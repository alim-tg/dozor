package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/seo"
)

type cell struct {
	Key   string `json:"key"`
	OK    bool   `json:"ok"`
	Ms    int    `json:"ms"`
	Err   string `json:"err,omitempty"`
	At    int64  `json:"at"`
	Fresh bool   `json:"fresh"`
	Total int    `json:"total"`
	Fails int    `json:"fails"`
}

type column struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
}

type overviewCheck struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Group    string  `json:"group"`
	URL      string  `json:"url"`
	State    string  `json:"state"`
	Cells    []cell  `json:"cells"`
	Uptime1  float64 `json:"uptime_1d"`
	Uptime30 float64 `json:"uptime_30d"`
	Budget   float64 `json:"budget_left_min"`
	CertDays int     `json:"cert_days"`
	P50      int     `json:"p50"`
	Spark    []int   `json:"spark"`
}

type overviewNode struct {
	Name       string  `json:"name"`
	Title      string  `json:"title"`
	IP         string  `json:"ip"`
	Region     string  `json:"region"`
	Provider   string  `json:"provider"`
	Online     bool    `json:"online"`
	LastSeen   int64   `json:"last_seen"`
	CPU        float64 `json:"cpu"`
	Mem        float64 `json:"mem"`
	Disk       float64 `json:"disk"`
	Load       float64 `json:"load"`
	CPUs       int     `json:"cpus"`
	Running    int     `json:"running"`
	Containers int     `json:"containers"`
	Uptime     float64 `json:"uptime"`
	Version    string  `json:"version"`
	Note       string  `json:"note,omitempty"`
}

func (s *Server) columns() []column {
	var cols []column
	for _, n := range s.cfg.Nodes {
		if n.Probe {
			cols = append(cols, column{n.Name, n.Title, "node"})
		}
	}
	cols = append(cols, column{"gp:RU", "РФ · дом. сети", "ru"}, column{"ch:RU", "РФ · check-host", "ru"})
	for _, c := range s.cfg.External.WorldCountries {
		cols = append(cols, column{"gp:" + c, countryTitle(c), "world"})
	}
	return cols
}

func (s *Server) apiOverview(r *http.Request) (any, error) {
	cols := s.columns()
	sparks := s.sparks()
	var checks []overviewCheck
	s.mu.RLock()
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		v := s.viewCheck(ch)
		oc := overviewCheck{ID: ch.ID, Name: ch.Name, Group: ch.Group, URL: ch.URL, State: v.State, CertDays: -1, Spark: sparks[ch.ID]}
		var oks []int
		for _, col := range cols {
			c := cell{Key: col.Key}
			switch col.Kind {
			case "node":
				for _, l := range v.Locs {
					if l.Loc == col.Key && l.Last != nil {
						c.OK, c.Ms, c.Err, c.At, c.Fresh = l.Last.OK, l.Last.Total, l.Last.Err, l.Last.At, l.Fresh
						if l.Last.OK && l.Fresh {
							oks = append(oks, l.Last.Total)
						}
						if l.Last.CertDays >= 0 && (oc.CertDays < 0 || l.Last.CertDays < oc.CertDays) {
							oc.CertDays = l.Last.CertDays
						}
					}
				}
			default:
				if list := s.ext[ch.ID][col.Key]; len(list) > 0 {
					rd := list[len(list)-1]
					c.At, c.Total, c.Fails, c.OK = rd.At, rd.Total, rd.Fails, !rd.Failed()
					c.Fresh = time.Since(time.UnixMilli(rd.At)) < 3*time.Hour
					var ms []int
					for _, p := range rd.Probes {
						if p.OK {
							ms = append(ms, p.Ms)
						} else if c.Err == "" {
							c.Err = p.Where + ": " + p.Err
						}
					}
					if len(ms) > 0 {
						sort.Ints(ms)
						c.Ms = ms[len(ms)/2]
					}
				}
			}
			oc.Cells = append(oc.Cells, c)
		}
		if len(oks) > 0 {
			sort.Ints(oks)
			oc.P50 = oks[len(oks)/2]
		}
		checks = append(checks, oc)
	}
	var nodes []overviewNode
	for _, n := range s.cfg.Nodes {
		on := overviewNode{Name: n.Name, Title: n.Title, IP: n.IP, Region: n.Region, Provider: n.Provider, Note: n.Note}
		if ns := s.nodes[n.Name]; ns != nil {
			on.LastSeen, on.Version = ns.LastSeen.UnixMilli(), ns.Version
			on.Online = time.Since(ns.LastSeen) < time.Duration(s.cfg.Alerts.NodeSilent)*time.Second
			if m := ns.Metrics; m != nil {
				on.CPU, on.Load, on.CPUs, on.Uptime = m.CPU, m.Load[0], m.CPUs, m.Uptime
				if m.MemTotal > 0 {
					on.Mem = 100 - float64(m.MemAvail)*100/float64(m.MemTotal)
				}
				for _, d := range m.Disks {
					if used := 100 - float64(d.Free)*100/float64(d.Total); used > on.Disk {
						on.Disk = used
					}
				}
			}
			on.Containers = len(ns.Containers)
			for _, c := range ns.Containers {
				if c.State == "running" {
					on.Running++
				}
			}
		}
		nodes = append(nodes, on)
	}
	s.mu.RUnlock()
	for i := range checks {
		checks[i].Uptime1 = s.uptime(checks[i].ID, 24*time.Hour)
		checks[i].Uptime30 = s.uptime(checks[i].ID, 30*24*time.Hour)
		down := s.downtime("down:"+checks[i].ID, time.Now().Add(-30*24*time.Hour), time.Now())
		checks[i].Budget = 43.2 - down.Minutes()
	}
	rem, reset := s.gp.budget()
	return map[string]any{
		"now": time.Now().UnixMilli(), "version": s.version, "columns": cols, "checks": checks, "nodes": nodes,
		"incidents": s.listOpen(), "seo": s.seoSummaries(),
		"globalping": map[string]any{"remaining": rem, "reset": reset.UnixMilli()},
	}, nil
}

func (s *Server) sparks() map[string][]int {
	from := time.Now().Add(-24 * time.Hour).Truncate(time.Hour)
	out := map[string][]int{}
	rows, err := s.db.Query(`select check_id, ts, total from results where source='node' and ok=1 and ts >= ?`, from.UnixMilli())
	if err != nil {
		return out
	}
	defer rows.Close()
	buckets := map[string]map[int][]int{}
	for rows.Next() {
		var id string
		var ts int64
		var total int
		rows.Scan(&id, &ts, &total)
		b := int((ts - from.UnixMilli()) / 3600000)
		if buckets[id] == nil {
			buckets[id] = map[int][]int{}
		}
		buckets[id][b] = append(buckets[id][b], total)
	}
	for id, m := range buckets {
		list := make([]int, 25)
		for i := range list {
			list[i] = percentile(m[i], 50)
		}
		out[id] = list
	}
	return out
}

func rangeOf(r *http.Request) (time.Duration, time.Duration) {
	switch r.URL.Query().Get("range") {
	case "7d":
		return 7 * 24 * time.Hour, time.Hour
	case "30d":
		return 30 * 24 * time.Hour, 6 * time.Hour
	case "90d":
		return 90 * 24 * time.Hour, 24 * time.Hour
	}
	return 24 * time.Hour, 10 * time.Minute
}

type seriesPoint struct {
	T      int64          `json:"t"`
	Values map[string]int `json:"v"`
	Fails  map[string]int `json:"f"`
}

type phasePoint struct {
	T        int64 `json:"t"`
	DNS      int   `json:"dns"`
	Connect  int   `json:"connect"`
	TLS      int   `json:"tls"`
	TTFB     int   `json:"ttfb"`
	Transfer int   `json:"transfer"`
}

func (s *Server) apiCheck(r *http.Request) (any, error) {
	ch := s.cfg.Check(r.PathValue("id"))
	if ch == nil {
		return nil, errors.New("нет такой проверки")
	}
	span, step := rangeOf(r)
	now := time.Now()
	from := now.Add(-span).Truncate(step)
	type acc struct {
		vals  []int
		fails int
	}
	byBucket := map[int64]map[string]*acc{}
	phases := map[int64][]phasePoint{}
	add := func(t int64, loc string, ok bool, total int) {
		b := t / step.Milliseconds() * step.Milliseconds()
		m := byBucket[b]
		if m == nil {
			m = map[string]*acc{}
			byBucket[b] = m
		}
		a := m[loc]
		if a == nil {
			a = &acc{}
			m[loc] = a
		}
		if ok {
			a.vals = append(a.vals, total)
		} else {
			a.fails++
		}
	}
	if span <= 7*24*time.Hour {
		rows, err := s.db.Query(`select loc, ts, ok, coalesce(total,0), coalesce(dns,0), coalesce(conn,0), coalesce(tls,0), coalesce(ttfb,0), coalesce(transfer,0), source
			from results where check_id=? and ts >= ?`, ch.ID, from.UnixMilli())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var loc, source string
			var ts int64
			var ok, total int
			var p phasePoint
			rows.Scan(&loc, &ts, &ok, &total, &p.DNS, &p.Connect, &p.TLS, &p.TTFB, &p.Transfer, &source)
			add(ts, loc, ok == 1, total)
			if ok == 1 && source == "node" {
				b := ts / step.Milliseconds() * step.Milliseconds()
				phases[b] = append(phases[b], p)
			}
		}
		rows.Close()
	} else {
		rows, err := s.db.Query(`select loc, hour, n, fails, p50, dns, conn, tls, ttfb, transfer from rollup_hour where check_id=? and hour >= ?`, ch.ID, from.Unix())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var loc string
			var hour int64
			var n, fails, p50 int
			var p phasePoint
			rows.Scan(&loc, &hour, &n, &fails, &p50, &p.DNS, &p.Connect, &p.TLS, &p.TTFB, &p.Transfer)
			ts := hour * 1000
			for i := 0; i < n-fails; i++ {
				add(ts, loc, true, p50)
			}
			for i := 0; i < fails; i++ {
				add(ts, loc, false, 0)
			}
			if n > fails && !strings.Contains(loc, ":") {
				b := ts / step.Milliseconds() * step.Milliseconds()
				phases[b] = append(phases[b], p)
			}
		}
		rows.Close()
	}
	locSet := map[string]bool{}
	var series []seriesPoint
	var phaseSeries []phasePoint
	for t := from.UnixMilli(); t <= now.UnixMilli(); t += step.Milliseconds() {
		pt := seriesPoint{T: t, Values: map[string]int{}, Fails: map[string]int{}}
		for loc, a := range byBucket[t] {
			locSet[loc] = true
			if len(a.vals) > 0 {
				pt.Values[loc] = percentile(a.vals, 50)
			}
			if a.fails > 0 {
				pt.Fails[loc] = a.fails
			}
		}
		series = append(series, pt)
		pp := phasePoint{T: t}
		if list := phases[t]; len(list) > 0 {
			for _, p := range list {
				pp.DNS += p.DNS
				pp.Connect += p.Connect
				pp.TLS += p.TLS
				pp.TTFB += p.TTFB
				pp.Transfer += p.Transfer
			}
			n := len(list)
			pp.DNS, pp.Connect, pp.TLS, pp.TTFB, pp.Transfer = pp.DNS/n, pp.Connect/n, pp.TLS/n, pp.TTFB/n, pp.Transfer/n
		}
		phaseSeries = append(phaseSeries, pp)
	}
	var locs []column
	for _, col := range s.columns() {
		if locSet[col.Key] {
			locs = append(locs, col)
		}
	}
	type dayUp struct {
		Day    string  `json:"day"`
		Uptime float64 `json:"uptime"`
		Down   float64 `json:"down_min"`
		NoData bool    `json:"no_data"`
	}
	var days []dayUp
	first := s.firstData()
	today := time.Date(now.In(s.cfg.Location).Year(), now.In(s.cfg.Location).Month(), now.In(s.cfg.Location).Day(), 0, 0, 0, 0, s.cfg.Location)
	for i := 89; i >= 0; i-- {
		d0 := today.AddDate(0, 0, -i)
		d1 := d0.AddDate(0, 0, 1)
		if d1.After(now) {
			d1 = now
		}
		du := dayUp{Day: d0.Format("2006-01-02")}
		if d1.Before(first) {
			du.NoData = true
		} else {
			start := d0
			if start.Before(first) {
				start = first
			}
			down := s.downtime("down:"+ch.ID, start, d1)
			du.Down = down.Minutes()
			if span := d1.Sub(start); span > 0 {
				du.Uptime = 100 * (1 - float64(down)/float64(span))
			}
		}
		days = append(days, du)
	}
	type failRow struct {
		At     int64  `json:"at"`
		Loc    string `json:"loc"`
		Kind   string `json:"kind"`
		Err    string `json:"err"`
		Detail string `json:"detail"`
	}
	var fails []failRow
	rows, err := s.db.Query(`select ts, loc, coalesce(kind,''), coalesce(err,''), coalesce(detail,'') from results where check_id=? and ok=0 order by ts desc limit 40`, ch.ID)
	if err == nil {
		for rows.Next() {
			var f failRow
			rows.Scan(&f.At, &f.Loc, &f.Kind, &f.Err, &f.Detail)
			fails = append(fails, f)
		}
		rows.Close()
	}
	s.mu.RLock()
	view := s.viewCheck(ch)
	ext := map[string][]ExtRound{}
	for k, v := range s.ext[ch.ID] {
		ext[k] = append([]ExtRound(nil), v...)
	}
	s.mu.RUnlock()
	var incidents []Incident
	for _, in := range s.listIncidents(500) {
		if strings.HasSuffix(in.Key, ":"+ch.ID) || strings.Contains(in.Key, ":"+ch.ID+":") {
			incidents = append(incidents, in)
		}
	}
	return map[string]any{
		"check": ch, "view": view, "locs": locs, "series": series, "phases": phaseSeries, "days": days, "fails": fails, "ext": ext,
		"incidents": incidents, "uptime_1d": s.uptime(ch.ID, 24*time.Hour), "uptime_30d": s.uptime(ch.ID, 30*24*time.Hour), "step": step.Milliseconds(),
	}, nil
}

func (s *Server) apiNode(r *http.Request) (any, error) {
	name := r.PathValue("name")
	n := s.cfg.Node(name)
	if n == nil {
		return nil, errors.New("нет такого узла")
	}
	span, step := rangeOf(r)
	if step < 5*time.Minute {
		step = 5 * time.Minute
	}
	from := time.Now().Add(-span).Truncate(step)
	type pt struct {
		T    int64   `json:"t"`
		CPU  float64 `json:"cpu"`
		Load float64 `json:"load"`
		Mem  float64 `json:"mem"`
		Disk float64 `json:"disk"`
		Rx   float64 `json:"rx"`
		Tx   float64 `json:"tx"`
	}
	var points []pt
	var q string
	var args []any
	if span <= 7*24*time.Hour {
		q = `select (ts/?)*?, avg(cpu), avg(load1), avg(100.0*(mem_total-mem_avail)/nullif(mem_total,0)), avg(100.0*(disk_total-disk_free)/nullif(disk_total,0)), avg(net_rx), avg(net_tx)
			from metrics where node=? and ts >= ? group by 1 order by 1`
		args = []any{step.Milliseconds(), step.Milliseconds(), name, from.UnixMilli()}
	} else {
		q = `select (hour*1000/?)*?, avg(cpu), avg(load1), avg(mem_used), avg(disk_used), avg(net_rx), avg(net_tx) from metrics_hour where node=? and hour >= ? group by 1 order by 1`
		args = []any{step.Milliseconds(), step.Milliseconds(), name, from.Unix()}
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p pt
		var cpu, load, mem, disk, rx, tx *float64
		rows.Scan(&p.T, &cpu, &load, &mem, &disk, &rx, &tx)
		for _, x := range []struct {
			src *float64
			dst *float64
		}{{cpu, &p.CPU}, {load, &p.Load}, {mem, &p.Mem}, {disk, &p.Disk}, {rx, &p.Rx}, {tx, &p.Tx}} {
			if x.src != nil {
				*x.dst = *x.src
			}
		}
		points = append(points, p)
	}
	rows.Close()
	s.mu.RLock()
	var snap *NodeState
	if ns := s.nodes[name]; ns != nil {
		c := *ns
		snap = &c
	}
	s.mu.RUnlock()
	var incidents []Incident
	for _, in := range s.listIncidents(500) {
		if strings.Contains(in.Key, ":"+name) {
			incidents = append(incidents, in)
		}
	}
	return map[string]any{"node": n, "state": snap, "series": points, "step": step.Milliseconds(), "incidents": incidents}, nil
}

func (s *Server) apiSEO(r *http.Request) (any, error) {
	type run struct {
		Site    string `json:"site"`
		T       int64  `json:"t"`
		Score   int    `json:"score"`
		Sitemap int    `json:"sitemap"`
		Pages   int    `json:"pages"`
		Issues  int    `json:"issues"`
	}
	var runs []run
	rows, err := s.db.Query(`select site, ts, score, sitemap, urls, issues from seo_runs where ts > ? order by ts`, time.Now().Add(-90*24*time.Hour).UnixMilli())
	if err == nil {
		for rows.Next() {
			var x run
			rows.Scan(&x.Site, &x.T, &x.Score, &x.Sitemap, &x.Pages, &x.Issues)
			runs = append(runs, x)
		}
		rows.Close()
	}
	return map[string]any{"sites": s.seoSummaries(), "runs": runs, "events": s.seoEvents("", 60), "search": s.searchStats()}, nil
}

type seoEvent struct {
	Site  string `json:"site"`
	URL   string `json:"url"`
	T     int64  `json:"t"`
	Field string `json:"field"`
	Old   string `json:"old"`
	New   string `json:"new"`
}

func (s *Server) seoEvents(site string, limit int) []seoEvent {
	q := `select site, url, ts, field, coalesce(old,''), coalesce(new,'') from seo_events`
	var args []any
	if site != "" {
		q += ` where site=?`
		args = append(args, site)
	}
	q += ` order by ts desc limit ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	var out []seoEvent
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var e seoEvent
		rows.Scan(&e.Site, &e.URL, &e.T, &e.Field, &e.Old, &e.New)
		out = append(out, e)
	}
	return out
}

func (s *Server) searchStats() map[string]any {
	rows, err := s.db.Query(`select source, site, day, metric, dim, value from search_stats where day >= ? order by day`, time.Now().AddDate(0, 0, -60).Format("2006-01-02"))
	if err != nil {
		return nil
	}
	defer rows.Close()
	type st struct {
		Source string  `json:"source"`
		Site   string  `json:"site"`
		Day    string  `json:"day"`
		Metric string  `json:"metric"`
		Dim    string  `json:"dim"`
		Value  float64 `json:"value"`
	}
	var list []st
	for rows.Next() {
		var x st
		rows.Scan(&x.Source, &x.Site, &x.Day, &x.Metric, &x.Dim, &x.Value)
		list = append(list, x)
	}
	return map[string]any{"rows": list, "yandex": s.cfg.Search.YandexToken != "", "psi": s.cfg.Search.PSIKey != ""}
}

func (s *Server) apiSEOSite(r *http.Request) (any, error) {
	id := r.PathValue("site")
	var site *conf.SEOSite
	for i := range s.cfg.SEO {
		if s.cfg.SEO[i].ID == id {
			site = &s.cfg.SEO[i]
		}
	}
	if site == nil {
		return nil, errors.New("нет такого сайта")
	}
	rows, err := s.db.Query(`select data from seo_pages where site=? order by in_sitemap desc, url`, id)
	if err != nil {
		return nil, err
	}
	var pages []seo.Page
	for rows.Next() {
		var d string
		rows.Scan(&d)
		var p seo.Page
		if json.Unmarshal([]byte(d), &p) == nil {
			pages = append(pages, p)
		}
	}
	rows.Close()
	var robots string
	s.db.QueryRow(`select coalesce(robots,'') from seo_runs where site=? order by ts desc limit 1`, id).Scan(&robots)
	var summary seoSummary
	for _, sum := range s.seoSummaries() {
		if sum.ID == id {
			summary = sum
		}
	}
	return map[string]any{"site": site, "summary": summary, "pages": pages, "events": s.seoEvents(id, 200), "robots": robots}, nil
}

func (s *Server) apiTraffic(r *http.Request) (any, error) {
	sites := s.rumSites()
	site := r.URL.Query().Get("site")
	if site == "" && len(sites) > 0 {
		site = sites[0]
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 120 {
		days = 30
	}
	countries := s.rumCountries(site, days)
	var top []string
	for _, c := range countries {
		if len(top) >= 4 {
			break
		}
		if c.Country != "??" {
			top = append(top, c.Country)
		}
	}
	if !contains(top, "RU") {
		if len(top) >= 4 {
			top = top[:3]
		}
		top = append(top, "RU")
	}
	type siteRow struct {
		Site   string    `json:"site"`
		Day    rumWindow `json:"day"`
		RU     rumWindow `json:"ru"`
		Errors rumWindow `json:"errors"`
	}
	var summary []siteRow
	for _, x := range sites {
		summary = append(summary, siteRow{Site: x, Day: s.rumWindow(x, "", 24*time.Hour, "sessions"), RU: s.rumWindow(x, "RU", 24*time.Hour, "sessions"), Errors: s.rumWindow(x, "", 24*time.Hour, "errors")})
	}
	var names []map[string]string
	for _, c := range top {
		names = append(names, map[string]string{"code": c, "name": countryTitle(c)})
	}
	return map[string]any{"sites": summary, "site": site, "daily": s.rumDaily(site, days, top), "top": names, "countries": countries, "configured": s.cfg.RUM.DSN != ""}, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) apiIncidents(r *http.Request) (any, error) {
	type mute struct {
		Pattern string `json:"pattern"`
		Until   int64  `json:"until"`
		Reason  string `json:"reason"`
	}
	var mutes []mute
	rows, err := s.db.Query(`select pattern, until, coalesce(reason,'') from mutes where until > ?`, time.Now().UnixMilli())
	if err == nil {
		for rows.Next() {
			var m mute
			rows.Scan(&m.Pattern, &m.Until, &m.Reason)
			mutes = append(mutes, m)
		}
		rows.Close()
	}
	return map[string]any{"incidents": s.listIncidents(300), "mutes": mutes}, nil
}

func (s *Server) apiInfra(r *http.Request) (any, error) {
	type dnsRow struct {
		Name    string `json:"name"`
		Type    string `json:"type"`
		Source  string `json:"source"`
		Answer  string `json:"answer"`
		OK      bool   `json:"ok"`
		Checked int64  `json:"checked"`
	}
	var dnsRows []dnsRow
	rows, err := s.db.Query(`select name, type, source, answer, ok, checked from dns_state order by name, type, source`)
	if err == nil {
		for rows.Next() {
			var d dnsRow
			var ok int
			rows.Scan(&d.Name, &d.Type, &d.Source, &d.Answer, &ok, &d.Checked)
			d.OK = ok == 1
			dnsRows = append(dnsRows, d)
		}
		rows.Close()
	}
	type domain struct {
		Name      string `json:"name"`
		Expires   int64  `json:"expires"`
		Registrar string `json:"registrar"`
		Checked   int64  `json:"checked"`
		Err       string `json:"err"`
	}
	var domains []domain
	rows, err = s.db.Query(`select name, coalesce(expires,0), coalesce(registrar,''), coalesce(checked,0), coalesce(err,'') from domains order by expires`)
	if err == nil {
		for rows.Next() {
			var d domain
			rows.Scan(&d.Name, &d.Expires, &d.Registrar, &d.Checked, &d.Err)
			domains = append(domains, d)
		}
		rows.Close()
	}
	type beat struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Last   int64  `json:"last"`
		Period int    `json:"period"`
	}
	var beats []beat
	for _, b := range s.cfg.Beats {
		x := beat{ID: b.ID[:min(4, len(b.ID))] + "…", Name: b.Name, Period: b.Period}
		s.db.QueryRow(`select last from heartbeats where id=?`, b.ID).Scan(&x.Last)
		beats = append(beats, x)
	}
	certs := map[string]int{}
	s.mu.RLock()
	for _, ch := range s.cfg.Checks {
		for _, list := range s.results[ch.ID] {
			if len(list) > 0 {
				if d := list[len(list)-1].CertDays; d >= 0 {
					h := ch.Host()
					if old, ok := certs[h]; !ok || d < old {
						certs[h] = d
					}
				}
			}
		}
	}
	s.mu.RUnlock()
	return map[string]any{"dns": dnsRows, "domains": domains, "backups": s.backups(), "beats": beats, "certs": certs}, nil
}

type action struct {
	Type     string `json:"type"`
	Target   string `json:"target"`
	Duration string `json:"duration"`
	ID       int64  `json:"id"`
}

func (s *Server) apiAction(r *http.Request) (any, error) {
	var a action
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		return nil, err
	}
	switch a.Type {
	case "mute":
		d, err := time.ParseDuration(a.Duration)
		if err != nil || a.Target == "" {
			return nil, errors.New("нужны target и duration")
		}
		s.mute(a.Target, d, "dashboard")
	case "unmute":
		s.db.Exec(`delete from mutes where pattern=?`, a.Target)
		s.db.Exec(`update incidents set muted=0 where resolved is null and (key like ? or key like ?)`, a.Target+"%", "%:"+a.Target+"%")
	case "ack":
		s.db.Exec(`update incidents set acked=1 where id=?`, a.ID)
	case "seo":
		for i := range s.cfg.SEO {
			site := &s.cfg.SEO[i]
			if a.Target == "" || site.ID == a.Target {
				go s.runSEO(context.Background(), site)
			}
		}
	case "probe":
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		return s.probeNow(ctx, a.Target, parseCountries(a.Duration))
	case "ru":
		var ids []string
		for _, ch := range s.cfg.Checks {
			if ch.RU && (a.Target == "" || ch.ID == a.Target) {
				ids = append(ids, ch.ID)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		text := s.runRUNow(ctx, ids)
		return map[string]string{"text": stripTags(text)}, nil
	default:
		return nil, fmt.Errorf("неизвестное действие %q", a.Type)
	}
	return map[string]bool{"ok": true}, nil
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&#34;", `"`, "&#39;", "'").Replace(b.String())
}
