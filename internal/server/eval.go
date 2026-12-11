package server

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/probe"
)

type locView struct {
	Loc     string        `json:"loc"`
	Title   string        `json:"title"`
	Fresh   bool          `json:"fresh"`
	Failing bool          `json:"failing"`
	Last    *probe.Result `json:"last,omitempty"`
}

type checkView struct {
	ID      string    `json:"id"`
	State   string    `json:"state"`
	Locs    []locView `json:"locs"`
	Failing int       `json:"failing"`
	Active  int       `json:"active"`
	IP      string    `json:"ip,omitempty"`
}

func (s *Server) tick(ctx context.Context) {
	grace := time.Since(s.started) < 100*time.Second
	if !grace {
		s.evalChecks()
		s.evalNodes()
		s.evalBeats()
		s.remind()
	}
	s.flush()
}

func (s *Server) viewCheck(ch *conf.Check) checkView {
	v := checkView{ID: ch.ID, State: "unknown"}
	now := time.Now()
	stale := time.Duration(3*ch.Interval+90) * time.Second
	rounds := s.cfg.Alerts.FailRounds
	byLoc := s.results[ch.ID]
	for _, n := range s.cfg.ProbeNodes(ch) {
		lv := locView{Loc: n, Title: s.nodeTitle(n)}
		list := byLoc[n]
		if len(list) > 0 {
			last := list[len(list)-1]
			lv.Last = &last
			lv.Fresh = now.Sub(time.UnixMilli(last.At)) < stale
			if lv.Fresh && len(list) >= rounds {
				lv.Failing = true
				for _, r := range list[len(list)-rounds:] {
					if r.OK {
						lv.Failing = false
						break
					}
				}
			}
			if last.IP != "" {
				v.IP = last.IP
			}
		}
		if lv.Fresh {
			v.Active++
			if lv.Failing {
				v.Failing++
			}
		}
		v.Locs = append(v.Locs, lv)
	}
	quorum := s.cfg.Alerts.Quorum
	if v.Active < quorum {
		quorum = v.Active
	}
	switch {
	case v.Active == 0:
		v.State = "unknown"
	case v.Failing >= quorum:
		v.State = "down"
	case v.Failing > 0:
		v.State = "partial"
	default:
		v.State = "up"
		for _, l := range v.Locs {
			if l.Fresh && l.Last != nil && !l.Last.OK {
				v.State = "flaky"
			}
		}
	}
	return v
}

func (s *Server) evalChecks() {
	s.mu.RLock()
	views := map[string]checkView{}
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		views[ch.ID] = s.viewCheck(ch)
	}
	ext := map[string]map[string][]ExtRound{}
	for k, v := range s.ext {
		m := map[string][]ExtRound{}
		for l, r := range v {
			m[l] = append([]ExtRound(nil), r...)
		}
		ext[k] = m
	}
	recent := map[string][]probe.Result{}
	cutoff := time.Now().Add(-10 * time.Minute).UnixMilli()
	for id, locs := range s.results {
		for _, list := range locs {
			for _, r := range list {
				if r.At >= cutoff {
					recent[id] = append(recent[id], r)
				}
			}
		}
	}
	s.mu.RUnlock()

	nodeFails := map[string][2]int{}
	for _, v := range views {
		for _, l := range v.Locs {
			if !l.Fresh {
				continue
			}
			c := nodeFails[l.Loc]
			c[1]++
			if l.Failing {
				c[0]++
			}
			nodeFails[l.Loc] = c
		}
	}
	badProbe := map[string]bool{}
	var conds []Cond
	for n, c := range nodeFails {
		if c[1] >= 4 && c[0]*2 > c[1] {
			allDown := 0
			for _, v := range views {
				if v.State == "down" {
					allDown++
				}
			}
			if allDown*2 < len(views) {
				badProbe[n] = true
				conds = append(conds, Cond{Key: "probe:" + n, Severity: "warning",
					Title:  fmt.Sprintf("Узел %s не видит %d из %d сайтов", s.nodeTitle(n), c[0], c[1]),
					Detail: "Остальные узлы сайты видят, похоже на проблему сети у самого узла. Его голос в проверках сейчас не учитывается."})
			}
		}
	}
	now := time.Now()
	open := s.openIncidents("checks")
	certs := map[string]Cond{}
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		v := views[ch.ID]
		if len(badProbe) > 0 {
			v = s.withoutProbes(v, badProbe)
		}
		if v.State == "down" {
			sev := "critical"
			if !s.cfg.IsCritical(ch) {
				sev = "warning"
			}
			group := ""
			if v.IP != "" {
				group = v.IP
				if owner := s.ipOwner(v.IP); owner != "" {
					group = v.IP + " (" + owner + ")"
				}
			}
			conds = append(conds, Cond{Key: "down:" + ch.ID, Severity: sev, Title: ch.Name + " недоступен", Detail: s.downDetail(ch, v), Group: group})
			for k, in := range open {
				if strings.HasPrefix(k, "ru:"+ch.ID) || strings.HasPrefix(k, "region:"+ch.ID+":") || k == "slow:"+ch.ID {
					conds = append(conds, Cond{Key: k, Severity: in.Severity, Title: in.Title, Detail: in.Detail})
				}
			}
			continue
		}
		for _, l := range v.Locs {
			key := "region:" + ch.ID + ":" + l.Loc
			if l.Failing && !badProbe[l.Loc] {
				since, ok := s.regional[key]
				if !ok {
					s.regional[key] = now
					continue
				}
				if now.Sub(since) >= 5*time.Minute {
					conds = append(conds, Cond{Key: key, Severity: "warning", Title: fmt.Sprintf("%s не открывается с узла %s", ch.Name, l.Title),
						Detail: fmt.Sprintf("%s\nОшибка: %s\nС других узлов всё в порядке.", ch.URL, esc(l.Last.Err))})
				}
			} else {
				delete(s.regional, key)
			}
		}
		conds = append(conds, s.extConds(ch, ext[ch.ID])...)
		var totals []int
		for _, r := range recent[ch.ID] {
			if r.OK {
				totals = append(totals, r.Total)
			}
			if r.OK && r.CertDays >= 0 && r.CertDays < s.cfg.Alerts.CertWarnDays {
				host := ch.Host()
				sev := "warning"
				if r.CertDays < 5 {
					sev = "critical"
				}
				certs[host] = Cond{Key: "cert:" + host, Severity: sev, Title: fmt.Sprintf("Сертификат %s истекает через %d дн.", host, r.CertDays),
					Detail: "Выпущен " + esc(r.CertIssuer) + ". Проверьте автопродление Let's Encrypt."}
			}
		}
		if len(totals) >= 4 {
			sort.Ints(totals)
			med := totals[len(totals)/2]
			if med > ch.SlowMs {
				conds = append(conds, Cond{Key: "slow:" + ch.ID, Severity: "warning", Title: fmt.Sprintf("%s тормозит: медиана %s", ch.Name, msText(med)),
					Detail: fmt.Sprintf("Порог %s, за 10 минут %d замеров со всех узлов", msText(ch.SlowMs), len(totals))})
			}
		}
	}
	for _, c := range certs {
		conds = append(conds, c)
	}
	s.reconcile("checks", conds)
}

func (s *Server) withoutProbes(v checkView, bad map[string]bool) checkView {
	out := checkView{ID: v.ID, IP: v.IP}
	for _, l := range v.Locs {
		if bad[l.Loc] {
			continue
		}
		out.Locs = append(out.Locs, l)
		if l.Fresh {
			out.Active++
			if l.Failing {
				out.Failing++
			}
		}
	}
	quorum := s.cfg.Alerts.Quorum
	if out.Active < quorum {
		quorum = out.Active
	}
	switch {
	case out.Active == 0:
		out.State = "unknown"
	case out.Failing >= quorum:
		out.State = "down"
	case out.Failing > 0:
		out.State = "partial"
	default:
		out.State = "up"
	}
	return out
}

func (s *Server) downDetail(ch *conf.Check, v checkView) string {
	var b strings.Builder
	b.WriteString(esc(ch.URL))
	for _, l := range v.Locs {
		if l.Last == nil || !l.Fresh {
			continue
		}
		if l.Last.OK {
			fmt.Fprintf(&b, "\n✅ %s: %s", esc(l.Title), msText(l.Last.Total))
		} else {
			fmt.Fprintf(&b, "\n❌ %s: %s", esc(l.Title), esc(l.Last.Err))
		}
	}
	if v.IP != "" {
		fmt.Fprintf(&b, "\nIP: %s", v.IP)
		if o := s.ipOwner(v.IP); o != "" {
			fmt.Fprintf(&b, " (%s)", esc(o))
		}
	}
	return b.String()
}

func (s *Server) extConds(ch *conf.Check, rounds map[string][]ExtRound) []Cond {
	var conds []Cond
	if rounds == nil {
		return nil
	}
	fresh := func(list []ExtRound, every int) []ExtRound {
		if len(list) == 0 {
			return nil
		}
		last := list[len(list)-1]
		if time.Since(time.UnixMilli(last.At)) > time.Duration(every*3)*time.Minute {
			return nil
		}
		return list
	}
	gp := fresh(rounds["gp:RU"], s.cfg.External.RUEvery)
	chk := fresh(rounds["ch:RU"], s.cfg.External.CheckHostEvery)
	lastFail := func(list []ExtRound, n int) bool {
		if len(list) < n {
			return false
		}
		for _, r := range list[len(list)-n:] {
			if !r.Failed() {
				return false
			}
		}
		return true
	}
	ruDown := (lastFail(gp, 1) && (lastFail(gp, 2) || lastFail(chk, 1))) || lastFail(chk, 2)
	if ruDown {
		var b strings.Builder
		b.WriteString(esc(ch.URL))
		b.WriteString("\nС зарубежных узлов сайт открывается, а из российских сетей нет.")
		for _, src := range []struct {
			name string
			list []ExtRound
		}{{"Globalping (домашние провайдеры)", gp}, {"check-host", chk}} {
			if len(src.list) == 0 {
				continue
			}
			r := src.list[len(src.list)-1]
			fmt.Fprintf(&b, "\n<b>%s</b>: не открылось у %d из %d", src.name, r.Fails, r.Total)
			shown := 0
			for _, p := range r.Probes {
				if !p.OK && shown < 4 {
					fmt.Fprintf(&b, "\n❌ %s, %s: %s", esc(p.Where), esc(p.Network), esc(p.Err))
					shown++
				}
			}
		}
		conds = append(conds, Cond{Key: "ru:" + ch.ID, Severity: "critical", Title: ch.Name + " недоступен из России", Detail: b.String()})
	}
	for loc, list := range rounds {
		if !strings.HasPrefix(loc, "gp:") || loc == "gp:RU" {
			continue
		}
		list = fresh(list, s.cfg.External.WorldEvery)
		allFail := len(list) >= 2
		for _, r := range list[max(0, len(list)-2):] {
			if r.Total == 0 || r.Fails < r.Total {
				allFail = false
			}
		}
		if allFail {
			country := strings.TrimPrefix(loc, "gp:")
			r := list[len(list)-1]
			var errs []string
			for _, p := range r.Probes {
				if !p.OK {
					errs = append(errs, p.Where+": "+p.Err)
				}
			}
			conds = append(conds, Cond{Key: "region:" + ch.ID + ":" + loc, Severity: "warning", Title: fmt.Sprintf("%s не открывается из %s", ch.Name, countryName(country)),
				Detail: esc(strings.Join(errs, "\n"))})
		}
	}
	return conds
}

func (s *Server) evalNodes() {
	a := s.cfg.Alerts
	now := time.Now()
	var conds []Cond
	type probeTarget struct{ key, title, ip string }
	var silent []probeTarget
	s.mu.Lock()
	for _, n := range s.cfg.Nodes {
		ns := s.nodes[n.Name]
		title := s.nodeTitle(n.Name)
		if ns == nil {
			continue
		}
		age := now.Sub(ns.LastSeen)
		if age > time.Duration(a.NodeSilent)*time.Second {
			ip := n.IP
			if ip == "" {
				ip = ns.IP
			}
			silent = append(silent, probeTarget{"node:" + n.Name, title, ip})
			continue
		}
		m := ns.Metrics
		if m == nil {
			continue
		}
		for _, d := range m.Disks {
			if d.Total == 0 {
				continue
			}
			used := 100 - float64(d.Free)*100/float64(d.Total)
			if used >= float64(a.DiskWarn) {
				sev := "warning"
				if used >= float64(a.DiskCrit) {
					sev = "critical"
				}
				conds = append(conds, Cond{Key: "disk:" + n.Name + ":" + d.Mount, Severity: sev,
					Title:  fmt.Sprintf("%s: диск %s занят на %.0f%%", title, d.Mount, used),
					Detail: fmt.Sprintf("Свободно %s из %s", humanBytes(int64(d.Free)), humanBytes(int64(d.Total)))})
			}
		}
		if m.MemTotal > 0 {
			used := 100 - float64(m.MemAvail)*100/float64(m.MemTotal)
			if used >= float64(a.MemWarn) {
				if ns.memSince.IsZero() {
					ns.memSince = now
				}
				if now.Sub(ns.memSince) >= 5*time.Minute {
					conds = append(conds, Cond{Key: "mem:" + n.Name, Severity: "warning", Title: fmt.Sprintf("%s: память занята на %.0f%%", title, used),
						Detail: fmt.Sprintf("Доступно %s из %s, swap занят %s", humanBytes(int64(m.MemAvail)), humanBytes(int64(m.MemTotal)), humanBytes(int64(m.SwapTotal-m.SwapFree))) + topContainers(ns.Containers)})
				}
			} else {
				ns.memSince = time.Time{}
			}
		}
		if m.CPU >= 90 {
			if ns.cpuSince.IsZero() {
				ns.cpuSince = now
			}
			if now.Sub(ns.cpuSince) >= 10*time.Minute {
				conds = append(conds, Cond{Key: "cpu:" + n.Name, Severity: "warning", Title: fmt.Sprintf("%s: процессор загружен на %.0f%% больше 10 минут", title, m.CPU),
					Detail: fmt.Sprintf("Load average %.2f / %.2f / %.2f на %d vCPU", m.Load[0], m.Load[1], m.Load[2], m.CPUs)})
			}
		} else {
			ns.cpuSince = time.Time{}
		}
		if ns.Docker {
			conds = append(conds, s.containerConds(n.Name, title, ns, now)...)
		}
	}
	s.mu.Unlock()
	for _, t := range silent {
		detail := "Агент не присылает данные."
		if t.ip != "" {
			if tcpAlive(t.ip+":22", 4*time.Second) {
				detail = "Сервер отвечает по SSH, значит упал только агент Дозора."
			} else {
				detail = "Сервер не отвечает и по SSH (" + t.ip + "), похоже, лежит сам сервер или сеть до него."
			}
		}
		conds = append(conds, Cond{Key: t.key, Severity: "critical", Title: t.title + " не выходит на связь", Detail: detail, Group: t.title})
	}
	s.reconcile("nodes", conds)
}

func topContainers(list []probe.Container) string {
	sorted := append([]probe.Container(nil), list...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Mem > sorted[j].Mem })
	var parts []string
	for i, c := range sorted {
		if i >= 3 || c.Mem == 0 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s %s", c.Name, humanBytes(int64(c.Mem))))
	}
	if len(parts) == 0 {
		return ""
	}
	return "\nБольше всех: " + esc(strings.Join(parts, ", "))
}

func (s *Server) containerConds(node, title string, ns *NodeState, now time.Time) []Cond {
	var conds []Cond
	if ns.restarts == nil {
		ns.restarts = map[string][]restartMark{}
	}
	if ns.badSince == nil {
		ns.badSince = map[string]time.Time{}
	}
	current := map[string]probe.Container{}
	for _, c := range ns.Containers {
		current[c.Name] = c
		marks := append(ns.restarts[c.Name], restartMark{now, c.Restarts})
		for len(marks) > 0 && now.Sub(marks[0].at) > 15*time.Minute {
			marks = marks[1:]
		}
		ns.restarts[c.Name] = marks
		if len(marks) > 1 && marks[len(marks)-1].count-marks[0].count >= 3 {
			conds = append(conds, Cond{Key: "loop:" + node + ":" + c.Name, Severity: "critical", Title: fmt.Sprintf("%s: контейнер %s перезапускается по кругу", title, c.Name),
				Detail: fmt.Sprintf("%d перезапусков за 15 минут, статус: %s", marks[len(marks)-1].count-marks[0].count, esc(c.Status))})
		}
		if c.Health == "unhealthy" && c.State == "running" {
			conds = append(conds, Cond{Key: "health:" + node + ":" + c.Name, Severity: "warning", Title: fmt.Sprintf("%s: контейнер %s нездоров", title, c.Name), Detail: esc(c.Status)})
		}
	}
	for name, last := range s.seen[node] {
		if now.Sub(last) > 24*time.Hour {
			delete(s.seen[node], name)
			continue
		}
		c, ok := current[name]
		running := ok && c.State == "running"
		if running {
			delete(ns.badSince, name)
			continue
		}
		if !ok && now.Sub(last) > time.Hour {
			continue
		}
		since, had := ns.badSince[name]
		if !had {
			ns.badSince[name] = now
			continue
		}
		if now.Sub(since) < 60*time.Second {
			continue
		}
		state := "удалён"
		if ok {
			state = c.Status
		}
		conds = append(conds, Cond{Key: "ctr:" + node + ":" + name, Severity: "warning", Title: fmt.Sprintf("%s: контейнер %s не работает", title, name),
			Detail: "Состояние: " + esc(state)})
	}
	return conds
}

func (s *Server) evalBeats() {
	var conds []Cond
	now := time.Now()
	for _, b := range s.cfg.Beats {
		var last int64
		s.db.QueryRow(`select last from heartbeats where id=?`, b.ID).Scan(&last)
		if last == 0 {
			continue
		}
		deadline := time.UnixMilli(last).Add(time.Duration(b.Period+b.Grace) * time.Minute)
		if now.After(deadline) {
			conds = append(conds, Cond{Key: "hb:" + b.ID, Severity: "warning", Title: b.Name + " не отметился вовремя",
				Detail: "Последний сигнал " + humanDur(now.Sub(time.UnixMilli(last))) + " назад"})
		}
	}
	s.reconcile("beats", conds)
}

func tcpAlive(addr string, d time.Duration) bool {
	c, err := net.DialTimeout("tcp", addr, d)
	if err != nil {
		return false
	}
	c.Close()
	return true
}
