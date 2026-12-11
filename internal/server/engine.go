package server

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type Cond struct {
	Key      string
	Severity string
	Title    string
	Detail   string
	Group    string
}

type Incident struct {
	ID       int64  `json:"id"`
	Key      string `json:"key"`
	Scope    string `json:"scope"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Opened   int64  `json:"opened"`
	Resolved int64  `json:"resolved,omitempty"`
	Notified int64  `json:"notified,omitempty"`
	MsgID    int64  `json:"msg_id,omitempty"`
	Acked    bool   `json:"acked"`
	Muted    bool   `json:"muted"`
}

type notice struct {
	kind  string
	inc   Incident
	group string
}

func icon(sev string) string {
	switch sev {
	case "critical":
		return "🔴"
	case "warning":
		return "🟠"
	}
	return "🔵"
}

func (s *Server) openIncidents(scope string) map[string]Incident {
	q := `select id, key, scope, severity, title, coalesce(detail,''), opened, coalesce(notified,0), coalesce(msg_id,0), acked, muted from incidents where resolved is null`
	var args []any
	if scope != "" {
		q += ` and scope = ?`
		args = append(args, scope)
	}
	rows, err := s.db.Query(q, args...)
	out := map[string]Incident{}
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var in Incident
		var acked, muted int
		rows.Scan(&in.ID, &in.Key, &in.Scope, &in.Severity, &in.Title, &in.Detail, &in.Opened, &in.Notified, &in.MsgID, &acked, &muted)
		in.Acked, in.Muted = acked == 1, muted == 1
		out[in.Key] = in
	}
	return out
}

func (s *Server) reconcile(scope string, conds []Cond) {
	open := s.openIncidents(scope)
	now := time.Now().UnixMilli()
	want := map[string]Cond{}
	for _, c := range conds {
		want[c.Key] = c
	}
	for key, c := range want {
		if in, ok := open[key]; ok {
			if in.Detail != c.Detail || in.Severity != c.Severity || in.Title != c.Title {
				s.db.Exec(`update incidents set detail=?, severity=?, title=? where id=?`, c.Detail, c.Severity, c.Title, in.ID)
				if c.Severity == "critical" && in.Severity != "critical" {
					in.Severity, in.Title, in.Detail = c.Severity, c.Title, c.Detail
					s.queue(notice{kind: "escalate", inc: in})
				}
			}
			continue
		}
		muted := s.isMuted(key)
		res, err := s.db.Exec(`insert into incidents(key, scope, severity, title, detail, opened, muted) values(?,?,?,?,?,?,?)`,
			key, scope, c.Severity, c.Title, c.Detail, now, b2i(muted))
		if err != nil {
			continue
		}
		id, _ := res.LastInsertId()
		in := Incident{ID: id, Key: key, Scope: scope, Severity: c.Severity, Title: c.Title, Detail: c.Detail, Opened: now, Muted: muted}
		if muted || s.flapping(key) {
			continue
		}
		s.queue(notice{kind: "open", inc: in, group: c.Group})
	}
	for key, in := range open {
		if _, ok := want[key]; ok {
			continue
		}
		s.db.Exec(`update incidents set resolved=? where id=?`, now, in.ID)
		in.Resolved = now
		if in.Muted || s.isMuted(key) || in.Notified == 0 {
			continue
		}
		s.queue(notice{kind: "resolve", inc: in})
	}
}

func (s *Server) queue(n notice) {
	s.outMu.Lock()
	s.outbox = append(s.outbox, n)
	s.outMu.Unlock()
}

func (s *Server) isMuted(key string) bool {
	rows, err := s.db.Query(`select pattern from mutes where until > ?`, time.Now().UnixMilli())
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		rows.Scan(&p)
		if p == "*" || strings.HasPrefix(key, p) || strings.Contains(key, ":"+p) {
			return true
		}
	}
	return false
}

func (s *Server) mute(pattern string, d time.Duration, reason string) {
	s.db.Exec(`insert into mutes(pattern, until, reason) values(?,?,?) on conflict(pattern) do update set until=excluded.until, reason=excluded.reason`,
		pattern, time.Now().Add(d).UnixMilli(), reason)
	s.db.Exec(`update incidents set muted=1 where resolved is null and (key like ? or key like ?)`, pattern+"%", "%:"+pattern+"%")
}

func (s *Server) flapping(key string) bool {
	var n int
	s.db.QueryRow(`select count(*) from incidents where key=? and opened > ?`, key, time.Now().Add(-time.Hour).UnixMilli()).Scan(&n)
	if n < 4 {
		return false
	}
	s.mute(key, time.Hour, "flap")
	s.tg.send(fmt.Sprintf("🟡 <code>%s</code> мигает: %d раз за час. Уведомления по нему отключены на час, состояние видно в /status и на дашборде.", esc(key), n), 0, nil)
	return true
}

func (s *Server) flush() {
	s.outMu.Lock()
	list := s.outbox
	s.outbox = nil
	s.outMu.Unlock()
	if len(list) == 0 {
		return
	}
	var opens, resolves []notice
	for _, n := range list {
		switch n.kind {
		case "open", "escalate":
			opens = append(opens, n)
		case "resolve":
			resolves = append(resolves, n)
		}
	}
	if len(opens) >= 3 {
		s.sendGroup(opens)
	} else {
		for _, n := range opens {
			s.sendOpen(n)
		}
	}
	if len(resolves) >= 3 {
		var b strings.Builder
		fmt.Fprintf(&b, "🟢 <b>Восстановилось %d</b>\n", len(resolves))
		for _, n := range resolves {
			fmt.Fprintf(&b, "• %s — %s\n", esc(n.inc.Title), humanDur(time.Since(time.UnixMilli(n.inc.Opened))))
		}
		s.tg.send(b.String(), 0, nil)
	} else {
		for _, n := range resolves {
			text := fmt.Sprintf("🟢 <b>Снова в порядке</b>: %s\nДлилось %s · <i>%s</i>", esc(n.inc.Title), humanDur(time.Since(time.UnixMilli(n.inc.Opened))), tags(n.inc.Key))
			s.tg.send(text, n.inc.MsgID, nil)
		}
	}
}

func (s *Server) incidentButtons(id int64) [][]button {
	in, _ := s.incidentByID(id)
	kb := [][]button{{
		{Text: "🔕 1 ч", Data: fmt.Sprintf("mute:%d:1h", id)},
		{Text: "🔕 сутки", Data: fmt.Sprintf("mute:%d:24h", id)},
		{Text: "✔️ Принял", Data: fmt.Sprintf("ack:%d", id)},
	}}
	if d := s.detailView(in.Key); d != "" {
		kb = append(kb, []button{{Text: "🔍 Подробнее", Data: d}, {Text: "🚨 Все проблемы", Data: "v:incidents"}})
	}
	return kb
}

func (s *Server) detailView(key string) string {
	parts := strings.Split(key, ":")
	if len(parts) < 2 {
		return ""
	}
	switch parts[0] {
	case "down", "ru", "region", "slow":
		if s.cfg.Check(parts[1]) != nil {
			return "v:check:" + parts[1]
		}
	case "node", "disk", "mem", "cpu", "ctr", "loop", "health", "probe":
		if s.cfg.Node(parts[1]) != nil {
			return "v:node:" + parts[1]
		}
	case "seo":
		return "v:seosite:" + parts[1]
	case "rum":
		return "v:traffic:" + parts[1]
	case "dns":
		return "v:dns"
	case "domain", "cert":
		return "v:domains"
	case "backup":
		return "v:backup"
	}
	return ""
}

func tags(key string) string {
	parts := strings.Split(key, ":")
	var out []string
	for i, p := range parts {
		if i > 1 || p == "" {
			break
		}
		t := strings.NewReplacer("-", "_", ".", "_", "/", "_").Replace(p)
		out = append(out, "#"+t)
	}
	return strings.Join(out, " ")
}

func (s *Server) sendOpen(n notice) {
	prefix := ""
	if n.kind == "escalate" {
		prefix = "Стало хуже: "
	}
	sev := map[string]string{"critical": "критично", "warning": "внимание"}[n.inc.Severity]
	text := fmt.Sprintf("%s <b>%s%s</b>", icon(n.inc.Severity), prefix, esc(n.inc.Title))
	if n.inc.Detail != "" {
		text += "\n\n" + n.inc.Detail
	}
	text += fmt.Sprintf("\n\n<i>%s · %s · %s</i>", time.UnixMilli(n.inc.Opened).In(s.cfg.Location).Format("15:04"), sev, tags(n.inc.Key))
	if s.cfg.PublicURL != "" {
		text += fmt.Sprintf(" · <a href=\"%s/#/incidents\">дашборд</a>", s.cfg.PublicURL)
	}
	id := s.tg.send(text, 0, s.incidentButtons(n.inc.ID))
	s.markNotified(n.inc.ID, id)
}

func (s *Server) sendGroup(list []notice) {
	groups := map[string]int{}
	for _, n := range list {
		if n.group != "" {
			groups[n.group]++
		}
	}
	var b strings.Builder
	worst := "warning"
	for _, n := range list {
		if n.inc.Severity == "critical" {
			worst = "critical"
		}
	}
	fmt.Fprintf(&b, "%s <b>Сразу %d проблем</b>\n", icon(worst), len(list))
	type kv struct {
		k string
		v int
	}
	var gs []kv
	for k, v := range groups {
		gs = append(gs, kv{k, v})
	}
	sort.Slice(gs, func(i, j int) bool { return gs[i].v > gs[j].v })
	if len(gs) > 0 && gs[0].v >= 2 {
		fmt.Fprintf(&b, "Похоже, общая причина: <b>%s</b> (%d из %d)\n", esc(gs[0].k), gs[0].v, len(list))
	}
	for _, n := range list {
		fmt.Fprintf(&b, "\n%s <b>%s</b>", icon(n.inc.Severity), esc(n.inc.Title))
		if first := firstLine(n.inc.Detail); first != "" {
			fmt.Fprintf(&b, "\n%s", first)
		}
	}
	if s.cfg.PublicURL != "" {
		fmt.Fprintf(&b, "\n\n<a href=\"%s/#/incidents\">Дашборд</a>", s.cfg.PublicURL)
	}
	id := s.tg.send(b.String(), 0, [][]button{{{Text: "🔕 Всё на 1 ч", Data: "muteall:1h"}}})
	for _, n := range list {
		s.markNotified(n.inc.ID, id)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func (s *Server) markNotified(id, msgID int64) {
	s.db.Exec(`update incidents set notified=?, msg_id=? where id=?`, time.Now().UnixMilli(), msgID, id)
}

func (s *Server) remind() {
	cutoff := time.Now().Add(-time.Duration(s.cfg.Alerts.RemindHours) * time.Hour).UnixMilli()
	for _, in := range s.openIncidents("") {
		if in.Severity != "critical" || in.Acked || in.Muted || in.Notified == 0 || in.Notified > cutoff || s.isMuted(in.Key) {
			continue
		}
		text := fmt.Sprintf("⏰ Всё ещё: <b>%s</b>, уже %s", esc(in.Title), humanDur(time.Since(time.UnixMilli(in.Opened))))
		s.tg.send(text, in.MsgID, s.incidentButtons(in.ID))
		s.db.Exec(`update incidents set notified=? where id=?`, time.Now().UnixMilli(), in.ID)
	}
}

func (s *Server) incidentByID(id int64) (Incident, bool) {
	var in Incident
	var acked, muted int
	var resolved *int64
	err := s.db.QueryRow(`select id, key, scope, severity, title, coalesce(detail,''), opened, resolved, coalesce(msg_id,0), acked, muted from incidents where id=?`, id).
		Scan(&in.ID, &in.Key, &in.Scope, &in.Severity, &in.Title, &in.Detail, &in.Opened, &resolved, &in.MsgID, &acked, &muted)
	if err != nil {
		return in, false
	}
	if resolved != nil {
		in.Resolved = *resolved
	}
	in.Acked, in.Muted = acked == 1, muted == 1
	return in, true
}

func (s *Server) listIncidents(limit int) []Incident {
	rows, err := s.db.Query(`select id, key, scope, severity, title, coalesce(detail,''), opened, coalesce(resolved,0), acked, muted from incidents order by (resolved is null) desc, opened desc limit ?`, limit)
	var out []Incident
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var in Incident
		var acked, muted int
		rows.Scan(&in.ID, &in.Key, &in.Scope, &in.Severity, &in.Title, &in.Detail, &in.Opened, &in.Resolved, &acked, &muted)
		in.Acked, in.Muted = acked == 1, muted == 1
		out = append(out, in)
	}
	return out
}

func (s *Server) downtime(key string, from, to time.Time) time.Duration {
	rows, err := s.db.Query(`select opened, coalesce(resolved, ?) from incidents where key=? and opened < ? and coalesce(resolved, ?) > ?`,
		to.UnixMilli(), key, to.UnixMilli(), to.UnixMilli(), from.UnixMilli())
	if err != nil {
		return 0
	}
	defer rows.Close()
	var total time.Duration
	for rows.Next() {
		var o, r int64
		rows.Scan(&o, &r)
		if o < from.UnixMilli() {
			o = from.UnixMilli()
		}
		if r > to.UnixMilli() {
			r = to.UnixMilli()
		}
		if r > o {
			total += time.Duration(r-o) * time.Millisecond
		}
	}
	return total
}

func (s *Server) uptime(checkID string, d time.Duration) float64 {
	to := time.Now()
	from := to.Add(-d)
	if from.Before(s.firstData()) {
		from = s.firstData()
	}
	span := to.Sub(from)
	if span <= 0 {
		return 100
	}
	down := s.downtime("down:"+checkID, from, to)
	return 100 * (1 - float64(down)/float64(span))
}

func (s *Server) firstData() time.Time {
	v := s.kvGet("first_data")
	if v == "" {
		now := time.Now()
		s.kvSet("first_data", fmt.Sprint(now.UnixMilli()))
		return now
	}
	var ms int64
	fmt.Sscan(v, &ms)
	return time.UnixMilli(ms)
}
