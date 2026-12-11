package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/probe"
	"github.com/alim-tg/dozor/internal/store"
)

const keepResults = 12
const keepRounds = 6

type ExtRound struct {
	At     int64      `json:"at"`
	Total  int        `json:"total"`
	Fails  int        `json:"fails"`
	Probes []ExtProbe `json:"probes"`
}

type ExtProbe struct {
	Where   string `json:"where"`
	Network string `json:"network"`
	OK      bool   `json:"ok"`
	Status  int    `json:"status"`
	Ms      int    `json:"ms"`
	Err     string `json:"err,omitempty"`
	IP      string `json:"ip,omitempty"`
}

func (r ExtRound) Failed() bool { return r.Total > 0 && r.Fails*2 >= r.Total }

type NodeState struct {
	Name       string            `json:"name"`
	LastSeen   time.Time         `json:"last_seen"`
	IP         string            `json:"ip"`
	Version    string            `json:"version"`
	Metrics    *probe.Metrics    `json:"metrics"`
	Containers []probe.Container `json:"containers"`
	Docker     bool              `json:"docker"`
	prevUptime float64
	hasPrev    bool
	prevOOM    uint64
	memSince   time.Time
	cpuSince   time.Time
	restarts   map[string][]restartMark
	badSince   map[string]time.Time
}

type restartMark struct {
	at    time.Time
	count int
}

type Server struct {
	cfg      *conf.Config
	db       *sql.DB
	tokens   map[string]string
	tg       *Telegram
	version  string
	started  time.Time
	mu       sync.RWMutex
	results  map[string]map[string][]probe.Result
	ext      map[string]map[string][]ExtRound
	nodes    map[string]*NodeState
	seen     map[string]map[string]time.Time
	regional map[string]time.Time
	dnsFails map[string]int
	extLast  map[string]time.Time
	gp       *globalping
	outbox   []notice
	outMu    sync.Mutex
	seoBusy  sync.Map
	devAuth  bool
	um       umamiPool
	demo     bool
}

func New(cfg *conf.Config, version string) (*Server, error) {
	if err := os.MkdirAll(cfg.Data, 0o700); err != nil {
		return nil, err
	}
	db, err := store.Open(filepath.Join(cfg.Data, "dozor.db"))
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:      cfg,
		db:       db,
		tokens:   map[string]string{},
		version:  version,
		started:  time.Now(),
		results:  map[string]map[string][]probe.Result{},
		ext:      map[string]map[string][]ExtRound{},
		nodes:    map[string]*NodeState{},
		seen:     map[string]map[string]time.Time{},
		regional: map[string]time.Time{},
		dnsFails: map[string]int{},
		extLast:  map[string]time.Time{},
		devAuth:  os.Getenv("DOZOR_DEV_AUTH") == "1",
	}
	for _, pair := range strings.Split(os.Getenv("DOZOR_NODE_TOKENS"), ",") {
		name, token, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && token != "" {
			s.tokens[token] = name
		}
	}
	for k, env := range map[string]string{"tg_owner": "DOZOR_TG_OWNER", "tg_chat": "DOZOR_TG_CHAT"} {
		if v := os.Getenv(env); v != "" && s.kvGet(k) == "" {
			s.kvSet(k, v)
		}
	}
	s.gp = newGlobalping(cfg.External.GlobalpingToken)
	s.tg = newTelegram(os.Getenv("TELEGRAM_TOKEN"), s)
	s.warmup()
	return s, nil
}

func (s *Server) warmup() {
	since := time.Now().Add(-2 * time.Hour).UnixMilli()
	rows, err := s.db.Query(`select check_id, loc, source, ts, ok, coalesce(kind,''), coalesce(err,''), coalesce(status,0), coalesce(total,0),
		coalesce(dns,0), coalesce(conn,0), coalesce(tls,0), coalesce(ttfb,0), coalesce(transfer,0), coalesce(bytes,0), coalesce(ip,''), coalesce(cert_days,-1), coalesce(detail,'')
		from results where ts >= ? order by ts`, since)
	if err == nil {
		for rows.Next() {
			var r probe.Result
			var loc, source, detail string
			var ok int
			rows.Scan(&r.Check, &loc, &source, &r.At, &ok, &r.Kind, &r.Err, &r.Status, &r.Total, &r.DNS, &r.Connect, &r.TLS, &r.TTFB, &r.Transfer, &r.Bytes, &r.IP, &r.CertDays, &detail)
			r.OK = ok == 1
			if source == "node" {
				s.pushResult(loc, r)
			}
		}
		rows.Close()
	}
	var raw string
	if s.db.QueryRow(`select v from kv where k='ext_rounds'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &s.ext)
	}
	if s.db.QueryRow(`select v from kv where k='ext_last'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &s.extLast)
	}
	if s.db.QueryRow(`select v from kv where k='containers_seen'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &s.seen)
	}
	nrows, err := s.db.Query(`select name, last_seen, coalesce(ip,''), coalesce(version,''), coalesce(snapshot,'') from nodes`)
	if err == nil {
		for nrows.Next() {
			var name, ip, ver, snap string
			var last int64
			nrows.Scan(&name, &last, &ip, &ver, &snap)
			ns := &NodeState{Name: name, LastSeen: time.UnixMilli(last), IP: ip, Version: ver}
			var rep probe.Report
			if json.Unmarshal([]byte(snap), &rep) == nil {
				ns.Metrics, ns.Containers, ns.Docker = rep.Metrics, rep.Containers, rep.Docker
				if ns.Metrics != nil {
					ns.prevUptime, ns.prevOOM = ns.Metrics.Uptime, ns.Metrics.OOMKills
				}
			}
			s.nodes[name] = ns
		}
		nrows.Close()
	}
}

func (s *Server) pushResult(loc string, r probe.Result) {
	m := s.results[r.Check]
	if m == nil {
		m = map[string][]probe.Result{}
		s.results[r.Check] = m
	}
	list := append(m[loc], r)
	if len(list) > keepResults {
		list = list[len(list)-keepResults:]
	}
	m[loc] = list
}

func (s *Server) Run(ctx context.Context) error {
	mux := http.NewServeMux()
	s.routes(mux)
	srv := &http.Server{Addr: s.cfg.Listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	go s.every(ctx, 15*time.Second, s.tick)
	go s.every(ctx, 10*time.Minute, s.rollupJob)
	if s.demo {
		go s.every(ctx, 30*time.Second, s.demoTick)
		addr := s.cfg.Listen
		if strings.HasPrefix(addr, ":") {
			addr = "localhost" + addr
		}
		log.Printf("dozor demo is running, open http://%s", addr)
		err := srv.ListenAndServe()
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
	go s.tg.poll(ctx)
	go s.every(ctx, time.Minute, s.externalLoop)
	go s.every(ctx, 5*time.Minute, s.dnsJob)
	go s.every(ctx, 6*time.Hour, s.domainJob)
	go s.every(ctx, 10*time.Minute, s.seoLoop)
	go s.every(ctx, 15*time.Minute, s.rumJob)
	go s.every(ctx, time.Hour, s.backupJob)
	go s.every(ctx, time.Hour, s.searchJob)
	go s.every(ctx, time.Minute, s.digestLoop)
	log.Printf("dozor %s listening on %s", s.version, s.cfg.Listen)
	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (s *Server) every(ctx context.Context, d time.Duration, f func(context.Context)) {
	run := func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("job panic: %v", r)
			}
		}()
		f(ctx)
	}
	time.Sleep(5 * time.Second)
	run()
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

func (s *Server) kvGet(k string) string {
	var v string
	s.db.QueryRow(`select v from kv where k=?`, k).Scan(&v)
	return v
}

func (s *Server) kvSet(k, v string) {
	s.db.Exec(`insert into kv(k,v) values(?,?) on conflict(k) do update set v=excluded.v`, k, v)
}

func (s *Server) saveExt() {
	s.mu.RLock()
	b, _ := json.Marshal(s.ext)
	s.mu.RUnlock()
	s.kvSet("ext_rounds", string(b))
}

func (s *Server) nodeTitle(name string) string {
	if n := s.cfg.Node(name); n != nil && n.Title != "" {
		return n.Title
	}
	return name
}

func (s *Server) ipOwner(ip string) string {
	for _, n := range s.cfg.Nodes {
		if n.IP == ip {
			return n.Title
		}
	}
	return ""
}
