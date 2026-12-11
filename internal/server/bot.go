package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/alim-tg/dozor/internal/seo"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alim-tg/dozor/internal/conf"
)

type view struct {
	text string
	kb   [][]button
}

func bar(pct float64, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	full := int(pct/100*float64(width) + 0.5)
	return strings.Repeat("▰", full) + strings.Repeat("▱", width-full)
}

func pad(s string, n int) string {
	l := utf8.RuneCountInString(s)
	if l > n {
		r := []rune(s)
		return string(r[:n-1]) + "…"
	}
	return s + strings.Repeat(" ", n-l)
}

func lpad(s string, n int) string {
	l := utf8.RuneCountInString(s)
	if l >= n {
		return s
	}
	return strings.Repeat(" ", n-l) + s
}

func shortMs(ms int) string {
	if ms >= 10000 {
		return fmt.Sprintf("%ds", ms/1000)
	}
	if ms >= 1000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	return fmt.Sprintf("%dms", ms)
}

func quote(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	return "<blockquote expandable>" + strings.TrimSpace(body) + "</blockquote>"
}

func pre(body string) string {
	return "<pre>" + esc(strings.TrimRight(body, "\n")) + "</pre>"
}

func (s *Server) stamp() string {
	return time.Now().In(s.cfg.Location).Format("15:04")
}

func nav(active string) [][]button {
	items := []button{
		{Text: "🏠 Главная", Data: "v:status"}, {Text: "🌐 Сайты", Data: "v:sites"}, {Text: "🖥 Серверы", Data: "v:servers"},
		{Text: "🇷🇺 Россия", Data: "v:ru"}, {Text: "🔎 SEO", Data: "v:seo"}, {Text: "📈 Посещаемость", Data: "v:stats"},
		{Text: "🚨 Проблемы", Data: "v:incidents"}, {Text: "📊 Аптайм", Data: "v:uptime"}, {Text: "🧰 Ещё", Data: "v:more"},
	}
	var rows [][]button
	var row []button
	for _, b := range items {
		if b.Data == "v:"+active {
			b.Text = "• " + b.Text
		}
		row = append(row, b)
		if len(row) == 3 {
			rows = append(rows, row)
			row = nil
		}
	}
	return rows
}

func refresh(data string) []button {
	return []button{{Text: "🔄 Обновить", Data: data}}
}

func (s *Server) dashButton(path string) []button {
	if s.cfg.PublicURL == "" {
		return nil
	}
	return []button{{Text: "🔗 Дашборд", URL: s.cfg.PublicURL + "/#" + path}}
}

func (s *Server) render(ctx context.Context, name, arg string) view {
	switch name {
	case "status", "menu", "":
		return s.vStatus()
	case "sites":
		return s.vSites()
	case "check":
		return s.vCheck(arg)
	case "servers":
		return s.vServers()
	case "node":
		return s.vNode(arg)
	case "containers":
		return s.vContainers()
	case "ru":
		return s.vRU()
	case "world":
		return s.vWorld()
	case "seo":
		return s.vSEO()
	case "seosite":
		return s.vSEOSite(arg)
	case "changes":
		return s.vChanges()
	case "traffic":
		return s.vTraffic(arg)
	case "stats":
		return s.vStats(ctx, arg)
	case "live":
		return s.vLive(ctx)
	case "vitals":
		return s.vVitals()
	case "incidents":
		return s.vIncidents()
	case "history":
		return s.vHistory()
	case "uptime":
		return s.vUptime()
	case "dns":
		return s.vDNS()
	case "domains":
		return s.vDomains()
	case "backup":
		return view{text: s.backupText(), kb: append([][]button{refresh("v:backup")}, nav("more")...)}
	case "mutes":
		return s.vMutes()
	case "more":
		return s.vMore()
	case "ping":
		return s.vPing()
	case "help":
		return view{text: helpText, kb: nav("")}
	}
	return s.vStatus()
}

func (s *Server) vStatus() view {
	var b strings.Builder
	open := s.listOpen()
	crit := 0
	for _, in := range open {
		if in.Severity == "critical" {
			crit++
		}
	}
	switch {
	case len(open) == 0:
		fmt.Fprintf(&b, "🟢 <b>Всё в порядке</b> · %s\n", s.stamp())
	case crit > 0:
		fmt.Fprintf(&b, "🔴 <b>%d %s, критичных %d</b> · %s\n", len(open), plural(len(open), "проблема", "проблемы", "проблем"), crit, s.stamp())
	default:
		fmt.Fprintf(&b, "🟠 <b>%d %s</b> · %s\n", len(open), plural(len(open), "проблема", "проблемы", "проблем"), s.stamp())
	}
	s.mu.RLock()
	up, total, online := 0, len(s.cfg.Checks), 0
	for i := range s.cfg.Checks {
		if v := s.viewCheck(&s.cfg.Checks[i]); v.State == "up" || v.State == "flaky" {
			up++
		}
	}
	for _, n := range s.cfg.Nodes {
		if ns := s.nodes[n.Name]; ns != nil && time.Since(ns.LastSeen) < 2*time.Minute {
			online++
		}
	}
	ruOK, ruTotal := 0, 0
	for _, m := range s.ext {
		for _, key := range []string{"gp:RU", "ch:RU"} {
			if list := m[key]; len(list) > 0 {
				r := list[len(list)-1]
				if time.Since(time.UnixMilli(r.At)) < time.Hour {
					ruOK += r.Total - r.Fails
					ruTotal += r.Total
				}
			}
		}
	}
	s.mu.RUnlock()
	var lines []string
	lines = append(lines, fmt.Sprintf("Сайты     %s %d/%d", bar(100*float64(up)/float64(max(total, 1)), 10), up, total))
	lines = append(lines, fmt.Sprintf("Узлы      %s %d/%d", bar(100*float64(online)/float64(max(len(s.cfg.Nodes), 1)), 10), online, len(s.cfg.Nodes)))
	if ruTotal > 0 {
		lines = append(lines, fmt.Sprintf("Из РФ     %s %d%%", bar(100*float64(ruOK)/float64(ruTotal), 10), 100*ruOK/ruTotal))
	}
	seoSum, seoN := 0, 0
	for _, x := range s.seoSummaries() {
		if x.At > 0 {
			seoSum += x.Score
			seoN++
		}
	}
	if seoN > 0 {
		lines = append(lines, fmt.Sprintf("SEO       %s %d", bar(float64(seoSum/seoN), 10), seoSum/seoN))
	}
	b.WriteString(pre(strings.Join(lines, "\n")))
	if len(open) > 0 {
		var q strings.Builder
		for _, in := range open {
			mark := ""
			if in.Muted {
				mark = " 🔕"
			}
			if in.Acked {
				mark += " ✔️"
			}
			fmt.Fprintf(&q, "%s %s · %s%s\n", icon(in.Severity), esc(in.Title), humanDur(time.Since(time.UnixMilli(in.Opened))), mark)
		}
		b.WriteString("\n<b>Открыто</b>\n" + quote(q.String()))
	}
	if rem, reset := s.gp.budget(); rem >= 0 {
		fmt.Fprintf(&b, "\n<i>Globalping: %d проб до %s</i>", rem, reset.In(s.cfg.Location).Format("15:04"))
	}
	kb := [][]button{refresh("v:status")}
	if d := s.dashButton("/"); d != nil {
		kb[0] = append(kb[0], d...)
	}
	return view{text: b.String(), kb: append(kb, nav("status")...)}
}

func (s *Server) checkLine(ch *conf.Check, v checkView) string {
	var best []int
	failing := 0
	for _, l := range v.Locs {
		if l.Last != nil && l.Fresh {
			if l.Last.OK {
				best = append(best, l.Last.Total)
			} else {
				failing++
			}
		}
	}
	lat := "—"
	if len(best) > 0 {
		sort.Ints(best)
		lat = shortMs(best[len(best)/2])
	}
	ru := ""
	if rounds := s.ext[ch.ID]; rounds != nil {
		ok, total := 0, 0
		for _, key := range []string{"gp:RU", "ch:RU"} {
			if list := rounds[key]; len(list) > 0 {
				r := list[len(list)-1]
				ok += r.Total - r.Fails
				total += r.Total
			}
		}
		if total > 0 {
			ru = fmt.Sprintf("%d/%d", ok, total)
		}
	}
	fail := ""
	if failing > 0 {
		fail = fmt.Sprintf(" ✗%d", failing)
	}
	return fmt.Sprintf("%s %s%s%s%s", stateIcon(v.State), pad(ch.Name, 17), lpad(lat, 6), lpad(ru, 6), fail)
}

func (s *Server) vSites() view {
	var b strings.Builder
	fmt.Fprintf(&b, "🌐 <b>Сайты</b> · %s\n<i>медиана по узлам · из РФ: открыло/проб</i>\n", s.stamp())
	s.mu.RLock()
	group := "\x00"
	var block strings.Builder
	flush := func() {
		if block.Len() > 0 {
			b.WriteString(pre(block.String()))
			block.Reset()
		}
	}
	var btns []button
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		if ch.Group != group {
			flush()
			group = ch.Group
			if group != "" {
				fmt.Fprintf(&b, "\n<b>%s</b>\n", esc(group))
			}
		}
		v := s.viewCheck(ch)
		block.WriteString(s.checkLine(ch, v) + "\n")
		btns = append(btns, button{Text: stateIcon(v.State) + " " + ch.Name, Data: "v:check:" + ch.ID})
	}
	flush()
	s.mu.RUnlock()
	var kb [][]button
	for i := 0; i < len(btns); i += 2 {
		kb = append(kb, btns[i:min(i+2, len(btns))])
	}
	kb = append(kb, refresh("v:sites"))
	return view{text: b.String(), kb: append(kb, nav("sites")...)}
}

func (s *Server) findCheck(arg string) *conf.Check {
	if ch := s.cfg.Check(arg); ch != nil {
		return ch
	}
	arg = strings.ToLower(arg)
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		if strings.Contains(strings.ToLower(ch.ID), arg) || strings.Contains(strings.ToLower(ch.Name), arg) {
			return ch
		}
	}
	return nil
}

func (s *Server) vCheck(arg string) view {
	ch := s.findCheck(arg)
	if ch == nil {
		var names []string
		for _, c := range s.cfg.Checks {
			names = append(names, "<code>"+c.ID+"</code>")
		}
		return view{text: "Не нашёл проверку. Есть: " + strings.Join(names, ", "), kb: nav("sites")}
	}
	s.mu.RLock()
	v := s.viewCheck(ch)
	rounds := map[string][]ExtRound{}
	for k, r := range s.ext[ch.ID] {
		rounds[k] = append([]ExtRound(nil), r...)
	}
	s.mu.RUnlock()
	var b strings.Builder
	fmt.Fprintf(&b, "%s <b>%s</b> · %s\n%s\n", stateIcon(v.State), esc(ch.Name), esc(stateWord(v.State)), esc(ch.URL))
	var t strings.Builder
	t.WriteString(pad("Узел", 13) + lpad("DNS", 5) + lpad("TCP", 5) + lpad("TLS", 5) + lpad("TTFB", 6) + lpad("Всё", 7) + "\n")
	var errs []string
	cert := -1
	issuer := ""
	for _, l := range v.Locs {
		if l.Last == nil || !l.Fresh {
			t.WriteString(pad(l.Title, 13) + "  нет данных\n")
			continue
		}
		r := l.Last
		if r.CertDays >= 0 && (cert < 0 || r.CertDays < cert) {
			cert, issuer = r.CertDays, r.CertIssuer
		}
		if !r.OK {
			t.WriteString(pad(l.Title, 13) + "  ✗ " + r.Kind + "\n")
			errs = append(errs, fmt.Sprintf("❌ %s: %s", esc(l.Title), esc(r.Err)))
			continue
		}
		t.WriteString(pad(l.Title, 13) + lpad(fmt.Sprint(r.DNS), 5) + lpad(fmt.Sprint(r.Connect), 5) + lpad(fmt.Sprint(r.TLS), 5) + lpad(fmt.Sprint(r.TTFB), 6) + lpad(shortMs(r.Total), 7) + "\n")
	}
	b.WriteString(pre(t.String()))
	if len(errs) > 0 {
		b.WriteString("\n" + strings.Join(errs, "\n") + "\n")
	}
	var ext strings.Builder
	keys := make([]string, 0, len(rounds))
	for k := range rounds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		list := rounds[k]
		r := list[len(list)-1]
		label := extLabel(k)
		fmt.Fprintf(&ext, "%s %s: %d/%d, %s назад\n", okIcon(!r.Failed()), label, r.Total-r.Fails, r.Total, humanDur(time.Since(time.UnixMilli(r.At))))
		for _, p := range r.Probes {
			if p.OK {
				fmt.Fprintf(&ext, "   ✓ %s · %s · %s\n", esc(p.Where), esc(trim(p.Network, 28)), shortMs(p.Ms))
			} else {
				fmt.Fprintf(&ext, "   ✗ %s · %s · %s\n", esc(p.Where), esc(trim(p.Network, 28)), esc(p.Err))
			}
		}
	}
	if ext.Len() > 0 {
		b.WriteString("\n<b>Из других стран</b>\n" + quote(ext.String()))
	}
	u1, u7, u30 := s.uptime(ch.ID, 24*time.Hour), s.uptime(ch.ID, 7*24*time.Hour), s.uptime(ch.ID, 30*24*time.Hour)
	budget := 43.2 - s.downtime("down:"+ch.ID, time.Now().Add(-30*24*time.Hour), time.Now()).Minutes()
	fmt.Fprintf(&b, "\n📊 Аптайм: 24ч <b>%.2f%%</b> · 7д %.2f%% · 30д %.3f%%\n⏳ Бюджет простоя: %.0f из 43 мин", u1, u7, u30, maxf(budget, 0))
	if cert >= 0 {
		fmt.Fprintf(&b, "\n🔐 Сертификат: %d дн · %s", cert, esc(issuer))
	}
	rows, err := s.db.Query(`select ts, loc, coalesce(err,'') from results where check_id=? and ok=0 order by ts desc limit 5`, ch.ID)
	if err == nil {
		var f strings.Builder
		for rows.Next() {
			var ts int64
			var loc, e string
			rows.Scan(&ts, &loc, &e)
			fmt.Fprintf(&f, "%s · %s · %s\n", time.UnixMilli(ts).In(s.cfg.Location).Format("02.01 15:04"), esc(s.locName(loc)), esc(trim(e, 60)))
		}
		rows.Close()
		if f.Len() > 0 {
			b.WriteString("\n\n<b>Последние сбои</b>\n" + quote(f.String()))
		}
	}
	kb := [][]button{}
	probeRow := []button{{Text: "🌍 Из регионов", Data: "run:probe:" + ch.ID}}
	if ch.RU {
		probeRow = append(probeRow, button{Text: "🇷🇺 Из РФ", Data: "run:ru:" + ch.ID})
	}
	kb = append(kb, probeRow)
	kb = append(kb, []button{{Text: "🔕 1 ч", Data: "mutek:" + ch.ID + ":1h"}, {Text: "🔕 сутки", Data: "mutek:" + ch.ID + ":24h"}})
	row := []button{{Text: "← Сайты", Data: "v:sites"}, {Text: "🔄", Data: "v:check:" + ch.ID}}
	row = append(row, s.dashButton("/check/"+ch.ID)...)
	kb = append(kb, row)
	return view{text: b.String(), kb: kb}
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func okIcon(ok bool) string {
	if ok {
		return "🟢"
	}
	return "🔴"
}

func stateWord(st string) string {
	switch st {
	case "up":
		return "работает"
	case "flaky":
		return "работает, были сбои"
	case "partial":
		return "не открывается с части узлов"
	case "down":
		return "недоступен"
	}
	return "нет данных"
}

func extLabel(k string) string {
	switch k {
	case "gp:RU":
		return "РФ, домашние сети"
	case "ch:RU":
		return "РФ, check-host"
	}
	return countryTitle(strings.TrimPrefix(k, "gp:"))
}

func (s *Server) locName(loc string) string {
	if strings.Contains(loc, ":") {
		return extLabel(loc)
	}
	return s.nodeTitle(loc)
}

func (s *Server) vServers() view {
	var b strings.Builder
	fmt.Fprintf(&b, "🖥 <b>Серверы</b> · %s\n", s.stamp())
	var btns []button
	s.mu.RLock()
	for _, n := range s.cfg.Nodes {
		ns := s.nodes[n.Name]
		title := s.nodeTitle(n.Name)
		if ns == nil || ns.Metrics == nil {
			fmt.Fprintf(&b, "\n⚪️ <b>%s</b> — агент не подключён\n", esc(title))
			continue
		}
		m := ns.Metrics
		mark := "🟢"
		if time.Since(ns.LastSeen) > 2*time.Minute {
			mark = "🔴"
		}
		mem := 0.0
		if m.MemTotal > 0 {
			mem = 100 - float64(m.MemAvail)*100/float64(m.MemTotal)
		}
		disk := 0.0
		for _, d := range m.Disks {
			if u := 100 - float64(d.Free)*100/float64(d.Total); u > disk {
				disk = u
			}
		}
		run := 0
		for _, c := range ns.Containers {
			if c.State == "running" {
				run++
			}
		}
		fmt.Fprintf(&b, "\n%s <b>%s</b> <code>%s</code>\n", mark, esc(title), esc(n.IP))
		b.WriteString(pre(fmt.Sprintf("CPU  %s %3.0f%%\nRAM  %s %3.0f%%\nDisk %s %3.0f%%\nКонтейнеры %d/%d · up %s", bar(m.CPU, 12), m.CPU, bar(mem, 12), mem, bar(disk, 12), disk, run, len(ns.Containers), humanDur(time.Duration(m.Uptime)*time.Second))))
		btns = append(btns, button{Text: mark + " " + title, Data: "v:node:" + n.Name})
	}
	s.mu.RUnlock()
	var kb [][]button
	for i := 0; i < len(btns); i += 2 {
		kb = append(kb, btns[i:min(i+2, len(btns))])
	}
	kb = append(kb, []button{{Text: "📦 Контейнеры", Data: "v:containers"}, {Text: "🔄 Обновить", Data: "v:servers"}})
	return view{text: b.String(), kb: append(kb, nav("servers")...)}
}

func (s *Server) findNode(arg string) string {
	arg = strings.ToLower(arg)
	for _, n := range s.cfg.Nodes {
		if n.Name == arg || strings.Contains(strings.ToLower(n.Title), arg) || n.IP == arg || strings.Contains(n.IP, arg) {
			return n.Name
		}
	}
	return ""
}

func (s *Server) vNode(arg string) view {
	name := s.findNode(arg)
	if name == "" {
		var names []string
		for _, n := range s.cfg.Nodes {
			names = append(names, "<code>"+n.Name+"</code>")
		}
		return view{text: "Не нашёл сервер. Есть: " + strings.Join(names, ", "), kb: nav("servers")}
	}
	n := s.cfg.Node(name)
	s.mu.RLock()
	ns := s.nodes[name]
	var snap NodeState
	if ns != nil {
		snap = *ns
	}
	s.mu.RUnlock()
	var b strings.Builder
	if snap.Metrics == nil {
		return view{text: "⚪️ " + esc(n.Title) + ": агент ещё не подключён", kb: [][]button{{{Text: "← Серверы", Data: "v:servers"}}}}
	}
	m := snap.Metrics
	fmt.Fprintf(&b, "🖥 <b>%s</b> <code>%s</code>\n%s · %s · %d vCPU\n", esc(n.Title), esc(n.IP), esc(n.Provider), esc(m.OS), m.CPUs)
	fmt.Fprintf(&b, "Работает %s · связь %s назад · агент %s\n", humanDur(time.Duration(m.Uptime)*time.Second), humanDur(time.Since(snap.LastSeen)), esc(snap.Version))
	var t strings.Builder
	fmt.Fprintf(&t, "CPU  %s %3.0f%%  load %.2f\n", bar(m.CPU, 12), m.CPU, m.Load[0])
	if m.MemTotal > 0 {
		used := m.MemTotal - m.MemAvail
		fmt.Fprintf(&t, "RAM  %s %3.0f%%  %s/%s\n", bar(100*float64(used)/float64(m.MemTotal), 12), 100*float64(used)/float64(m.MemTotal), humanBytes(int64(used)), humanBytes(int64(m.MemTotal)))
	}
	if m.SwapTotal > 0 {
		sw := m.SwapTotal - m.SwapFree
		fmt.Fprintf(&t, "Swap %s %3.0f%%  %s\n", bar(100*float64(sw)/float64(m.SwapTotal), 12), 100*float64(sw)/float64(m.SwapTotal), humanBytes(int64(sw)))
	}
	for _, d := range m.Disks {
		u := 100 - float64(d.Free)*100/float64(d.Total)
		fmt.Fprintf(&t, "%s %s %3.0f%%  своб. %s\n", pad(d.Mount, 4), bar(u, 12), u, humanBytes(int64(d.Free)))
	}
	fmt.Fprintf(&t, "Сеть ↓ %s/с ↑ %s/с", humanBytes(int64(m.NetRx)), humanBytes(int64(m.NetTx)))
	b.WriteString(pre(t.String()))
	if len(snap.Containers) > 0 {
		list := append(snap.Containers[:0:0], snap.Containers...)
		sort.Slice(list, func(i, j int) bool {
			if (list[i].State == "running") != (list[j].State == "running") {
				return list[i].State != "running"
			}
			return list[i].Mem > list[j].Mem
		})
		var c strings.Builder
		c.WriteString(pad("Контейнер", 18) + lpad("CPU", 5) + lpad("RAM", 8) + lpad("↻", 3) + "\n")
		for _, x := range list {
			mark := " "
			if x.State != "running" {
				mark = "✗"
			} else if x.Health == "unhealthy" {
				mark = "!"
			}
			ram := "—"
			if x.Mem > 0 {
				ram = humanBytes(int64(x.Mem))
			}
			c.WriteString(mark + pad(x.Name, 17) + lpad(fmt.Sprintf("%.0f%%", x.CPU), 5) + lpad(strings.ReplaceAll(ram, " ", ""), 8) + lpad(fmt.Sprint(x.Restarts), 3) + "\n")
		}
		b.WriteString("\n<b>Контейнеры</b>\n" + pre(c.String()))
	}
	var inc []string
	for _, in := range s.listOpen() {
		if strings.Contains(in.Key, ":"+name) {
			inc = append(inc, icon(in.Severity)+" "+esc(in.Title))
		}
	}
	if len(inc) > 0 {
		b.WriteString("\n<b>Проблемы</b>\n" + strings.Join(inc, "\n"))
	}
	row := []button{{Text: "← Серверы", Data: "v:servers"}, {Text: "🔄", Data: "v:node:" + name}}
	row = append(row, s.dashButton("/server/"+name)...)
	return view{text: b.String(), kb: [][]button{row}}
}

func (s *Server) vContainers() view {
	var b strings.Builder
	fmt.Fprintf(&b, "📦 <b>Контейнеры</b> · %s\n", s.stamp())
	s.mu.RLock()
	for _, n := range s.cfg.Nodes {
		ns := s.nodes[n.Name]
		if ns == nil || len(ns.Containers) == 0 {
			continue
		}
		var bad, ok []string
		for _, c := range ns.Containers {
			switch {
			case c.State != "running":
				bad = append(bad, "✗ "+c.Name+" ("+c.Status+")")
			case c.Health == "unhealthy":
				bad = append(bad, "! "+c.Name+" (unhealthy)")
			default:
				ok = append(ok, c.Name)
			}
		}
		fmt.Fprintf(&b, "\n<b>%s</b> · %d/%d\n", esc(s.nodeTitle(n.Name)), len(ok), len(ns.Containers))
		if len(bad) > 0 {
			b.WriteString(esc(strings.Join(bad, "\n")) + "\n")
		}
		b.WriteString("<i>" + esc(strings.Join(ok, ", ")) + "</i>\n")
	}
	s.mu.RUnlock()
	return view{text: b.String(), kb: append([][]button{{{Text: "← Серверы", Data: "v:servers"}, {Text: "🔄", Data: "v:containers"}}}, nav("servers")...)}
}

func (s *Server) vRU() view {
	var b strings.Builder
	fmt.Fprintf(&b, "🇷🇺 <b>Доступность из России</b> · %s\n<i>домашние сети (Globalping) · дата-центры (check-host)</i>\n", s.stamp())
	var t strings.Builder
	t.WriteString(pad("Сайт", 16) + lpad("Дом.", 7) + lpad("ДЦ", 7) + lpad("мс", 7) + "\n")
	s.mu.RLock()
	var fails strings.Builder
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		if !ch.RU {
			continue
		}
		rounds := s.ext[ch.ID]
		cell := func(key string) (string, int) {
			list := rounds[key]
			if len(list) == 0 {
				return "—", 0
			}
			r := list[len(list)-1]
			var ms []int
			for _, p := range r.Probes {
				if p.OK {
					ms = append(ms, p.Ms)
				} else {
					fmt.Fprintf(&fails, "✗ %s · %s · %s: %s\n", esc(ch.Name), esc(p.Where), esc(trim(p.Network, 24)), esc(p.Err))
				}
			}
			med := 0
			if len(ms) > 0 {
				sort.Ints(ms)
				med = ms[len(ms)/2]
			}
			mark := "✓"
			if r.Failed() {
				mark = "✗"
			}
			return fmt.Sprintf("%s%d/%d", mark, r.Total-r.Fails, r.Total), med
		}
		gp, gms := cell("gp:RU")
		chk, cms := cell("ch:RU")
		med := gms
		if med == 0 {
			med = cms
		}
		ms := "—"
		if med > 0 {
			ms = shortMs(med)
		}
		t.WriteString(pad(ch.Name, 16) + lpad(gp, 7) + lpad(chk, 7) + lpad(ms, 7) + "\n")
	}
	s.mu.RUnlock()
	b.WriteString(pre(t.String()))
	if fails.Len() > 0 {
		b.WriteString("\n<b>Не открылось</b>\n" + quote(fails.String()))
	}
	kb := [][]button{{{Text: "▶️ Проверить всё сейчас", Data: "run:ru"}}, {{Text: "🌍 Другие страны", Data: "v:world"}, {Text: "🔄", Data: "v:ru"}}}
	var pb []button
	for _, c := range s.cfg.Checks {
		if c.World || c.RU && len(pb) < 4 {
			if len(pb) < 4 {
				pb = append(pb, button{Text: "🌍 " + c.Name, Data: "run:probe:" + c.ID})
			}
		}
	}
	for i := 0; i < len(pb); i += 2 {
		kb = append(kb, pb[i:min(i+2, len(pb))])
	}
	return view{text: b.String(), kb: append(kb, nav("ru")...)}
}

func (s *Server) vWorld() view {
	var b strings.Builder
	cs := s.cfg.External.WorldCountries
	fmt.Fprintf(&b, "🌍 <b>Из других стран</b> · %s\n<i>домашние сети Globalping, раз в час</i>\n", s.stamp())
	var t strings.Builder
	t.WriteString(pad("Сайт", 13))
	for _, c := range cs {
		t.WriteString(lpad(c, 6))
	}
	t.WriteString("\n")
	s.mu.RLock()
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		if !ch.World {
			continue
		}
		t.WriteString(pad(ch.Name, 13))
		for _, c := range cs {
			list := s.ext[ch.ID]["gp:"+c]
			cell := "—"
			if len(list) > 0 {
				r := list[len(list)-1]
				if r.Failed() {
					cell = "✗"
				} else if len(r.Probes) > 0 {
					cell = shortMs(r.Probes[0].Ms)
				}
			}
			t.WriteString(lpad(cell, 6))
		}
		t.WriteString("\n")
	}
	s.mu.RUnlock()
	b.WriteString(pre(t.String()))
	return view{text: b.String(), kb: append([][]button{{{Text: "← Россия", Data: "v:ru"}, {Text: "🔄", Data: "v:world"}}}, nav("ru")...)}
}

func (s *Server) vSEO() view {
	var b strings.Builder
	fmt.Fprintf(&b, "🔎 <b>SEO</b> · %s\n", s.stamp())
	var btns []button
	for _, sum := range s.seoSummaries() {
		if sum.At == 0 {
			fmt.Fprintf(&b, "\n⚪️ <b>%s</b> — ещё не обходил\n", esc(sum.Name))
			continue
		}
		mark := "🟢"
		if sum.Counts["error"] > 0 || len(sum.Issues) > 0 {
			mark = "🟠"
		}
		fmt.Fprintf(&b, "\n%s <b>%s</b> · %s назад\n", mark, esc(sum.Name), humanDur(time.Since(time.UnixMilli(sum.At))))
		b.WriteString(pre(fmt.Sprintf("Оценка  %s %d\nSitemap %d · проверено %d · 200: %d\nОшибки %d · предупр. %d · мелочи %d", bar(float64(sum.Score), 10), sum.Score, sum.Sitemap, sum.Pages, sum.OK, sum.Counts["error"], sum.Counts["warning"], sum.Counts["notice"])))
		for _, is := range sum.Issues {
			fmt.Fprintf(&b, "%s %s\n", sevIcon(is.Severity), esc(is.Text))
		}
		for _, bt := range sum.Bots {
			if !bt.Same {
				fmt.Fprintf(&b, "🟠 %s: HTTP %d %s\n", esc(bt.Agent), bt.Status, esc(bt.Err))
			}
		}
		btns = append(btns, button{Text: mark + " " + sum.Name, Data: "v:seosite:" + sum.ID})
	}
	var kb [][]button
	for i := 0; i < len(btns); i += 2 {
		kb = append(kb, btns[i:min(i+2, len(btns))])
	}
	kb = append(kb, []button{{Text: "▶️ Обойти все", Data: "run:seo"}, {Text: "📝 Изменения", Data: "v:changes"}}, refresh("v:seo"))
	return view{text: b.String(), kb: append(kb, nav("seo")...)}
}

func (s *Server) vSEOSite(id string) view {
	var sum *seoSummary
	for _, x := range s.seoSummaries() {
		if x.ID == id || strings.Contains(strings.ToLower(x.Name), strings.ToLower(id)) {
			c := x
			sum = &c
			break
		}
	}
	if sum == nil {
		return view{text: "Нет такого сайта в SEO", kb: nav("seo")}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🔎 <b>%s</b> · оценка <b>%d</b>/100\n%s\n", esc(sum.Name), sum.Score, esc(sum.URL))
	if sum.At > 0 {
		fmt.Fprintf(&b, "Обход %s назад, %s · sitemap %d, проверено %d\n", humanDur(time.Since(time.UnixMilli(sum.At))), msText(sum.Duration), sum.Sitemap, sum.Pages)
	}
	type agg struct {
		sev, text string
		n         int
		urls      []string
	}
	codes := map[string]*agg{}
	rows, err := s.db.Query(`select url, issues from seo_pages where site=?`, sum.ID)
	if err == nil {
		for rows.Next() {
			var u, raw string
			rows.Scan(&u, &raw)
			for _, part := range splitIssues(raw) {
				a := codes[part.Code]
				if a == nil {
					a = &agg{sev: part.Severity, text: part.Text}
					codes[part.Code] = a
				}
				a.n++
				if len(a.urls) < 3 {
					a.urls = append(a.urls, shortURL(u))
				}
			}
		}
		rows.Close()
	}
	rank := map[string]int{"critical": 0, "error": 1, "warning": 2, "notice": 3}
	keys := make([]string, 0, len(codes))
	for k := range codes {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, c := codes[keys[i]], codes[keys[j]]
		if rank[a.sev] != rank[c.sev] {
			return rank[a.sev] < rank[c.sev]
		}
		return a.n > c.n
	})
	var q strings.Builder
	for _, k := range keys {
		a := codes[k]
		fmt.Fprintf(&q, "%s <b>%d</b> × %s\n", sevIcon(a.sev), a.n, esc(issueLabel(k, a.text)))
		for _, u := range a.urls {
			fmt.Fprintf(&q, "    %s\n", esc(u))
		}
	}
	if q.Len() > 0 {
		b.WriteString("\n<b>Проблемы страниц</b>\n" + quote(q.String()))
	} else {
		b.WriteString("\n🟢 Проблем на страницах нет\n")
	}
	if len(sum.Bots) > 0 {
		var t strings.Builder
		for _, bt := range sum.Bots {
			mark := "✓"
			if !bt.Same {
				mark = "✗"
			}
			t.WriteString(fmt.Sprintf("%s %s HTTP %d %s\n", mark, pad(bt.Agent, 16), bt.Status, shortMs(bt.Ms)))
		}
		b.WriteString("\n<b>Что видят роботы</b>\n" + pre(t.String()))
	}
	if len(sum.Broken) > 0 {
		var t strings.Builder
		for i, x := range sum.Broken {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&t, "%d %s ← %s\n", x.Status, esc(shortURL(x.URL)), esc(shortURL(x.From)))
		}
		b.WriteString("\n<b>Битые ссылки</b>\n" + quote(t.String()))
	}
	row := []button{{Text: "← SEO", Data: "v:seo"}, {Text: "▶️ Обойти", Data: "run:seo:" + sum.ID}, {Text: "🔄", Data: "v:seosite:" + sum.ID}}
	row = append(row, s.dashButton("/seo/"+sum.ID)...)
	return view{text: b.String(), kb: [][]button{row}}
}

func issueLabel(code, fallback string) string {
	labels := map[string]string{
		"status": "отвечают не 200", "sitemap-redirect": "в sitemap с редиректом", "robots-blocked": "в sitemap, но закрыты robots.txt",
		"noindex": "с noindex", "title-missing": "без title", "title-long": "title длиннее 70", "title-short": "title короче 10",
		"desc-missing": "без description", "desc-long": "description длиннее 170", "desc-short": "description короче 50",
		"canonical-missing": "без canonical", "canonical-host": "canonical на другой домен", "canonical-other": "canonical на другую страницу",
		"h1-missing": "без h1", "h1-many": "несколько h1", "lang-missing": "без lang", "og-image": "без og:image", "jsonld-bad": "битый JSON-LD",
		"slow": "отвечают дольше 1,5 с", "heavy": "HTML тяжелее 1,5 МБ", "thin": "мало текста в HTML", "img-alt": "картинки без alt",
		"title-dup": "дубли title", "desc-dup": "дубли description", "fetch": "не загрузились",
	}
	if l, ok := labels[code]; ok {
		return l
	}
	return fallback
}

func (s *Server) vChanges() view {
	var b strings.Builder
	fmt.Fprintf(&b, "📝 <b>SEO-изменения</b> за 14 дней\n")
	events := s.seoEvents("", 25)
	var q strings.Builder
	cutoff := time.Now().Add(-14 * 24 * time.Hour).UnixMilli()
	for _, e := range events {
		if e.T < cutoff {
			continue
		}
		when := time.UnixMilli(e.T).In(s.cfg.Location).Format("02.01 15:04")
		if e.Field == "robots.txt" {
			fmt.Fprintf(&q, "<b>%s</b> · %s · robots.txt изменён\n", when, esc(e.Site))
			continue
		}
		fmt.Fprintf(&q, "<b>%s</b> · %s · %s\n  было: %s\n  стало: %s\n", when, esc(shortURL(e.URL)), esc(e.Field), esc(trim(e.Old, 70)), esc(trim(e.New, 70)))
	}
	if q.Len() == 0 {
		b.WriteString("\nИзменений не было")
	} else {
		b.WriteString(quote(q.String()))
	}
	return view{text: b.String(), kb: append([][]button{{{Text: "← SEO", Data: "v:seo"}, {Text: "🔄", Data: "v:changes"}}}, nav("seo")...)}
}

func (s *Server) vTraffic(site string) view {
	sites := s.rumSites()
	if len(sites) == 0 {
		return view{text: "📈 Данных Umami пока нет", kb: nav("traffic")}
	}
	var b strings.Builder
	if site == "" {
		fmt.Fprintf(&b, "📈 <b>Трафик за сутки</b> · %s\n<i>реальные посетители, к медиане 7 дней</i>\n", s.stamp())
		var t strings.Builder
		t.WriteString(pad("Сайт", 13) + lpad("Сесс.", 6) + lpad("Δ", 6) + lpad("РФ", 5) + lpad("Δ", 6) + "\n")
		var btns []button
		for _, x := range sites {
			w := s.rumWindow(x, "", 24*time.Hour, "sessions")
			ru := s.rumWindow(x, "RU", 24*time.Hour, "sessions")
			t.WriteString(pad(x, 13) + lpad(fmt.Sprint(w.Current), 6) + lpad(deltaText(w), 6) + lpad(fmt.Sprint(ru.Current), 5) + lpad(deltaText(ru), 6) + "\n")
			btns = append(btns, button{Text: x, Data: "v:traffic:" + x})
		}
		b.WriteString(pre(t.String()))
		var kb [][]button
		for i := 0; i < len(btns); i += 2 {
			kb = append(kb, btns[i:min(i+2, len(btns))])
		}
		kb = append(kb, []button{{Text: "⚡ Web Vitals", Data: "v:vitals"}, {Text: "🔄", Data: "v:traffic"}})
		return view{text: b.String(), kb: append(kb, nav("traffic")...)}
	}
	w := s.rumWindow(site, "", 24*time.Hour, "sessions")
	fmt.Fprintf(&b, "📈 <b>%s</b> · %d сессий за сутки %s\n", esc(site), w.Current, changeText(w))
	var t strings.Builder
	t.WriteString(pad("Страна", 12) + lpad("Сут.", 5) + lpad("Δ", 6) + lpad("LCP", 6) + lpad("TTFB", 6) + "\n")
	for _, c := range s.rumCountries(site, 1) {
		lcp, ttfb := "—", "—"
		if c.LCP > 0 {
			lcp = shortMs(int(c.LCP))
		}
		if c.TTFB > 0 {
			ttfb = shortMs(int(c.TTFB))
		}
		t.WriteString(pad(c.Name, 12) + lpad(fmt.Sprint(c.Sessions), 5) + lpad(deltaText(rumWindow{Current: c.Sessions, Baseline: c.Baseline, Change: c.Change}), 6) + lpad(lcp, 6) + lpad(ttfb, 6) + "\n")
	}
	b.WriteString(pre(t.String()))
	days := s.rumDaily(site, 14, nil)
	var maxV int64 = 1
	for _, d := range days {
		if d.Total > maxV {
			maxV = d.Total
		}
	}
	var spark strings.Builder
	blocks := []rune("▁▂▃▄▅▆▇█")
	for _, d := range days {
		spark.WriteRune(blocks[int(float64(d.Total)/float64(maxV)*float64(len(blocks)-1))])
	}
	fmt.Fprintf(&b, "\n14 дней: <code>%s</code>", spark.String())
	errs := s.rumWindow(site, "", 24*time.Hour, "errors")
	fmt.Fprintf(&b, "\nJS-ошибок за сутки: %d (обычно %.0f)", errs.Current, errs.Baseline)
	row := []button{{Text: "← Трафик", Data: "v:traffic"}, {Text: "🔄", Data: "v:traffic:" + site}}
	row = append(row, s.dashButton("/traffic")...)
	return view{text: b.String(), kb: [][]button{row}}
}

func deltaText(w rumWindow) string {
	if w.Baseline == 0 {
		return "—"
	}
	if w.Change > 0 {
		return fmt.Sprintf("+%.0f%%", w.Change)
	}
	return fmt.Sprintf("%.0f%%", w.Change)
}

func vitalMark(v, good, poor float64) string {
	switch {
	case v <= 0:
		return "·"
	case v <= good:
		return "✓"
	case v <= poor:
		return "~"
	}
	return "✗"
}

func (s *Server) vVitals() view {
	var b strings.Builder
	fmt.Fprintf(&b, "⚡ <b>Web Vitals</b> за 7 дней, p75\n<i>✓ хорошо · ~ средне · ✗ плохо</i>\n")
	for _, site := range s.rumSites() {
		var t strings.Builder
		t.WriteString(pad("Страна", 11) + lpad("LCP", 7) + lpad("INP", 7) + lpad("CLS", 6) + "\n")
		n := 0
		for _, c := range s.rumCountries(site, 7) {
			if c.Vitals < 5 {
				continue
			}
			n++
			t.WriteString(pad(c.Name, 11) + lpad(shortMs(int(c.LCP))+vitalMark(c.LCP, 2500, 4000), 7) + lpad(shortMs(int(c.INP))+vitalMark(c.INP, 200, 500), 7) + lpad(fmt.Sprintf("%.2f%s", c.CLS, vitalMark(c.CLS, 0.1, 0.25)), 6) + "\n")
		}
		if n > 0 {
			fmt.Fprintf(&b, "\n<b>%s</b>\n%s", esc(site), pre(t.String()))
		}
	}
	return view{text: b.String(), kb: append([][]button{{{Text: "← Трафик", Data: "v:traffic"}, {Text: "🔄", Data: "v:vitals"}}}, nav("traffic")...)}
}

func (s *Server) vIncidents() view {
	var b strings.Builder
	open := s.listOpen()
	fmt.Fprintf(&b, "🚨 <b>Открытые проблемы</b> · %d\n", len(open))
	if len(open) == 0 {
		b.WriteString("\n🟢 Ничего не горит")
	}
	for _, in := range open {
		flags := ""
		if in.Muted {
			flags += " 🔕"
		}
		if in.Acked {
			flags += " ✔️"
		}
		fmt.Fprintf(&b, "\n%s <b>%s</b>%s\n<i>%s · %s · #%d</i>\n", icon(in.Severity), esc(in.Title), flags, humanDur(time.Since(time.UnixMilli(in.Opened))), esc(in.Key), in.ID)
		if in.Detail != "" {
			b.WriteString(quote(in.Detail))
		}
	}
	kb := [][]button{
		{{Text: "✔️ Принять все", Data: "ackall"}, {Text: "🔕 Тишина 1 ч", Data: "muteall:1h"}},
		{{Text: "📜 История", Data: "v:history"}, {Text: "🔕 Заглушки", Data: "v:mutes"}, {Text: "🔄", Data: "v:incidents"}},
	}
	return view{text: b.String(), kb: append(kb, nav("incidents")...)}
}

func (s *Server) vHistory() view {
	var b strings.Builder
	b.WriteString("📜 <b>История проблем</b>\n")
	var q strings.Builder
	for _, in := range s.listIncidents(25) {
		when := time.UnixMilli(in.Opened).In(s.cfg.Location).Format("02.01 15:04")
		if in.Resolved == 0 {
			fmt.Fprintf(&q, "%s %s · %s · идёт %s\n", icon(in.Severity), when, esc(in.Title), humanDur(time.Since(time.UnixMilli(in.Opened))))
		} else {
			fmt.Fprintf(&q, "✅ %s · %s · %s\n", when, esc(in.Title), humanDur(time.Duration(in.Resolved-in.Opened)*time.Millisecond))
		}
	}
	if q.Len() == 0 {
		b.WriteString("\nПроблем ещё не было")
	} else {
		b.WriteString(quote(q.String()))
	}
	return view{text: b.String(), kb: append([][]button{{{Text: "← Проблемы", Data: "v:incidents"}, {Text: "🔄", Data: "v:history"}}}, nav("incidents")...)}
}

func (s *Server) vUptime() view {
	var b strings.Builder
	fmt.Fprintf(&b, "📊 <b>Доступность</b> · подтверждённые простои\n<i>бюджет: сколько минут простоя осталось до 99,9%% за 30 дней</i>\n")
	var t strings.Builder
	t.WriteString(pad("Проверка", 15) + lpad("24ч", 6) + lpad("7д", 6) + lpad("30д", 7) + lpad("бюдж", 5) + "\n")
	for _, ch := range s.cfg.Checks {
		u1, u7, u30 := s.uptime(ch.ID, 24*time.Hour), s.uptime(ch.ID, 7*24*time.Hour), s.uptime(ch.ID, 30*24*time.Hour)
		budget := 43.2 - s.downtime("down:"+ch.ID, time.Now().Add(-30*24*time.Hour), time.Now()).Minutes()
		t.WriteString(pad(ch.Name, 15) + lpad(upText(u1), 6) + lpad(upText(u7), 6) + lpad(upText(u30), 7) + lpad(fmt.Sprintf("%.0f", maxf(budget, 0)), 5) + "\n")
	}
	b.WriteString(pre(t.String()))
	return view{text: b.String(), kb: append([][]button{refresh("v:uptime")}, nav("uptime")...)}
}

func upText(v float64) string {
	if v >= 99.995 {
		return "100"
	}
	return fmt.Sprintf("%.2f", v)
}

func (s *Server) vDNS() view {
	var b strings.Builder
	b.WriteString("🧭 <b>DNS</b>\n")
	rows, err := s.db.Query(`select name, type, sum(ok), count(*), max(checked) from dns_state group by name, type order by name, type`)
	if err != nil {
		return view{text: "Ошибка", kb: nav("more")}
	}
	var t strings.Builder
	var bad []string
	for rows.Next() {
		var name, typ string
		var ok, n int
		var checked int64
		rows.Scan(&name, &typ, &ok, &n, &checked)
		mark := "✓"
		if ok < n {
			mark = "✗"
			bad = append(bad, name+" "+typ)
		}
		t.WriteString(fmt.Sprintf("%s %s %s %d/%d\n", mark, pad(name, 21), pad(typ, 4), ok, n))
	}
	rows.Close()
	if len(bad) == 0 {
		b.WriteString("🟢 Все записи совпадают у авторитетных NS и у Google, Cloudflare, Яндекса\n")
	} else {
		b.WriteString("🟠 Расхождения: " + esc(strings.Join(bad, ", ")) + "\n")
	}
	b.WriteString(pre(t.String()))
	return view{text: b.String(), kb: append([][]button{{{Text: "🌐 Домены", Data: "v:domains"}, {Text: "🔄", Data: "v:dns"}}}, nav("more")...)}
}

func (s *Server) vDomains() view {
	var b strings.Builder
	b.WriteString("🌐 <b>Домены и сертификаты</b>\n")
	var t strings.Builder
	rows, err := s.db.Query(`select name, coalesce(expires,0), coalesce(err,'') from domains order by expires`)
	if err == nil {
		for rows.Next() {
			var name, e string
			var exp int64
			rows.Scan(&name, &exp, &e)
			if exp == 0 {
				t.WriteString(fmt.Sprintf("? %s %s\n", pad(name, 14), trim(e, 20)))
				continue
			}
			days := int(time.Until(time.UnixMilli(exp)).Hours() / 24)
			mark := "✓"
			if days < s.cfg.Alerts.DomainWarn {
				mark = "!"
			}
			t.WriteString(fmt.Sprintf("%s %s %s %4d дн\n", mark, pad(name, 14), time.UnixMilli(exp).In(s.cfg.Location).Format("02.01.06"), days))
		}
		rows.Close()
	}
	b.WriteString(pre(t.String()))
	certs := map[string]int{}
	s.mu.RLock()
	for _, ch := range s.cfg.Checks {
		for _, list := range s.results[ch.ID] {
			if len(list) > 0 {
				if d := list[len(list)-1].CertDays; d >= 0 {
					if old, ok := certs[ch.Host()]; !ok || d < old {
						certs[ch.Host()] = d
					}
				}
			}
		}
	}
	s.mu.RUnlock()
	hosts := make([]string, 0, len(certs))
	for h := range certs {
		hosts = append(hosts, h)
	}
	sort.Slice(hosts, func(i, j int) bool { return certs[hosts[i]] < certs[hosts[j]] })
	var c strings.Builder
	for _, h := range hosts {
		mark := "✓"
		if certs[h] < s.cfg.Alerts.CertWarnDays {
			mark = "!"
		}
		c.WriteString(fmt.Sprintf("%s %s %3d дн\n", mark, pad(h, 22), certs[h]))
	}
	if c.Len() > 0 {
		b.WriteString("\n<b>Сертификаты</b>\n" + pre(c.String()))
	}
	return view{text: b.String(), kb: append([][]button{{{Text: "🧭 DNS", Data: "v:dns"}, {Text: "🔄", Data: "v:domains"}}}, nav("more")...)}
}

func (s *Server) vMutes() view {
	text := s.mutesText()
	rows, _ := s.db.Query(`select pattern from mutes where until > ? order by until`, time.Now().UnixMilli())
	var kb [][]button
	if rows != nil {
		for rows.Next() {
			var p string
			rows.Scan(&p)
			kb = append(kb, []button{{Text: "🔔 Снять " + trim(p, 30), Data: "unmute:" + trim(p, 50)}})
		}
		rows.Close()
	}
	kb = append(kb, []button{{Text: "← Проблемы", Data: "v:incidents"}, {Text: "🔄", Data: "v:mutes"}})
	return view{text: text, kb: kb}
}

func (s *Server) vMore() view {
	text := "🧰 <b>Ещё</b>\n\nDNS, домены и сертификаты, бэкапы, контейнеры, Web Vitals, SEO-изменения, заглушки, сводка и состояние самого Дозора."
	kb := [][]button{
		{{Text: "🧭 DNS", Data: "v:dns"}, {Text: "🌐 Домены", Data: "v:domains"}, {Text: "💾 Бэкапы", Data: "v:backup"}},
		{{Text: "📦 Контейнеры", Data: "v:containers"}, {Text: "⚡ Vitals", Data: "v:vitals"}, {Text: "📝 SEO-изм.", Data: "v:changes"}},
		{{Text: "🟢 Онлайн", Data: "v:live"}, {Text: "🌍 Трафик по странам", Data: "v:traffic"}},
		{{Text: "🔕 Заглушки", Data: "v:mutes"}, {Text: "📋 Сводка", Data: "digest"}, {Text: "🛰 Дозор", Data: "v:ping"}},
		{{Text: "🔑 Войти в дашборд", Data: "login"}},
	}
	return view{text: text, kb: append(kb, nav("more")...)}
}

func (s *Server) vPing() view {
	var b strings.Builder
	fmt.Fprintf(&b, "🛰 <b>Дозор</b> %s · работает %s\n", esc(s.version), humanDur(time.Since(s.started)))
	var t strings.Builder
	s.mu.RLock()
	for _, n := range s.cfg.Nodes {
		ns := s.nodes[n.Name]
		if ns == nil {
			t.WriteString(pad(n.Name, 10) + " не подключён\n")
			continue
		}
		mark := "✓"
		if time.Since(ns.LastSeen) > 2*time.Minute {
			mark = "✗"
		}
		role := ""
		if n.Probe {
			role += "проба "
		}
		if n.Watchdog {
			role += "сторож"
		}
		t.WriteString(fmt.Sprintf("%s %s %s %s назад %s\n", mark, pad(n.Name, 10), pad(ns.Version, 13), humanDur(time.Since(ns.LastSeen)), role))
	}
	s.mu.RUnlock()
	b.WriteString(pre(t.String()))
	var results, incidents int
	s.db.QueryRow(`select count(*) from results where ts > ?`, time.Now().Add(-time.Hour).UnixMilli()).Scan(&results)
	s.db.QueryRow(`select count(*) from incidents`).Scan(&incidents)
	fmt.Fprintf(&b, "Замеров за час: %d · инцидентов в базе: %d", results, incidents)
	if rem, reset := s.gp.budget(); rem >= 0 {
		fmt.Fprintf(&b, "\nGlobalping: %d проб до %s", rem, reset.In(s.cfg.Location).Format("15:04"))
	}
	return view{text: b.String(), kb: append([][]button{refresh("v:ping")}, nav("more")...)}
}

func plural(n int, one, few, many string) string {
	m10, m100 := n%10, n%100
	switch {
	case m10 == 1 && m100 != 11:
		return one
	case m10 >= 2 && m10 <= 4 && (m100 < 10 || m100 >= 20):
		return few
	}
	return many
}

func splitIssues(raw string) []seo.Issue {
	var out []seo.Issue
	json.Unmarshal([]byte(raw), &out)
	return out
}
