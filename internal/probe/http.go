package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

const DefaultUA = "Mozilla/5.0 (compatible; DozorMonitor/1.0; +https://github.com/alim-tg/dozor)"

const maxBody = 3 << 20
const maxAsset = 6 << 20
const maxAssets = 8

func Run(ctx context.Context, spec CheckSpec) Result {
	switch spec.Kind {
	case "tcp":
		return TCP(ctx, spec)
	default:
		return HTTP(ctx, spec)
	}
}

func timeoutOf(spec CheckSpec) time.Duration {
	if spec.Timeout > 0 {
		return time.Duration(spec.Timeout) * time.Second
	}
	return 15 * time.Second
}

func TCP(ctx context.Context, spec CheckSpec) Result {
	r := Result{Check: spec.ID, At: time.Now().UnixMilli(), CertDays: -1}
	ctx, cancel := context.WithTimeout(ctx, timeoutOf(spec))
	defer cancel()
	start := time.Now()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", spec.Addr)
	r.Total = ms(time.Since(start))
	r.Connect = r.Total
	if err != nil {
		r.Kind, r.Err = classify(err)
		return r
	}
	if a, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
		r.IP = a.IP.String()
	}
	conn.Close()
	r.OK = true
	return r
}

type phases struct {
	mu        sync.Mutex
	dnsStart  time.Time
	connStart time.Time
	tlsStart  time.Time
	wrote     time.Time
	dns       time.Duration
	conn      time.Duration
	tls       time.Duration
	ttfb      time.Duration
	ip        string
}

func (p *phases) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { p.mu.Lock(); p.dnsStart = time.Now(); p.mu.Unlock() },
		DNSDone: func(httptrace.DNSDoneInfo) {
			p.mu.Lock()
			p.dns += time.Since(p.dnsStart)
			p.mu.Unlock()
		},
		ConnectStart: func(string, string) { p.mu.Lock(); p.connStart = time.Now(); p.mu.Unlock() },
		ConnectDone: func(_, addr string, err error) {
			p.mu.Lock()
			if err == nil {
				p.conn += time.Since(p.connStart)
				if host, _, e := net.SplitHostPort(addr); e == nil {
					p.ip = host
				}
			}
			p.mu.Unlock()
		},
		TLSHandshakeStart: func() { p.mu.Lock(); p.tlsStart = time.Now(); p.mu.Unlock() },
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			p.mu.Lock()
			p.tls += time.Since(p.tlsStart)
			p.mu.Unlock()
		},
		WroteRequest: func(httptrace.WroteRequestInfo) { p.mu.Lock(); p.wrote = time.Now(); p.mu.Unlock() },
		GotFirstResponseByte: func() {
			p.mu.Lock()
			if !p.wrote.IsZero() {
				p.ttfb += time.Since(p.wrote)
			}
			p.mu.Unlock()
		},
	}
}

func newTransport(timeout time.Duration, keepAlive bool) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: timeout}).DialContext,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     !keepAlive,
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   4,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
}

func HTTP(ctx context.Context, spec CheckSpec) Result {
	r := Result{Check: spec.ID, At: time.Now().UnixMilli(), CertDays: -1}
	timeout := timeoutOf(spec)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	p := &phases{}
	tr := newTransport(timeout, false)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	redirects := 0
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !spec.Follow {
			return http.ErrUseLastResponse
		}
		redirects++
		if redirects > 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	method := spec.Method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, p.trace()), method, spec.URL, nil)
	if err != nil {
		r.Kind, r.Err = "config", err.Error()
		return r
	}
	ua := spec.UserAgent
	if ua == "" {
		ua = DefaultUA
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "text/html,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "ru,en;q=0.8")
	for k, v := range spec.Headers {
		req.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := client.Do(req)
	fill := func() {
		p.mu.Lock()
		r.DNS, r.Connect, r.TLS, r.TTFB, r.IP = ms(p.dns), ms(p.conn), ms(p.tls), ms(p.ttfb), p.ip
		p.mu.Unlock()
	}
	if err != nil {
		r.Total = ms(time.Since(start))
		fill()
		r.Kind, r.Err = classify(err)
		return r
	}
	defer resp.Body.Close()
	afterHeaders := time.Now()
	var body bytes.Buffer
	n, readErr := io.Copy(&body, io.LimitReader(resp.Body, maxBody))
	r.Bytes = n
	r.Transfer = ms(time.Since(afterHeaders))
	r.Total = ms(time.Since(start))
	r.Status = resp.StatusCode
	fill()
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		c := resp.TLS.PeerCertificates[0]
		r.CertDays = int(time.Until(c.NotAfter).Hours() / 24)
		r.CertIssuer = issuerName(c)
	}
	if readErr != nil {
		r.Kind = "transfer"
		r.Err = fmt.Sprintf("обрыв после %s: %s", humanBytes(n), short(readErr))
		if isTimeout(readErr) {
			r.Kind = "timeout"
		}
		return r
	}
	expect := spec.ExpectStatus
	if len(expect) == 0 {
		if spec.Location != "" {
			expect = []int{301, 302, 307, 308}
		} else {
			expect = []int{200}
		}
	}
	if !slices.Contains(expect, resp.StatusCode) {
		r.Kind = "status"
		r.Err = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return r
	}
	if spec.Location != "" {
		loc := resp.Header.Get("Location")
		if lu, err := resp.Request.URL.Parse(loc); err == nil {
			loc = lu.String()
		}
		if !strings.HasPrefix(loc, spec.Location) {
			r.Kind = "redirect"
			r.Err = fmt.Sprintf("редирект на %q вместо %q", loc, spec.Location)
			return r
		}
	}
	if spec.Contains != "" && !bytes.Contains(body.Bytes(), []byte(spec.Contains)) {
		r.Kind = "content"
		r.Err = fmt.Sprintf("в ответе нет %q", spec.Contains)
		return r
	}
	if spec.Assets && strings.Contains(resp.Header.Get("Content-Type"), "html") {
		base := resp.Request.URL
		list := AssetURLs(base, body.Bytes())
		if len(list) > 0 {
			count, total, dur, aerr := fetchAssets(ctx, list, ua, timeout)
			r.Assets, r.AssetBytes, r.AssetMs = count, total, ms(dur)
			r.Total += r.AssetMs
			if aerr != nil {
				r.Kind = "assets"
				r.Err = aerr.Error()
				return r
			}
		}
	}
	r.OK = true
	return r
}

func AssetURLs(base *url.URL, page []byte) []string {
	var out []string
	seen := map[string]bool{}
	z := html.NewTokenizer(bytes.NewReader(page))
	for len(out) < maxAssets {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		if !hasAttr {
			continue
		}
		tag := string(name)
		attrs := map[string]string{}
		for {
			k, v, more := z.TagAttr()
			attrs[string(k)] = string(v)
			if !more {
				break
			}
		}
		var ref string
		switch tag {
		case "script":
			ref = attrs["src"]
		case "link":
			rel := strings.ToLower(attrs["rel"])
			if rel == "stylesheet" || rel == "modulepreload" || (rel == "preload" && (attrs["as"] == "script" || attrs["as"] == "style")) {
				ref = attrs["href"]
			}
		}
		if ref == "" {
			continue
		}
		u, err := base.Parse(ref)
		if err != nil || u.Host != base.Host || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		u.Fragment = ""
		s := u.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func fetchAssets(ctx context.Context, list []string, ua string, timeout time.Duration) (int, int64, time.Duration, error) {
	tr := newTransport(timeout, true)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	start := time.Now()
	var mu sync.Mutex
	var total int64
	var firstErr error
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, u := range list {
		wg.Add(1)
		sem <- struct{}{}
		go func(u string) {
			defer wg.Done()
			defer func() { <-sem }()
			n, err := fetchOne(ctx, client, u, ua)
			mu.Lock()
			total += n
			if err != nil && firstErr == nil {
				firstErr = err
			}
			mu.Unlock()
		}(u)
	}
	wg.Wait()
	return len(list), total, time.Since(start), firstErr
}

func fetchOne(ctx context.Context, client *http.Client, u, ua string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	path := u
	if pu, e := url.Parse(u); e == nil {
		path = pu.Path
	}
	if err != nil {
		_, msg := classify(err)
		return 0, fmt.Errorf("ресурс %s: %s", path, msg)
	}
	defer resp.Body.Close()
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, maxAsset))
	if resp.StatusCode != 200 {
		return n, fmt.Errorf("ресурс %s: HTTP %d", path, resp.StatusCode)
	}
	if err != nil {
		return n, fmt.Errorf("ресурс %s оборвался после %s: %s", path, humanBytes(n), short(err))
	}
	return n, nil
}

func issuerName(c *x509.Certificate) string {
	if len(c.Issuer.Organization) > 0 {
		return c.Issuer.Organization[0] + " " + c.Issuer.CommonName
	}
	return c.Issuer.CommonName
}

func classify(err error) (string, string) {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalid x509.CertificateInvalidError
	var recErr tls.RecordHeaderError
	switch {
	case errors.As(err, &dnsErr):
		return "dns", "DNS: " + dnsErr.Err
	case errors.As(err, &unknown):
		return "tls", "сертификат не доверенный (самоподписанный или неизвестный УЦ)"
	case errors.As(err, &hostErr):
		return "tls", "сертификат выдан на другой домен: " + short(hostErr)
	case errors.As(err, &invalid):
		return "tls", "сертификат недействителен: " + short(invalid)
	case errors.As(err, &certErr):
		return "tls", "ошибка сертификата: " + short(certErr.Err)
	case errors.As(err, &recErr):
		return "tls", "TLS не согласован"
	case isTimeout(err):
		return "timeout", "таймаут"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"):
		return "connect", "соединение отклонено"
	case strings.Contains(msg, "connection reset"):
		return "connect", "соединение сброшено"
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "network is unreachable"):
		return "connect", "нет маршрута до хоста"
	case strings.Contains(msg, "tls:"), strings.Contains(msg, "x509"):
		return "tls", short(err)
	case strings.Contains(msg, "EOF"):
		return "connect", "соединение закрыто сервером"
	}
	return "error", short(err)
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func short(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i > 0 && len(s) > 120 {
		s = s[i+2:]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func ms(d time.Duration) int { return int(d.Milliseconds()) }

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f МБ", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d КБ", n>>10)
	}
	return fmt.Sprintf("%d Б", n)
}
