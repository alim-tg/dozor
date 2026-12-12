package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data,omitempty"`
	URL  string `json:"url,omitempty"`
}

type Telegram struct {
	token  string
	s      *Server
	client *http.Client
}

func newTelegram(token string, s *Server) *Telegram {
	return &Telegram{token: strings.TrimSpace(token), s: s, client: &http.Client{Timeout: 70 * time.Second}}
}

func (t *Telegram) call(method string, params url.Values, out any) error {
	if t.token == "" {
		return fmt.Errorf("no telegram token")
	}
	resp, err := t.client.PostForm("https://api.telegram.org/bot"+t.token+"/"+method, params)
	if err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), t.token, "***"))
	}
	defer resp.Body.Close()
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return err
	}
	if !env.OK {
		return fmt.Errorf("telegram %s: %s", method, env.Description)
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (t *Telegram) chatID() int64 {
	id, _ := strconv.ParseInt(t.s.kvGet("tg_chat"), 10, 64)
	return id
}

func (t *Telegram) send(text string, replyTo int64, buttons [][]button) int64 {
	return t.sendTo(t.chatID(), text, replyTo, buttons)
}

func (t *Telegram) sendTo(chat int64, text string, replyTo int64, buttons [][]button) int64 {
	if chat == 0 {
		log.Printf("telegram: no chat yet, dropped: %s", firstLine(text))
		return 0
	}
	if len(text) > 4000 {
		text = text[:4000] + "…"
	}
	p := url.Values{"chat_id": {strconv.FormatInt(chat, 10)}, "text": {text}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}}
	if replyTo != 0 {
		p.Set("reply_parameters", fmt.Sprintf(`{"message_id":%d,"allow_sending_without_reply":true}`, replyTo))
	}
	if len(buttons) > 0 {
		b, _ := json.Marshal(map[string]any{"inline_keyboard": buttons})
		p.Set("reply_markup", string(b))
	}
	var msg struct {
		ID int64 `json:"message_id"`
	}
	if err := t.call("sendMessage", p, &msg); err != nil {
		log.Printf("telegram send: %v", err)
		if strings.Contains(err.Error(), "can't parse entities") {
			p.Del("parse_mode")
			t.call("sendMessage", p, &msg)
		}
	}
	return msg.ID
}

type update struct {
	ID      int64 `json:"update_id"`
	Message *struct {
		From struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"from"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message"`
	Callback *struct {
		ID   string `json:"id"`
		From struct {
			ID int64 `json:"id"`
		} `json:"from"`
		Data    string `json:"data"`
		Message *struct {
			ID   int64 `json:"message_id"`
			Chat struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"message"`
	} `json:"callback_query"`
}

func (t *Telegram) poll(ctx context.Context) {
	if t.token == "" {
		log.Printf("telegram: TELEGRAM_TOKEN is empty, bot disabled")
		return
	}
	cmds, _ := json.Marshal([]map[string]string{
		{"command": "status", "description": "Сводка и открытые проблемы"},
		{"command": "sites", "description": "Сайты по узлам и из РФ"},
		{"command": "check", "description": "Сайт подробно: /check shop"},
		{"command": "ru", "description": "Доступность из России"},
		{"command": "world", "description": "Доступность из других стран"},
		{"command": "uptime", "description": "Аптайм и бюджет простоя"},
		{"command": "servers", "description": "Серверы: CPU, память, диск"},
		{"command": "node", "description": "Сервер подробно: /node fra"},
		{"command": "containers", "description": "Контейнеры на всех серверах"},
		{"command": "seo", "description": "SEO по сайтам"},
		{"command": "changes", "description": "SEO-изменения"},
		{"command": "stats", "description": "Посещаемость из Umami: /stats shop.example.com 7d"},
		{"command": "live", "description": "Кто сейчас на сайтах"},
		{"command": "probe", "description": "Проверить сайт из регионов: /probe shop"},
		{"command": "traffic", "description": "Трафик по странам и аномалии"},
		{"command": "vitals", "description": "Web Vitals по странам"},
		{"command": "incidents", "description": "Открытые проблемы"},
		{"command": "history", "description": "История проблем"},
		{"command": "ack", "description": "Принять все проблемы"},
		{"command": "mute", "description": "Заглушить: /mute shop 2h"},
		{"command": "maint", "description": "Режим работ: /maint 30m"},
		{"command": "mutes", "description": "Что заглушено"},
		{"command": "dns", "description": "DNS-записи"},
		{"command": "domains", "description": "Домены и сертификаты"},
		{"command": "backup", "description": "Бэкапы баз"},
		{"command": "digest", "description": "Сводка за сутки"},
		{"command": "ping", "description": "Состояние Дозора и агентов"},
		{"command": "login", "description": "Ссылка на дашборд"},
		{"command": "help", "description": "Все команды"},
	})
	t.call("setMyCommands", url.Values{"commands": {string(cmds)}}, nil)
	offset, _ := strconv.ParseInt(t.s.kvGet("tg_offset"), 10, 64)
	for ctx.Err() == nil {
		var ups []update
		err := t.call("getUpdates", url.Values{"offset": {strconv.FormatInt(offset, 10)}, "timeout": {"50"}, "allowed_updates": {`["message","callback_query"]`}}, &ups)
		if err != nil {
			log.Printf("telegram poll: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		for _, u := range ups {
			offset = u.ID + 1
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("telegram handler panic: %v", r)
					}
				}()
				if u.Message != nil {
					t.onMessage(ctx, u)
				}
				if u.Callback != nil {
					t.onCallback(ctx, u)
				}
			}()
		}
		if len(ups) > 0 {
			t.s.kvSet("tg_offset", strconv.FormatInt(offset, 10))
		}
	}
}

func (t *Telegram) isOwner(id int64, username string) bool {
	owner, _ := strconv.ParseInt(t.s.kvGet("tg_owner"), 10, 64)
	if owner != 0 {
		return owner == id
	}
	if username != "" && strings.EqualFold(username, t.s.cfg.Telegram.Owner) {
		t.s.kvSet("tg_owner", strconv.FormatInt(id, 10))
		return true
	}
	return false
}

const helpText = `<b>◉ Дозор</b> следит за сайтами, серверами, SEO и трафиком и пишет, когда что-то не так. Под каждым ответом кнопки: можно ходить по разделам, не набирая команд.

<b>Главное</b>
/status — сводка и открытые проблемы
/menu — меню с кнопками

<b>Сайты</b>
/sites — все проверки по узлам и из РФ
/check shop — подробно: фазы, страны, аптайм, сбои
/ru — доступность из России, /ru now — проверить сейчас
/world — Турция, Узбекистан, Казахстан, Германия, США
/uptime — аптайм 24ч/7д/30д и бюджет простоя

<b>Серверы</b>
/servers — CPU, память, диск
/node fra — подробно о сервере и контейнерах
/containers — контейнеры на всех серверах

<b>Посещаемость (Umami)</b>
/stats — посетители, визиты, отказы, страницы, источники
/stats shop.example.com 7d — сайт и период: today, 24h, 7d, 30d
/live — кто сейчас на сайтах

<b>Проверка из регионов</b>
/probe shop — из РФ, Турции, Узбекистана, Казахстана, Европы, США, Азии
/probe example.com RU,TR,KZ — любой адрес и свои страны

<b>SEO и трафик</b>
/seo — оценки и проблемы, /seo run — обойти заново
/changes — что поменялось в title, description, robots
/traffic — сессии к обычному, /traffic shop.example.com
/vitals — Web Vitals по странам

<b>Инфраструктура</b>
/dns · /domains · /backup

<b>Проблемы</b>
/incidents — открытые, /history — история
/ack — принять все, /ack 12 — одну
/mute shop 2h · /unmute shop · /mutes
/maint 30m — тишина на время работ, /maint off

/digest — сводка за сутки · /ping — состояние Дозора · /login — дашборд`

func (t *Telegram) show(chat int64, v view) {
	t.sendTo(chat, v.text, 0, v.kb)
}

func (t *Telegram) edit(chat, msg int64, v view) error {
	p := url.Values{"chat_id": {strconv.FormatInt(chat, 10)}, "message_id": {strconv.FormatInt(msg, 10)}, "text": {v.text}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}}
	if len(v.kb) > 0 {
		b, _ := json.Marshal(map[string]any{"inline_keyboard": v.kb})
		p.Set("reply_markup", string(b))
	}
	err := t.call("editMessageText", p, nil)
	if err != nil && strings.Contains(err.Error(), "not modified") {
		return nil
	}
	return err
}

func (t *Telegram) loginButton(chat int64) {
	s := t.s
	token := randomToken()
	s.db.Exec(`insert into login_tokens(token, expires) values(?,?)`, token, time.Now().Add(10*time.Minute).UnixMilli())
	link := s.cfg.PublicURL + "/auth?t=" + token
	t.sendTo(chat, "🔑 Ссылка на дашборд: действует 10 минут, открывается один раз", 0, [][]button{{{Text: "Открыть Дозор", URL: link}}})
}

func (t *Telegram) onMessage(ctx context.Context, u update) {
	m := u.Message
	if m.Chat.Type != "private" || !t.isOwner(m.From.ID, m.From.Username) {
		return
	}
	if t.s.kvGet("tg_chat") != strconv.FormatInt(m.Chat.ID, 10) {
		t.s.kvSet("tg_chat", strconv.FormatInt(m.Chat.ID, 10))
	}
	fields := strings.Fields(m.Text)
	if len(fields) == 0 {
		return
	}
	cmd := strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	args := fields[1:]
	arg := strings.Join(args, " ")
	s := t.s
	chat := m.Chat.ID
	reply := func(text string) { t.sendTo(chat, text, 0, nil) }
	show := func(name, a string) { t.show(chat, s.render(ctx, name, a)) }
	switch cmd {
	case "/start", "/help":
		t.sendTo(chat, helpText, 0, nav(""))
	case "/status", "/menu":
		show("status", "")
	case "/sites":
		show("sites", "")
	case "/check", "/site":
		if arg == "" {
			show("sites", "")
			return
		}
		show("check", arg)
	case "/servers":
		show("servers", "")
	case "/node", "/server":
		if arg == "" {
			show("servers", "")
			return
		}
		show("node", arg)
	case "/containers":
		show("containers", "")
	case "/ru":
		if arg == "" {
			show("ru", "")
			return
		}
		t.runRU(ctx, chat, arg)
	case "/world":
		show("world", "")
	case "/uptime":
		show("uptime", "")
	case "/seo":
		if len(args) > 0 && args[0] == "run" {
			site := ""
			if len(args) > 1 {
				site = args[1]
			}
			t.runSEO(ctx, chat, site)
			return
		}
		if arg != "" {
			show("seosite", arg)
			return
		}
		show("seo", "")
	case "/changes":
		show("changes", "")
	case "/traffic":
		show("traffic", arg)
	case "/stats", "/visits":
		a := ""
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			a += "|" + args[1]
		} else if len(args) == 1 && rangeTitles[args[0]] != "" {
			a = "|" + args[0]
		}
		show("stats", a)
	case "/live", "/online":
		show("live", "")
	case "/probe", "/regions":
		if len(args) == 0 {
			reply("Формат: <code>/probe shop</code> или <code>/probe example.com RU,TR,KZ</code>. По умолчанию: " + strings.Join(defaultProbeCountries, ", ") + " и узлы check-host.")
			return
		}
		t.runProbe(ctx, chat, args[0], parseCountries(strings.Join(args[1:], ",")))
	case "/vitals":
		show("vitals", "")
	case "/incidents":
		show("incidents", "")
	case "/history":
		show("history", "")
	case "/dns":
		show("dns", "")
	case "/domains", "/certs":
		show("domains", "")
	case "/backup":
		show("backup", "")
	case "/mutes":
		show("mutes", "")
	case "/ping":
		show("ping", "")
	case "/ack":
		if arg == "" {
			n, _ := s.db.Exec(`update incidents set acked=1 where resolved is null and acked=0`)
			c, _ := n.RowsAffected()
			reply(fmt.Sprintf("✔️ Принято открытых проблем: %d. Напоминаний по ним не будет.", c))
			return
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(arg, "#"), 10, 64)
		s.db.Exec(`update incidents set acked=1 where id=?`, id)
		reply(fmt.Sprintf("✔️ Проблема #%d принята", id))
	case "/maint":
		if arg == "off" || arg == "stop" {
			s.db.Exec(`delete from mutes where pattern='*'`)
			reply("🔔 Режим работ выключен, алерты снова приходят")
			return
		}
		d := 30 * time.Minute
		if arg != "" {
			if pd, err := time.ParseDuration(arg); err == nil {
				d = pd
			}
		}
		s.mute("*", d, "maintenance")
		reply(fmt.Sprintf("🛠 Режим работ до %s: проблемы записываются, но не присылаются. /maint off — выключить раньше.", time.Now().Add(d).In(s.cfg.Location).Format("15:04")))
	case "/mute":
		if len(args) == 0 {
			reply("Формат: <code>/mute shop 2h</code>. Глушит все проблемы, в ключе которых есть это слово. <code>/mute * 30m</code> — всё.")
			return
		}
		d := time.Hour
		if len(args) > 1 {
			if pd, err := time.ParseDuration(args[1]); err == nil {
				d = pd
			}
		}
		s.mute(args[0], d, "manual")
		reply(fmt.Sprintf("🔕 Заглушено <code>%s</code> до %s", esc(args[0]), time.Now().Add(d).In(s.cfg.Location).Format("02.01 15:04")))
	case "/unmute":
		if len(args) == 0 {
			s.db.Exec(`delete from mutes`)
			s.db.Exec(`update incidents set muted=0 where resolved is null`)
			reply("🔔 Все заглушки сняты")
			return
		}
		t.unmute(args[0])
		reply("🔔 Снято: <code>" + esc(args[0]) + "</code>")
	case "/digest":
		reply(s.digestText())
	case "/login":
		t.loginButton(chat)
	default:
		t.sendTo(chat, "Не знаю такой команды. Вот что умею:\n\n"+helpText, 0, nav(""))
	}
}

func (t *Telegram) unmute(p string) {
	t.s.db.Exec(`delete from mutes where pattern=?`, p)
	t.s.db.Exec(`update incidents set muted=0 where resolved is null and (key like ? or key like ?)`, p+"%", "%:"+p+"%")
}

func (t *Telegram) runRU(ctx context.Context, chat int64, filter string) {
	s := t.s
	var ids []string
	for _, ch := range s.cfg.Checks {
		if ch.RU && (filter == "" || filter == "now" || filter == "all" || strings.Contains(ch.ID, filter)) {
			ids = append(ids, ch.ID)
		}
	}
	msg := t.sendTo(chat, fmt.Sprintf("🇷🇺 Проверяю %d сайтов из российских сетей, около минуты…", len(ids)), 0, nil)
	go func() {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		s.runRUNow(cctx, ids)
		v := s.render(cctx, "ru", "")
		v.text = "✅ Проверено только что\n" + v.text
		if msg == 0 || t.edit(chat, msg, v) != nil {
			t.show(chat, v)
		}
	}()
}

func (t *Telegram) runProbe(ctx context.Context, chat int64, target string, countries []string) {
	msg := t.sendTo(chat, "🌍 Проверяю <b>"+esc(target)+"</b> из разных стран, это 10–30 секунд…", 0, nil)
	go func() {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		rep, err := t.s.probeNow(cctx, target, countries)
		var v view
		if err != nil {
			v = view{text: "⚠️ " + esc(err.Error())}
		} else {
			v = view{text: t.s.probeText(rep)}
			if len(target) <= 50 {
				v.kb = [][]button{{{Text: "🔁 Ещё раз", Data: "run:probe:" + target}}}
			}
		}
		if msg == 0 || t.edit(chat, msg, v) != nil {
			t.show(chat, v)
		}
	}()
}

func (t *Telegram) runSEO(ctx context.Context, chat int64, site string) {
	s := t.s
	msg := t.sendTo(chat, "🔎 Обхожу сайты, это несколько минут…", 0, nil)
	go func() {
		var b strings.Builder
		for i := range s.cfg.SEO {
			x := &s.cfg.SEO[i]
			if site != "" && x.ID != site {
				continue
			}
			if rep := s.runSEO(ctx, x); rep != nil {
				fmt.Fprintf(&b, "\n%s <b>%s</b>: %d/100 · страниц %d · ошибок %d · предупреждений %d", okIcon(rep.Counts["error"] == 0), esc(x.Name), rep.Score, len(rep.Pages), rep.Counts["error"], rep.Counts["warning"])
			} else {
				fmt.Fprintf(&b, "\n⏳ <b>%s</b>: обход уже идёт", esc(x.Name))
			}
		}
		v := view{text: "🔎 <b>SEO-обход готов</b>" + b.String(), kb: [][]button{{{Text: "Подробнее", Data: "v:seo"}}}}
		if msg == 0 || t.edit(chat, msg, v) != nil {
			t.show(chat, v)
		}
	}()
}

func (t *Telegram) onCallback(ctx context.Context, u update) {
	cb := u.Callback
	answer := func(text string) {
		t.call("answerCallbackQuery", url.Values{"callback_query_id": {cb.ID}, "text": {text}}, nil)
	}
	if !t.isOwner(cb.From.ID, "") {
		answer("Нет доступа")
		return
	}
	var chat, msg int64
	if cb.Message != nil {
		chat, msg = cb.Message.Chat.ID, cb.Message.ID
	}
	parts := strings.SplitN(cb.Data, ":", 3)
	s := t.s
	switch parts[0] {
	case "v":
		answer("")
		name, arg := "", ""
		if len(parts) > 1 {
			name = parts[1]
		}
		if len(parts) > 2 {
			arg = parts[2]
		}
		v := s.render(ctx, name, arg)
		if msg == 0 || t.edit(chat, msg, v) != nil {
			t.show(chat, v)
		}
	case "run":
		what := ""
		if len(parts) > 1 {
			what = parts[1]
		}
		arg := ""
		if len(parts) > 2 {
			arg = parts[2]
		}
		switch what {
		case "ru":
			answer("Проверяю из РФ…")
			t.runRU(ctx, chat, arg)
		case "seo":
			answer("Запускаю обход")
			t.runSEO(ctx, chat, arg)
		case "probe":
			answer("Проверяю из регионов…")
			t.runProbe(ctx, chat, arg, nil)
		}
	case "mute":
		if len(parts) < 3 {
			return
		}
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		d, _ := time.ParseDuration(parts[2])
		in, ok := s.incidentByID(id)
		if !ok {
			answer("Не нашёл проблему")
			return
		}
		s.mute(in.Key, d, "button")
		answer("🔕 Заглушено на " + humanDur(d))
	case "mutek":
		if len(parts) < 3 {
			return
		}
		d, _ := time.ParseDuration(parts[2])
		s.mute(parts[1], d, "button")
		answer("🔕 " + parts[1] + " заглушен на " + humanDur(d))
	case "muteall":
		d, _ := time.ParseDuration(parts[1])
		s.mute("*", d, "button")
		answer("🔕 Всё заглушено на " + humanDur(d))
	case "unmute":
		if len(parts) > 1 {
			t.unmute(strings.Join(parts[1:], ":"))
		}
		answer("🔔 Снято")
		v := s.render(ctx, "mutes", "")
		t.edit(chat, msg, v)
	case "ack":
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		s.db.Exec(`update incidents set acked=1 where id=?`, id)
		answer("✔️ Принято, напоминать не буду")
	case "ackall":
		s.db.Exec(`update incidents set acked=1 where resolved is null`)
		answer("✔️ Все открытые приняты")
		t.edit(chat, msg, s.render(ctx, "incidents", ""))
	case "digest":
		answer("")
		t.sendTo(chat, s.digestText(), 0, nil)
	case "login":
		answer("")
		t.loginButton(chat)
	default:
		answer("")
	}
}

func randomToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}
