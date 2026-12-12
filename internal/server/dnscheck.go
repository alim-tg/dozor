package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

var publicResolvers = []struct{ name, addr string }{
	{"Google 8.8.8.8", "8.8.8.8:53"},
	{"Cloudflare 1.1.1.1", "1.1.1.1:53"},
	{"Яндекс 77.88.8.8", "77.88.8.8:53"},
}

type rcodeError string

func (e rcodeError) Error() string { return string(e) }

func dnsExchange(name string, qtype uint16, server string) (*dns.Msg, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), qtype)
	m.RecursionDesired = true
	var err error
	for _, network := range []string{"udp", "udp", "tcp"} {
		c := &dns.Client{Net: network, Timeout: 3 * time.Second}
		var r *dns.Msg
		r, _, err = c.Exchange(m, server)
		if err == nil && r.Truncated && network == "udp" {
			continue
		}
		if err == nil {
			return r, nil
		}
	}
	return nil, err
}

func dnsQuery(name string, qtype uint16, server string) ([]string, error) {
	r, err := dnsExchange(name, qtype, server)
	if err != nil {
		return nil, err
	}
	if r.Rcode != dns.RcodeSuccess {
		return nil, rcodeError(dns.RcodeToString[r.Rcode])
	}
	var out []string
	for _, rr := range r.Answer {
		switch v := rr.(type) {
		case *dns.A:
			if qtype == dns.TypeA {
				out = append(out, v.A.String())
			}
		case *dns.AAAA:
			if qtype == dns.TypeAAAA {
				out = append(out, v.AAAA.String())
			}
		case *dns.CNAME:
			if qtype == dns.TypeCNAME {
				out = append(out, strings.TrimSuffix(v.Target, "."))
			}
		case *dns.NS:
			if qtype == dns.TypeNS {
				out = append(out, strings.TrimSuffix(v.Ns, "."))
			}
		case *dns.MX:
			if qtype == dns.TypeMX {
				out = append(out, strings.TrimSuffix(v.Mx, "."))
			}
		case *dns.TXT:
			if qtype == dns.TypeTXT {
				out = append(out, strings.Join(v.Txt, ""))
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

type dnsAnswer struct {
	source string
	auth   bool
	got    []string
	err    error
}

func (a dnsAnswer) unreachable() bool {
	if a.err == nil {
		return false
	}
	var rc rcodeError
	return !errors.As(a.err, &rc)
}

func (a dnsAnswer) text() string {
	if a.unreachable() {
		return "не ответил: " + a.err.Error()
	}
	if a.err != nil {
		return "ошибка: " + a.err.Error()
	}
	if len(a.got) == 0 {
		return "записей нет"
	}
	return strings.Join(a.got, ", ")
}

func dnsVerdict(answers []dnsAnswer, strict bool, want []string) (failed bool, lines []string) {
	auth, authDown := 0, 0
	for _, a := range answers {
		if a.auth {
			auth++
			if a.unreachable() {
				authDown++
			}
		}
	}
	for _, a := range answers {
		switch {
		case a.unreachable():
			lines = append(lines, a.source+": "+a.text())
		case a.err != nil || (strict && !slices.Equal(a.got, want)):
			failed = true
			lines = append(lines, a.source+": "+a.text())
		}
	}
	if auth > 0 && authDown == auth {
		failed = true
	}
	return failed, lines
}

func authNS(name string) []string {
	labels := strings.Split(strings.TrimSuffix(name, "."), ".")
	for i := 0; i < len(labels)-1; i++ {
		zone := strings.Join(labels[i:], ".")
		ns, err := dnsQuery(zone, dns.TypeNS, "8.8.8.8:53")
		if err == nil && len(ns) > 0 {
			return ns
		}
	}
	return nil
}

func (s *Server) dnsJob(ctx context.Context) {
	var conds []Cond
	now := time.Now().UnixMilli()
	nsCache := map[string][]string{}
	for _, rec := range s.cfg.DNS {
		qtype, ok := dns.StringToType[strings.ToUpper(rec.Type)]
		if !ok {
			qtype = dns.TypeA
		}
		strict := rec.Expect != nil
		want := append([]string{}, rec.Expect...)
		slices.Sort(want)
		zoneKey := rec.Name
		if parts := strings.Split(rec.Name, "."); len(parts) > 2 {
			zoneKey = strings.Join(parts[len(parts)-2:], ".")
		}
		nsList, ok := nsCache[zoneKey]
		if !ok {
			nsList = authNS(rec.Name)
			nsCache[zoneKey] = nsList
		}
		answers := make([]dnsAnswer, 0, len(nsList)+len(publicResolvers))
		addrs := make([]string, 0, cap(answers))
		for _, ns := range nsList {
			answers = append(answers, dnsAnswer{source: "NS " + ns, auth: true})
			addrs = append(addrs, net.JoinHostPort(ns, "53"))
		}
		for _, r := range publicResolvers {
			answers = append(answers, dnsAnswer{source: r.name})
			addrs = append(addrs, r.addr)
		}
		var wg sync.WaitGroup
		for i := range answers {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				answers[i].got, answers[i].err = dnsQuery(rec.Name, qtype, addrs[i])
			}(i)
		}
		wg.Wait()
		for _, a := range answers {
			okAns := a.err == nil && (!strict || slices.Equal(a.got, want))
			s.db.Exec(`insert into dns_state(name, type, source, answer, ok, checked) values(?,?,?,?,?,?)
				on conflict(name, type, source) do update set answer=excluded.answer, ok=excluded.ok, checked=excluded.checked`,
				rec.Name, rec.Type, a.source, a.text(), b2i(okAns), now)
		}
		failed, lines := dnsVerdict(answers, strict, want)
		key := "dns:" + rec.Name + ":" + rec.Type
		if failed {
			s.dnsFails[key]++
		} else {
			s.dnsFails[key] = 0
		}
		if s.dnsFails[key] >= 2 {
			conds = append(conds, Cond{Key: key, Severity: "warning", Title: fmt.Sprintf("DNS %s %s отвечает не то", rec.Name, rec.Type),
				Detail: fmt.Sprintf("Ожидается: %s\n%s", expectText(want), esc(strings.Join(lines, "\n")))})
		}
	}
	s.reconcile("dns", conds)
	s.flush()
}

var expiryPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)paid-till:\s*(\S+)`),
	regexp.MustCompile(`(?i)Registry Expiry Date:\s*(\S+)`),
	regexp.MustCompile(`(?i)Expir\w* Date:\s*(\S+)`),
	regexp.MustCompile(`(?i)expires?:\s*(\S+)`),
}

var registrarPattern = regexp.MustCompile(`(?i)registrar:\s*(.+)`)

func whois(server, domain string) (string, error) {
	conn, err := net.DialTimeout("tcp", server+":43", 10*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	fmt.Fprintf(conn, "%s\r\n", domain)
	b, err := io.ReadAll(bufio.NewReader(io.LimitReader(conn, 256<<10)))
	return string(b), err
}

func rdapExpiry(ctx context.Context, domain string) (time.Time, string, error) {
	tld := domain[strings.LastIndex(domain, ".")+1:]
	base := "https://rdap.org/domain/"
	switch tld {
	case "com", "net":
		base = "https://rdap.verisign.com/" + tld + "/v1/domain/"
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+domain, nil)
	req.Header.Set("Accept", "application/rdap+json")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return time.Time{}, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return time.Time{}, "", fmt.Errorf("RDAP HTTP %d", resp.StatusCode)
	}
	var data struct {
		Events []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
		Entities []struct {
			Roles []string `json:"roles"`
			VCard []any    `json:"vcardArray"`
		} `json:"entities"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return time.Time{}, "", err
	}
	registrar := ""
	for _, e := range data.Entities {
		if slices.Contains(e.Roles, "registrar") && len(e.VCard) > 1 {
			if props, ok := e.VCard[1].([]any); ok {
				for _, p := range props {
					if arr, ok := p.([]any); ok && len(arr) > 3 && arr[0] == "fn" {
						registrar, _ = arr[3].(string)
					}
				}
			}
		}
	}
	for _, e := range data.Events {
		if e.Action == "expiration" {
			t, err := time.Parse(time.RFC3339, e.Date)
			return t, registrar, err
		}
	}
	return time.Time{}, registrar, fmt.Errorf("RDAP без даты окончания")
}

func domainExpiry(ctx context.Context, domain string) (time.Time, string, error) {
	tld := domain[strings.LastIndex(domain, ".")+1:]
	if tld == "ru" || tld == "su" || tld == "xn--p1ai" {
		text, err := whois("whois.tcinet.ru", domain)
		if err != nil {
			return time.Time{}, "", err
		}
		reg := ""
		if m := registrarPattern.FindStringSubmatch(text); m != nil {
			reg = strings.TrimSpace(m[1])
		}
		for _, p := range expiryPatterns {
			if m := p.FindStringSubmatch(text); m != nil {
				if t, err := parseDate(m[1]); err == nil {
					return t, reg, nil
				}
			}
		}
		return time.Time{}, reg, fmt.Errorf("в WHOIS нет даты окончания")
	}
	return rdapExpiry(ctx, domain)
}

func parseDate(s string) (time.Time, error) {
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02", "2006.01.02", "02-Jan-2006"} {
		if t, err := time.Parse(f, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unknown date %q", s)
}

func (s *Server) domainJob(ctx context.Context) {
	var conds []Cond
	now := time.Now()
	for _, d := range s.cfg.Domains {
		exp, reg, err := domainExpiry(ctx, d)
		errText := ""
		if err != nil {
			errText = err.Error()
			var prev int64
			s.db.QueryRow(`select coalesce(expires,0) from domains where name=?`, d).Scan(&prev)
			if prev > 0 {
				exp = time.UnixMilli(prev)
			}
		}
		var expMs int64
		if !exp.IsZero() {
			expMs = exp.UnixMilli()
		}
		s.db.Exec(`insert into domains(name, expires, registrar, checked, err) values(?,?,?,?,?)
			on conflict(name) do update set expires=case when excluded.expires > 0 then excluded.expires else domains.expires end,
			registrar=case when excluded.registrar != '' then excluded.registrar else domains.registrar end, checked=excluded.checked, err=excluded.err`,
			d, expMs, reg, now.UnixMilli(), errText)
		if exp.IsZero() {
			continue
		}
		days := int(exp.Sub(now).Hours() / 24)
		if days < s.cfg.Alerts.DomainWarn {
			sev := "warning"
			if days < 7 {
				sev = "critical"
			}
			conds = append(conds, Cond{Key: "domain:" + d, Severity: sev, Title: fmt.Sprintf("Домен %s истекает через %d дн.", d, days),
				Detail: fmt.Sprintf("Оплачен до %s. Регистратор: %s", exp.In(s.cfg.Location).Format("02.01.2006"), esc(reg))})
		}
	}
	s.reconcile("domains", conds)
	s.flush()
}

func expectText(want []string) string {
	if len(want) == 0 {
		return "записей нет"
	}
	return strings.Join(want, ", ")
}
