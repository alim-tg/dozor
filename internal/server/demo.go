package server

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/probe"
	"github.com/alim-tg/dozor/internal/seo"
)

type demoNode struct {
	name, title, region, provider, ip string
	base                              float64
	probe                             bool
	containers                        []string
}

var demoNodes = []demoNode{
	{"fra", "Frankfurt", "DE", "Hetzner", "203.0.113.10", 95, true, []string{"traefik", "shop-web", "shop-api", "worker", "redis"}},
	{"ams", "Amsterdam", "NL", "OVHcloud", "203.0.113.20", 110, true, []string{"traefik", "blog", "docs", "umami", "umami-db"}},
	{"nyc", "New York", "US", "DigitalOcean", "203.0.113.30", 210, true, []string{"traefik", "legacy-api"}},
	{"sgp", "Singapore", "SG", "Vultr", "203.0.113.40", 290, true, []string{"traefik", "edge-cache"}},
	{"db", "Database box", "DE", "Hetzner", "203.0.113.50", 0, false, []string{"postgres", "pgbouncer", "backup"}},
}

type demoCheck struct {
	id, name, group, url string
	weight               float64
	ru, world, critical  bool
	location             string
	cert                 int
	flaky                float64
}

var demoChecks = []demoCheck{
	{"shop", "Shop", "Shop", "https://shop.example.com/", 1.6, true, true, true, "", 64, 0.002},
	{"shop-api", "Shop API", "Shop", "https://api.example.com/health", 0.6, true, false, true, "", 64, 0.001},
	{"shop-www", "www → apex", "Shop", "https://www.shop.example.com/", 0.4, false, false, false, "https://shop.example.com/", 64, 0},
	{"blog", "Blog", "Content", "https://blog.example.com/", 1.2, true, true, true, "", 41, 0.001},
	{"docs", "Docs", "Content", "https://docs.example.com/", 0.9, false, true, true, "", 41, 0},
	{"status", "Status page", "Content", "https://status.example.com/", 0.5, false, false, false, "", 77, 0},
	{"legacy", "Legacy API", "Infra", "https://legacy.example.com/v1/ping", 1.1, false, false, true, "", 9, 0.02},
}

func DemoConfig(listen string) *conf.Config {
	c := &conf.Config{PublicURL: "", Timezone: "Europe/Berlin", Listen: listen}
	c.Telegram.Owner = "demo"
	for _, n := range demoNodes {
		c.Nodes = append(c.Nodes, conf.Node{Name: n.name, Title: n.title, Region: n.region, Provider: n.provider, IP: n.ip, Probe: n.probe, Watchdog: n.name == "fra"})
	}
	for _, d := range demoChecks {
		critical := d.critical
		c.Checks = append(c.Checks, conf.Check{ID: d.id, Name: d.name, Group: d.group, URL: d.url, RU: d.ru, World: d.world, Location: d.location, Critical: &critical, Assets: d.id == "shop" || d.id == "blog"})
	}
	c.External.WorldCountries = []string{"TR", "UZ", "KZ", "DE", "US"}
	c.SEO = []conf.SEOSite{{ID: "shop", Name: "Shop", URL: "https://shop.example.com"}, {ID: "blog", Name: "Blog", URL: "https://blog.example.com"}}
	c.RUM.DSN = "demo"
	c.Domains = []string{"example.com", "example.org"}
	return c
}

func NewDemo(listen, version string) (*Server, error) {
	dir, err := os.MkdirTemp("", "dozor-demo-")
	if err != nil {
		return nil, err
	}
	cfg := DemoConfig(listen)
	cfg.Data = dir
	if err := cfg.Prepare(); err != nil {
		return nil, err
	}
	os.Setenv("DOZOR_DEV_AUTH", "1")
	s, err := New(cfg, version)
	if err != nil {
		return nil, err
	}
	s.demo = true
	s.devAuth = true
	s.tg = newTelegram("", s)
	s.seedDemo()
	s.warmup()
	return s, nil
}

func wave(t time.Time, phase float64) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	return 0.5 + 0.5*math.Sin((h-9+phase)/24*2*math.Pi)
}

func (s *Server) demoResult(r *rand.Rand, d demoCheck, n demoNode, t time.Time) probe.Result {
	load := wave(t, 0)
	total := n.base*d.weight*(0.85+0.35*load) + r.NormFloat64()*n.base*0.08
	if total < 20 {
		total = 20
	}
	res := probe.Result{Check: d.id, At: t.UnixMilli(), OK: true, Status: 200, IP: "203.0.113.10", CertDays: d.cert, CertIssuer: "Let's Encrypt R11"}
	if d.location != "" {
		res.Status = 301
	}
	res.DNS = int(4 + r.Float64()*18)
	res.Connect = int(total * 0.18)
	res.TLS = int(total * 0.24)
	res.TTFB = int(total * 0.42)
	res.Transfer = int(total) - res.DNS - res.Connect - res.TLS - res.TTFB
	if res.Transfer < 1 {
		res.Transfer = 1
	}
	res.Total = res.DNS + res.Connect + res.TLS + res.TTFB + res.Transfer
	res.Bytes = int64(40000 + r.Intn(160000))
	if r.Float64() < d.flaky {
		res.OK, res.Kind, res.Err, res.Status = false, "timeout", "таймаут", 0
	}
	return res
}

func inWindow(t time.Time, ago, mins time.Duration) bool {
	start := time.Now().Add(-ago)
	return !t.Before(start) && t.Before(start.Add(mins))
}

func (s *Server) seedDemo() {
	r := rand.New(rand.NewSource(42))
	now := time.Now()
	first := now.Add(-90 * 24 * time.Hour)
	s.kvSet("first_data", fmt.Sprint(first.UnixMilli()))
	tx, _ := s.db.Begin()
	stmt, _ := tx.Prepare(`insert into results(check_id, loc, source, ts, ok, kind, err, status, total, dns, conn, tls, ttfb, transfer, bytes, ip, cert_days) values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	roll, _ := tx.Prepare(`insert or replace into rollup_hour(check_id, loc, hour, n, fails, p50, p95, dns, conn, tls, ttfb, transfer) values(?,?,?,?,?,?,?,?,?,?,?,?)`)
	for _, d := range demoChecks {
		for _, n := range demoNodes {
			if !n.probe {
				continue
			}
			for t := first.Truncate(time.Hour); t.Before(now.Add(-7 * 24 * time.Hour)); t = t.Add(time.Hour) {
				x := s.demoResult(r, d, n, t)
				fails := 0
				if r.Float64() < d.flaky*3 {
					fails = 1
				}
				roll.Exec(d.id, n.name, t.Unix(), 60, fails, x.Total, int(float64(x.Total)*1.6), x.DNS, x.Connect, x.TLS, x.TTFB, x.Transfer)
			}
			for t := now.Add(-7 * 24 * time.Hour); t.Before(now.Add(-2 * time.Minute)); t = t.Add(5 * time.Minute) {
				x := s.demoResult(r, d, n, t)
				if (d.id == "legacy" && inWindow(t, 50*time.Hour, 25*time.Minute)) || (d.id == "shop" && inWindow(t, 121*time.Hour, 8*time.Minute)) {
					x.OK, x.Kind, x.Err, x.Status = false, "status", "HTTP 502", 502
				}
				stmt.Exec(x.Check, n.name, "node", x.At, b2i(x.OK), x.Kind, x.Err, x.Status, x.Total, x.DNS, x.Connect, x.TLS, x.TTFB, x.Transfer, x.Bytes, x.IP, x.CertDays)
			}
		}
	}
	stmt.Close()
	roll.Close()
	mh, _ := tx.Prepare(`insert or replace into metrics_hour(node, hour, cpu, cpu_max, load1, mem_used, mem_max, disk_used, net_rx, net_tx) values(?,?,?,?,?,?,?,?,?,?)`)
	mt, _ := tx.Prepare(`insert into metrics(node, ts, cpu, load1, mem_total, mem_avail, swap_total, swap_free, disk_total, disk_free, net_rx, net_tx, uptime, oom) values(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	for i, n := range demoNodes {
		for t := first.Truncate(time.Hour); t.Before(now.Add(-7 * 24 * time.Hour)); t = t.Add(time.Hour) {
			cpu := 8 + 30*wave(t, float64(i)) + r.Float64()*5
			disk := 48 + float64(i)*6 + 10*float64(t.Sub(first))/float64(now.Sub(first))
			mh.Exec(n.name, t.Unix(), cpu, cpu*1.8, cpu/40, 52+12*wave(t, 2), 70, disk, 2e5+1e6*wave(t, 0), 3e5+2e6*wave(t, 0))
		}
		for t := now.Add(-7 * 24 * time.Hour); t.Before(now); t = t.Add(5 * time.Minute) {
			m := s.demoMetrics(r, i, n, t, first, now)
			mt.Exec(n.name, t.UnixMilli(), m.CPU, m.Load[0], m.MemTotal, m.MemAvail, m.SwapTotal, m.SwapFree, m.Disks[0].Total, m.Disks[0].Free, m.NetRx, m.NetTx, m.Uptime, 0)
		}
	}
	mh.Close()
	mt.Close()
	inc := func(key, scope, sev, title, detail string, ago, dur time.Duration) {
		opened := now.Add(-ago)
		var resolved any
		if dur > 0 {
			resolved = opened.Add(dur).UnixMilli()
		}
		tx.Exec(`insert into incidents(key, scope, severity, title, detail, opened, resolved, notified) values(?,?,?,?,?,?,?,?)`, key, scope, sev, title, detail, opened.UnixMilli(), resolved, opened.UnixMilli())
	}
	inc("down:shop", "checks", "critical", "Shop недоступен", "https://shop.example.com/\n❌ Frankfurt: HTTP 502\n❌ Amsterdam: HTTP 502\n❌ New York: HTTP 502\nIP: 203.0.113.10 (Frankfurt)", 121*time.Hour, 8*time.Minute)
	inc("down:legacy", "checks", "critical", "Legacy API недоступен", "https://legacy.example.com/v1/ping\n❌ все узлы: HTTP 502", 50*time.Hour, 25*time.Minute)
	inc("region:blog:gp:UZ", "checks", "warning", "Blog не открывается из Узбекистана", "Tashkent: таймаут", 75*time.Hour, 42*time.Minute)
	inc("loop:nyc:legacy-api", "nodes", "critical", "New York: контейнер legacy-api перезапускается по кругу", "4 перезапуска за 15 минут", 50*time.Hour, 27*time.Minute)
	inc("disk:db:/", "nodes", "warning", "Database box: диск / занят на 86%", "Свободно 11 ГБ из 80 ГБ", 26*time.Hour, 3*time.Hour)
	inc("seo:blog:sitemap-drop", "seo:blog", "warning", "Blog: в sitemap стало меньше адресов", "Было 212, стало 96", 9*24*time.Hour, 6*time.Hour)
	for _, d := range []string{"example.com", "example.org"} {
		exp := now.AddDate(0, 7, 0)
		if d == "example.org" {
			exp = now.AddDate(0, 0, 47)
		}
		tx.Exec(`insert into domains(name, expires, registrar, checked) values(?,?,?,?)`, d, exp.UnixMilli(), "Example Registrar Inc.", now.UnixMilli())
	}
	for _, rec := range []struct{ name, typ, ans string }{{"shop.example.com", "A", "203.0.113.10"}, {"api.example.com", "A", "203.0.113.10"}, {"blog.example.com", "A", "203.0.113.20"}, {"shop.example.com", "AAAA", ""}} {
		for _, src := range []string{"NS ns1.example-dns.net", "NS ns2.example-dns.net", "Google 8.8.8.8", "Cloudflare 1.1.1.1", "Яндекс 77.88.8.8"} {
			tx.Exec(`insert or replace into dns_state(name, type, source, answer, ok, checked) values(?,?,?,?,1,?)`, rec.name, rec.typ, src, rec.ans, now.UnixMilli())
		}
	}
	for d := 60; d >= 1; d-- {
		day := now.AddDate(0, 0, -d)
		for _, site := range []struct {
			id    string
			score int
			urls  int
		}{{"shop", 88 + d%5, 340}, {"blog", 91 - d%4, 212}} {
			urls := site.urls
			if site.id == "blog" && d <= 9 && d >= 8 {
				urls = 96
			}
			tx.Exec(`insert into seo_runs(site, ts, urls, ok, issues, score, sitemap, robots, data) values(?,?,?,?,?,?,?,?,?)`, site.id, day.UnixMilli(), min(urls, 300), min(urls, 300)-2, 6, site.score, urls, "User-agent: *\nAllow: /\nSitemap: https://"+site.id+".example.com/sitemap.xml", "{}")
		}
	}
	for i, ev := range []struct{ site, url, field, old, nw string }{
		{"shop", "https://shop.example.com/", "title", "Shop — handmade ceramics", "Shop — handmade ceramics and tableware"},
		{"shop", "https://shop.example.com/sale", "noindex", "false", "true"},
		{"blog", "https://blog.example.com/posts/glaze-guide", "description", "", "A practical guide to food-safe glazes"},
		{"blog", "https://blog.example.com/", "h1", "Notes", "Studio notes"},
	} {
		tx.Exec(`insert into seo_events(site, url, ts, field, old, new) values(?,?,?,?,?,?)`, ev.site, ev.url, now.Add(-time.Duration(6+i*19)*time.Hour).UnixMilli(), ev.field, ev.old, ev.nw)
	}
	countries := []struct {
		cc    string
		share float64
		lcp   float64
		ttfb  float64
	}{{"DE", 0.27, 1700, 320}, {"US", 0.21, 2100, 450}, {"RU", 0.18, 2600, 610}, {"TR", 0.09, 2300, 520}, {"GB", 0.08, 1800, 380}, {"FR", 0.06, 1900, 400}, {"UZ", 0.04, 3100, 820}, {"KZ", 0.03, 2800, 700}, {"NL", 0.04, 1600, 290}}
	for _, site := range []struct {
		name  string
		daily float64
	}{{"shop.example.com", 1400}, {"blog.example.com", 620}} {
		for t := now.Add(-35 * 24 * time.Hour).Truncate(time.Hour); t.Before(now); t = t.Add(time.Hour) {
			weekend := 1.0
			if wd := t.Weekday(); wd == time.Saturday || wd == time.Sunday {
				weekend = 0.78
			}
			hourly := site.daily / 24 * (0.35 + 1.3*wave(t, 1)) * weekend
			for _, c := range countries {
				share := c.share
				lcp := c.lcp
				if c.cc == "RU" && site.name == "shop.example.com" && now.Sub(t) < 26*time.Hour {
					share *= 0.3
					lcp *= 1.9
				}
				sessions := int64(hourly*share*(0.8+0.4*r.Float64()) + 0.5)
				if sessions == 0 {
					continue
				}
				views := sessions*2 + int64(r.Intn(int(sessions)+1))
				errs := int64(0)
				if r.Float64() < 0.08 {
					errs = 1
				}
				tx.Exec(`insert or replace into rum_hourly(site, country, hour, sessions, views, errors, lcp, inp, cls, ttfb, vitals) values(?,?,?,?,?,?,?,?,?,?,?)`,
					site.name, c.cc, t.Unix(), sessions, views, errs, lcp*(0.9+0.2*r.Float64()), 120+r.Float64()*140, 0.02+r.Float64()*0.08, c.ttfb*(0.9+0.2*r.Float64()), sessions/2+1)
			}
		}
	}
	tx.Commit()
	for _, site := range s.cfg.SEO {
		s.persistSEO(&site, demoSEOReport(site.ID, r))
	}
	s.demoExternal(r)
	s.rumConds()
	s.outbox = nil
	s.mu.Lock()
	for i, n := range demoNodes {
		s.nodes[n.name] = &NodeState{Name: n.name, LastSeen: now, IP: n.ip, Version: s.version, Metrics: s.demoMetrics(r, i, n, now, first, now), Containers: demoContainers(r, n), Docker: true}
	}
	s.mu.Unlock()
}

func (s *Server) demoMetrics(r *rand.Rand, i int, n demoNode, t, first, now time.Time) *probe.Metrics {
	total := uint64(4) << 30
	if n.name == "db" {
		total = 8 << 30
	}
	cpu := 8 + 30*wave(t, float64(i)) + r.Float64()*6
	mem := 0.52 + 0.12*wave(t, 2) + r.Float64()*0.03
	disk := (48 + float64(i)*6 + 10*float64(t.Sub(first))/float64(now.Sub(first))) / 100
	if n.name == "db" {
		disk += 0.08
	}
	dt := uint64(80) << 30
	return &probe.Metrics{Hostname: n.name, OS: "Ubuntu 24.04 LTS", CPUs: 2 + i%3*2, CPU: cpu, Load: [3]float64{cpu / 40, cpu / 45, cpu / 50},
		MemTotal: total, MemAvail: uint64(float64(total) * (1 - mem)), SwapTotal: 2 << 30, SwapFree: 2<<30 - 120<<20,
		Disks: []probe.Disk{{Mount: "/", Total: dt, Free: uint64(float64(dt) * (1 - disk))}}, NetRx: 2e5 + 1e6*wave(t, 0), NetTx: 3e5 + 2e6*wave(t, 0), Uptime: float64(19*24*3600 + i*86400)}
}

func demoContainers(r *rand.Rand, n demoNode) []probe.Container {
	var out []probe.Container
	for i, c := range n.containers {
		out = append(out, probe.Container{Name: c, Image: c + ":latest", State: "running", Status: fmt.Sprintf("Up %d days", 3+i), Mem: uint64(40+r.Intn(300)) << 20, MemLimit: 512 << 20, CPU: r.Float64() * 12, Restarts: 0})
	}
	return out
}

func demoSEOReport(site string, r *rand.Rand) *seo.Report {
	rep := &seo.Report{Site: site, At: time.Now().UnixMilli(), RobotsStatus: 200, Robots: "User-agent: *\nAllow: /\nSitemap: https://" + site + ".example.com/sitemap.xml", RobotsHash: "demo", Counts: map[string]int{}, Duration: 41000}
	rep.Sitemaps = []seo.SitemapInfo{{URL: "https://" + site + ".example.com/sitemap.xml", Status: 200, Count: 340}}
	rep.SitemapURLs = 340
	base := "https://" + site + ".example.com"
	paths := []string{"/", "/about", "/contact", "/catalog", "/catalog/bowls", "/catalog/mugs", "/catalog/plates", "/sale", "/journal", "/journal/glaze-guide", "/journal/kiln-diary", "/shipping", "/returns", "/faq"}
	for i := 0; i < 40; i++ {
		path := paths[i%len(paths)]
		if i >= len(paths) {
			path = fmt.Sprintf("/catalog/item-%d", 100+i)
		}
		p := seo.Page{URL: base + path, Status: 200, TTFB: 120 + r.Intn(400), Bytes: 60000 + r.Intn(90000), ContentType: "text/html; charset=utf-8",
			Title: titleCase(strings.ReplaceAll(strings.Trim(path, "/"), "/", " · ")) + " — " + titleCase(site), Description: "Handmade ceramics, small batches, shipped from the studio. Care guides and seasonal collections.",
			Canonical: base + path, Lang: "en", H1: "Studio", H1Count: 1, OGImage: base + "/og.png", Words: 300 + r.Intn(900), InSitemap: true}
		switch {
		case path == "/sale":
			p.Robots = "noindex, follow"
		case i == 17 || i == 23:
			p.Description = ""
		case i == 29:
			p.Status = 404
		case i == 31:
			p.TTFB = 1900
		}
		p.Evaluate()
		rep.Pages = append(rep.Pages, p)
	}
	rep.Bots = []seo.BotCheck{{Agent: "Обычный браузер", Status: 200, Title: "Shop", Same: true, Ms: 210}, {Agent: "Googlebot", Status: 200, Title: "Shop", Same: true, Ms: 230}, {Agent: "YandexBot", Status: 200, Title: "Shop", Same: true, Ms: 260}}
	rep.Broken = []seo.Broken{{From: base + "/journal/kiln-diary", URL: base + "/journal/old-kiln", Status: 404}}
	rep.Issues = []seo.Issue{{Code: "broken-links", Severity: "warning", Text: "1 битая внутренняя ссылка"}}
	total := 0.0
	for _, p := range rep.Pages {
		sc := 100.0
		for _, is := range p.Issues {
			rep.Counts[is.Severity]++
			switch is.Severity {
			case "error":
				sc -= 25
			case "warning":
				sc -= 8
			case "notice":
				sc -= 2
			}
		}
		total += math.Max(sc, 0)
	}
	rep.Score = int(total/float64(len(rep.Pages)) - 5 + 0.5)
	return rep
}

func (s *Server) demoExternal(r *rand.Rand) {
	ruNets := []struct{ city, net string }{{"Moscow, RU", "Rostelecom AS12389"}, {"Saint Petersburg, RU", "MTS PJSC AS8359"}, {"Kazan, RU", "Beeline AS3216"}, {"Novosibirsk, RU", "ER-Telecom AS9049"}, {"Yekaterinburg, RU", "MegaFon AS31133"}}
	world := map[string]string{"TR": "Istanbul, TR", "UZ": "Tashkent, UZ", "KZ": "Almaty, KZ", "DE": "Berlin, DE", "US": "Chicago, US"}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range demoChecks {
		m := map[string][]ExtRound{}
		if d.ru {
			for k := 5; k >= 0; k-- {
				gp := ExtRound{At: now.Add(-time.Duration(k*15) * time.Minute).UnixMilli()}
				for j := 0; j < 3; j++ {
					n := ruNets[(j+k)%len(ruNets)]
					p := ExtProbe{Where: n.city, Network: n.net, OK: true, Status: 200, Ms: 180 + r.Intn(380), IP: "203.0.113.10"}
					if d.id == "shop" && k == 0 && j == 2 {
						p.OK, p.Status, p.Err, p.Ms = false, 0, "таймаут", 0
					}
					gp.Probes = append(gp.Probes, p)
					gp.Total++
					if !p.OK {
						gp.Fails++
					}
				}
				m["gp:RU"] = append(m["gp:RU"], gp)
				ch := ExtRound{At: now.Add(-time.Duration(k*5) * time.Minute).UnixMilli(), Total: 5}
				for j, city := range []string{"Москва", "Москва", "Санкт-Петербург", "Санкт-Петербург", "Москва"} {
					ch.Probes = append(ch.Probes, ExtProbe{Where: city, Network: fmt.Sprintf("check-host ru%d", j+1), OK: true, Status: 200, Ms: 140 + r.Intn(260)})
				}
				m["ch:RU"] = append(m["ch:RU"], ch)
			}
		}
		if d.world {
			for cc, city := range world {
				for k := 1; k >= 0; k-- {
					rd := ExtRound{At: now.Add(-time.Duration(k) * time.Hour).UnixMilli(), Total: 2}
					for j := 0; j < 2; j++ {
						rd.Probes = append(rd.Probes, ExtProbe{Where: city, Network: "Home ISP AS" + fmt.Sprint(10000+r.Intn(50000)), OK: true, Status: 200, Ms: 150 + r.Intn(420)})
					}
					m["gp:"+cc] = append(m["gp:"+cc], rd)
				}
			}
		}
		s.ext[d.id] = m
	}
}

func (s *Server) demoTick(ctx context.Context) {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	now := time.Now()
	first := now.Add(-90 * 24 * time.Hour)
	for i, n := range demoNodes {
		rep := probe.Report{Node: n.name, Version: s.version, Metrics: s.demoMetrics(r, i, n, now, first, now), Containers: demoContainers(r, n), Docker: true}
		if n.probe {
			for _, d := range demoChecks {
				rep.Results = append(rep.Results, s.demoResult(r, d, n, now))
			}
		}
		s.storeResults(n.name, "node", rep.Results, nil)
		s.storeNode(n.name, n.ip, &rep, now)
	}
}

func (s *Server) demoStats(site, rng string) *umamiStats {
	sites := s.rumSites()
	if site == "" && len(sites) > 0 {
		site = sites[0]
	}
	for _, x := range sites {
		if strings.Contains(x, site) {
			site = x
			break
		}
	}
	from, to, step, rng := s.umamiRange(rng)
	span := to.Sub(from)
	sum := func(a, b time.Time) (int64, int64) {
		var sess, views int64
		s.db.QueryRow(`select coalesce(sum(sessions),0), coalesce(sum(views),0) from rum_hourly where site=? and hour >= ? and hour < ?`, site, a.Unix(), b.Unix()).Scan(&sess, &views)
		return sess, views
	}
	vis, views := sum(from, to)
	pvis, pviews := sum(from.Add(-span), from)
	st := &umamiStats{Site: site, Range: rng, From: from.UnixMilli(), To: to.UnixMilli(), Step: step,
		Now:  umamiTotals{Visitors: vis * 82 / 100, Visits: vis, Views: views, Bounces: vis * 41 / 100, Duration: float64(vis) * 96},
		Prev: umamiTotals{Visitors: pvis * 82 / 100, Visits: pvis, Views: pviews, Bounces: pvis * 44 / 100, Duration: float64(pvis) * 88}, Live: 7}
	st.BounceRate, st.PrevBounce, st.AvgTime, st.PrevTime = st.Now.BounceRate(), st.Prev.BounceRate(), st.Now.AvgTime(), st.Prev.AvgTime()
	inc := time.Hour
	if step == "day" {
		inc = 24 * time.Hour
	}
	for t := from.Truncate(inc); t.Before(to); t = t.Add(inc) {
		a, b := sum(t, t.Add(inc))
		st.Series = append(st.Series, umamiPoint{T: t.UnixMilli(), Visitors: a * 82 / 100, Views: b})
	}
	share := func(keys []string, weights []float64, total int64) []kvCount {
		var out []kvCount
		for i, k := range keys {
			out = append(out, kvCount{Key: k, Count: int64(float64(total) * weights[i]), Extra: int64(float64(total) * weights[i] * 0.7)})
		}
		return out
	}
	st.Pages = share([]string{"/", "/catalog", "/catalog/bowls", "/journal/glaze-guide", "/sale", "/catalog/mugs", "/about", "/shipping"}, []float64{.31, .17, .09, .08, .07, .06, .04, .03}, views)
	st.Entries = share([]string{"/", "/journal/glaze-guide", "/catalog/bowls", "/sale"}, []float64{.52, .14, .09, .06}, vis)
	st.Referrers = share([]string{"google.com", "yandex.ru", "instagram.com", "pinterest.com", "t.me", "duckduckgo.com"}, []float64{.34, .14, .09, .06, .04, .02}, vis)
	rows, _ := s.db.Query(`select country, sum(sessions) from rum_hourly where site=? and hour >= ? group by 1 order by 2 desc limit 8`, site, from.Unix())
	if rows != nil {
		for rows.Next() {
			var k kvCount
			rows.Scan(&k.Key, &k.Count)
			k.Count = k.Count * 82 / 100
			st.Countries = append(st.Countries, k)
		}
		rows.Close()
	}
	st.Cities = share([]string{"Berlin, DE", "Moscow, RU", "New York, US", "Istanbul, TR", "London, GB"}, []float64{.08, .07, .06, .05, .05}, vis)
	st.Devices = share([]string{"mobile", "desktop", "tablet"}, []float64{.61, .34, .05}, vis*82/100)
	st.Browsers = share([]string{"chrome", "ios", "safari", "yandexbrowser", "firefox"}, []float64{.46, .21, .12, .09, .05}, vis*82/100)
	st.OS = share([]string{"Android OS", "iOS", "Windows 10", "Mac OS"}, []float64{.38, .25, .2, .12}, vis*82/100)
	st.UTM = share([]string{"newsletter / email / winter-sale", "instagram / social / reels"}, []float64{.05, .03}, vis)
	st.Events = share([]string{"add-to-cart", "checkout", "newsletter-signup"}, []float64{.11, .04, .02}, vis)
	st.LivePages = []kvCount{{Key: "/", Count: 3}, {Key: "/catalog/bowls", Count: 2}, {Key: "/sale", Count: 2}}
	return st
}

func (s *Server) demoLive() []liveSite {
	var out []liveSite
	for i, site := range s.rumSites() {
		var today int64
		s.db.QueryRow(`select coalesce(sum(sessions),0) from rum_hourly where site=? and hour >= ?`, site, time.Now().Truncate(24*time.Hour).Unix()).Scan(&today)
		out = append(out, liveSite{Site: site, Live: int64(7 - i*4), Today: today, Pages: []kvCount{{Key: "/", Count: int64(3 - i)}, {Key: "/catalog/bowls", Count: 2}}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Live > out[j].Live })
	return out
}

func titleCase(s string) string {
	if s == "" {
		return "Home"
	}
	words := strings.Fields(strings.ReplaceAll(s, "-", " "))
	for i, w := range words {
		r := []rune(w)
		words[i] = strings.ToUpper(string(r[:1])) + string(r[1:])
	}
	return strings.Join(words, " ")
}
