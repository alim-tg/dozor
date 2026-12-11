package seo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRobotsMatching(t *testing.T) {
	r := ParseRobots(`User-agent: *
Disallow: /admin
Disallow: /*?sort=
Allow: /admin/public
Sitemap: https://x.ru/sitemap.xml

User-agent: Yandex
Disallow: /
`)
	cases := []struct {
		agent, path string
		want        bool
	}{
		{"Googlebot", "/", true},
		{"Googlebot", "/admin/users", false},
		{"Googlebot", "/admin/public/page", true},
		{"Googlebot", "/list?sort=asc", false},
		{"YandexBot", "/", false},
	}
	for _, c := range cases {
		if got := r.Allowed(c.agent, c.path); got != c.want {
			t.Errorf("%s %s: got %v want %v", c.agent, c.path, got, c.want)
		}
	}
	if !r.BlocksAll("Yandex") || r.BlocksAll("Googlebot") {
		t.Errorf("BlocksAll is wrong")
	}
	if len(r.Sitemaps) != 1 {
		t.Errorf("sitemaps: %v", r.Sitemaps)
	}
}

func TestAnalyzeAndEvaluate(t *testing.T) {
	u, _ := url.Parse("https://x.ru/page")
	h := http.Header{"Content-Type": {"text/html"}}
	body := `<html lang="ru"><head><title>Страница про котов и собак</title>
<meta name="description" content="Короткое">
<meta name="robots" content="noindex, follow">
<link rel="canonical" href="https://other.ru/page">
<script type="application/ld+json">{"@type":"Organization"}</script>
<script type="application/ld+json">{broken</script>
</head><body><h1>Коты</h1><h1>Собаки</h1><img src="a.png"><a href="/about">о нас</a><a href="https://ext.com/">внешняя</a></body></html>`
	p := Analyze(u, h, []byte(body))
	p.Status, p.InSitemap = 200, true
	if p.Title != "Страница про котов и собак" || p.Lang != "ru" || p.H1Count != 2 || p.JSONLD != 2 || p.JSONLDBad != 1 || p.ImgNoAlt != 1 {
		t.Fatalf("analyze: %+v", p)
	}
	if len(p.Links) != 1 || p.Links[0] != "https://x.ru/about" {
		t.Fatalf("links: %v", p.Links)
	}
	p.Evaluate()
	codes := map[string]string{}
	for _, is := range p.Issues {
		codes[is.Code] = is.Severity
	}
	for code, sev := range map[string]string{"noindex": "error", "canonical-host": "error", "desc-short": "notice", "h1-many": "notice", "jsonld-bad": "warning"} {
		if codes[code] != sev {
			t.Errorf("issue %s: got %q want %q (all %v)", code, codes[code], sev, codes)
		}
	}
}

func TestCrawlFindsProblems(t *testing.T) {
	var srv *httptest.Server
	mux := http.NewServeMux()
	page := func(title string) string {
		return fmt.Sprintf(`<html lang="ru"><head><title>%s</title><meta name="description" content="Достаточно длинное описание страницы для поисковой выдачи, больше пятидесяти символов"><link rel="canonical" href="%s"></head><body><h1>Заголовок</h1>%s<a href="/missing">битая</a></body></html>`,
			title, "{{self}}", strings.Repeat("слово ", 100))
	}
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "User-agent: *\nDisallow: /private\nSitemap: %s/sitemap.xml\n", srv.URL)
	})
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<?xml version="1.0"?><urlset><url><loc>%[1]s/</loc></url><url><loc>%[1]s/a</loc></url><url><loc>%[1]s/gone</loc></url><url><loc>%[1]s/private</loc></url></urlset>`, srv.URL)
	})
	serve := func(title string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(strings.Replace(page(title), "{{self}}", srv.URL+r.URL.Path, 1)))
		}
	}
	mux.HandleFunc("/{$}", serve("Главная страница сайта"))
	mux.HandleFunc("/a", serve("Страница А на сайте"))
	mux.HandleFunc("/private", serve("Закрытая страница сайта"))
	mux.HandleFunc("/gone", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	srv = httptest.NewServer(mux)
	defer srv.Close()
	rep := Crawl(context.Background(), NewClient(), Site{ID: "t", URL: srv.URL, MaxURLs: 50})
	if rep.SitemapURLs != 4 || len(rep.Pages) != 4 {
		t.Fatalf("sitemap %d pages %d", rep.SitemapURLs, len(rep.Pages))
	}
	found := map[string]bool{}
	for _, p := range rep.Pages {
		for _, is := range p.Issues {
			found[is.Code+" "+strings.TrimPrefix(p.URL, srv.URL)] = true
		}
	}
	for _, want := range []string{"status /gone", "robots-blocked /private"} {
		if !found[want] {
			t.Errorf("missing issue %q in %v", want, found)
		}
	}
	if len(rep.Broken) != 1 || !strings.HasSuffix(rep.Broken[0].URL, "/missing") {
		t.Errorf("broken: %+v", rep.Broken)
	}
	for _, b := range rep.Bots {
		if !b.Same {
			t.Errorf("bot %s differs: %+v", b.Agent, b)
		}
	}
	if rep.Score <= 0 || rep.Score >= 100 {
		t.Errorf("score %d", rep.Score)
	}
}
