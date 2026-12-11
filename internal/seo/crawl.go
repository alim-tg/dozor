package seo

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const UA = "Mozilla/5.0 (compatible; DozorSEO/1.0; +https://github.com/alim-tg/dozor)"
const GoogleUA = "Mozilla/5.0 (Linux; Android 6.0.1; Nexus 5X Build/MMB29P) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
const YandexUA = "Mozilla/5.0 (compatible; YandexBot/3.0; +http://yandex.com/bots)"

type Site struct {
	ID       string
	URL      string
	MaxURLs  int
	Sitemaps []string
}

type SitemapInfo struct {
	URL    string `json:"url"`
	Status int    `json:"status"`
	Count  int    `json:"count"`
	Err    string `json:"err,omitempty"`
}

type BotCheck struct {
	Agent  string `json:"agent"`
	Status int    `json:"status"`
	Title  string `json:"title"`
	Same   bool   `json:"same"`
	Err    string `json:"err,omitempty"`
	Ms     int    `json:"ms"`
}

type Broken struct {
	From   string `json:"from"`
	URL    string `json:"url"`
	Status int    `json:"status"`
	Err    string `json:"err,omitempty"`
}

type Report struct {
	Site         string         `json:"site"`
	At           int64          `json:"at"`
	RobotsStatus int            `json:"robots_status"`
	Robots       string         `json:"robots"`
	RobotsHash   string         `json:"robots_hash"`
	Sitemaps     []SitemapInfo  `json:"sitemaps"`
	SitemapURLs  int            `json:"sitemap_urls"`
	Pages        []Page         `json:"-"`
	Bots         []BotCheck     `json:"bots"`
	Broken       []Broken       `json:"broken"`
	Issues       []Issue        `json:"issues"`
	Score        int            `json:"score"`
	Counts       map[string]int `json:"counts"`
	Duration     int            `json:"duration_ms"`
}

type crawler struct {
	client *http.Client
	site   Site
	base   *url.URL
}

func NewClient() *http.Client {
	return &http.Client{
		Timeout: 25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *crawler) get(ctx context.Context, u, ua string, limit int64) (int, http.Header, []byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Language", "ru,en;q=0.8")
	start := time.Now()
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	ttfb := int(time.Since(start).Milliseconds())
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return resp.StatusCode, resp.Header, body, ttfb, err
}

func Crawl(ctx context.Context, client *http.Client, site Site) *Report {
	started := time.Now()
	base, _ := url.Parse(site.URL)
	c := &crawler{client: client, site: site, base: base}
	rep := &Report{Site: site.ID, At: started.UnixMilli(), Counts: map[string]int{}}
	robots := &Robots{}
	status, _, body, _, err := c.get(ctx, site.URL+"/robots.txt", UA, 512<<10)
	rep.RobotsStatus = status
	switch {
	case err != nil:
		rep.Issues = append(rep.Issues, Issue{"robots-fetch", "error", "robots.txt не загрузился: " + err.Error()})
	case status == 200:
		rep.Robots = string(body)
		sum := sha1.Sum(body)
		rep.RobotsHash = hex.EncodeToString(sum[:])
		robots = ParseRobots(rep.Robots)
	case status == 404:
		rep.Issues = append(rep.Issues, Issue{"robots-missing", "notice", "нет robots.txt"})
	default:
		rep.Issues = append(rep.Issues, Issue{"robots-status", "error", fmt.Sprintf("robots.txt отвечает HTTP %d, роботы могут перестать обходить сайт", status)})
	}
	for _, ua := range []string{"Googlebot", "Yandex"} {
		if robots.BlocksAll(ua) {
			rep.Issues = append(rep.Issues, Issue{"robots-block-all", "critical", "robots.txt закрывает весь сайт для " + ua})
		}
	}
	maps := site.Sitemaps
	if len(maps) == 0 {
		maps = robots.Sitemaps
	}
	if len(maps) == 0 {
		maps = []string{site.URL + "/sitemap.xml"}
	}
	inSitemap := map[string]bool{}
	var order []string
	seenMaps := map[string]bool{}
	var walkMap func(u string, depth int)
	walkMap = func(u string, depth int) {
		if seenMaps[u] || depth > 2 || len(seenMaps) > 30 {
			return
		}
		seenMaps[u] = true
		info := SitemapInfo{URL: u}
		st, _, data, _, err := c.get(ctx, u, UA, 50<<20)
		info.Status = st
		if err != nil {
			info.Err = err.Error()
		} else if st != 200 {
			info.Err = fmt.Sprintf("HTTP %d", st)
		} else {
			urls, children, perr := ParseSitemap(data)
			if perr != nil {
				info.Err = perr.Error()
			}
			info.Count = len(urls)
			for _, x := range urls {
				x = normalize(x)
				if !inSitemap[x] {
					inSitemap[x] = true
					order = append(order, x)
				}
			}
			rep.Sitemaps = append(rep.Sitemaps, info)
			for _, ch := range children {
				walkMap(ch, depth+1)
			}
			return
		}
		rep.Sitemaps = append(rep.Sitemaps, info)
	}
	for _, m := range maps {
		walkMap(m, 0)
	}
	rep.SitemapURLs = len(order)
	for _, s := range rep.Sitemaps {
		if s.Err != "" {
			rep.Issues = append(rep.Issues, Issue{"sitemap-error", "warning", "sitemap " + s.URL + ": " + s.Err})
		}
	}
	if len(order) == 0 {
		rep.Issues = append(rep.Issues, Issue{"sitemap-empty", "warning", "в sitemap нет адресов"})
	}
	home := c.resolveHome(ctx)
	targets := []string{home}
	for _, u := range order {
		if len(targets) >= site.MaxURLs {
			break
		}
		if u != targets[0] {
			targets = append(targets, u)
		}
	}
	rep.Pages = c.fetchPages(ctx, targets, inSitemap, robots)
	crawled := map[string]bool{}
	for _, p := range rep.Pages {
		crawled[p.URL] = true
		if p.FinalURL != "" {
			crawled[p.FinalURL] = true
		}
	}
	rep.Broken = c.checkLinks(ctx, rep.Pages, crawled, 150)
	if len(rep.Broken) > 0 {
		rep.Issues = append(rep.Issues, Issue{"broken-links", "warning", fmt.Sprintf("%d битых внутренних ссылок", len(rep.Broken))})
	}
	rep.Bots = c.botChecks(ctx, home)
	for _, b := range rep.Bots {
		if b.Agent != "Обычный браузер" && !b.Same {
			rep.Issues = append(rep.Issues, Issue{"bot-diff", "warning", fmt.Sprintf("%s получает другой ответ: HTTP %d %s", b.Agent, b.Status, b.Err)})
		}
	}
	duplicates(rep)
	score(rep)
	rep.Duration = int(time.Since(started).Milliseconds())
	return rep
}

func (c *crawler) fetchPages(ctx context.Context, targets []string, inSitemap map[string]bool, robots *Robots) []Page {
	pages := make([]Page, len(targets))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, u := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, u string) {
			defer wg.Done()
			defer func() { <-sem }()
			pages[i] = c.fetchPage(ctx, u, inSitemap[u], robots)
			time.Sleep(150 * time.Millisecond)
		}(i, u)
	}
	wg.Wait()
	return pages
}

func (c *crawler) fetchPage(ctx context.Context, u string, sm bool, robots *Robots) Page {
	pu, err := url.Parse(u)
	if err != nil {
		p := Page{URL: u, Err: err.Error(), InSitemap: sm}
		p.Evaluate()
		return p
	}
	status, hdr, body, ttfb, err := c.get(ctx, u, UA, 4<<20)
	var p Page
	if err != nil {
		p = Page{URL: u, Err: err.Error()}
	} else {
		p = Analyze(pu, hdr, body)
		p.Status, p.TTFB = status, ttfb
		if loc := hdr.Get("Location"); loc != "" {
			if lu, e := pu.Parse(loc); e == nil {
				p.FinalURL = lu.String()
			}
		}
	}
	p.InSitemap = sm
	p.Blocked = !robots.Allowed("Googlebot", pu.EscapedPath()) || !robots.Allowed("Yandex", pu.EscapedPath())
	p.Evaluate()
	return p
}

func (c *crawler) checkLinks(ctx context.Context, pages []Page, crawled map[string]bool, limit int) []Broken {
	from := map[string]string{}
	var list []string
	for _, p := range pages {
		for _, l := range p.Links {
			n := normalize(l)
			if crawled[n] || from[n] != "" {
				continue
			}
			from[n] = p.URL
			list = append(list, n)
		}
	}
	sort.Strings(list)
	if len(list) > limit {
		list = list[:limit]
	}
	var mu sync.Mutex
	var out []Broken
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for _, u := range list {
		wg.Add(1)
		sem <- struct{}{}
		go func(u string) {
			defer wg.Done()
			defer func() { <-sem }()
			st, _, _, _, err := c.get(ctx, u, UA, 64<<10)
			if err != nil || st >= 400 {
				b := Broken{From: from[u], URL: u, Status: st}
				if err != nil {
					b.Err = err.Error()
				}
				mu.Lock()
				out = append(out, b)
				mu.Unlock()
			}
		}(u)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out
}

func (c *crawler) resolveHome(ctx context.Context) string {
	home := normalize(c.site.URL + "/")
	for i := 0; i < 3; i++ {
		st, hdr, _, _, err := c.get(ctx, home, UA, 1<<20)
		if err != nil || st < 300 || st >= 400 {
			return home
		}
		hu, _ := url.Parse(home)
		next, err := hu.Parse(hdr.Get("Location"))
		if err != nil || next.Host != hu.Host {
			return home
		}
		home = normalize(next.String())
	}
	return home
}

func (c *crawler) botChecks(ctx context.Context, home string) []BotCheck {
	agents := []struct{ name, ua string }{{"Обычный браузер", UA}, {"Googlebot", GoogleUA}, {"YandexBot", YandexUA}}
	out := make([]BotCheck, len(agents))
	for i, a := range agents {
		start := time.Now()
		st, hdr, body, _, err := c.get(ctx, home, a.ua, 4<<20)
		b := BotCheck{Agent: a.name, Status: st, Ms: int(time.Since(start).Milliseconds())}
		if err != nil {
			b.Err = err.Error()
		} else {
			b.Title = Analyze(c.base, hdr, body).Title
		}
		out[i] = b
	}
	for i := range out {
		out[i].Same = out[i].Err == "" && out[i].Status == out[0].Status && out[i].Title == out[0].Title
	}
	return out
}

func duplicates(rep *Report) {
	titles := map[string][]int{}
	descs := map[string][]int{}
	for i, p := range rep.Pages {
		if p.Status != 200 || Noindex(p) {
			continue
		}
		if p.Title != "" {
			titles[p.Title] = append(titles[p.Title], i)
		}
		if p.Description != "" {
			descs[p.Description] = append(descs[p.Description], i)
		}
	}
	for _, idx := range titles {
		if len(idx) > 1 {
			for _, i := range idx {
				rep.Pages[i].Issues = append(rep.Pages[i].Issues, Issue{"title-dup", "warning", fmt.Sprintf("такой же title ещё у %d страниц", len(idx)-1)})
			}
		}
	}
	for _, idx := range descs {
		if len(idx) > 1 {
			for _, i := range idx {
				rep.Pages[i].Issues = append(rep.Pages[i].Issues, Issue{"desc-dup", "notice", fmt.Sprintf("такой же description ещё у %d страниц", len(idx)-1)})
			}
		}
	}
}

func score(rep *Report) {
	if len(rep.Pages) == 0 {
		rep.Score = 0
		return
	}
	total := 0.0
	for _, p := range rep.Pages {
		s := 100.0
		for _, is := range p.Issues {
			rep.Counts[is.Severity]++
			switch is.Severity {
			case "error":
				s -= 25
			case "warning":
				s -= 8
			case "notice":
				s -= 2
			}
		}
		if s < 0 {
			s = 0
		}
		total += s
	}
	sc := total / float64(len(rep.Pages))
	for _, is := range rep.Issues {
		rep.Counts["site_"+is.Severity]++
		switch is.Severity {
		case "critical":
			sc -= 40
		case "error":
			sc -= 15
		case "warning":
			sc -= 5
		}
	}
	if sc < 0 {
		sc = 0
	}
	rep.Score = int(sc + 0.5)
}

type urlset struct {
	URLs []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

func ParseSitemap(data []byte) ([]string, []string, error) {
	if len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, nil, err
		}
		data, err = io.ReadAll(io.LimitReader(zr, 100<<20))
		if err != nil {
			return nil, nil, err
		}
	}
	var s urlset
	if err := xml.Unmarshal(data, &s); err != nil {
		return nil, nil, fmt.Errorf("sitemap не разбирается как XML: %w", err)
	}
	var urls, maps []string
	for _, u := range s.URLs {
		if v := strings.TrimSpace(u.Loc); v != "" {
			urls = append(urls, v)
		}
	}
	for _, m := range s.Sitemaps {
		if v := strings.TrimSpace(m.Loc); v != "" {
			maps = append(maps, v)
		}
	}
	return urls, maps, nil
}
