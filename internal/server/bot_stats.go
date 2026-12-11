package server

import (
	"context"
	"fmt"
	"strings"
)

func deltaPct(now, prev float64) string {
	if prev == 0 {
		if now == 0 {
			return ""
		}
		return "new"
	}
	d := (now - prev) / prev * 100
	if d >= 0.5 {
		return fmt.Sprintf("+%.0f%%", d)
	}
	if d <= -0.5 {
		return fmt.Sprintf("−%.0f%%", -d)
	}
	return "0%"
}

func secText(sec float64) string {
	s := int(sec + 0.5)
	if s < 60 {
		return fmt.Sprintf("%dс", s)
	}
	if s < 3600 {
		return fmt.Sprintf("%dм %02dс", s/60, s%60)
	}
	return fmt.Sprintf("%dч %02dм", s/3600, (s%3600)/60)
}

var rangeTitles = map[string]string{"today": "сегодня", "24h": "24 часа", "7d": "7 дней", "30d": "30 дней", "90d": "90 дней"}

func topBlock(title string, list []kvCount, n int, total int64, withFlag bool) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	for i, x := range list {
		if i >= n {
			break
		}
		key := x.Key
		if withFlag {
			key = flag(x.Key) + " " + countryTitle(x.Key)
		}
		share := ""
		if total > 0 {
			share = fmt.Sprintf(" · %.0f%%", 100*float64(x.Count)/float64(total))
		}
		fmt.Fprintf(&b, "<b>%d</b>%s  %s\n", x.Count, share, esc(trim(key, 48)))
	}
	return "\n<b>" + title + "</b>\n" + quote(b.String())
}

func inlineTop(list []kvCount, n int) string {
	var parts []string
	for i, x := range list {
		if i >= n {
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d", x.Key, x.Count))
	}
	return strings.Join(parts, " · ")
}

func (s *Server) vStats(ctx context.Context, arg string) view {
	site, rng, _ := strings.Cut(arg, "|")
	if rng == "" {
		rng = "24h"
	}
	st, err := s.umamiStats(ctx, site, rng)
	if err != nil {
		return view{text: "📈 " + esc(err.Error()), kb: nav("traffic")}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "📈 <b>%s</b> · %s\n", esc(st.Site), rangeTitles[st.Range])
	if st.Live > 0 {
		fmt.Fprintf(&b, "🟢 Сейчас на сайте: <b>%d</b>\n", st.Live)
	} else {
		b.WriteString("⚪️ Сейчас на сайте никого\n")
	}
	n, p := st.Now, st.Prev
	row := func(label, val, delta string) string {
		return pad(label, 11) + lpad(val, 9) + lpad(delta, 7) + "\n"
	}
	var t strings.Builder
	t.WriteString(row("Посетители", fmt.Sprint(n.Visitors), deltaPct(float64(n.Visitors), float64(p.Visitors))))
	t.WriteString(row("Визиты", fmt.Sprint(n.Visits), deltaPct(float64(n.Visits), float64(p.Visits))))
	t.WriteString(row("Просмотры", fmt.Sprint(n.Views), deltaPct(float64(n.Views), float64(p.Views))))
	bd := ""
	if p.Visits > 0 {
		bd = fmt.Sprintf("%+.0f п", st.BounceRate-st.PrevBounce)
	}
	t.WriteString(row("Отказы", fmt.Sprintf("%.0f%%", st.BounceRate), bd))
	t.WriteString(row("Время", secText(st.AvgTime), deltaPct(st.AvgTime, st.PrevTime)))
	if n.Visits > 0 {
		t.WriteString(row("Стр/визит", fmt.Sprintf("%.1f", float64(n.Views)/float64(n.Visits)), ""))
	}
	b.WriteString(pre(t.String()))
	b.WriteString("<i>сравнение с предыдущим таким же периодом</i>\n")
	if len(st.Series) > 1 {
		var maxV int64 = 1
		for _, x := range st.Series {
			if x.Visitors > maxV {
				maxV = x.Visitors
			}
		}
		blocks := []rune("▁▂▃▄▅▆▇█")
		var sp strings.Builder
		series := st.Series
		if len(series) > 30 {
			series = series[len(series)-30:]
		}
		for _, x := range series {
			sp.WriteRune(blocks[int(float64(x.Visitors)/float64(maxV)*float64(len(blocks)-1))])
		}
		unit := "по часам"
		if st.Step == "day" {
			unit = "по дням"
		}
		fmt.Fprintf(&b, "\nПосетители %s: <code>%s</code> макс %d\n", unit, sp.String(), maxV)
	}
	b.WriteString(topBlock("Страницы", st.Pages, 8, n.Views, false))
	b.WriteString(topBlock("Источники", st.Referrers, 8, n.Visits, false))
	b.WriteString(topBlock("Страны", st.Countries, 8, n.Visitors, true))
	var dev []string
	if x := inlineTop(st.Devices, 3); x != "" {
		dev = append(dev, "📱 "+x)
	}
	if x := inlineTop(st.Browsers, 4); x != "" {
		dev = append(dev, "🌐 "+x)
	}
	if x := inlineTop(st.OS, 4); x != "" {
		dev = append(dev, "💻 "+x)
	}
	if len(dev) > 0 {
		b.WriteString("\n<b>Устройства</b>\n" + esc(strings.Join(dev, "\n")) + "\n")
	}
	b.WriteString(topBlock("UTM-метки", st.UTM, 6, n.Visits, false))
	b.WriteString(topBlock("События", st.Events, 6, 0, false))
	var ranges []button
	for _, r := range []string{"today", "24h", "7d", "30d"} {
		label := rangeTitles[r]
		if r == st.Range {
			label = "• " + label
		}
		ranges = append(ranges, button{Text: label, Data: "v:stats:" + st.Site + "|" + r})
	}
	kb := [][]button{ranges}
	var sites []button
	for _, x := range s.umamiSites(ctx) {
		label := x
		if x == st.Site {
			label = "• " + x
		}
		sites = append(sites, button{Text: label, Data: "v:stats:" + x + "|" + st.Range})
	}
	for i := 0; i < len(sites); i += 2 {
		kb = append(kb, sites[i:min(i+2, len(sites))])
	}
	kb = append(kb, []button{{Text: "🟢 Онлайн", Data: "v:live"}, {Text: "🌍 По странам", Data: "v:traffic:" + st.Site}, {Text: "🔄", Data: "v:stats:" + st.Site + "|" + st.Range}})
	return view{text: b.String(), kb: append(kb, nav("stats")...)}
}

func (s *Server) vLive(ctx context.Context) view {
	list, err := s.umamiLive(ctx)
	if err != nil {
		return view{text: "🟢 " + esc(err.Error()), kb: nav("stats")}
	}
	var b strings.Builder
	var total int64
	for _, l := range list {
		total += l.Live
	}
	fmt.Fprintf(&b, "🟢 <b>Сейчас на сайтах: %d</b> · %s\n<i>активны за последние 5 минут</i>\n", total, s.stamp())
	for _, l := range list {
		fmt.Fprintf(&b, "\n<b>%s</b> · онлайн %d · за сегодня %d\n", esc(l.Site), l.Live, l.Today)
		for _, p := range l.Pages {
			fmt.Fprintf(&b, "   %d · %s\n", p.Count, esc(trim(p.Key, 50)))
		}
	}
	return view{text: b.String(), kb: append([][]button{{{Text: "📈 Статистика", Data: "v:stats"}, {Text: "🔄 Обновить", Data: "v:live"}}}, nav("stats")...)}
}
