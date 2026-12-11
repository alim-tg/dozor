package server

import (
	"context"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/alim-tg/dozor/internal/probe"
)

var tagRe = regexp.MustCompile(`<(/?)([a-z]+)[^>]*>`)

var preRe = regexp.MustCompile(`(?s)<pre>(.*?)</pre>`)

func narrow(t *testing.T, name, text string) {
	t.Helper()
	for _, m := range preRe.FindAllStringSubmatch(text, -1) {
		body := html.UnescapeString(m[1])
		for _, line := range strings.Split(body, "\n") {
			if n := utf8.RuneCountInString(line); n > 34 {
				t.Errorf("%s: monospace line is %d chars, wraps on phones: %q", name, n, line)
			}
		}
	}
}

func balanced(t *testing.T, name, text string) {
	t.Helper()
	allowed := map[string]bool{"b": true, "i": true, "code": true, "pre": true, "blockquote": true, "a": true}
	var stack []string
	for _, m := range tagRe.FindAllStringSubmatch(text, -1) {
		tag := m[2]
		if !allowed[tag] {
			t.Errorf("%s: tag <%s> is not allowed by Telegram", name, tag)
			continue
		}
		if m[1] == "" {
			stack = append(stack, tag)
			continue
		}
		if len(stack) == 0 || stack[len(stack)-1] != tag {
			t.Errorf("%s: unbalanced </%s> in %q", name, tag, text)
			return
		}
		stack = stack[:len(stack)-1]
	}
	if len(stack) > 0 {
		t.Errorf("%s: unclosed %v", name, stack)
	}
	if len([]rune(text)) > 4096 {
		t.Errorf("%s: too long %d", name, len([]rune(text)))
	}
}

func TestBotViewsRender(t *testing.T) {
	s := testServer(t)
	for _, id := range []string{"site", "s2", "s3", "s4"} {
		feed(s, id, "a", true, false)
		feed(s, id, "b", true, true)
	}
	s.nodes["a"] = &NodeState{Name: "a", LastSeen: time.Now(), Version: "t", Docker: true,
		Metrics:    &probe.Metrics{CPU: 12, CPUs: 2, MemTotal: 2 << 30, MemAvail: 1 << 30, Disks: []probe.Disk{{Mount: "/", Total: 50 << 30, Free: 20 << 30}}, Uptime: 3600},
		Containers: []probe.Container{{Name: "web<1>", State: "running", Mem: 50 << 20}, {Name: "db", State: "exited", Status: "Exited (1)"}}}
	s.ext["site"] = map[string][]ExtRound{"gp:RU": {{At: time.Now().UnixMilli(), Total: 3, Fails: 1, Probes: []ExtProbe{{Where: "Москва", Network: "Rostelecom <AS12389>", OK: false, Err: "таймаут & сброс"}, {Where: "Казань", OK: true, Ms: 300}}}}}
	s.reconcile("checks", []Cond{{Key: "down:site", Severity: "critical", Title: "Site <down>", Detail: "❌ A: таймаут"}})
	ctx := context.Background()
	for _, name := range []string{"status", "sites", "check", "servers", "node", "containers", "ru", "world", "seo", "seosite", "changes", "traffic", "vitals", "incidents", "history", "uptime", "dns", "domains", "backup", "mutes", "more", "ping", "help", "stats", "live"} {
		arg := ""
		switch name {
		case "check":
			arg = "site"
		case "node":
			arg = "a"
		}
		v := s.render(ctx, name, arg)
		if strings.TrimSpace(v.text) == "" {
			t.Errorf("%s: empty text", name)
		}
		balanced(t, name, v.text)
		narrow(t, name, v.text)
		for _, row := range v.kb {
			for _, b := range row {
				if len(b.Data) > 64 {
					t.Errorf("%s: callback data too long %q", name, b.Data)
				}
			}
		}
	}
	rep := &probeReport{Target: "https://x.test/", Rows: []probeRow{{Source: "gp", Country: "RU", Where: "Москва", Network: "<isp>", OK: true, Ms: 120}, {Source: "ch", Country: "TR", Where: "Istanbul", Err: "timeout <x>"}}}
	balanced(t, "probe", s.probeText(rep))
	narrow(t, "probe", s.probeText(rep))
	balanced(t, "digest", s.digestText())
}
