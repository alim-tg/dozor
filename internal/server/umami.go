package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type umamiPool struct {
	once sync.Once
	pool *pgxpool.Pool
	err  error
}

func (s *Server) umami(ctx context.Context) (*pgxpool.Pool, error) {
	if s.cfg.RUM.DSN == "" {
		return nil, errors.New("Umami не подключён (rum.dsn)")
	}
	s.um.once.Do(func() {
		cfg, err := pgxpool.ParseConfig(s.cfg.RUM.DSN)
		if err != nil {
			s.um.err = err
			return
		}
		cfg.MaxConns = 2
		cfg.MaxConnIdleTime = 5 * time.Minute
		s.um.pool, s.um.err = pgxpool.NewWithConfig(context.Background(), cfg)
	})
	return s.um.pool, s.um.err
}

type kvCount struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
	Extra int64  `json:"extra,omitempty"`
}

type umamiTotals struct {
	Visitors int64   `json:"visitors"`
	Visits   int64   `json:"visits"`
	Views    int64   `json:"views"`
	Bounces  int64   `json:"bounces"`
	Duration float64 `json:"duration"`
}

func (t umamiTotals) BounceRate() float64 {
	if t.Visits == 0 {
		return 0
	}
	return 100 * float64(t.Bounces) / float64(t.Visits)
}

func (t umamiTotals) AvgTime() float64 {
	if t.Visits == 0 {
		return 0
	}
	return t.Duration / float64(t.Visits)
}

type umamiPoint struct {
	T        int64 `json:"t"`
	Visitors int64 `json:"visitors"`
	Views    int64 `json:"views"`
}

type umamiStats struct {
	Site       string       `json:"site"`
	Range      string       `json:"range"`
	From       int64        `json:"from"`
	To         int64        `json:"to"`
	Step       string       `json:"step"`
	Now        umamiTotals  `json:"now"`
	Prev       umamiTotals  `json:"prev"`
	BounceRate float64      `json:"bounce_rate"`
	PrevBounce float64      `json:"prev_bounce_rate"`
	AvgTime    float64      `json:"avg_time"`
	PrevTime   float64      `json:"prev_avg_time"`
	Live       int64        `json:"live"`
	LivePages  []kvCount    `json:"live_pages"`
	Pages      []kvCount    `json:"pages"`
	Entries    []kvCount    `json:"entries"`
	Referrers  []kvCount    `json:"referrers"`
	Countries  []kvCount    `json:"countries"`
	Cities     []kvCount    `json:"cities"`
	Devices    []kvCount    `json:"devices"`
	Browsers   []kvCount    `json:"browsers"`
	OS         []kvCount    `json:"os"`
	UTM        []kvCount    `json:"utm"`
	Events     []kvCount    `json:"events"`
	Series     []umamiPoint `json:"series"`
}

func (s *Server) umamiRange(rng string) (time.Time, time.Time, string, string) {
	now := time.Now().In(s.cfg.Location)
	switch rng {
	case "today":
		from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.cfg.Location)
		return from, now, "hour", "today"
	case "7d":
		return now.Add(-7 * 24 * time.Hour), now, "day", "7d"
	case "30d":
		return now.Add(-30 * 24 * time.Hour), now, "day", "30d"
	case "90d":
		return now.Add(-90 * 24 * time.Hour), now, "day", "90d"
	}
	return now.Add(-24 * time.Hour), now, "hour", "24h"
}

func (s *Server) umamiSite(ctx context.Context, pool *pgxpool.Pool, site string) (string, string, error) {
	var id, domain string
	q := `select website_id::text, domain from website where deleted_at is null and (domain = $1 or domain ilike '%' || $1 || '%' or name ilike '%' || $1 || '%') order by (domain = $1) desc limit 1`
	if site == "" {
		q = `select website_id::text, domain from website where deleted_at is null and $1 = '' order by created_at limit 1`
	}
	err := pool.QueryRow(ctx, q, site).Scan(&id, &domain)
	if err != nil {
		return "", "", fmt.Errorf("сайт %q не найден в Umami", site)
	}
	return id, domain, nil
}

func (s *Server) umamiSites(ctx context.Context) []string {
	if s.demo {
		return s.rumSites()
	}
	pool, err := s.umami(ctx)
	if err != nil {
		return nil
	}
	rows, err := pool.Query(ctx, `select domain from website where deleted_at is null order by created_at`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		rows.Scan(&d)
		out = append(out, d)
	}
	return out
}

const umamiTotalsSQL = `
with e as (
  select session_id, visit_id, created_at from website_event
  where website_id = $1::uuid and created_at >= $2 and created_at < $3 and event_type = 1
), v as (
  select visit_id, count(*) as c, extract(epoch from max(created_at) - min(created_at)) as d from e group by visit_id
)
select (select count(distinct session_id) from e), (select count(*) from v), (select count(*) from e),
  (select count(*) from v where c = 1), (select coalesce(sum(d), 0) from v)`

func umamiTotalsFor(ctx context.Context, pool *pgxpool.Pool, id string, from, to time.Time) (umamiTotals, error) {
	var t umamiTotals
	err := pool.QueryRow(ctx, umamiTotalsSQL, id, from, to).Scan(&t.Visitors, &t.Visits, &t.Views, &t.Bounces, &t.Duration)
	return t, err
}

func topList(ctx context.Context, pool *pgxpool.Pool, q string, args ...any) []kvCount {
	rows, err := pool.Query(ctx, q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []kvCount
	for rows.Next() {
		var k kvCount
		var key *string
		if err := rows.Scan(&key, &k.Count, &k.Extra); err != nil {
			continue
		}
		if key == nil || *key == "" {
			k.Key = "(нет)"
		} else {
			k.Key = *key
		}
		out = append(out, k)
	}
	return out
}

func (s *Server) umamiStats(ctx context.Context, site, rng string) (*umamiStats, error) {
	if s.demo {
		return s.demoStats(site, rng), nil
	}
	pool, err := s.umami(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	id, domain, err := s.umamiSite(ctx, pool, site)
	if err != nil {
		return nil, err
	}
	from, to, step, rng := s.umamiRange(rng)
	st := &umamiStats{Site: domain, Range: rng, From: from.UnixMilli(), To: to.UnixMilli(), Step: step}
	if st.Now, err = umamiTotalsFor(ctx, pool, id, from, to); err != nil {
		return nil, err
	}
	span := to.Sub(from)
	st.Prev, _ = umamiTotalsFor(ctx, pool, id, from.Add(-span), from)
	st.BounceRate, st.PrevBounce = st.Now.BounceRate(), st.Prev.BounceRate()
	st.AvgTime, st.PrevTime = st.Now.AvgTime(), st.Prev.AvgTime()
	base := `from website_event e where e.website_id = $1::uuid and e.created_at >= $2 and e.created_at < $3`
	withSession := `from website_event e join session s on s.session_id = e.session_id where e.website_id = $1::uuid and e.created_at >= $2 and e.created_at < $3 and e.event_type = 1`
	st.Pages = topList(ctx, pool, `select e.url_path, count(*), count(distinct e.session_id) `+base+` and e.event_type = 1 group by 1 order by 2 desc limit 10`, id, from, to)
	st.Entries = topList(ctx, pool, `select url_path, count(*), 0 from (select distinct on (e.visit_id) e.url_path `+base+` and e.event_type = 1 order by e.visit_id, e.created_at) x group by 1 order by 2 desc limit 8`, id, from, to)
	st.Referrers = topList(ctx, pool, `select e.referrer_domain, count(distinct e.visit_id), 0 `+base+` and e.event_type = 1 and e.referrer_domain is not null and e.referrer_domain <> '' and e.referrer_domain not like '%' || $4 group by 1 order by 2 desc limit 10`, id, from, to, strings.TrimPrefix(domain, "www."))
	st.Countries = topList(ctx, pool, `select s.country, count(distinct e.session_id), 0 `+withSession+` group by 1 order by 2 desc limit 10`, id, from, to)
	st.Cities = topList(ctx, pool, `select coalesce(s.city, '') || case when s.country is not null then ', ' || s.country else '' end, count(distinct e.session_id), 0 `+withSession+` and s.city is not null group by 1 order by 2 desc limit 8`, id, from, to)
	st.Devices = topList(ctx, pool, `select s.device, count(distinct e.session_id), 0 `+withSession+` group by 1 order by 2 desc limit 5`, id, from, to)
	st.Browsers = topList(ctx, pool, `select s.browser, count(distinct e.session_id), 0 `+withSession+` group by 1 order by 2 desc limit 6`, id, from, to)
	st.OS = topList(ctx, pool, `select s.os, count(distinct e.session_id), 0 `+withSession+` group by 1 order by 2 desc limit 6`, id, from, to)
	st.UTM = topList(ctx, pool, `select coalesce(e.utm_source, '') || coalesce(' / ' || e.utm_medium, '') || coalesce(' / ' || e.utm_campaign, ''), count(distinct e.visit_id), 0 `+base+` and e.event_type = 1 and e.utm_source is not null group by 1 order by 2 desc limit 8`, id, from, to)
	st.Events = topList(ctx, pool, `select e.event_name, count(*), count(distinct e.session_id) `+base+` and e.event_type = 2 and e.event_name is not null group by 1 order by 2 desc limit 8`, id, from, to)
	rows, err := pool.Query(ctx, `select extract(epoch from date_trunc($4, e.created_at at time zone $5))::bigint, count(distinct e.session_id), count(*) `+base+` and e.event_type = 1 group by 1 order by 1`, id, from, to, step, s.cfg.Location.String())
	if err == nil {
		got := map[int64]umamiPoint{}
		for rows.Next() {
			var p umamiPoint
			if rows.Scan(&p.T, &p.Visitors, &p.Views) == nil {
				got[p.T] = p
			}
		}
		rows.Close()
		_, offset := time.Now().In(s.cfg.Location).Zone()
		inc := time.Hour
		if step == "day" {
			inc = 24 * time.Hour
		}
		local := func(t time.Time) time.Time {
			t = t.In(s.cfg.Location)
			if step == "day" {
				return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
			}
			return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.UTC)
		}
		for t := local(from); !t.After(local(to)); t = t.Add(inc) {
			key := t.Unix()
			p := got[key]
			p.T = (key - int64(offset)) * 1000
			st.Series = append(st.Series, p)
		}
	}
	pool.QueryRow(ctx, `select count(distinct session_id) from website_event where website_id = $1::uuid and created_at > now() - interval '5 minutes'`, id).Scan(&st.Live)
	st.LivePages = topList(ctx, pool, `select url_path, count(distinct session_id), 0 from website_event where website_id = $1::uuid and created_at > now() - interval '5 minutes' and event_type = 1 group by 1 order by 2 desc limit 8`, id)
	return st, nil
}

type liveSite struct {
	Site  string    `json:"site"`
	Live  int64     `json:"live"`
	Pages []kvCount `json:"pages"`
	Today int64     `json:"today"`
}

func (s *Server) umamiLive(ctx context.Context) ([]liveSite, error) {
	if s.demo {
		return s.demoLive(), nil
	}
	pool, err := s.umami(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	now := time.Now().In(s.cfg.Location)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.cfg.Location)
	rows, err := pool.Query(ctx, `select w.website_id::text, w.domain,
		(select count(distinct session_id) from website_event e where e.website_id = w.website_id and e.created_at > now() - interval '5 minutes'),
		(select count(distinct session_id) from website_event e where e.website_id = w.website_id and e.created_at >= $1 and e.event_type = 1)
		from website w where w.deleted_at is null order by w.created_at`, midnight)
	if err != nil {
		return nil, err
	}
	var out []liveSite
	var ids []string
	for rows.Next() {
		var l liveSite
		var id string
		rows.Scan(&id, &l.Site, &l.Live, &l.Today)
		out = append(out, l)
		ids = append(ids, id)
	}
	rows.Close()
	for i, id := range ids {
		if out[i].Live > 0 {
			out[i].Pages = topList(ctx, pool, `select url_path, count(distinct session_id), 0 from website_event where website_id = $1::uuid and created_at > now() - interval '5 minutes' and event_type = 1 group by 1 order by 2 desc limit 5`, id)
		}
	}
	return out, nil
}
