package server

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/alim-tg/dozor/internal/conf"
)

var defaultProbeCountries = []string{"RU", "TR", "UZ", "KZ", "BY", "AM", "DE", "NL", "US", "SG"}

var checkHostWorld = []string{"ru1", "ru2", "ru3", "ru4", "tr1", "kz1", "de1", "nl1", "us1", "fi1"}

type probeRow struct {
	Source  string `json:"source"`
	Country string `json:"country"`
	Where   string `json:"where"`
	Network string `json:"network"`
	OK      bool   `json:"ok"`
	Status  int    `json:"status"`
	Ms      int    `json:"ms"`
	Err     string `json:"err,omitempty"`
	IP      string `json:"ip,omitempty"`
}

type probeReport struct {
	Target string     `json:"target"`
	Rows   []probeRow `json:"rows"`
	Errors []string   `json:"errors"`
}

func (s *Server) adhocCheck(target string) (*conf.Check, error) {
	if ch := s.findCheck(target); ch != nil && ch.Kind == "http" {
		c := *ch
		return &c, nil
	}
	if !strings.Contains(target, "://") {
		target = "https://" + target
	}
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" || !strings.Contains(u.Hostname(), ".") {
		return nil, fmt.Errorf("не понял адрес %q", target)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return &conf.Check{ID: "adhoc", Name: u.Hostname(), Kind: "http", URL: u.String(), ExpectStatus: []int{200, 301, 302, 303, 307, 308}}, nil
}

func parseCountries(arg string) []string {
	var out []string
	for _, c := range strings.FieldsFunc(strings.ToUpper(arg), func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if len(c) == 2 {
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) probeNow(ctx context.Context, target string, countries []string) (*probeReport, error) {
	ch, err := s.adhocCheck(target)
	if err != nil {
		return nil, err
	}
	if len(countries) == 0 {
		countries = defaultProbeCountries
	}
	rep := &probeReport{Target: ch.URL}
	var mu sync.Mutex
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		var locs []gpLocation
		for _, c := range countries {
			limit := 1
			if c == "RU" {
				limit = 3
			}
			locs = append(locs, gpLocation{Country: c, Tags: []string{"eyeball-network"}, Limit: limit})
		}
		res, err := s.gp.measureMany(ctx, ch, locs)
		if err != nil && strings.Contains(err.Error(), "No matching") {
			for i := range locs {
				locs[i].Tags = nil
			}
			res, err = s.gp.measureMany(ctx, ch, locs)
		}
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			rep.Errors = append(rep.Errors, "Globalping: "+err.Error())
			return
		}
		for _, r := range res.Results {
			row := probeRow{Source: "gp", Country: r.Probe.Country, Where: r.Probe.City, Network: fmt.Sprintf("%s AS%d", r.Probe.Network, r.Probe.ASN),
				Status: r.Result.StatusCode, Ms: r.Result.Timings.Total, IP: r.Result.ResolvedAddress}
			switch {
			case r.Result.Status != "finished":
				row.Err = gpError(r.Result.RawOutput)
			case r.Result.TLS != nil && !r.Result.TLS.Authorized:
				row.Err = "сертификат не принят"
			case !expectOK(ch, r.Result.StatusCode):
				row.Err = fmt.Sprintf("HTTP %d", r.Result.StatusCode)
			default:
				row.OK = true
			}
			rep.Rows = append(rep.Rows, row)
		}
	}()
	go func() {
		defer wg.Done()
		round, err := s.runCheckHostRaw(ctx, ch, checkHostWorld)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			rep.Errors = append(rep.Errors, "check-host: "+err.Error())
			return
		}
		for _, p := range round.Probes {
			cc := strings.ToUpper(strings.TrimPrefix(p.Network, "check-host "))
			if len(cc) >= 2 {
				cc = cc[:2]
			}
			rep.Rows = append(rep.Rows, probeRow{Source: "ch", Country: cc, Where: p.Where, Network: "дата-центр check-host", OK: p.OK, Status: p.Status, Ms: p.Ms, Err: p.Err, IP: p.IP})
		}
	}()
	wg.Wait()
	order := map[string]int{}
	for i, c := range countries {
		order[c] = i
	}
	sort.SliceStable(rep.Rows, func(i, j int) bool {
		a, b := rep.Rows[i], rep.Rows[j]
		oa, okA := order[a.Country]
		ob, okB := order[b.Country]
		if !okA {
			oa = 100
		}
		if !okB {
			ob = 100
		}
		if oa != ob {
			return oa < ob
		}
		return a.Source > b.Source
	})
	return rep, nil
}

func (s *Server) probeText(rep *probeReport) string {
	var b strings.Builder
	ok := 0
	for _, r := range rep.Rows {
		if r.OK {
			ok++
		}
	}
	mark := "🟢"
	if ok < len(rep.Rows) {
		mark = "🟠"
	}
	if ok*2 < len(rep.Rows) {
		mark = "🔴"
	}
	fmt.Fprintf(&b, "%s <b>%s</b> из регионов: открылось %d из %d\n", mark, esc(rep.Target), ok, len(rep.Rows))
	var t strings.Builder
	for _, r := range rep.Rows {
		res := shortMs(r.Ms)
		if !r.OK {
			res = "✗ " + trim(r.Err, 10)
		}
		src := "дом"
		if r.Source == "ch" {
			src = "ДЦ "
		}
		t.WriteString(fmt.Sprintf("%s %s %s %s\n", strings.ToUpper(r.Country), src, pad(r.Where, 13), res))
	}
	b.WriteString(pre(t.String()))
	var nets strings.Builder
	for _, r := range rep.Rows {
		if r.Source == "gp" {
			line := fmt.Sprintf("%s %s · %s", flag(r.Country), esc(r.Where), esc(trim(r.Network, 40)))
			if r.IP != "" {
				line += " → " + r.IP
			}
			nets.WriteString(line + "\n")
		}
	}
	if nets.Len() > 0 {
		b.WriteString("\n<b>Провайдеры</b>\n" + quote(nets.String()))
	}
	for _, e := range rep.Errors {
		b.WriteString("\n⚠️ " + esc(e))
	}
	b.WriteString("\n<i>дом — домашние сети Globalping, ДЦ — дата-центры check-host</i>")
	return b.String()
}
