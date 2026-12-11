package server

import (
	"strings"
	"testing"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/probe"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	cfg := &conf.Config{
		Data: t.TempDir(),
		Nodes: []conf.Node{
			{Name: "a", Title: "A", Probe: true}, {Name: "b", Title: "B", Probe: true}, {Name: "c", Title: "C", Probe: true},
		},
		Checks: []conf.Check{
			{ID: "site", Name: "Site", URL: "https://site.test/"}, {ID: "s2", Name: "S2", URL: "https://s2.test/"},
			{ID: "s3", Name: "S3", URL: "https://s3.test/"}, {ID: "s4", Name: "S4", URL: "https://s4.test/"},
		},
	}
	cfgDefaults(cfg)
	s, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() })
	return s
}

func cfgDefaults(c *conf.Config) {
	c.Alerts = conf.Alerts{Quorum: 2, FailRounds: 2, NodeSilent: 150, DiskWarn: 85, DiskCrit: 95, MemWarn: 92, CertWarnDays: 14, DomainWarn: 30, RemindHours: 4}
	c.External = conf.External{RUEvery: 15, CheckHostEvery: 10, WorldEvery: 60}
	c.Location = time.UTC
	for i := range c.Checks {
		c.Checks[i].Kind, c.Checks[i].Interval, c.Checks[i].SlowMs = "http", 60, 3000
	}
}

func feed(s *Server, check, loc string, ok ...bool) {
	now := time.Now()
	for i, o := range ok {
		r := probe.Result{Check: check, At: now.Add(time.Duration(i-len(ok)) * time.Second).UnixMilli(), OK: o, Total: 100, CertDays: 60}
		if !o {
			r.Err = "таймаут"
		}
		s.pushResult(loc, r)
	}
}

func openKeys(s *Server) string {
	var keys []string
	for k := range s.openIncidents("") {
		keys = append(keys, k)
	}
	return strings.Join(keys, ",")
}

func TestQuorumAndLifecycle(t *testing.T) {
	s := testServer(t)
	for _, id := range []string{"site", "s2", "s3", "s4"} {
		for _, n := range []string{"a", "b", "c"} {
			feed(s, id, n, true, true)
		}
	}
	feed(s, "site", "a", false, false)
	s.evalChecks()
	if strings.Contains(openKeys(s), "down:site") {
		t.Fatalf("one failing node must not open down: %s", openKeys(s))
	}
	feed(s, "site", "b", false, false)
	s.evalChecks()
	if !strings.Contains(openKeys(s), "down:site") {
		t.Fatalf("two failing nodes must open down: %s", openKeys(s))
	}
	if len(s.outbox) != 1 || s.outbox[0].kind != "open" {
		t.Fatalf("expected one open notice, got %+v", s.outbox)
	}
	s.flush()
	feed(s, "site", "a", true)
	feed(s, "site", "b", true)
	s.evalChecks()
	if strings.Contains(openKeys(s), "down:site") {
		t.Fatalf("recovery not detected: %s", openKeys(s))
	}
}

func TestBadProbeIsIgnored(t *testing.T) {
	s := testServer(t)
	for _, id := range []string{"site", "s2", "s3", "s4"} {
		feed(s, id, "a", false, false)
		feed(s, id, "b", true, true)
		feed(s, id, "c", true, true)
	}
	s.evalChecks()
	keys := openKeys(s)
	if !strings.Contains(keys, "probe:a") || strings.Contains(keys, "down:") || strings.Contains(keys, "region:") {
		t.Fatalf("expected only probe:a, got %s", keys)
	}
}

func TestMuteAndFlap(t *testing.T) {
	s := testServer(t)
	s.mute("site", time.Hour, "test")
	s.reconcile("x", []Cond{{Key: "down:site", Severity: "critical", Title: "t"}})
	if len(s.outbox) != 0 {
		t.Fatalf("muted incident notified: %+v", s.outbox)
	}
	s.db.Exec(`delete from mutes`)
	for i := 0; i < 5; i++ {
		s.reconcile("y", []Cond{{Key: "slow:s2", Severity: "warning", Title: "slow"}})
		s.reconcile("y", nil)
	}
	opens := 0
	for _, n := range s.outbox {
		if n.kind == "open" {
			opens++
		}
	}
	if opens != 3 {
		t.Fatalf("flapping must stop notifications after 3 opens, got %d", opens)
	}
}

func TestExternalRU(t *testing.T) {
	s := testServer(t)
	ch := s.cfg.Check("site")
	fail := ExtRound{At: time.Now().UnixMilli(), Total: 3, Fails: 2}
	ok := ExtRound{At: time.Now().UnixMilli(), Total: 3, Fails: 0}
	if c := s.extConds(ch, map[string][]ExtRound{"gp:RU": {ok, fail}}); len(c) != 0 {
		t.Fatalf("single failed round must not alert: %+v", c)
	}
	if c := s.extConds(ch, map[string][]ExtRound{"gp:RU": {fail}, "ch:RU": {fail}}); len(c) != 1 || c[0].Key != "ru:site" {
		t.Fatalf("two sources failing must alert: %+v", c)
	}
	if c := s.extConds(ch, map[string][]ExtRound{"ch:RU": {fail, fail}}); len(c) != 1 {
		t.Fatalf("two check-host rounds must alert: %+v", c)
	}
}

func TestStoppedContainerHealthIgnored(t *testing.T) {
	s := testServer(t)
	ns := &NodeState{Name: "a", Containers: []probe.Container{{Name: "old", State: "exited", Health: "unhealthy"}, {Name: "live", State: "running", Health: "unhealthy"}}}
	conds := s.containerConds("a", "A", ns, time.Now())
	if len(conds) != 1 || conds[0].Key != "health:a:live" {
		t.Fatalf("expected only running unhealthy container, got %+v", conds)
	}
}
