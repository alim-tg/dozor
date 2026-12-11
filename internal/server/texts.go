package server

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

func stateIcon(state string) string {
	switch state {
	case "up":
		return "🟢"
	case "flaky", "partial":
		return "🟡"
	case "down":
		return "🔴"
	}
	return "⚪️"
}

func (s *Server) statusText() string {
	var b strings.Builder
	open := s.listOpen()
	if len(open) == 0 {
		b.WriteString("🟢 <b>Всё в порядке</b>, открытых проблем нет\n")
	} else {
		fmt.Fprintf(&b, "<b>Открыто проблем: %d</b>\n", len(open))
		for _, in := range open {
			mark := ""
			if in.Muted {
				mark = " 🔕"
			}
			fmt.Fprintf(&b, "%s %s — %s%s\n", icon(in.Severity), esc(in.Title), humanDur(time.Since(time.UnixMilli(in.Opened))), mark)
		}
	}
	s.mu.RLock()
	up, total := 0, 0
	for i := range s.cfg.Checks {
		total++
		if v := s.viewCheck(&s.cfg.Checks[i]); v.State == "up" || v.State == "flaky" {
			up++
		}
	}
	online := 0
	for _, n := range s.cfg.Nodes {
		if ns := s.nodes[n.Name]; ns != nil && time.Since(ns.LastSeen) < 2*time.Minute {
			online++
		}
	}
	s.mu.RUnlock()
	fmt.Fprintf(&b, "\nСайты: %d из %d в порядке · узлы на связи: %d из %d", up, total, online, len(s.cfg.Nodes))
	if rem, reset := s.gp.budget(); rem >= 0 {
		fmt.Fprintf(&b, "\nGlobalping: осталось %d проб до %s", rem, reset.In(s.cfg.Location).Format("15:04"))
	}
	if s.cfg.PublicURL != "" {
		fmt.Fprintf(&b, "\n<a href=\"%s\">Дашборд</a> · /sites · /servers · /login", s.cfg.PublicURL)
	}
	return b.String()
}

func (s *Server) listOpen() []Incident {
	m := s.openIncidents("")
	out := make([]Incident, 0, len(m))
	for _, in := range m {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity == "critical"
		}
		return out[i].Opened < out[j].Opened
	})
	return out
}

func (s *Server) sitesText() string {
	var b strings.Builder
	b.WriteString("<b>Сайты</b>")
	s.mu.RLock()
	defer s.mu.RUnlock()
	group := ""
	for i := range s.cfg.Checks {
		ch := &s.cfg.Checks[i]
		if ch.Group != group {
			group = ch.Group
			if group != "" {
				fmt.Fprintf(&b, "\n\n<b>%s</b>", esc(group))
			}
		}
		v := s.viewCheck(ch)
		var parts []string
		for _, l := range v.Locs {
			if l.Last == nil || !l.Fresh {
				continue
			}
			if l.Last.OK {
				parts = append(parts, msText(l.Last.Total))
			} else {
				parts = append(parts, "❌")
			}
		}
		ru := ""
		if rounds := s.ext[ch.ID]; rounds != nil {
			for _, key := range []string{"gp:RU", "ch:RU"} {
				if list := rounds[key]; len(list) > 0 {
					r := list[len(list)-1]
					ru += fmt.Sprintf(" %d/%d", r.Total-r.Fails, r.Total)
				}
			}
			if ru != "" {
				ru = " · РФ" + ru
			}
		}
		fmt.Fprintf(&b, "\n%s %s: %s%s", stateIcon(v.State), esc(ch.Name), strings.Join(parts, " / "), ru)
	}
	return b.String()
}

func (s *Server) serversText() string {
	var parts []string
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range s.cfg.Nodes {
		ns := s.nodes[n.Name]
		title := s.nodeTitle(n.Name)
		if ns == nil || ns.Metrics == nil {
			parts = append(parts, "⚪️ <b>"+esc(title)+"</b>: агент ещё не подключён")
			continue
		}
		m := ns.Metrics
		mark := "🟢"
		if time.Since(ns.LastSeen) > 2*time.Minute {
			mark = "🔴"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s <b>%s</b> · %s · работает %s", mark, esc(title), esc(n.IP), humanDur(time.Duration(m.Uptime)*time.Second))
		fmt.Fprintf(&b, "\nCPU %.0f%% · load %.2f на %d vCPU", m.CPU, m.Load[0], m.CPUs)
		if m.MemTotal > 0 {
			fmt.Fprintf(&b, "\nПамять %s из %s", humanBytes(int64(m.MemTotal-m.MemAvail)), humanBytes(int64(m.MemTotal)))
			if m.SwapTotal > 0 {
				fmt.Fprintf(&b, ", swap %s", humanBytes(int64(m.SwapTotal-m.SwapFree)))
			}
		}
		for _, d := range m.Disks {
			fmt.Fprintf(&b, "\nДиск %s: %.0f%% (свободно %s)", d.Mount, 100-float64(d.Free)*100/float64(d.Total), humanBytes(int64(d.Free)))
		}
		if len(ns.Containers) > 0 {
			var run, stop []string
			for _, c := range ns.Containers {
				if c.State == "running" {
					run = append(run, c.Name)
				} else {
					stop = append(stop, c.Name)
				}
			}
			fmt.Fprintf(&b, "\nКонтейнеры: %s", esc(strings.Join(run, ", ")))
			if len(stop) > 0 {
				fmt.Fprintf(&b, "\nОстановлены: %s", esc(strings.Join(stop, ", ")))
			}
		}
		parts = append(parts, b.String())
	}
	return strings.Join(parts, "\n\n")
}

func (s *Server) seoText() string {
	var b strings.Builder
	b.WriteString("🔎 <b>SEO</b>")
	for _, sum := range s.seoSummaries() {
		if sum.At == 0 {
			fmt.Fprintf(&b, "\n\n<b>%s</b>: ещё не обходил", esc(sum.Name))
			continue
		}
		fmt.Fprintf(&b, "\n\n<b>%s</b> — %d/100, %s назад", esc(sum.Name), sum.Score, humanDur(time.Since(time.UnixMilli(sum.At))))
		fmt.Fprintf(&b, "\nВ sitemap %d адресов, проверено %d, отвечают 200: %d", sum.Sitemap, sum.Pages, sum.OK)
		fmt.Fprintf(&b, "\nОшибок %d, предупреждений %d, мелочей %d", sum.Counts["error"], sum.Counts["warning"], sum.Counts["notice"])
		for _, is := range sum.Issues {
			fmt.Fprintf(&b, "\n%s %s", sevIcon(is.Severity), esc(is.Text))
		}
	}
	rows, err := s.db.Query(`select site, url, field, old, new, ts from seo_events where ts > ? order by ts desc limit 10`, time.Now().Add(-7*24*time.Hour).UnixMilli())
	if err == nil {
		first := true
		for rows.Next() {
			var site, u, field, old, nw string
			var ts int64
			rows.Scan(&site, &u, &field, &old, &nw, &ts)
			if first {
				b.WriteString("\n\n<b>Изменения за неделю</b>")
				first = false
			}
			if field == "robots.txt" {
				fmt.Fprintf(&b, "\n%s · %s: robots.txt", time.UnixMilli(ts).In(s.cfg.Location).Format("02.01"), esc(site))
				continue
			}
			fmt.Fprintf(&b, "\n%s · %s %s: «%s» → «%s»", time.UnixMilli(ts).In(s.cfg.Location).Format("02.01"), esc(shortURL(u)), field, esc(trim(old, 60)), esc(trim(nw, 60)))
		}
		rows.Close()
	}
	b.WriteString("\n\n/seo run — обойти заново")
	return b.String()
}

func sevIcon(sev string) string {
	switch sev {
	case "critical", "error":
		return "🔴"
	case "warning":
		return "🟠"
	}
	return "▫️"
}

func shortURL(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	return trim(u, 60)
}

func trim(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (s *Server) trafficText() string {
	var b strings.Builder
	b.WriteString("📈 <b>Трафик за сутки</b> (реальные посетители из Umami, сравнение с медианой за 7 дней)")
	for _, site := range s.rumSites() {
		w := s.rumWindow(site, "", 24*time.Hour, "sessions")
		fmt.Fprintf(&b, "\n\n<b>%s</b>: %d сессий %s", esc(site), w.Current, changeText(w))
		for i, c := range s.rumCountries(site, 1) {
			if i >= 5 {
				break
			}
			line := fmt.Sprintf("\n%s %s: %d %s", flag(c.Country), esc(c.Name), c.Sessions, changeText(rumWindow{Current: c.Sessions, Baseline: c.Baseline, Change: c.Change}))
			if c.LCP > 0 {
				line += fmt.Sprintf(" · LCP %s", msText(int(c.LCP)))
			}
			b.WriteString(line)
		}
	}
	return b.String()
}

func changeText(w rumWindow) string {
	if w.Baseline == 0 {
		return ""
	}
	sign := "+"
	if w.Change < 0 {
		sign = "−"
	}
	ch := w.Change
	if ch < 0 {
		ch = -ch
	}
	mark := ""
	if w.Change <= -50 {
		mark = " ⚠️"
	}
	return fmt.Sprintf("(%s%.0f%%, обычно %.0f)%s", sign, ch, w.Baseline, mark)
}

func flag(cc string) string {
	if len(cc) != 2 || cc == "??" {
		return "🏳️"
	}
	r := []rune(strings.ToUpper(cc))
	return string(rune(0x1F1E6+r[0]-'A')) + string(rune(0x1F1E6+r[1]-'A'))
}

func (s *Server) incidentsText() string {
	var b strings.Builder
	list := s.listIncidents(15)
	if len(list) == 0 {
		return "Проблем ещё не было"
	}
	b.WriteString("<b>Проблемы</b>")
	for _, in := range list {
		when := time.UnixMilli(in.Opened).In(s.cfg.Location).Format("02.01 15:04")
		if in.Resolved == 0 {
			fmt.Fprintf(&b, "\n%s %s — %s, идёт %s", icon(in.Severity), when, esc(in.Title), humanDur(time.Since(time.UnixMilli(in.Opened))))
		} else {
			fmt.Fprintf(&b, "\n✅ %s — %s, %s", when, esc(in.Title), humanDur(time.Duration(in.Resolved-in.Opened)*time.Millisecond))
		}
	}
	return b.String()
}

func (s *Server) mutesText() string {
	rows, err := s.db.Query(`select pattern, until, coalesce(reason,'') from mutes where until > ? order by until`, time.Now().UnixMilli())
	if err != nil {
		return "Ошибка"
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var p, reason string
		var until int64
		rows.Scan(&p, &until, &reason)
		fmt.Fprintf(&b, "\n🔕 <code>%s</code> до %s", esc(p), time.UnixMilli(until).In(s.cfg.Location).Format("02.01 15:04"))
	}
	if b.Len() == 0 {
		return "Ничего не заглушено"
	}
	return "<b>Заглушено</b>" + b.String() + "\n\n/unmute &lt;что&gt; или /unmute для всех"
}

func (s *Server) backupText() string {
	var b strings.Builder
	b.WriteString("<b>Бэкапы баз</b>")
	for _, bk := range s.backups() {
		if bk.Last == 0 {
			fmt.Fprintf(&b, "\n🔴 %s: бэкапов нет", esc(bk.DB))
			continue
		}
		mark := "🟢"
		if time.Since(time.UnixMilli(bk.Last)) > time.Duration(s.cfg.Backups.MaxAge)*time.Hour {
			mark = "🟠"
		}
		fmt.Fprintf(&b, "\n%s %s: %s, %s, всего %d", mark, esc(bk.DB), time.UnixMilli(bk.Last).In(s.cfg.Location).Format("02.01 15:04"), humanBytes(bk.Size), bk.Count)
	}
	return b.String()
}

func (s *Server) digestText() string {
	var b strings.Builder
	now := time.Now()
	b.WriteString("📋 <b>Сводка за сутки</b>")
	var worst []string
	allGood := true
	for _, ch := range s.cfg.Checks {
		up := s.uptime(ch.ID, 24*time.Hour)
		if up < 99.95 {
			allGood = false
			worst = append(worst, fmt.Sprintf("%s %.2f%%", esc(ch.Name), up))
		}
	}
	if allGood {
		fmt.Fprintf(&b, "\n🟢 Все %d проверок без подтверждённых простоев", len(s.cfg.Checks))
	} else {
		b.WriteString("\n🟠 Были простои: " + strings.Join(worst, ", "))
	}
	var opened, open int
	s.db.QueryRow(`select count(*) from incidents where opened > ?`, now.Add(-24*time.Hour).UnixMilli()).Scan(&opened)
	s.db.QueryRow(`select count(*) from incidents where resolved is null`).Scan(&open)
	fmt.Fprintf(&b, "\nПроблем за сутки: %d, открыто сейчас: %d", opened, open)
	var ruTotal, ruFail int
	s.db.QueryRow(`select count(*), coalesce(sum(1-ok),0) from results where loc in ('gp:RU','ch:RU') and ts > ?`, now.Add(-24*time.Hour).UnixMilli()).Scan(&ruTotal, &ruFail)
	if ruTotal > 0 {
		fmt.Fprintf(&b, "\n🇷🇺 Из России: %.1f%% успешных проверок (%d)", 100*float64(ruTotal-ruFail)/float64(ruTotal), ruTotal)
	}
	s.mu.RLock()
	for _, n := range s.cfg.Nodes {
		ns := s.nodes[n.Name]
		if ns == nil || ns.Metrics == nil {
			continue
		}
		for _, d := range ns.Metrics.Disks {
			if used := 100 - float64(d.Free)*100/float64(d.Total); used >= 75 {
				fmt.Fprintf(&b, "\n💾 %s: диск %s занят на %.0f%%", esc(s.nodeTitle(n.Name)), d.Mount, used)
			}
		}
	}
	s.mu.RUnlock()
	for _, site := range s.rumSites() {
		w := s.rumWindow(site, "", 24*time.Hour, "sessions")
		ru := s.rumWindow(site, "RU", 24*time.Hour, "sessions")
		fmt.Fprintf(&b, "\n📈 %s: %d сессий %s, из РФ %d %s", esc(site), w.Current, changeText(w), ru.Current, changeText(ru))
	}
	var events int
	s.db.QueryRow(`select count(*) from seo_events where ts > ?`, now.Add(-24*time.Hour).UnixMilli()).Scan(&events)
	for _, sum := range s.seoSummaries() {
		if sum.At > 0 {
			fmt.Fprintf(&b, "\n🔎 %s: SEO %d/100, ошибок %d", esc(sum.Name), sum.Score, sum.Counts["error"])
		}
	}
	if events > 0 {
		fmt.Fprintf(&b, "\nSEO-изменений за сутки: %d, подробнее /seo", events)
	}
	rows, err := s.db.Query(`select name, expires from domains where expires > 0 and expires < ? order by expires`, now.Add(60*24*time.Hour).UnixMilli())
	if err == nil {
		for rows.Next() {
			var name string
			var exp int64
			rows.Scan(&name, &exp)
			fmt.Fprintf(&b, "\n🌐 Домен %s до %s", esc(name), time.UnixMilli(exp).In(s.cfg.Location).Format("02.01.2006"))
		}
		rows.Close()
	}
	return b.String()
}

func (s *Server) digestLoop(ctx context.Context) {
	now := time.Now().In(s.cfg.Location)
	if now.Format("15:04") < s.cfg.Telegram.DigestAt {
		return
	}
	day := now.Format("2006-01-02")
	last := s.kvGet("digest_day")
	if last == day {
		return
	}
	if last == "" {
		s.kvSet("digest_day", day)
		return
	}
	s.kvSet("digest_day", day)
	s.tg.send(s.digestText(), 0, nil)
}
