package server

import (
	"context"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const rumSQL = `
with ev as (
  select w.domain as site, coalesce(nullif(trim(s.country),''),'??') as country, date_trunc('hour', e.created_at) as h,
    e.event_type, e.session_id, e.lcp, e.inp, e.cls, e.ttfb
  from website_event e
  join session s on s.session_id = e.session_id
  join website w on w.website_id = e.website_id
  where e.created_at >= $1 and w.deleted_at is null
)
select site, country, extract(epoch from h)::bigint,
  count(distinct session_id) filter (where event_type = 1),
  count(*) filter (where event_type = 1),
  coalesce(percentile_cont(0.75) within group (order by lcp) filter (where lcp is not null), 0),
  coalesce(percentile_cont(0.75) within group (order by inp) filter (where inp is not null), 0),
  coalesce(percentile_cont(0.75) within group (order by cls) filter (where cls is not null), 0),
  coalesce(percentile_cont(0.75) within group (order by ttfb) filter (where ttfb is not null), 0),
  count(*) filter (where lcp is not null or inp is not null or cls is not null or ttfb is not null)
from ev group by 1, 2, 3`

const rumErrSQL = `
select w.domain, coalesce(nullif(trim(s.country),''),'??'), extract(epoch from date_trunc('hour', e.created_at))::bigint, count(*)
from error_event e
join website w on w.website_id = e.website_id
left join session s on s.session_id = e.session_id
where e.created_at >= $1 and w.deleted_at is null
group by 1, 2, 3`

func (s *Server) rumJob(ctx context.Context) {
	dsn := s.cfg.RUM.DSN
	if dsn == "" {
		return
	}
	var n int
	s.db.QueryRow(`select count(*) from rum_hourly`).Scan(&n)
	since := time.Now().Add(-49 * time.Hour).Truncate(time.Hour)
	if n == 0 {
		since = time.Now().Add(-35 * 24 * time.Hour).Truncate(time.Hour)
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(cctx, dsn)
	if err != nil {
		log.Printf("rum connect: %v", err)
		return
	}
	defer conn.Close(context.Background())
	type row struct {
		site, country                string
		hour                         int64
		sessions, views, errors, vit int64
		lcp, inp, cls, ttfb          float64
	}
	data := map[string]*row{}
	rows, err := conn.Query(cctx, rumSQL, since)
	if err != nil {
		log.Printf("rum query: %v", err)
		return
	}
	for rows.Next() {
		r := &row{}
		if err := rows.Scan(&r.site, &r.country, &r.hour, &r.sessions, &r.views, &r.lcp, &r.inp, &r.cls, &r.ttfb, &r.vit); err != nil {
			log.Printf("rum scan: %v", err)
			continue
		}
		data[fmt.Sprintf("%s|%s|%d", r.site, r.country, r.hour)] = r
	}
	rows.Close()
	erows, err := conn.Query(cctx, rumErrSQL, since)
	if err == nil {
		for erows.Next() {
			var site, country string
			var hour, cnt int64
			if erows.Scan(&site, &country, &hour, &cnt) != nil {
				continue
			}
			k := fmt.Sprintf("%s|%s|%d", site, country, hour)
			r := data[k]
			if r == nil {
				r = &row{site: site, country: country, hour: hour}
				data[k] = r
			}
			r.errors = cnt
		}
		erows.Close()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	tx.Exec(`delete from rum_hourly where hour >= ?`, since.Unix())
	for _, r := range data {
		tx.Exec(`insert into rum_hourly(site, country, hour, sessions, views, errors, lcp, inp, cls, ttfb, vitals) values(?,?,?,?,?,?,?,?,?,?,?)
			on conflict(site, country, hour) do update set sessions=excluded.sessions, views=excluded.views, errors=excluded.errors,
			lcp=excluded.lcp, inp=excluded.inp, cls=excluded.cls, ttfb=excluded.ttfb, vitals=excluded.vitals`,
			r.site, r.country, r.hour, r.sessions, r.views, r.errors, r.lcp, r.inp, r.cls, r.ttfb, r.vit)
	}
	tx.Commit()
	s.rumConds()
	s.flush()
}

type rumWindow struct {
	Current  int64   `json:"current"`
	Baseline float64 `json:"baseline"`
	Change   float64 `json:"change"`
}

func (s *Server) rumWindow(site, country string, window time.Duration, field string) rumWindow {
	now := time.Now().Truncate(time.Hour)
	sum := func(from, to time.Time) int64 {
		q := `select coalesce(sum(` + field + `),0) from rum_hourly where site=? and hour >= ? and hour < ?`
		args := []any{site, from.Unix(), to.Unix()}
		if country != "" {
			q += ` and country=?`
			args = append(args, country)
		}
		var v int64
		s.db.QueryRow(q, args...).Scan(&v)
		return v
	}
	w := rumWindow{Current: sum(now.Add(-window), now)}
	var base []float64
	for k := 1; k <= 7; k++ {
		shift := time.Duration(k) * 24 * time.Hour
		base = append(base, float64(sum(now.Add(-window-shift), now.Add(-shift))))
	}
	slices.Sort(base)
	w.Baseline = base[3]
	if w.Baseline > 0 {
		w.Change = (float64(w.Current) - w.Baseline) / w.Baseline * 100
	}
	return w
}

func (s *Server) rumSites() []string {
	rows, err := s.db.Query(`select distinct site from rum_hourly order by site`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var x string
		rows.Scan(&x)
		out = append(out, x)
	}
	return out
}

func (s *Server) rumConds() {
	var conds []Cond
	r := s.cfg.RUM
	for _, site := range s.rumSites() {
		total := s.rumWindow(site, "", 24*time.Hour, "sessions")
		silent := s.rumWindow(site, "", 6*time.Hour, "views")
		if silent.Current == 0 && silent.Baseline >= 5 {
			conds = append(conds, Cond{Key: "rum:" + site + ":silent", Severity: "warning", Title: site + ": счётчик не получает данных 6 часов",
				Detail: fmt.Sprintf("Обычно за эти часы %.0f просмотров. Проверьте, грузится ли скрипт Umami и не лежит ли сайт.", silent.Baseline)})
		}
		countries := append([]string{""}, r.Countries...)
		for _, c := range countries {
			w := total
			if c != "" {
				w = s.rumWindow(site, c, 24*time.Hour, "sessions")
			}
			if w.Baseline >= float64(r.MinBase) && float64(w.Current) < w.Baseline*r.DropRatio {
				name := "всего"
				key := "rum:" + site + ":all"
				if c != "" {
					name = "из " + countryName(c)
					key = "rum:" + site + ":" + c
				}
				conds = append(conds, Cond{Key: key, Severity: "warning", Title: fmt.Sprintf("%s: трафик %s упал на %.0f%%", site, name, -w.Change),
					Detail: fmt.Sprintf("За сутки %d сессий, обычно %.0f (медиана за 7 дней). Если упало только из России, проверьте доступность из РФ: /ru", w.Current, w.Baseline)})
			}
		}
		errs := s.rumWindow(site, "", 24*time.Hour, "errors")
		if errs.Current >= 20 && float64(errs.Current) > errs.Baseline*3 {
			conds = append(conds, Cond{Key: "rum:" + site + ":errors", Severity: "warning", Title: fmt.Sprintf("%s: всплеск JS-ошибок", site),
				Detail: fmt.Sprintf("%d ошибок за сутки, обычно %.0f. Подробности в Umami → Errors.", errs.Current, errs.Baseline)})
		}
	}
	s.reconcile("rum", conds)
}

type rumCountry struct {
	Country  string  `json:"country"`
	Name     string  `json:"name"`
	Sessions int64   `json:"sessions"`
	Baseline float64 `json:"baseline"`
	Change   float64 `json:"change"`
	LCP      float64 `json:"lcp"`
	INP      float64 `json:"inp"`
	CLS      float64 `json:"cls"`
	TTFB     float64 `json:"ttfb"`
	Vitals   int64   `json:"vitals"`
	Errors   int64   `json:"errors"`
}

func (s *Server) rumCountries(site string, days int) []rumCountry {
	from := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	rows, err := s.db.Query(`select country, sum(sessions), sum(errors),
		sum(lcp*vitals)/nullif(sum(case when lcp>0 then vitals end),0), sum(inp*vitals)/nullif(sum(case when inp>0 then vitals end),0),
		sum(cls*vitals)/nullif(sum(case when cls>0 then vitals end),0), sum(ttfb*vitals)/nullif(sum(case when ttfb>0 then vitals end),0), sum(vitals)
		from rum_hourly where site=? and hour >= ? group by country order by 2 desc limit 12`, site, from)
	if err != nil {
		return nil
	}
	var out []rumCountry
	for rows.Next() {
		var c rumCountry
		var lcp, inp, cls, ttfb *float64
		rows.Scan(&c.Country, &c.Sessions, &c.Errors, &lcp, &inp, &cls, &ttfb, &c.Vitals)
		if lcp != nil {
			c.LCP = *lcp
		}
		if inp != nil {
			c.INP = *inp
		}
		if cls != nil {
			c.CLS = *cls
		}
		if ttfb != nil {
			c.TTFB = *ttfb
		}
		c.Name = countryTitle(c.Country)
		out = append(out, c)
	}
	rows.Close()
	for i := range out {
		w := s.rumWindow(site, out[i].Country, 24*time.Hour, "sessions")
		out[i].Baseline, out[i].Change = w.Baseline, w.Change
	}
	return out
}

type rumDay struct {
	Day       string           `json:"day"`
	Countries map[string]int64 `json:"countries"`
	Total     int64            `json:"total"`
}

func (s *Server) rumDaily(site string, days int, top []string) []rumDay {
	from := time.Now().In(s.cfg.Location).AddDate(0, 0, -days+1)
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, s.cfg.Location)
	rows, err := s.db.Query(`select hour, country, sessions from rum_hourly where site=? and hour >= ?`, site, from.Unix())
	if err != nil {
		return nil
	}
	defer rows.Close()
	keep := map[string]bool{}
	for _, c := range top {
		keep[c] = true
	}
	byDay := map[string]*rumDay{}
	for rows.Next() {
		var hour, sess int64
		var c string
		rows.Scan(&hour, &c, &sess)
		day := time.Unix(hour, 0).In(s.cfg.Location).Format("2006-01-02")
		d := byDay[day]
		if d == nil {
			d = &rumDay{Day: day, Countries: map[string]int64{}}
			byDay[day] = d
		}
		if !keep[c] {
			c = "other"
		}
		d.Countries[c] += sess
		d.Total += sess
	}
	var out []rumDay
	for i := 0; i < days; i++ {
		day := from.AddDate(0, 0, i).Format("2006-01-02")
		if d := byDay[day]; d != nil {
			out = append(out, *d)
		} else {
			out = append(out, rumDay{Day: day, Countries: map[string]int64{}})
		}
	}
	return out
}

var countries = map[string]string{
	"RU": "России", "TR": "Турции", "UZ": "Узбекистана", "KZ": "Казахстана", "BY": "Беларуси", "UA": "Украины", "DE": "Германии",
	"US": "США", "NL": "Нидерландов", "FR": "Франции", "GB": "Великобритании", "CN": "Китая", "SG": "Сингапура", "KG": "Киргизии",
	"AZ": "Азербайджана", "GE": "Грузии", "AM": "Армении", "PL": "Польши", "FI": "Финляндии", "SE": "Швеции", "IT": "Италии", "ES": "Испании",
}

var countryShort = map[string]string{
	"RU": "Россия", "TR": "Турция", "UZ": "Узбекистан", "KZ": "Казахстан", "BY": "Беларусь", "UA": "Украина", "DE": "Германия",
	"US": "США", "NL": "Нидерланды", "FR": "Франция", "GB": "Великобритания", "CN": "Китай", "SG": "Сингапур", "KG": "Киргизия",
	"AZ": "Азербайджан", "GE": "Грузия", "AM": "Армения", "PL": "Польша", "FI": "Финляндия", "SE": "Швеция", "IT": "Италия", "ES": "Испания",
	"??": "Неизвестно",
}

func countryName(code string) string {
	if n, ok := countries[strings.ToUpper(code)]; ok {
		return n
	}
	return code
}

func countryTitle(code string) string {
	if n, ok := countryShort[strings.ToUpper(code)]; ok {
		return n
	}
	return code
}

func sortedKeys(m map[string]int64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] })
	return keys
}
