package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/probe"
)

type globalping struct {
	token     string
	client    *http.Client
	mu        sync.Mutex
	remaining int
	reset     time.Time
}

func newGlobalping(token string) *globalping {
	return &globalping{token: token, client: &http.Client{Timeout: 30 * time.Second}, remaining: -1}
}

type gpLocation struct {
	Country string   `json:"country,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Limit   int      `json:"limit"`
}

type gpResult struct {
	Status  string `json:"status"`
	Results []struct {
		Probe struct {
			Country string `json:"country"`
			City    string `json:"city"`
			ASN     int    `json:"asn"`
			Network string `json:"network"`
		} `json:"probe"`
		Result struct {
			Status          string `json:"status"`
			RawOutput       string `json:"rawOutput"`
			ResolvedAddress string `json:"resolvedAddress"`
			StatusCode      int    `json:"statusCode"`
			Timings         struct {
				Total     int `json:"total"`
				DNS       int `json:"dns"`
				TCP       int `json:"tcp"`
				TLS       int `json:"tls"`
				FirstByte int `json:"firstByte"`
				Download  int `json:"download"`
			} `json:"timings"`
			TLS *struct {
				Authorized bool   `json:"authorized"`
				Error      string `json:"error"`
				ExpiresAt  string `json:"expiresAt"`
			} `json:"tls"`
		} `json:"result"`
	} `json:"results"`
}

func (g *globalping) budget() (int, time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.remaining, g.reset
}

func (g *globalping) measure(ctx context.Context, ch *conf.Check, loc gpLocation) (*gpResult, error) {
	return g.measureMany(ctx, ch, []gpLocation{loc})
}

func (g *globalping) measureMany(ctx context.Context, ch *conf.Check, locs []gpLocation) (*gpResult, error) {
	need := 0
	for _, l := range locs {
		need += l.Limit
	}
	if rem, reset := g.budget(); rem >= 0 && rem < need && time.Now().Before(reset) {
		return nil, fmt.Errorf("лимит Globalping исчерпан до %s", reset.Format("15:04"))
	}
	u, err := url.Parse(ch.URL)
	if err != nil {
		return nil, err
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	proto := "HTTPS"
	if u.Scheme == "http" {
		proto = "HTTP"
	}
	request := map[string]any{"method": "GET", "path": path}
	if u.RawQuery != "" {
		request["query"] = u.RawQuery
	}
	body := map[string]any{
		"type":               "http",
		"target":             u.Hostname(),
		"locations":          locs,
		"measurementOptions": map[string]any{"protocol": proto, "request": request},
	}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.globalping.io/v1/measurements", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	g.track(resp)
	var created struct {
		ID    string `json:"id"`
		Error struct {
			Message string            `json:"message"`
			Params  map[string]string `json:"params"`
		} `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != 202 && resp.StatusCode != 200 {
		return nil, fmt.Errorf("globalping %d: %s %v", resp.StatusCode, created.Error.Message, created.Error.Params)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.globalping.io/v1/measurements/"+created.ID, nil)
		resp, err := g.client.Do(req)
		if err != nil {
			continue
		}
		var res gpResult
		err = json.NewDecoder(resp.Body).Decode(&res)
		resp.Body.Close()
		if err == nil && res.Status != "in-progress" {
			return &res, nil
		}
	}
	return nil, errors.New("globalping: не дождались результата")
}

func (g *globalping) track(resp *http.Response) {
	rem := resp.Header.Get("X-RateLimit-Remaining")
	reset := resp.Header.Get("X-RateLimit-Reset")
	if rem == "" {
		return
	}
	n, _ := strconv.Atoi(rem)
	sec, _ := strconv.Atoi(reset)
	g.mu.Lock()
	g.remaining = n
	g.reset = time.Now().Add(time.Duration(sec) * time.Second)
	g.mu.Unlock()
}

func expectOK(ch *conf.Check, status int) bool {
	if len(ch.ExpectStatus) > 0 {
		return slices.Contains(ch.ExpectStatus, status)
	}
	if ch.Location != "" {
		return status >= 300 && status < 400
	}
	return status == 200
}

func (s *Server) runGlobalping(ctx context.Context, ch *conf.Check, loc gpLocation, key string) (ExtRound, error) {
	res, err := s.gp.measure(ctx, ch, loc)
	if err != nil && len(loc.Tags) > 0 && strings.Contains(err.Error(), "No matching") {
		loc.Tags = nil
		res, err = s.gp.measure(ctx, ch, loc)
	}
	if err != nil {
		return ExtRound{}, err
	}
	round := ExtRound{At: time.Now().UnixMilli()}
	var list []probe.Result
	var details []string
	for _, r := range res.Results {
		p := ExtProbe{Where: strings.TrimSpace(r.Probe.City + ", " + r.Probe.Country), Network: fmt.Sprintf("%s AS%d", r.Probe.Network, r.Probe.ASN),
			Status: r.Result.StatusCode, Ms: r.Result.Timings.Total, IP: r.Result.ResolvedAddress}
		switch {
		case r.Result.Status != "finished":
			p.Err = gpError(r.Result.RawOutput)
		case r.Result.TLS != nil && !r.Result.TLS.Authorized:
			p.Err = "сертификат не принят: " + r.Result.TLS.Error
		case !expectOK(ch, r.Result.StatusCode):
			p.Err = fmt.Sprintf("HTTP %d", r.Result.StatusCode)
		default:
			p.OK = true
		}
		round.Total++
		if !p.OK {
			round.Fails++
		}
		round.Probes = append(round.Probes, p)
		t := r.Result.Timings
		pr := probe.Result{Check: ch.ID, At: round.At, OK: p.OK, Err: p.Err, Status: p.Status, Total: t.Total, DNS: t.DNS, Connect: t.TCP, TLS: t.TLS, TTFB: t.FirstByte, Transfer: t.Download, IP: p.IP, CertDays: -1}
		if !p.OK {
			pr.Kind = "external"
		}
		list = append(list, pr)
		d, _ := json.Marshal(map[string]any{"where": p.Where, "network": p.Network, "country": r.Probe.Country})
		details = append(details, string(d))
	}
	s.storeResults(key, "globalping", list, details)
	return round, nil
}

func gpError(raw string) string {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.Contains(raw, "ETIMEDOUT"), strings.Contains(raw, "timed out"), strings.Contains(raw, "Timeout"):
		return "таймаут"
	case strings.Contains(raw, "ECONNRESET"):
		return "соединение сброшено"
	case strings.Contains(raw, "ECONNREFUSED"):
		return "соединение отклонено"
	case strings.Contains(raw, "ENOTFOUND"), strings.Contains(raw, "EAI_AGAIN"):
		return "DNS не нашёл адрес"
	}
	if len(raw) > 120 {
		raw = raw[:120]
	}
	if raw == "" {
		return "не удалось"
	}
	return raw
}

var checkHostCities = map[string]string{"ru1": "Москва", "ru2": "Москва", "ru3": "Санкт-Петербург", "ru4": "Санкт-Петербург", "ru5": "Москва", "tr1": "Стамбул", "tr2": "Стамбул", "kz1": "Караганда"}

func (s *Server) runCheckHost(ctx context.Context, ch *conf.Check, nodes []string, key string) (ExtRound, error) {
	round, err := s.runCheckHostRaw(ctx, ch, nodes)
	if err != nil {
		return round.ExtRound, err
	}
	s.storeResults(key, "checkhost", round.results, round.details)
	return round.ExtRound, nil
}

type chRound struct {
	ExtRound
	results []probe.Result
	details []string
}

func (s *Server) runCheckHostRaw(ctx context.Context, ch *conf.Check, nodes []string) (chRound, error) {
	q := url.Values{"host": {ch.URL}}
	for _, n := range nodes {
		q.Add("node", n+".node.check-host.net")
	}
	client := &http.Client{Timeout: 20 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://check-host.net/check-http?"+q.Encode(), nil)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return chRound{}, err
	}
	var created struct {
		RequestID string `json:"request_id"`
		OK        int    `json:"ok"`
	}
	json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if created.RequestID == "" {
		return chRound{}, fmt.Errorf("check-host: HTTP %d", resp.StatusCode)
	}
	var final map[string]json.RawMessage
	for i := 0; i < 8; i++ {
		select {
		case <-ctx.Done():
			return chRound{}, ctx.Err()
		case <-time.After(3 * time.Second):
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://check-host.net/check-result/"+created.RequestID, nil)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		var m map[string]json.RawMessage
		err = json.NewDecoder(resp.Body).Decode(&m)
		resp.Body.Close()
		if err != nil {
			continue
		}
		final = m
		done := true
		for _, v := range m {
			if string(v) == "null" {
				done = false
			}
		}
		if done && len(m) > 0 {
			break
		}
	}
	round := chRound{ExtRound: ExtRound{At: time.Now().UnixMilli()}}
	for node, raw := range final {
		short := strings.SplitN(node, ".", 2)[0]
		p := ExtProbe{Where: checkHostCities[short], Network: "check-host " + short}
		if p.Where == "" {
			p.Where = s.checkHostCity(ctx, short)
		}
		var rows [][]any
		if string(raw) == "null" || json.Unmarshal(raw, &rows) != nil || len(rows) == 0 || len(rows[0]) < 3 {
			continue
		}
		row := rows[0]
		okFlag, _ := row[0].(float64)
		secs, _ := row[1].(float64)
		msg, _ := row[2].(string)
		code := 0
		if len(row) > 3 {
			if c, ok := row[3].(string); ok {
				code, _ = strconv.Atoi(c)
			}
		}
		if len(row) > 4 {
			p.IP, _ = row[4].(string)
		}
		p.Ms = int(secs * 1000)
		p.Status = code
		switch {
		case okFlag == 1 && (expectOK(ch, code) || code == 0):
			p.OK = true
		case okFlag == 1:
			p.Err = fmt.Sprintf("HTTP %d", code)
		default:
			p.Err = msg
		}
		round.Total++
		if !p.OK {
			round.Fails++
		}
		round.Probes = append(round.Probes, p)
		pr := probe.Result{Check: ch.ID, At: round.At, OK: p.OK, Err: p.Err, Status: code, Total: p.Ms, IP: p.IP, CertDays: -1}
		if !p.OK {
			pr.Kind = "external"
		}
		round.results = append(round.results, pr)
		d, _ := json.Marshal(map[string]any{"where": p.Where, "network": p.Network, "country": strings.ToUpper(short[:2])})
		round.details = append(round.details, string(d))
	}
	if round.Total == 0 {
		return round, errors.New("check-host не вернул результатов")
	}
	return round, nil
}

func (s *Server) addRound(checkID, key string, r ExtRound) {
	s.mu.Lock()
	m := s.ext[checkID]
	if m == nil {
		m = map[string][]ExtRound{}
		s.ext[checkID] = m
	}
	list := append(m[key], r)
	if len(list) > keepRounds {
		list = list[len(list)-keepRounds:]
	}
	m[key] = list
	s.mu.Unlock()
	s.saveExt()
}

func (s *Server) due(key string, every int) bool {
	s.mu.Lock()
	last := s.extLast[key]
	if time.Since(last) < time.Duration(every)*time.Minute-20*time.Second {
		s.mu.Unlock()
		return false
	}
	s.extLast[key] = time.Now()
	b, _ := json.Marshal(s.extLast)
	s.mu.Unlock()
	s.kvSet("ext_last", string(b))
	return true
}

func (s *Server) externalLoop(ctx context.Context) {
	e := s.cfg.External
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		if ch.Kind != "http" {
			continue
		}
		if ch.RU && s.due("ch:"+ch.ID, e.CheckHostEvery) {
			if r, err := s.runCheckHost(ctx, ch, e.CheckHostNodes, "ch:RU"); err == nil {
				s.addRound(ch.ID, "ch:RU", r)
			} else {
				log.Printf("check-host %s: %v", ch.ID, err)
			}
		}
		if ch.RU && s.due("gp:RU:"+ch.ID, e.RUEvery) {
			if r, err := s.runGlobalping(ctx, ch, gpLocation{Country: "RU", Tags: []string{"eyeball-network"}, Limit: e.RUProbes}, "gp:RU"); err == nil {
				s.addRound(ch.ID, "gp:RU", r)
			} else {
				log.Printf("globalping RU %s: %v", ch.ID, err)
			}
		}
		if ch.World && s.due("gp:world:"+ch.ID, e.WorldEvery) {
			for _, c := range e.WorldCountries {
				if r, err := s.runGlobalping(ctx, ch, gpLocation{Country: c, Tags: []string{"eyeball-network"}, Limit: 2}, "gp:"+c); err == nil {
					s.addRound(ch.ID, "gp:"+c, r)
				} else {
					log.Printf("globalping %s %s: %v", c, ch.ID, err)
				}
			}
		}
	}
}

func (s *Server) runRUNow(ctx context.Context, ids []string) string {
	var b strings.Builder
	for _, id := range ids {
		ch := s.cfg.Check(id)
		if ch == nil || ch.Kind != "http" {
			continue
		}
		fmt.Fprintf(&b, "\n<b>%s</b>", esc(ch.Name))
		if r, err := s.runCheckHost(ctx, ch, s.cfg.External.CheckHostNodes, "ch:RU"); err == nil {
			s.addRound(ch.ID, "ch:RU", r)
			fmt.Fprintf(&b, "\ncheck-host: %d из %d ок%s", r.Total-r.Fails, r.Total, roundErrors(r))
		} else {
			fmt.Fprintf(&b, "\ncheck-host: %s", esc(err.Error()))
		}
		if r, err := s.runGlobalping(ctx, ch, gpLocation{Country: "RU", Tags: []string{"eyeball-network"}, Limit: s.cfg.External.RUProbes}, "gp:RU"); err == nil {
			s.addRound(ch.ID, "gp:RU", r)
			fmt.Fprintf(&b, "\nдомашние сети: %d из %d ок%s", r.Total-r.Fails, r.Total, roundErrors(r))
		} else {
			fmt.Fprintf(&b, "\nGlobalping: %s", esc(err.Error()))
		}
	}
	return b.String()
}

func roundErrors(r ExtRound) string {
	var b strings.Builder
	var ms []int
	for _, p := range r.Probes {
		if p.OK {
			ms = append(ms, p.Ms)
		} else {
			fmt.Fprintf(&b, "\n  ❌ %s, %s: %s", esc(p.Where), esc(p.Network), esc(p.Err))
		}
	}
	if len(ms) > 0 {
		slices.Sort(ms)
		return fmt.Sprintf(", медиана %s", msText(ms[len(ms)/2])) + b.String()
	}
	return b.String()
}

var chCities struct {
	sync.Mutex
	m map[string]string
}

func (s *Server) checkHostCity(ctx context.Context, short string) string {
	chCities.Lock()
	defer chCities.Unlock()
	if chCities.m == nil {
		chCities.m = map[string]string{}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://check-host.net/nodes/hosts", nil)
		req.Header.Set("Accept", "application/json")
		if resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req); err == nil {
			var data struct {
				Nodes map[string]struct {
					Location []string `json:"location"`
				} `json:"nodes"`
			}
			json.NewDecoder(resp.Body).Decode(&data)
			resp.Body.Close()
			for k, v := range data.Nodes {
				if len(v.Location) > 2 {
					chCities.m[strings.SplitN(k, ".", 2)[0]] = v.Location[2]
				}
			}
		}
	}
	if c, ok := chCities.m[short]; ok {
		return c
	}
	return short
}
