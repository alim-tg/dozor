package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type backupInfo struct {
	DB    string `json:"db"`
	Last  int64  `json:"last"`
	Size  int64  `json:"size"`
	Count int    `json:"count"`
}

func (s *Server) backups() []backupInfo {
	var out []backupInfo
	for _, db := range s.cfg.Backups.DBs {
		info := backupInfo{DB: db}
		entries, _ := os.ReadDir(filepath.Join(s.cfg.Backups.Path, db))
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".dump") {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				continue
			}
			info.Count++
			if fi.ModTime().UnixMilli() > info.Last {
				info.Last, info.Size = fi.ModTime().UnixMilli(), fi.Size()
			}
		}
		out = append(out, info)
	}
	return out
}

func (s *Server) backupJob(ctx context.Context) {
	if s.cfg.Backups.Path == "" {
		return
	}
	var conds []Cond
	limit := time.Duration(s.cfg.Backups.MaxAge) * time.Hour
	for _, b := range s.backups() {
		age := time.Since(time.UnixMilli(b.Last))
		switch {
		case b.Last == 0:
			conds = append(conds, Cond{Key: "backup:" + b.DB, Severity: "warning", Title: "Нет бэкапов базы " + b.DB, Detail: "Папка " + s.cfg.Backups.Path + "/" + b.DB + " пуста"})
		case age > limit:
			conds = append(conds, Cond{Key: "backup:" + b.DB, Severity: "warning", Title: "Бэкап базы " + b.DB + " устарел",
				Detail: fmt.Sprintf("Последний %s назад, ожидался не реже раза в %s", humanDur(age), humanDur(limit))})
		case b.Size < 1024:
			conds = append(conds, Cond{Key: "backup:" + b.DB, Severity: "warning", Title: "Бэкап базы " + b.DB + " подозрительно маленький", Detail: humanBytes(b.Size)})
		}
	}
	s.reconcile("backups", conds)
	s.flush()
}

func (s *Server) searchJob(ctx context.Context) {
	if s.kvGet("search_day") == time.Now().Format("2006-01-02-15") {
		return
	}
	s.kvSet("search_day", time.Now().Format("2006-01-02-15"))
	if s.cfg.Search.YandexToken != "" {
		hour := time.Now().In(s.cfg.Location).Hour()
		if hour%6 == 0 {
			s.webmasterJob(ctx)
			s.metrikaJob(ctx)
		}
	}
	if s.cfg.Search.PSIKey != "" && time.Now().In(s.cfg.Location).Hour() == 6 {
		s.psiJob(ctx)
	}
}

func (s *Server) yandexGet(ctx context.Context, u string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Authorization", "OAuth "+s.cfg.Search.YandexToken)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (s *Server) stat(source, site, day, metric, dim string, value float64) {
	s.db.Exec(`insert into search_stats(source, site, day, metric, dim, value) values(?,?,?,?,?,?)
		on conflict(source, site, day, metric, dim) do update set value=excluded.value`, source, site, day, metric, dim, value)
}

func (s *Server) webmasterJob(ctx context.Context) {
	base := "https://api.webmaster.yandex.net/v4"
	var user struct {
		UserID int64 `json:"user_id"`
	}
	if err := s.yandexGet(ctx, base+"/user", &user); err != nil {
		log.Printf("webmaster user: %v", err)
		return
	}
	var hosts struct {
		Hosts []struct {
			HostID   string `json:"host_id"`
			URL      string `json:"ascii_host_url"`
			Verified bool   `json:"verified"`
		} `json:"hosts"`
	}
	if err := s.yandexGet(ctx, fmt.Sprintf("%s/user/%d/hosts", base, user.UserID), &hosts); err != nil {
		log.Printf("webmaster hosts: %v", err)
		return
	}
	day := time.Now().In(s.cfg.Location).Format("2006-01-02")
	var conds []Cond
	for _, h := range hosts.Hosts {
		if !h.Verified {
			continue
		}
		site := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(h.URL, "https://"), "http://"), "/")
		var sum struct {
			SQI        float64        `json:"sqi"`
			Searchable float64        `json:"searchable_pages_count"`
			Excluded   float64        `json:"excluded_pages_count"`
			Problems   map[string]int `json:"site_problems"`
		}
		if err := s.yandexGet(ctx, fmt.Sprintf("%s/user/%d/hosts/%s/summary", base, user.UserID, url.PathEscape(h.HostID)), &sum); err != nil {
			log.Printf("webmaster summary %s: %v", site, err)
			continue
		}
		s.stat("webmaster", site, day, "sqi", "", sum.SQI)
		s.stat("webmaster", site, day, "searchable", "", sum.Searchable)
		s.stat("webmaster", site, day, "excluded", "", sum.Excluded)
		for k, v := range sum.Problems {
			s.stat("webmaster", site, day, "problems", k, float64(v))
		}
		var diag struct {
			Problems map[string]struct {
				Severity string `json:"severity"`
				State    string `json:"state"`
			} `json:"problems"`
		}
		if s.yandexGet(ctx, fmt.Sprintf("%s/user/%d/hosts/%s/diagnostics", base, user.UserID, url.PathEscape(h.HostID)), &diag) == nil {
			var bad []string
			worst := "warning"
			for name, p := range diag.Problems {
				if p.State == "PRESENT" && (p.Severity == "FATAL" || p.Severity == "CRITICAL") {
					bad = append(bad, name)
					if p.Severity == "FATAL" {
						worst = "critical"
					}
				}
			}
			if len(bad) > 0 {
				sort.Strings(bad)
				conds = append(conds, Cond{Key: "webmaster:" + site, Severity: worst, Title: site + ": Яндекс.Вебмастер видит проблемы",
					Detail: esc(strings.Join(bad, ", "))})
			}
		}
	}
	s.reconcile("webmaster", conds)
	s.flush()
}

func (s *Server) metrikaJob(ctx context.Context) {
	for site, id := range s.cfg.Search.MetrikaIDs {
		q := url.Values{
			"ids": {fmt.Sprint(id)}, "metrics": {"ym:s:visits,ym:s:bounceRate,ym:s:avgVisitDurationSeconds"},
			"dimensions": {"ym:s:date,ym:s:regionCountryIsoName"}, "date1": {"30daysAgo"}, "date2": {"today"}, "limit": {"10000"},
		}
		var res struct {
			Data []struct {
				Dimensions []struct {
					Name string `json:"name"`
					ISO  string `json:"iso_name"`
				} `json:"dimensions"`
				Metrics []float64 `json:"metrics"`
			} `json:"data"`
		}
		if err := s.yandexGet(ctx, "https://api-metrika.yandex.net/stat/v1/data?"+q.Encode(), &res); err != nil {
			log.Printf("metrika %s: %v", site, err)
			continue
		}
		for _, d := range res.Data {
			if len(d.Dimensions) < 2 || len(d.Metrics) < 3 {
				continue
			}
			day, cc := d.Dimensions[0].Name, d.Dimensions[1].ISO
			if cc == "" {
				cc = "??"
			}
			s.stat("metrika", site, day, "visits", cc, d.Metrics[0])
			s.stat("metrika", site, day, "bounce", cc, d.Metrics[1])
			s.stat("metrika", site, day, "duration", cc, d.Metrics[2])
		}
	}
}

func (s *Server) psiJob(ctx context.Context) {
	day := time.Now().In(s.cfg.Location).Format("2006-01-02")
	for _, site := range s.cfg.SEO {
		q := url.Values{"url": {site.URL + "/"}, "strategy": {"mobile"}, "category": {"performance", "seo", "accessibility", "best-practices"}, "key": {s.cfg.Search.PSIKey}}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/pagespeedonline/v5/runPagespeed?"+q.Encode(), nil)
		resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
		if err != nil {
			continue
		}
		var res struct {
			Lighthouse struct {
				Categories map[string]struct {
					Score float64 `json:"score"`
				} `json:"categories"`
				Audits map[string]struct {
					NumericValue float64 `json:"numericValue"`
				} `json:"audits"`
			} `json:"lighthouseResult"`
			Field struct {
				Metrics map[string]struct {
					Percentile float64 `json:"percentile"`
				} `json:"metrics"`
			} `json:"loadingExperience"`
		}
		json.NewDecoder(resp.Body).Decode(&res)
		resp.Body.Close()
		for k, v := range res.Lighthouse.Categories {
			s.stat("psi", site.ID, day, "score", k, v.Score*100)
		}
		for _, a := range []string{"largest-contentful-paint", "cumulative-layout-shift", "total-blocking-time", "first-contentful-paint", "speed-index"} {
			if v, ok := res.Lighthouse.Audits[a]; ok {
				s.stat("psi", site.ID, day, "lab", a, v.NumericValue)
			}
		}
		for k, v := range res.Field.Metrics {
			s.stat("psi", site.ID, day, "field", k, v.Percentile)
		}
	}
}

func (s *Server) rollupJob(ctx context.Context) {
	now := time.Now().Truncate(time.Hour)
	var last int64
	fmt.Sscan(s.kvGet("rollup_until"), &last)
	from := time.UnixMilli(last)
	if last == 0 {
		var minTs sql.NullInt64
		s.db.QueryRow(`select min(ts) from results`).Scan(&minTs)
		if !minTs.Valid {
			return
		}
		from = time.UnixMilli(minTs.Int64).Truncate(time.Hour)
	}
	for h := from; h.Before(now); h = h.Add(time.Hour) {
		s.rollupHour(h)
		s.kvSet("rollup_until", fmt.Sprint(h.Add(time.Hour).UnixMilli()))
	}
	cut := time.Now().Add(-8 * 24 * time.Hour).UnixMilli()
	s.db.Exec(`delete from results where ts < ?`, cut)
	s.db.Exec(`delete from metrics where ts < ?`, cut)
	old := time.Now().Add(-400 * 24 * time.Hour)
	s.db.Exec(`delete from rollup_hour where hour < ?`, old.Unix())
	s.db.Exec(`delete from metrics_hour where hour < ?`, old.Unix())
	s.db.Exec(`delete from rum_hourly where hour < ?`, old.Unix())
	s.db.Exec(`delete from seo_events where ts < ?`, old.UnixMilli())
	s.db.Exec(`delete from seo_runs where ts < ?`, time.Now().Add(-120*24*time.Hour).UnixMilli())
	s.db.Exec(`delete from incidents where resolved is not null and resolved < ?`, old.UnixMilli())
	s.db.Exec(`delete from sessions where expires < ?`, time.Now().UnixMilli())
	s.db.Exec(`delete from login_tokens where expires < ?`, time.Now().UnixMilli())
	s.db.Exec(`delete from mutes where until < ?`, time.Now().UnixMilli())
}

func (s *Server) rollupHour(h time.Time) {
	a, b := h.UnixMilli(), h.Add(time.Hour).UnixMilli()
	rows, err := s.db.Query(`select check_id, loc, ok, total, dns, conn, tls, ttfb, transfer from results where ts >= ? and ts < ?`, a, b)
	if err != nil {
		return
	}
	type agg struct {
		n, fails                   int
		totals                     []int
		dns, conn, tls, ttfb, xfer int
	}
	m := map[[2]string]*agg{}
	for rows.Next() {
		var id, loc string
		var ok, total, dns, conn, tls, ttfb, xfer int
		rows.Scan(&id, &loc, &ok, &total, &dns, &conn, &tls, &ttfb, &xfer)
		k := [2]string{id, loc}
		g := m[k]
		if g == nil {
			g = &agg{}
			m[k] = g
		}
		g.n++
		if ok == 0 {
			g.fails++
			continue
		}
		g.totals = append(g.totals, total)
		g.dns += dns
		g.conn += conn
		g.tls += tls
		g.ttfb += ttfb
		g.xfer += xfer
	}
	rows.Close()
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	for k, g := range m {
		okN := len(g.totals)
		p50, p95 := percentile(g.totals, 50), percentile(g.totals, 95)
		div := func(v int) int {
			if okN == 0 {
				return 0
			}
			return v / okN
		}
		tx.Exec(`insert or replace into rollup_hour(check_id, loc, hour, n, fails, p50, p95, dns, conn, tls, ttfb, transfer) values(?,?,?,?,?,?,?,?,?,?,?,?)`,
			k[0], k[1], h.Unix(), g.n, g.fails, p50, p95, div(g.dns), div(g.conn), div(g.tls), div(g.ttfb), div(g.xfer))
	}
	mrows, err := s.db.Query(`select node, avg(cpu), max(cpu), avg(load1), avg(100.0*(mem_total-mem_avail)/mem_total), max(100.0*(mem_total-mem_avail)/mem_total),
		avg(100.0*(disk_total-disk_free)/nullif(disk_total,0)), avg(net_rx), avg(net_tx) from metrics where ts >= ? and ts < ? and mem_total > 0 group by node`, a, b)
	if err == nil {
		type mh struct {
			node                                         string
			cpu, cpuMax, load, mem, memMax, disk, rx, tx sql.NullFloat64
		}
		var list []mh
		for mrows.Next() {
			var x mh
			mrows.Scan(&x.node, &x.cpu, &x.cpuMax, &x.load, &x.mem, &x.memMax, &x.disk, &x.rx, &x.tx)
			list = append(list, x)
		}
		mrows.Close()
		for _, x := range list {
			tx.Exec(`insert or replace into metrics_hour(node, hour, cpu, cpu_max, load1, mem_used, mem_max, disk_used, net_rx, net_tx) values(?,?,?,?,?,?,?,?,?,?)`,
				x.node, h.Unix(), x.cpu.Float64, x.cpuMax.Float64, x.load.Float64, x.mem.Float64, x.memMax.Float64, x.disk.Float64, x.rx.Float64, x.tx.Float64)
		}
	}
	tx.Commit()
}

func percentile(v []int, p int) int {
	if len(v) == 0 {
		return 0
	}
	c := append([]int(nil), v...)
	sort.Ints(c)
	i := (len(c) - 1) * p / 100
	return c[i]
}

func esc(s string) string { return html.EscapeString(s) }

func humanDur(d time.Duration) string {
	sec := int(d.Seconds())
	switch {
	case sec < 60:
		return fmt.Sprintf("%d с", sec)
	case sec < 3600:
		return fmt.Sprintf("%d мин", sec/60)
	case sec < 48*3600:
		h, m := sec/3600, (sec%3600)/60
		if m == 0 {
			return fmt.Sprintf("%d ч", h)
		}
		return fmt.Sprintf("%d ч %d мин", h, m)
	}
	return fmt.Sprintf("%d дн %d ч", sec/86400, (sec%86400)/3600)
}

func humanBytes(n int64) string {
	f := float64(n)
	switch {
	case f >= 1<<30:
		return fmt.Sprintf("%.1f ГБ", f/(1<<30))
	case f >= 1<<20:
		return fmt.Sprintf("%.0f МБ", f/(1<<20))
	case f >= 1<<10:
		return fmt.Sprintf("%.0f КБ", f/(1<<10))
	}
	return fmt.Sprintf("%d Б", n)
}

func msText(ms int) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.1f с", float64(ms)/1000)
	}
	return fmt.Sprintf("%d мс", ms)
}
