package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/seo"
)

func (s *Server) seoLoop(ctx context.Context) {
	for i := range s.cfg.SEO {
		site := &s.cfg.SEO[i]
		var last int64
		s.db.QueryRow(`select coalesce(max(ts),0) from seo_runs where site=?`, site.ID).Scan(&last)
		if time.Since(time.UnixMilli(last)) < time.Duration(site.Every)*time.Hour {
			continue
		}
		s.runSEO(ctx, site)
	}
}

func (s *Server) runSEO(ctx context.Context, site *conf.SEOSite) *seo.Report {
	if _, busy := s.seoBusy.LoadOrStore(site.ID, true); busy {
		return nil
	}
	defer s.seoBusy.Delete(site.ID)
	rep := seo.Crawl(ctx, seo.NewClient(), seo.Site{ID: site.ID, URL: site.URL, MaxURLs: site.MaxURLs, Sitemaps: site.Sitemaps})
	s.persistSEO(site, rep)
	return rep
}

type pageFields struct {
	Status      int
	Title       string
	Description string
	Canonical   string
	H1          string
	Noindex     bool
}

func fieldsOf(p seo.Page) pageFields {
	return pageFields{p.Status, p.Title, p.Description, p.Canonical, p.H1, seo.Noindex(p)}
}

func (s *Server) persistSEO(site *conf.SEOSite, rep *seo.Report) {
	now := time.Now().UnixMilli()
	prev := map[string]seo.Page{}
	rows, err := s.db.Query(`select url, data from seo_pages where site=?`, site.ID)
	if err == nil {
		for rows.Next() {
			var u, d string
			rows.Scan(&u, &d)
			var p seo.Page
			if json.Unmarshal([]byte(d), &p) == nil {
				prev[u] = p
			}
		}
		rows.Close()
	}
	var prevRun struct {
		sitemap int
		robots  string
		hash    string
	}
	var prevData string
	s.db.QueryRow(`select sitemap, coalesce(robots,''), coalesce(data,'') from seo_runs where site=? order by ts desc limit 1`, site.ID).Scan(&prevRun.sitemap, &prevRun.robots, &prevData)
	var prevRep seo.Report
	json.Unmarshal([]byte(prevData), &prevRep)
	prevRun.hash = prevRep.RobotsHash
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	var changes []string
	current := map[string]bool{}
	okPages := 0
	for _, p := range rep.Pages {
		current[p.URL] = true
		if p.Status == 200 {
			okPages++
		}
		data, _ := json.Marshal(p)
		issues, _ := json.Marshal(p.Issues)
		tx.Exec(`insert into seo_pages(site, url, fetched, status, in_sitemap, data, issues) values(?,?,?,?,?,?,?)
			on conflict(site, url) do update set fetched=excluded.fetched, status=excluded.status, in_sitemap=excluded.in_sitemap, data=excluded.data, issues=excluded.issues`,
			site.ID, p.URL, now, p.Status, b2i(p.InSitemap), string(data), string(issues))
		old, had := prev[p.URL]
		if !had {
			continue
		}
		a, b := fieldsOf(old), fieldsOf(p)
		diff := func(field, o, n string) {
			if o == n {
				return
			}
			tx.Exec(`insert into seo_events(site, url, ts, field, old, new) values(?,?,?,?,?,?)`, site.ID, p.URL, now, field, o, n)
			changes = append(changes, fmt.Sprintf("%s: %s", field, p.URL))
		}
		if old.Err == "" && p.Err == "" {
			diff("status", fmt.Sprint(a.Status), fmt.Sprint(b.Status))
			if a.Status == 200 && b.Status == 200 {
				diff("title", a.Title, b.Title)
				diff("description", a.Description, b.Description)
				diff("canonical", a.Canonical, b.Canonical)
				diff("h1", a.H1, b.H1)
				diff("noindex", fmt.Sprint(a.Noindex), fmt.Sprint(b.Noindex))
			}
		}
	}
	tx.Exec(`delete from seo_pages where site=? and fetched < ?`, site.ID, now-7*24*3600*1000)
	if prevRun.hash != "" && rep.RobotsHash != "" && prevRun.hash != rep.RobotsHash {
		tx.Exec(`insert into seo_events(site, url, ts, field, old, new) values(?,?,?,?,?,?)`, site.ID, site.URL+"/robots.txt", now, "robots.txt", prevRun.robots, rep.Robots)
	}
	data, _ := json.Marshal(rep)
	tx.Exec(`insert into seo_runs(site, ts, urls, ok, issues, score, sitemap, robots, data) values(?,?,?,?,?,?,?,?,?)`,
		site.ID, now, len(rep.Pages), okPages, rep.Counts["error"]+rep.Counts["warning"], rep.Score, rep.SitemapURLs, rep.Robots, string(data))
	if err := tx.Commit(); err != nil {
		log.Printf("seo persist %s: %v", site.ID, err)
		return
	}
	if prevRun.hash != "" && rep.RobotsHash != "" && prevRun.hash != rep.RobotsHash {
		s.tg.send(fmt.Sprintf("🔵 <b>%s</b>: изменился robots.txt\n%s", esc(site.Name), robotsDiff(prevRun.robots, rep.Robots)), 0, nil)
	}
	s.seoConds(site, rep, prevRun.sitemap)
	s.flush()
}

func robotsDiff(a, b string) string {
	al := map[string]bool{}
	bl := map[string]bool{}
	for _, l := range strings.Split(a, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			al[l] = true
		}
	}
	for _, l := range strings.Split(b, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			bl[l] = true
		}
	}
	var out []string
	for l := range bl {
		if !al[l] {
			out = append(out, "+ "+l)
		}
	}
	for l := range al {
		if !bl[l] {
			out = append(out, "− "+l)
		}
	}
	sort.Strings(out)
	if len(out) > 15 {
		out = append(out[:15], "…")
	}
	return "<pre>" + esc(strings.Join(out, "\n")) + "</pre>"
}

func (s *Server) seoConds(site *conf.SEOSite, rep *seo.Report, prevSitemap int) {
	var conds []Cond
	key := "seo:" + site.ID + ":"
	for _, is := range rep.Issues {
		switch is.Code {
		case "robots-block-all":
			conds = append(conds, Cond{Key: key + "robots", Severity: "critical", Title: site.Name + ": сайт закрыт от поисковиков", Detail: esc(is.Text)})
		case "robots-status", "robots-fetch":
			conds = append(conds, Cond{Key: key + "robots-status", Severity: "warning", Title: site.Name + ": robots.txt не отдаётся", Detail: esc(is.Text)})
		case "sitemap-error", "sitemap-empty":
			conds = append(conds, Cond{Key: key + "sitemap", Severity: "warning", Title: site.Name + ": проблема с sitemap", Detail: esc(is.Text)})
		case "bot-diff":
			conds = append(conds, Cond{Key: key + "bots", Severity: "warning", Title: site.Name + ": поисковые роботы получают другую страницу", Detail: esc(is.Text)})
		}
	}
	if prevSitemap >= 10 && rep.SitemapURLs < prevSitemap*7/10 {
		conds = append(conds, Cond{Key: key + "sitemap-drop", Severity: "warning", Title: fmt.Sprintf("%s: в sitemap стало меньше адресов", site.Name),
			Detail: fmt.Sprintf("Было %d, стало %d", prevSitemap, rep.SitemapURLs)})
	}
	byCode := map[string][]string{}
	labels := map[string]string{
		"status": "в sitemap, но отвечают ошибкой", "noindex": "в sitemap, но с noindex", "robots-blocked": "в sitemap, но закрыты в robots.txt",
		"canonical-host": "canonical ведёт на другой домен", "title-missing": "без title", "fetch": "не загрузились",
	}
	for _, p := range rep.Pages {
		for _, is := range p.Issues {
			if is.Severity == "error" && labels[is.Code] != "" {
				byCode[is.Code] = append(byCode[is.Code], p.URL)
			}
		}
	}
	if len(byCode) > 0 {
		var b strings.Builder
		total := 0
		codes := make([]string, 0, len(byCode))
		for c := range byCode {
			codes = append(codes, c)
		}
		sort.Strings(codes)
		for _, c := range codes {
			urls := byCode[c]
			total += len(urls)
			fmt.Fprintf(&b, "\n<b>%d стр. %s</b>", len(urls), labels[c])
			for i, u := range urls {
				if i >= 3 {
					fmt.Fprintf(&b, "\n…и ещё %d", len(urls)-3)
					break
				}
				fmt.Fprintf(&b, "\n%s", esc(u))
			}
		}
		conds = append(conds, Cond{Key: key + "pages", Severity: "warning", Title: fmt.Sprintf("%s: SEO-ошибки на %d страницах", site.Name, total), Detail: strings.TrimPrefix(b.String(), "\n")})
	}
	s.reconcile("seo:"+site.ID, conds)
}

type seoSummary struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	URL      string            `json:"url"`
	At       int64             `json:"at"`
	Score    int               `json:"score"`
	Pages    int               `json:"pages"`
	OK       int               `json:"ok"`
	Sitemap  int               `json:"sitemap"`
	Counts   map[string]int    `json:"counts"`
	Issues   []seo.Issue       `json:"issues"`
	Bots     []seo.BotCheck    `json:"bots"`
	Broken   []seo.Broken      `json:"broken"`
	Sitemaps []seo.SitemapInfo `json:"sitemaps"`
	Running  bool              `json:"running"`
	Duration int               `json:"duration_ms"`
}

func (s *Server) seoSummaries() []seoSummary {
	var out []seoSummary
	for _, site := range s.cfg.SEO {
		sum := seoSummary{ID: site.ID, Name: site.Name, URL: site.URL}
		var data string
		s.db.QueryRow(`select ts, score, urls, ok, sitemap, coalesce(data,'') from seo_runs where site=? order by ts desc limit 1`, site.ID).
			Scan(&sum.At, &sum.Score, &sum.Pages, &sum.OK, &sum.Sitemap, &data)
		var rep seo.Report
		if json.Unmarshal([]byte(data), &rep) == nil {
			sum.Counts, sum.Issues, sum.Bots, sum.Broken, sum.Sitemaps, sum.Duration = rep.Counts, rep.Issues, rep.Bots, rep.Broken, rep.Sitemaps, rep.Duration
		}
		_, sum.Running = s.seoBusy.Load(site.ID)
		out = append(out, sum)
	}
	return out
}
