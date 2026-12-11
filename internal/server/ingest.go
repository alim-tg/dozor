package server

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/alim-tg/dozor/internal/probe"
)

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	name, ok := s.tokens[token]
	if !ok || token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var rep probe.Report
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&rep); err != nil {
		http.Error(w, "bad report", http.StatusBadRequest)
		return
	}
	rep.Node = name
	now := time.Now()
	s.storeResults(name, "node", rep.Results, nil)
	s.storeNode(name, clientIP(r), &rep, now)
	reply := probe.Reply{Checks: s.cfg.SpecsFor(name), Interval: 30}
	if n := s.cfg.Node(name); n != nil && n.Watchdog {
		reply.ChatID = s.tg.chatID()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(reply)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		return strings.TrimSpace(first)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) storeResults(loc, source string, list []probe.Result, details []string) {
	if len(list) == 0 {
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	stmt, err := tx.Prepare(`insert into results(check_id, loc, source, ts, ok, kind, err, status, total, dns, conn, tls, ttfb, transfer, bytes, ip, cert_days, assets, asset_ms, detail)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return
	}
	for i, r := range list {
		if s.cfg.Check(r.Check) == nil {
			continue
		}
		detail := ""
		if details != nil {
			detail = details[i]
		}
		stmt.Exec(r.Check, loc, source, r.At, b2i(r.OK), r.Kind, r.Err, r.Status, r.Total, r.DNS, r.Connect, r.TLS, r.TTFB, r.Transfer, r.Bytes, r.IP, r.CertDays, r.Assets, r.AssetMs, detail)
	}
	stmt.Close()
	tx.Commit()
	if source != "node" {
		return
	}
	s.mu.Lock()
	for _, r := range list {
		if s.cfg.Check(r.Check) != nil {
			s.pushResult(loc, r)
		}
	}
	s.mu.Unlock()
}

func (s *Server) storeNode(name, ip string, rep *probe.Report, now time.Time) {
	s.mu.Lock()
	ns := s.nodes[name]
	if ns == nil {
		ns = &NodeState{Name: name}
		s.nodes[name] = ns
	}
	ns.hasPrev = ns.Metrics != nil
	if ns.hasPrev {
		ns.prevUptime, ns.prevOOM = ns.Metrics.Uptime, ns.Metrics.OOMKills
	}
	ns.LastSeen, ns.IP, ns.Version = now, ip, rep.Version
	ns.Metrics, ns.Docker = rep.Metrics, rep.Docker
	if rep.Docker {
		ns.Containers = rep.Containers
		seen := s.seen[name]
		if seen == nil {
			seen = map[string]time.Time{}
			s.seen[name] = seen
		}
		for _, c := range rep.Containers {
			if c.State == "running" {
				seen[c.Name] = now
			}
		}
	}
	events := s.nodeEvents(ns)
	seenJSON, _ := json.Marshal(s.seen)
	s.mu.Unlock()
	snap, _ := json.Marshal(probe.Report{Metrics: rep.Metrics, Containers: rep.Containers, Docker: rep.Docker})
	s.db.Exec(`insert into nodes(name, last_seen, ip, version, snapshot) values(?,?,?,?,?)
		on conflict(name) do update set last_seen=excluded.last_seen, ip=excluded.ip, version=excluded.version, snapshot=excluded.snapshot`,
		name, now.UnixMilli(), ip, rep.Version, string(snap))
	if m := rep.Metrics; m != nil {
		var dt, df uint64
		for _, d := range m.Disks {
			if d.Mount == "/" || dt == 0 {
				dt, df = d.Total, d.Free
			}
		}
		s.db.Exec(`insert into metrics(node, ts, cpu, load1, mem_total, mem_avail, swap_total, swap_free, disk_total, disk_free, net_rx, net_tx, uptime, oom)
			values(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, name, now.UnixMilli(), m.CPU, m.Load[0], m.MemTotal, m.MemAvail, m.SwapTotal, m.SwapFree, dt, df, m.NetRx, m.NetTx, m.Uptime, m.OOMKills)
	}
	s.kvSet("containers_seen", string(seenJSON))
	for _, e := range events {
		s.tg.send(e, 0, nil)
	}
}

func (s *Server) nodeEvents(ns *NodeState) []string {
	var out []string
	m := ns.Metrics
	if m == nil {
		return nil
	}
	title := s.nodeTitle(ns.Name)
	if ns.hasPrev && m.Uptime+60 < ns.prevUptime {
		out = append(out, "🔵 <b>"+esc(title)+"</b> перезагрузился, работает "+humanDur(time.Duration(m.Uptime)*time.Second))
	}
	if ns.hasPrev && m.OOMKills > ns.prevOOM {
		out = append(out, "🟠 <b>"+esc(title)+"</b>: не хватило памяти, ядро убило процесс (OOM). Свободно "+humanBytes(int64(m.MemAvail))+" из "+humanBytes(int64(m.MemTotal)))
	}
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
