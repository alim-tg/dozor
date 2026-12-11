import { lineChart, stackedBars, uptimeStrip, sparkline, meter, escapeHtml as h, hideTip, SERIES } from './charts.js';

const app = document.getElementById('app');
let timer = null;
let current = '';

async function api(path, opts) {
  const res = await fetch(path, { credentials: 'same-origin', ...opts });
  if (res.status === 401) throw Object.assign(new Error('login'), { login: true });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

const action = (body) => api('/api/action', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

const ms = (v) => (v == null ? '—' : v >= 1000 ? (v / 1000).toFixed(1) + ' с' : Math.round(v) + ' мс');
const pct = (v, d = 1) => (v == null ? '—' : v.toFixed(d) + '%');
const num = (v) => (v == null ? '—' : Math.round(v).toLocaleString('ru-RU'));
const bytes = (v) => {
  if (!v) return '0';
  const u = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'];
  let i = 0;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (i >= 2 ? v.toFixed(1) : Math.round(v)) + ' ' + u[i];
};
const ago = (t) => {
  if (!t) return '—';
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 60) return Math.round(s) + ' с назад';
  if (s < 3600) return Math.round(s / 60) + ' мин назад';
  if (s < 172800) return Math.round(s / 3600) + ' ч назад';
  return Math.round(s / 86400) + ' дн назад';
};
const dur = (a, b) => {
  const s = Math.max(0, ((b || Date.now()) - a) / 1000);
  if (s < 60) return Math.round(s) + ' с';
  if (s < 3600) return Math.round(s / 60) + ' мин';
  if (s < 172800) return Math.floor(s / 3600) + ' ч ' + Math.round((s % 3600) / 60) + ' мин';
  return Math.floor(s / 86400) + ' дн ' + Math.round((s % 86400) / 3600) + ' ч';
};
const when = (t) => new Date(t).toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
const stateText = { up: 'работает', flaky: 'были сбои', partial: 'частично', down: 'лежит', unknown: 'нет данных' };
const sevText = { critical: 'критично', warning: 'внимание', info: 'инфо', error: 'ошибка', notice: 'мелочь' };

function stripTags(s) {
  const map = { '&lt;': '<', '&gt;': '>', '&quot;': '"', '&#34;': '"', '&#39;': "'", '&amp;': '&' };
  return String(s || '').replace(/<[^>]+>/g, '').replace(/&(lt|gt|quot|#34|#39|amp);/g, (m) => map[m]);
}

function tabs(name) {
  document.querySelectorAll('#tabs a').forEach((a) => a.classList.toggle('active', a.dataset.tab === name));
  const active = document.querySelector('#tabs a.active');
  if (active && active.scrollIntoView) active.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

function setUpdated() {
  document.getElementById('updated').textContent = 'обновлено ' + new Date().toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function loginScreen() {
  app.innerHTML = `<div class="login card"><div class="brand-mark">◉</div><h1>Дозор</h1>
    <p class="sub">Чтобы войти, напишите боту в Telegram команду <b>/login</b> и откройте ссылку из ответа. Она действует 10 минут.</p></div>`;
}

function seg(options, value, onChange) {
  const wrap = document.createElement('div');
  wrap.className = 'seg';
  for (const [v, label] of options) {
    const b = document.createElement('button');
    b.textContent = label;
    b.className = v === value ? 'on' : '';
    b.onclick = () => onChange(v);
    wrap.appendChild(b);
  }
  return wrap;
}

function incidentHtml(i, withActions = true) {
  const state = i.resolved ? `<span class="status ok">решено за ${dur(i.opened, i.resolved)}</span>` : `<span class="status ${i.severity}">${sevText[i.severity] || i.severity}, ${dur(i.opened)}</span>`;
  const flags = [i.muted ? '🔕 заглушено' : '', i.acked ? '✔️ принято' : ''].filter(Boolean).join(' · ');
  const actions = withActions && !i.resolved
    ? `<div class="actions"><button class="btn" data-act="ack" data-id="${i.id}">Принял</button><button class="btn" data-act="mute" data-key="${h(i.key)}">🔕 1 ч</button></div>` : '';
  return `<div class="incident"><div class="body"><div class="title">${h(i.title)}</div>
    <div class="small muted">${when(i.opened)} · ${state}${flags ? ' · ' + flags : ''} · <span class="mono">${h(i.key)}</span></div>
    ${i.detail ? `<div class="detail">${h(stripTags(i.detail))}</div>` : ''}</div>${actions}</div>`;
}

function bindIncidentActions(root, reload) {
  root.querySelectorAll('[data-act]').forEach((b) => {
    b.onclick = async () => {
      b.disabled = true;
      if (b.dataset.act === 'ack') await action({ type: 'ack', id: Number(b.dataset.id) });
      if (b.dataset.act === 'mute') await action({ type: 'mute', target: b.dataset.key, duration: '1h' });
      if (b.dataset.act === 'unmute') await action({ type: 'unmute', target: b.dataset.key });
      reload();
    };
  });
}

function cellHtml(c, col) {
  if (!c || !c.at) return '<span class="c stale"><i></i>—</span>';
  const title = h(c.err || '');
  if (col.kind !== 'node') {
    const ok = c.total - c.fails;
    const cls = !c.fresh ? 'stale' : c.ok ? 'ok' : 'bad';
    return `<span class="c ${cls}" title="${title}"><i></i>${ok}/${c.total}${c.ms ? ' · ' + ms(c.ms) : ''}</span>`;
  }
  const cls = !c.fresh ? 'stale' : c.ok ? 'ok' : 'bad';
  return `<span class="c ${cls}" title="${title}"><i></i>${c.ok ? ms(c.ms) : 'сбой'}</span>`;
}

async function overview() {
  tabs('overview');
  const d = await api('/api/overview');
  const open = d.incidents || [];
  const up = d.checks.filter((c) => c.state === 'up' || c.state === 'flaky').length;
  const online = d.nodes.filter((n) => n.online).length;
  const avg30 = d.checks.reduce((a, c) => a + c.uptime_30d, 0) / Math.max(1, d.checks.length);
  const seoScores = (d.seo || []).filter((s) => s.at);
  const seoAvg = seoScores.length ? Math.round(seoScores.reduce((a, s) => a + s.score, 0) / seoScores.length) : null;
  const ru = d.checks.flatMap((c) => c.cells.filter((x) => x.key.endsWith(':RU') && x.at));
  const ruOk = ru.reduce((a, x) => a + (x.total - x.fails), 0);
  const ruTotal = ru.reduce((a, x) => a + x.total, 0);
  const crit = open.filter((i) => i.severity === 'critical').length;
  let groups = '';
  let last = null;
  for (const c of d.checks) {
    if (c.group !== last) {
      last = c.group;
      if (c.group) groups += `<tr class="group"><td colspan="${d.columns.length + 5}">${h(c.group)}</td></tr>`;
    }
    groups += `<tr class="link" data-check="${h(c.id)}"><td><span class="status ${c.state}">${h(c.name)}</span><div class="small muted">${h(stateText[c.state])}</div></td>
      ${d.columns.map((col, i) => `<td class="cell" data-label="${h(col.title)}">${cellHtml(c.cells[i], col)}</td>`).join('')}
      <td class="spark-cell">${sparkline(c.spark)}</td><td class="num">${pct(c.uptime_30d, 2)}</td><td class="num">${c.cert_days >= 0 ? c.cert_days + ' дн' : '—'}</td></tr>`;
  }
  app.innerHTML = `
    <div class="card"><div class="hero">
      <div class="big">${open.length === 0 ? '✓' : open.length}</div>
      <div><h1>${open.length === 0 ? 'Всё в порядке' : open.length + ' ' + plural(open.length, 'проблема', 'проблемы', 'проблем')}${crit ? `, критичных ${crit}` : ''}</h1>
      <div class="muted">Сайты ${up} из ${d.checks.length} · узлы ${online} из ${d.nodes.length} ${d.globalping.remaining >= 0 ? '· Globalping осталось ' + d.globalping.remaining + ' проб' : ''}</div></div>
    </div></div>
    <div class="tiles">
      <div class="tile"><div class="label">Доступность за 30 дней</div><div class="value">${pct(avg30, 2)}</div><div class="delta">среднее по ${d.checks.length} проверкам</div></div>
      <div class="tile"><div class="label">Из России сейчас</div><div class="value">${ruTotal ? Math.round((100 * ruOk) / ruTotal) + '%' : '—'}</div><div class="delta">${ruOk} из ${ruTotal} проб открыли сайт</div></div>
      <div class="tile"><div class="label">SEO в среднем</div><div class="value">${seoAvg ?? '—'}</div><div class="delta">из 100 по ${seoScores.length} сайтам</div></div>
      <div class="tile"><div class="label">Узлы на связи</div><div class="value">${online}/${d.nodes.length}</div><div class="delta">${d.nodes.filter((n) => !n.online).map((n) => h(n.title)).join(', ') || 'все'}</div></div>
    </div>
    ${open.length ? `<div class="card" id="open"><div class="card-head"><h2>Открытые проблемы</h2></div>${open.map((i) => incidentHtml(i)).join('')}</div>` : ''}
    <div class="card"><div class="card-head"><h2>Сайты по точкам проверки</h2><span class="hint">последний замер с каждого узла, из РФ: проб открыло / всего</span></div>
      <div class="table-scroll"><table class="matrix"><thead><tr><th>Проверка</th>${d.columns.map((c) => `<th class="col">${h(c.title)}</th>`).join('')}<th>24 ч</th><th class="num">30 дн</th><th class="num">Серт.</th></tr></thead>
      <tbody>${groups}</tbody></table></div></div>
    <h2>Серверы</h2>
    <div class="grid cols-3">${d.nodes.map(nodeCard).join('')}</div>`;
  app.querySelectorAll('[data-check]').forEach((tr) => (tr.onclick = () => (location.hash = '#/check/' + tr.dataset.check)));
  app.querySelectorAll('[data-node]').forEach((el) => (el.onclick = () => (location.hash = '#/server/' + el.dataset.node)));
  const box = document.getElementById('open');
  if (box) bindIncidentActions(box, render);
}

function plural(n, one, few, many) {
  const m10 = n % 10, m100 = n % 100;
  if (m10 === 1 && m100 !== 11) return one;
  if (m10 >= 2 && m10 <= 4 && (m100 < 10 || m100 >= 20)) return few;
  return many;
}

function nodeCard(n) {
  return `<div class="card node-card link" data-node="${h(n.name)}" style="cursor:pointer">
    <div class="card-head"><h2><span class="status ${n.online ? 'up' : n.last_seen ? 'down' : 'unknown'}">${h(n.title)}</span></h2><span class="hint mono">${h(n.ip || '')}</span></div>
    ${n.last_seen ? `
    <div class="row"><span>CPU</span><span>${meter(n.cpu, 80, 95)} ${pct(n.cpu, 0)}</span></div>
    <div class="row"><span>Память</span><span>${meter(n.mem, 85, 95)} ${pct(n.mem, 0)}</span></div>
    <div class="row"><span>Диск</span><span>${meter(n.disk, 85, 95)} ${pct(n.disk, 0)}</span></div>
    <div class="row"><span>Контейнеры</span><span>${n.running} из ${n.containers}</span></div>
    <div class="row"><span>Связь</span><span>${ago(n.last_seen)}</span></div>` : '<div class="empty">Агент ещё не подключён</div>'}
    ${n.note ? `<div class="small muted">${h(n.note)}</div>` : ''}</div>`;
}


let visitSite = '';
let visitRange = '24h';
const rangeName = { today: 'сегодня', '24h': '24 часа', '7d': '7 дней', '30d': '30 дней', '90d': '90 дней' };

function deltaHtml(now, prev, invert = false, unit = '%') {
  if (!prev) return '<span class="delta">нет данных для сравнения</span>';
  const d = unit === 'п' ? now - prev : ((now - prev) / prev) * 100;
  const good = invert ? d < 0 : d > 0;
  const cls = Math.abs(d) < 0.5 ? '' : good ? 'up' : 'down';
  const sign = d > 0 ? '+' : d < 0 ? '−' : '';
  return `<span class="delta ${cls}">${sign}${Math.abs(d).toFixed(0)}${unit === 'п' ? ' п.' : '%'} к прошлому периоду</span>`;
}

function secs(v) {
  const s = Math.round(v || 0);
  return s < 60 ? s + ' с' : Math.floor(s / 60) + ' мин ' + String(s % 60).padStart(2, '0') + ' с';
}

function topTable(title, list, total, keyTitle, opts = {}) {
  if (!list || !list.length) return `<div class="card"><div class="card-head"><h2>${title}</h2></div><div class="empty">Нет данных</div></div>`;
  return `<div class="card"><div class="card-head"><h2>${title}</h2></div><table><thead><tr><th>${keyTitle}</th><th class="num">${opts.countTitle || 'Число'}</th>${opts.extraTitle ? `<th class="num">${opts.extraTitle}</th>` : ''}<th class="num">Доля</th></tr></thead><tbody>
    ${list.map((x) => `<tr><td class="small wrap">${h(opts.flag ? regionName(x.key) : opts.label ? opts.label(x.key) : x.key)}</td><td class="num">${num(x.count)}</td>${opts.extraTitle ? `<td class="num">${num(x.extra)}</td>` : ''}<td class="num">${total ? Math.round((100 * x.count) / total) + '%' : ''}</td></tr>`).join('')}
  </tbody></table></div>`;
}

const regionNames = (() => { try { return new Intl.DisplayNames(['ru'], { type: 'region' }); } catch (_) { return null; } })();

function regionName(cc) {
  if (!cc || cc.length !== 2 || !regionNames) return cc || '—';
  try { return regionNames.of(cc.toUpperCase()); } catch (_) { return cc; }
}

function flagEmoji(cc) {
  if (!cc || cc.length !== 2) return '🏳️';
  return String.fromCodePoint(...[...cc.toUpperCase()].map((c) => 0x1f1e6 + c.charCodeAt(0) - 65));
}

async function visits() {
  tabs('visits');
  const [d, live] = await Promise.all([api(`/api/umami?site=${encodeURIComponent(visitSite)}&range=${visitRange}`), api('/api/live').catch(() => [])]);
  const st = d.stats;
  visitSite = st.site;
  const n = st.now, p = st.prev;
  const liveSite = (live || []).find((x) => x.site === st.site);
  app.innerHTML = `<h1>Посещаемость</h1><p class="sub">Данные Umami: посетители — уникальные сессии, визиты — заходы, отказ — визит из одной страницы. Сравнение с предыдущим таким же периодом.</p>
    <div class="toolbar"><select id="vsite">${(d.sites || []).map((x) => `<option ${x === st.site ? 'selected' : ''}>${h(x)}</option>`).join('')}</select><span id="vrange"></span></div>
    <div class="tiles">
      <div class="tile"><div class="label">Сейчас на сайте</div><div class="value">${num(st.live)}</div><span class="delta">за последние 5 минут</span></div>
      <div class="tile"><div class="label">Посетители</div><div class="value">${num(n.visitors)}</div>${deltaHtml(n.visitors, p.visitors)}</div>
      <div class="tile"><div class="label">Визиты</div><div class="value">${num(n.visits)}</div>${deltaHtml(n.visits, p.visits)}</div>
      <div class="tile"><div class="label">Просмотры</div><div class="value">${num(n.views)}</div>${deltaHtml(n.views, p.views)}</div>
      <div class="tile"><div class="label">Отказы</div><div class="value">${st.bounce_rate.toFixed(0)}%</div>${deltaHtml(st.bounce_rate, st.prev_bounce_rate, true, 'п')}</div>
      <div class="tile"><div class="label">Среднее время визита</div><div class="value">${secs(st.avg_time)}</div>${deltaHtml(st.avg_time, st.prev_avg_time)}</div>
    </div>
    <div class="card"><div class="card-head"><h2>Посетители и просмотры</h2><span class="hint">${st.step === 'day' ? 'по дням' : 'по часам'}, ${rangeName[st.range]}</span></div><div id="vchart"></div></div>
    <div class="grid cols-2">
      ${topTable('Страницы', st.pages, n.views, 'Адрес', { countTitle: 'Просмотры', extraTitle: 'Посетители' })}
      ${topTable('Источники', st.referrers, n.visits, 'Откуда', { countTitle: 'Визиты' })}
      ${topTable('Страны', st.countries, n.visitors, 'Страна', { countTitle: 'Посетители', flag: true })}
      ${topTable('Города', st.cities, n.visitors, 'Город', { countTitle: 'Посетители' })}
      ${topTable('Страницы входа', st.entries, n.visits, 'Адрес', { countTitle: 'Визиты' })}
      ${topTable('Устройства', st.devices, n.visitors, 'Тип', { countTitle: 'Посетители' })}
      ${topTable('Браузеры', st.browsers, n.visitors, 'Браузер', { countTitle: 'Посетители' })}
      ${topTable('Системы', st.os, n.visitors, 'ОС', { countTitle: 'Посетители' })}
      ${st.utm && st.utm.length ? topTable('UTM-метки', st.utm, n.visits, 'source / medium / campaign', { countTitle: 'Визиты' }) : ''}
      ${st.events && st.events.length ? topTable('События', st.events, 0, 'Событие', { countTitle: 'Раз', extraTitle: 'Посетители' }) : ''}
    </div>
    <div class="card"><div class="card-head"><h2>Онлайн на всех сайтах</h2><span class="hint">активны за 5 минут</span></div>
      <table><thead><tr><th>Сайт</th><th class="num">Сейчас</th><th class="num">Сегодня</th><th>Страницы</th></tr></thead><tbody>
      ${(live || []).map((l) => `<tr><td>${h(l.site)}</td><td class="num"><span class="status ${l.live ? 'up' : 'unknown'}">${l.live}</span></td><td class="num">${num(l.today)}</td><td class="small muted">${(l.pages || []).map((x) => h(x.key) + ' · ' + x.count).join('<br>')}</td></tr>`).join('')}
      </tbody></table></div>`;
  lineChart(document.getElementById('vchart'), {
    xs: st.series.map((x) => x.t),
    series: [{ name: 'Посетители', color: SERIES[0], values: st.series.map((x) => x.visitors), area: true }, { name: 'Просмотры', color: SERIES[1], values: st.series.map((x) => x.views) }],
    yFmt: num, height: 240,
  });
  document.getElementById('vsite').onchange = (e) => { visitSite = e.target.value; render(); };
  document.getElementById('vrange').appendChild(seg([['today', 'Сегодня'], ['24h', '24 часа'], ['7d', '7 дней'], ['30d', '30 дней'], ['90d', '90 дней']], visitRange, (v) => { visitRange = v; render(); }));
  void liveSite;
}

function probeTable(rep) {
  const ok = rep.rows.filter((r) => r.ok).length;
  return `<div class="small" style="margin:8px 0">${ok} из ${rep.rows.length} открыли ${h(rep.target)}${rep.errors && rep.errors.length ? ' · ' + h(rep.errors.join('; ')) : ''}</div>
    <div class="table-scroll"><table><thead><tr><th>Страна</th><th>Город</th><th>Сеть</th><th>Результат</th><th class="num">Время</th><th>IP</th></tr></thead><tbody>
    ${rep.rows.map((r) => `<tr><td>${h(regionName(r.country))}</td><td>${h(r.where)}</td><td class="small muted">${h(r.network)}</td><td><span class="status ${r.ok ? 'ok' : 'down'}">${r.ok ? 'HTTP ' + r.status : h(r.err)}</span></td><td class="num">${ms(r.ms)}</td><td class="mono">${h(r.ip || '')}</td></tr>`).join('')}
    </tbody></table></div>`;
}

let checkRange = '24h';

async function checkPage(id) {
  tabs('overview');
  const d = await api(`/api/check/${encodeURIComponent(id)}?range=${checkRange}`);
  const c = d.check;
  const xs = d.series.map((p) => p.t);
  const series = d.locs.map((l, i) => ({ key: l.key, name: l.title, color: SERIES[i % SERIES.length], values: d.series.map((p) => p.v[l.key] ?? null) }));
  const fails = d.series.map((p) => Object.values(p.f).reduce((a, b) => a + b, 0));
  const budget = 43.2 - d.days.slice(-30).reduce((a, x) => a + x.down_min, 0);
  const ext = d.ext || {};
  const extRows = Object.entries(ext).flatMap(([key, rounds]) => {
    const r = rounds[rounds.length - 1];
    return (r.probes || []).map((p) => ({ key, at: r.at, ...p }));
  });
  app.innerHTML = `
    <div class="toolbar"><a href="#/" class="btn">← Обзор</a></div>
    <h1><span class="status ${d.view.state}">${h(c.Name)}</span></h1>
    <p class="sub"><a href="${h(c.URL || '#')}" target="_blank" rel="noopener">${h(c.URL || c.Addr)}</a> · каждые ${c.Interval} с с узлов ${d.view.locs.length}${c.RU ? ' · проверка из РФ' : ''}${c.Assets ? ' · с ресурсами страницы' : ''}</p>
    <div class="tiles">
      <div class="tile"><div class="label">Сейчас</div><div class="value">${h(stateText[d.view.state])}</div><div class="delta">${d.view.failing} из ${d.view.active} узлов со сбоем</div></div>
      <div class="tile"><div class="label">Доступность за сутки</div><div class="value">${pct(d.uptime_1d, 2)}</div></div>
      <div class="tile"><div class="label">Доступность за 30 дней</div><div class="value">${pct(d.uptime_30d, 3)}</div><div class="delta">цель 99,9%</div></div>
      <div class="tile"><div class="label">Бюджет простоя на 30 дней</div><div class="value">${Math.max(0, budget).toFixed(0)} мин</div><div class="delta ${budget < 0 ? 'down' : ''}">из 43 мин при 99,9%</div></div>
    </div>
    <div class="toolbar" id="range"></div>
    <div class="card"><div class="card-head"><h2>Проверка из регионов</h2><span class="hint">Globalping: домашние сети РФ, Турции, Узбекистана, Казахстана, Беларуси, Армении, Европы, США, Сингапура + check-host</span></div>
      <div class="toolbar" style="margin:0"><button class="btn primary" id="probe-now">Проверить сейчас</button><span class="small muted" id="probe-status"></span></div><div id="probe-out"></div></div>
    <div class="card"><div class="card-head"><h2>Время ответа по точкам</h2><span class="hint">медиана полного ответа, красные полосы — неудачные замеры</span></div><div id="lat"></div></div>
    <div class="card"><div class="card-head"><h2>Из чего складывается время</h2><span class="hint">среднее по узлам: DNS, соединение, TLS, ожидание ответа, загрузка</span></div><div id="phases"></div></div>
    <div class="card"><div class="card-head"><h2>90 дней</h2><span class="hint">подтверждённые простои по дням</span></div><div id="strip"></div><div class="strip-legend"><span>90 дней назад</span><span>сегодня</span></div></div>
    ${extRows.length ? `<div class="card"><div class="card-head"><h2>Последние проверки из других стран</h2><span class="hint">Globalping — домашние провайдеры, check-host — дата-центры</span></div>
      <div class="table-scroll"><table><thead><tr><th>Источник</th><th>Где</th><th>Сеть</th><th>Результат</th><th class="num">Время</th><th>IP</th></tr></thead><tbody>
      ${extRows.map((p) => `<tr><td class="small">${h(p.key)}</td><td>${h(p.where)}</td><td class="small muted">${h(p.network)}</td><td><span class="status ${p.ok ? 'ok' : 'down'}">${p.ok ? 'HTTP ' + p.status : h(p.err)}</span></td><td class="num">${ms(p.ms)}</td><td class="mono">${h(p.ip || '')}</td></tr>`).join('')}
      </tbody></table></div><div class="toolbar" style="margin:12px 0 0"><button class="btn" id="ru-now">Проверить из РФ сейчас</button><span class="small muted" id="ru-out"></span></div></div>` : ''}
    <div class="grid cols-2">
      <div class="card"><div class="card-head"><h2>Последние сбои</h2></div>${d.fails && d.fails.length ? `<div class="table-scroll"><table><thead><tr><th>Когда</th><th>Откуда</th><th>Ошибка</th></tr></thead><tbody>
        ${d.fails.map((f) => `<tr><td class="nowrap small">${when(f.at)}</td><td class="small">${h(locTitle(f, d))}</td><td class="small wrap">${h(f.err)}</td></tr>`).join('')}</tbody></table></div>` : '<div class="empty">Сбоев не было</div>'}</div>
      <div class="card"><div class="card-head"><h2>Проблемы</h2></div>${d.incidents && d.incidents.length ? d.incidents.slice(0, 20).map((i) => incidentHtml(i, false)).join('') : '<div class="empty">Не было</div>'}</div>
    </div>`;
  document.getElementById('range').appendChild(seg([['24h', '24 часа'], ['7d', '7 дней'], ['30d', '30 дней'], ['90d', '90 дней']], checkRange, (v) => { checkRange = v; render(); }));
  lineChart(document.getElementById('lat'), { xs, series, yFmt: (v) => ms(v), fails, refs: c.SlowMs ? [{ value: c.SlowMs, label: 'порог' }] : [] });
  const keys = [
    { key: 'dns', name: 'DNS', color: SERIES[0] }, { key: 'connect', name: 'Соединение', color: SERIES[1] },
    { key: 'tls', name: 'TLS', color: SERIES[2] }, { key: 'ttfb', name: 'Ожидание ответа', color: SERIES[3] }, { key: 'transfer', name: 'Загрузка', color: SERIES[4] },
  ];
  stackedBars(document.getElementById('phases'), { xs, keys, rows: d.phases, yFmt: (v) => ms(v), height: 200 });
  uptimeStrip(document.getElementById('strip'), d.days);
  document.getElementById('probe-now').onclick = async (e) => {
    e.target.disabled = true;
    document.getElementById('probe-status').textContent = 'проверяю, 10–30 секунд…';
    try {
      const rep = await action({ type: 'probe', target: c.ID });
      document.getElementById('probe-out').innerHTML = probeTable(rep);
      document.getElementById('probe-status').textContent = '';
    } catch (err) { document.getElementById('probe-status').textContent = err.message; }
    e.target.disabled = false;
  };
  const ruBtn = document.getElementById('ru-now');
  if (ruBtn) ruBtn.onclick = async () => {
    ruBtn.disabled = true;
    document.getElementById('ru-out').textContent = 'проверяю, около минуты…';
    try {
      const r = await action({ type: 'ru', target: c.ID });
      document.getElementById('ru-out').textContent = r.text.replace(/\n+/g, ' · ');
    } catch (e) { document.getElementById('ru-out').textContent = e.message; }
    ruBtn.disabled = false;
  };
}

function locTitle(f, d) {
  const loc = d.locs.find((l) => l.key === f.loc);
  let base = loc ? loc.title : f.loc;
  if (f.detail) {
    try { const x = JSON.parse(f.detail); base += ' · ' + x.where; } catch (_) { }
  }
  return base;
}

async function servers() {
  tabs('servers');
  const d = await api('/api/overview');
  app.innerHTML = `<h1>Серверы</h1><p class="sub">Метрики присылает агент Дозора каждые 30 секунд</p><div class="grid cols-3">${d.nodes.map(nodeCard).join('')}</div>`;
  app.querySelectorAll('[data-node]').forEach((el) => (el.onclick = () => (location.hash = '#/server/' + el.dataset.node)));
}

let nodeRange = '24h';

async function serverPage(name) {
  tabs('servers');
  const d = await api(`/api/nodes/${encodeURIComponent(name)}?range=${nodeRange}`);
  const st = d.state || {};
  const m = st.metrics || {};
  const xs = d.series.map((p) => p.t);
  const line = (key) => d.series.map((p) => p[key]);
  const cont = (st.containers || []).slice().sort((a, b) => (a.state === b.state ? a.name.localeCompare(b.name) : a.state === 'running' ? 1 : -1));
  app.innerHTML = `
    <div class="toolbar"><a href="#/servers" class="btn">← Серверы</a></div>
    <h1>${h(d.node.Title || d.node.Name)}</h1>
    <p class="sub">${h(d.node.IP || '')} · ${h(d.node.Provider || '')} ${h(d.node.Region || '')} · ${h(m.os || '')} · ${m.cpus || '—'} vCPU · работает ${m.uptime ? dur(Date.now() - m.uptime * 1000) : '—'} · агент ${h(st.version || '—')}, связь ${ago(st.last_seen ? Date.parse(st.last_seen) : 0)}</p>
    <div class="toolbar" id="range"></div>
    <div class="grid cols-2">
      <div class="card"><div class="card-head"><h2>Процессор</h2><span class="hint">сейчас ${pct(m.cpu, 0)}, load ${m.load ? m.load.map((x) => x.toFixed(2)).join(' / ') : '—'}</span></div><div id="cpu"></div></div>
      <div class="card"><div class="card-head"><h2>Память</h2><span class="hint">${m.mem_total ? bytes(m.mem_total - m.mem_avail) + ' из ' + bytes(m.mem_total) : ''}${m.swap_total ? ', swap ' + bytes(m.swap_total - m.swap_free) : ''}</span></div><div id="mem"></div></div>
      <div class="card"><div class="card-head"><h2>Диск</h2><span class="hint">${(m.disks || []).map((x) => `${h(x.mount)}: свободно ${bytes(x.free)} из ${bytes(x.total)}`).join(' · ')}</span></div><div id="disk"></div></div>
      <div class="card"><div class="card-head"><h2>Сеть</h2><span class="hint">байт в секунду</span></div><div id="net"></div></div>
    </div>
    <div class="card"><div class="card-head"><h2>Контейнеры</h2><span class="hint">${cont.filter((c) => c.state === 'running').length} из ${cont.length} работают</span></div>
      ${cont.length ? `<div class="table-scroll"><table><thead><tr><th>Имя</th><th>Образ</th><th>Состояние</th><th class="num">CPU</th><th class="num">Память</th><th class="num">Перезапуски</th></tr></thead><tbody>
      ${cont.map((c) => `<tr><td><span class="status ${c.state === 'running' ? (c.health === 'unhealthy' ? 'warning' : 'up') : 'down'}">${h(c.name)}</span></td><td class="small muted wrap">${h(c.image)}</td><td class="small">${h(c.status)}${c.health ? ' · ' + h(c.health) : ''}</td>
        <td class="num">${c.state === 'running' ? pct(c.cpu, 1) : '—'}</td><td class="num">${c.mem ? bytes(c.mem) : '—'}${c.mem_limit && c.mem_limit < (m.mem_total || Infinity) ? ' / ' + bytes(c.mem_limit) : ''}</td><td class="num">${c.restarts}</td></tr>`).join('')}
      </tbody></table></div>` : '<div class="empty">Docker не найден</div>'}</div>
    <div class="card"><div class="card-head"><h2>Проблемы сервера</h2></div>${d.incidents && d.incidents.length ? d.incidents.slice(0, 20).map((i) => incidentHtml(i, false)).join('') : '<div class="empty">Не было</div>'}</div>`;
  document.getElementById('range').appendChild(seg([['24h', '24 часа'], ['7d', '7 дней'], ['30d', '30 дней'], ['90d', '90 дней']], nodeRange, (v) => { nodeRange = v; render(); }));
  lineChart(document.getElementById('cpu'), { xs, series: [{ name: 'CPU', color: SERIES[0], values: line('cpu'), area: true }], yFmt: (v) => Math.round(v) + '%', refs: [{ value: 90, label: 'порог' }], height: 180 });
  lineChart(document.getElementById('mem'), { xs, series: [{ name: 'Память', color: SERIES[0], values: line('mem'), area: true }], yFmt: (v) => Math.round(v) + '%', refs: [{ value: 92, label: 'порог' }], height: 180 });
  lineChart(document.getElementById('disk'), { xs, series: [{ name: 'Диск', color: SERIES[0], values: line('disk'), area: true }], yFmt: (v) => Math.round(v) + '%', refs: [{ value: 85, label: 'порог' }], height: 180 });
  lineChart(document.getElementById('net'), { xs, series: [{ name: 'Входящий', color: SERIES[0], values: line('rx') }, { name: 'Исходящий', color: SERIES[1], values: line('tx') }], yFmt: (v) => bytes(v) + '/с', height: 180 });
}

async function seoPage() {
  tabs('seo');
  const d = await api('/api/seo');
  const sites = d.sites || [];
  const runs = d.runs || [];
  app.innerHTML = `<h1>SEO</h1><p class="sub">Обход robots.txt, sitemap и страниц раз в 6 часов. Проверяем коды ответа, noindex, canonical, title и description, дубли, битые ссылки и то, что видят Googlebot и YandexBot.</p>
    <div class="toolbar"><button class="btn primary" id="seo-run">Обойти все сайты сейчас</button><span class="small muted" id="seo-out"></span></div>
    <div class="grid cols-2">${sites.map((s) => `
      <div class="card link" data-site="${h(s.id)}" style="cursor:pointer">
        <div class="card-head"><h2>${h(s.name)}</h2><span class="hint">${s.at ? ago(s.at) : 'ещё не обходил'}${s.running ? ' · идёт обход…' : ''}</span></div>
        ${s.at ? `<div class="hero"><div class="big">${s.score}</div><div><div>из 100</div><div class="small muted">sitemap ${num(s.sitemap)} · проверено ${s.pages} · 200: ${s.ok}</div>
          <div class="small">ошибок <b>${s.counts?.error || 0}</b> · предупреждений <b>${s.counts?.warning || 0}</b> · мелочей ${s.counts?.notice || 0}</div></div></div>
        <ul class="issues-list" style="margin-top:10px">${(s.issues || []).map((i) => `<li><span class="sev ${i.severity}">${sevText[i.severity] || i.severity}</span><span>${h(i.text)}</span></li>`).join('')}
        ${(s.bots || []).map((b) => `<li><span class="status ${b.same ? 'ok' : 'warning'}">${h(b.agent)}</span><span class="small muted">HTTP ${b.status} · ${ms(b.ms)}</span></li>`).join('')}</ul>` : ''}
      </div>`).join('')}</div>
    <div class="card"><div class="card-head"><h2>Оценка по времени</h2></div><div id="score"></div></div>
    <div class="card"><div class="card-head"><h2>Адресов в sitemap</h2><span class="hint">резкое падение — повод проверить генерацию sitemap</span></div><div id="sitemap"></div></div>
    ${searchBlock(d.search)}
    <div class="card"><div class="card-head"><h2>Журнал изменений</h2><span class="hint">title, description, canonical, h1, noindex, код ответа, robots.txt</span></div>${eventsTable(d.events)}</div>`;
  const byTime = [...new Set(runs.map((r) => r.t))].sort((a, b) => a - b);
  if (byTime.length > 1) {
    const ids = sites.map((s) => s.id);
    const xs = byTime;
    const val = (site, t, key) => { const r = runs.find((x) => x.site === site && x.t === t); return r ? r[key] : null; };
    const fill = (site, key) => { let lastV = null; return xs.map((t) => { const v = val(site, t, key); if (v != null) lastV = v; return lastV; }); };
    lineChart(document.getElementById('score'), { xs, series: ids.map((id, i) => ({ name: sites[i].name, color: SERIES[i], values: fill(id, 'score') })), yFmt: (v) => Math.round(v), height: 200 });
    lineChart(document.getElementById('sitemap'), { xs, series: ids.map((id, i) => ({ name: sites[i].name, color: SERIES[i], values: fill(id, 'sitemap') })), yFmt: (v) => num(v), height: 200 });
  } else {
    document.getElementById('score').innerHTML = '<div class="empty">График появится после второго обхода</div>';
    document.getElementById('sitemap').innerHTML = '<div class="empty">График появится после второго обхода</div>';
  }
  app.querySelectorAll('[data-site]').forEach((el) => (el.onclick = () => (location.hash = '#/seo/' + el.dataset.site)));
  document.getElementById('seo-run').onclick = async (e) => {
    e.target.disabled = true;
    await action({ type: 'seo' });
    document.getElementById('seo-out').textContent = 'Обход запущен, это займёт несколько минут. Итог придёт и в Telegram, если найдутся ошибки.';
  };
}

function searchBlock(search) {
  if (!search) return '';
  const rows = search.rows || [];
  const wm = rows.filter((r) => r.source === 'webmaster' && r.metric === 'searchable');
  if (!search.yandex && !search.psi) {
    return `<div class="card"><div class="card-head"><h2>Поисковые системы</h2></div><div class="small muted">Яндекс.Вебмастер, Метрика и PageSpeed подключаются токенами в конфиге: <span class="mono">search.yandex_token</span>, <span class="mono">search.psi_key</span>. Без них Дозор смотрит на сайт глазами робота сам.</div></div>`;
  }
  const latest = {};
  for (const r of wm) latest[r.site] = r;
  return `<div class="card"><div class="card-head"><h2>Яндекс.Вебмастер</h2></div>${Object.values(latest).length ? `<table><thead><tr><th>Сайт</th><th class="num">В поиске</th><th class="num">Исключено</th><th class="num">ИКС</th></tr></thead><tbody>
    ${Object.values(latest).map((r) => { const ex = rows.find((x) => x.source === 'webmaster' && x.site === r.site && x.metric === 'excluded' && x.day === r.day); const sqi = rows.find((x) => x.source === 'webmaster' && x.site === r.site && x.metric === 'sqi' && x.day === r.day); return `<tr><td>${h(r.site)}</td><td class="num">${num(r.value)}</td><td class="num">${num(ex?.value)}</td><td class="num">${num(sqi?.value)}</td></tr>`; }).join('')}</tbody></table>` : '<div class="empty">Данных пока нет</div>'}</div>`;
}

function eventsTable(events) {
  if (!events || !events.length) return '<div class="empty">Изменений пока не было</div>';
  return `<div class="table-scroll"><table><thead><tr><th>Когда</th><th>Страница</th><th>Что</th><th>Было</th><th>Стало</th></tr></thead><tbody>
    ${events.map((e) => `<tr><td class="nowrap small">${when(e.t)}</td><td class="small wrap"><a href="${h(e.url)}" target="_blank" rel="noopener">${h(e.url.replace(/^https?:\/\//, ''))}</a></td><td class="small">${h(e.field)}</td>
    <td class="small wrap muted">${h(trimText(e.old, 120))}</td><td class="small wrap">${h(trimText(e.new, 120))}</td></tr>`).join('')}</tbody></table></div>`;
}

function trimText(s, n) { s = String(s || ''); return s.length > n ? s.slice(0, n) + '…' : s; }

let seoFilter = 'issues';

async function seoSite(id) {
  tabs('seo');
  const d = await api(`/api/seo/${encodeURIComponent(id)}`);
  const s = d.summary;
  const rank = { critical: 0, error: 1, warning: 2, notice: 3 };
  const worst = (p) => Math.min(...(p.issues || []).map((i) => rank[i.severity] ?? 9), 9);
  let pages = (d.pages || []).slice().sort((a, b) => worst(a) - worst(b) || a.url.localeCompare(b.url));
  if (seoFilter === 'issues') pages = pages.filter((p) => worst(p) <= 2);
  app.innerHTML = `
    <div class="toolbar"><a href="#/seo" class="btn">← SEO</a></div>
    <h1>${h(d.site.Name)}</h1><p class="sub"><a href="${h(d.site.URL)}" target="_blank" rel="noopener">${h(d.site.URL)}</a> · обход ${s.at ? ago(s.at) : '—'}, длился ${ms(s.duration_ms)}</p>
    <div class="tiles">
      <div class="tile"><div class="label">Оценка</div><div class="value">${s.score ?? '—'}</div><div class="delta">из 100</div></div>
      <div class="tile"><div class="label">Адресов в sitemap</div><div class="value">${num(s.sitemap)}</div><div class="delta">${(s.sitemaps || []).length} файлов sitemap</div></div>
      <div class="tile"><div class="label">Ошибки</div><div class="value">${s.counts?.error || 0}</div><div class="delta">предупреждений ${s.counts?.warning || 0}</div></div>
      <div class="tile"><div class="label">Битые ссылки</div><div class="value">${(s.broken || []).length}</div><div class="delta">внутренние, вне sitemap</div></div>
    </div>
    <div class="card"><div class="card-head"><h2>Страницы</h2><div id="flt"></div></div>
      <div class="table-scroll"><table><thead><tr><th>Адрес</th><th class="num">Код</th><th>Title</th><th class="num">Ответ</th><th>Проблемы</th></tr></thead><tbody>
      ${pages.map((p) => `<tr><td class="small wrap"><a href="${h(p.url)}" target="_blank" rel="noopener">${h(p.url.replace(/^https?:\/\/[^/]+/, '') || '/')}</a>${p.in_sitemap ? '' : ' <span class="muted">(не в sitemap)</span>'}</td>
        <td class="num">${p.status || '—'}</td><td class="small wrap">${h(trimText(p.title, 80))}</td><td class="num">${ms(p.ttfb)}</td>
        <td class="small">${(p.issues || []).map((i) => `<div><span class="sev ${i.severity}">${sevText[i.severity] || i.severity}</span> ${h(i.text)}</div>`).join('') || '<span class="status ok">ок</span>'}</td></tr>`).join('') || '<tr><td colspan="5" class="empty">Проблемных страниц нет</td></tr>'}
      </tbody></table></div></div>
    ${(s.broken || []).length ? `<div class="card"><div class="card-head"><h2>Битые ссылки</h2></div><table><thead><tr><th>Ссылка</th><th class="num">Код</th><th>Где стоит</th></tr></thead><tbody>
      ${s.broken.map((b) => `<tr><td class="small wrap">${h(b.url)}</td><td class="num">${b.status || h(b.err)}</td><td class="small wrap muted">${h(b.from)}</td></tr>`).join('')}</tbody></table></div>` : ''}
    <div class="card"><div class="card-head"><h2>Что видят роботы</h2></div><table><thead><tr><th>Кто</th><th class="num">Код</th><th>Title</th><th class="num">Время</th></tr></thead><tbody>
      ${(s.bots || []).map((b) => `<tr><td><span class="status ${b.same ? 'ok' : 'warning'}">${h(b.agent)}</span></td><td class="num">${b.status || '—'}</td><td class="small">${h(b.title || b.err)}</td><td class="num">${ms(b.ms)}</td></tr>`).join('')}</tbody></table></div>
    <div class="card"><div class="card-head"><h2>Журнал изменений</h2></div>${eventsTable(d.events)}</div>
    <div class="card"><details><summary>robots.txt</summary><pre class="robots">${h(d.robots || 'нет')}</pre></details></div>`;
  document.getElementById('flt').appendChild(seg([['issues', 'С проблемами'], ['all', 'Все']], seoFilter, (v) => { seoFilter = v; render(); }));
}

let trafficSite = '';
let trafficDays = 30;

function vital(v, good, poor, fmt) {
  if (!v) return '<span class="muted">—</span>';
  const cls = v <= good ? 'good' : v <= poor ? 'warning' : 'critical';
  const label = { good: 'хорошо', warning: 'средне', critical: 'плохо' }[cls];
  return `<span class="vital ${cls}" title="${label}">${fmt(v)}</span>`;
}

async function traffic() {
  tabs('traffic');
  const d = await api(`/api/traffic?site=${encodeURIComponent(trafficSite)}&days=${trafficDays}`);
  if (!d.configured) {
    app.innerHTML = '<h1>Трафик</h1><div class="card empty">Подключение к Umami не настроено (rum.dsn)</div>';
    return;
  }
  trafficSite = d.site;
  const top = d.top || [];
  const keys = [...top.map((c, i) => ({ key: c.code, name: c.name, color: SERIES[i] })), { key: 'other', name: 'Остальные', color: '--series-other' }];
  const rows = (d.daily || []).map((x) => { const r = {}; for (const k of keys) r[k.key] = x.countries[k.key] || 0; return r; });
  const labels = (d.daily || []).map((x) => new Date(x.day).toLocaleDateString('ru-RU', { day: '2-digit', month: '2-digit' }));
  const cur = (d.sites || []).find((x) => x.site === d.site);
  const chg = (w) => (w && w.baseline ? `<span class="delta ${w.change < 0 ? 'down' : 'up'}">${w.change > 0 ? '+' : ''}${w.change.toFixed(0)}% к обычному (${num(w.baseline)})</span>` : '<span class="delta">нет базы для сравнения</span>');
  app.innerHTML = `<h1>Трафик и реальные пользователи</h1><p class="sub">Данные Umami: сессии, Web Vitals (75-й перцентиль) и JS-ошибки по странам. «Обычно» — медиана тех же суток за 7 предыдущих дней.</p>
    <div class="toolbar"><select id="site">${(d.sites || []).map((x) => `<option ${x.site === d.site ? 'selected' : ''}>${h(x.site)}</option>`).join('')}</select><span id="days"></span></div>
    <div class="tiles">
      <div class="tile"><div class="label">Сессий за сутки</div><div class="value">${num(cur?.day.current)}</div>${chg(cur?.day)}</div>
      <div class="tile"><div class="label">Из России за сутки</div><div class="value">${num(cur?.ru.current)}</div>${chg(cur?.ru)}</div>
      <div class="tile"><div class="label">JS-ошибок за сутки</div><div class="value">${num(cur?.errors.current)}</div><span class="delta">обычно ${num(cur?.errors.baseline)}</span></div>
    </div>
    <div class="card"><div class="card-head"><h2>Сессии по дням и странам</h2></div><div id="daily"></div></div>
    <div class="card"><div class="card-head"><h2>Страны за ${trafficDays} дней</h2><span class="hint">LCP ≤ 2,5 с, INP ≤ 200 мс, CLS ≤ 0,1, TTFB ≤ 800 мс — хорошо</span></div>
      <div class="table-scroll"><table><thead><tr><th>Страна</th><th class="num">Сессии</th><th class="num">Сутки к обычному</th><th class="num">LCP</th><th class="num">INP</th><th class="num">CLS</th><th class="num">TTFB</th><th class="num">Замеров</th><th class="num">Ошибки</th></tr></thead><tbody>
      ${(d.countries || []).map((c) => `<tr><td>${h(c.name)}</td><td class="num">${num(c.sessions)}</td><td class="num">${c.baseline ? `<span class="${c.change <= -50 ? 'sev error' : ''}">${c.change > 0 ? '+' : ''}${c.change.toFixed(0)}%</span>` : '—'}</td>
        <td class="num">${vital(c.lcp, 2500, 4000, ms)}</td><td class="num">${vital(c.inp, 200, 500, ms)}</td><td class="num">${vital(c.cls, 0.1, 0.25, (v) => v.toFixed(2))}</td><td class="num">${vital(c.ttfb, 800, 1800, ms)}</td><td class="num">${num(c.vitals)}</td><td class="num">${num(c.errors)}</td></tr>`).join('')}
      </tbody></table></div></div>
    <div class="card"><div class="card-head"><h2>Все сайты за сутки</h2></div><table><thead><tr><th>Сайт</th><th class="num">Сессии</th><th class="num">К обычному</th><th class="num">Из РФ</th><th class="num">К обычному</th><th class="num">JS-ошибки</th></tr></thead><tbody>
      ${(d.sites || []).map((x) => `<tr><td>${h(x.site)}</td><td class="num">${num(x.day.current)}</td><td class="num">${x.day.baseline ? x.day.change.toFixed(0) + '%' : '—'}</td><td class="num">${num(x.ru.current)}</td><td class="num">${x.ru.baseline ? x.ru.change.toFixed(0) + '%' : '—'}</td><td class="num">${num(x.errors.current)}</td></tr>`).join('')}
    </tbody></table></div>`;
  stackedBars(document.getElementById('daily'), { labels, keys, rows, yFmt: num, height: 240, labelFmt: (i) => new Date(d.daily[i].day).toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', weekday: 'short' }) });
  document.getElementById('site').onchange = (e) => { trafficSite = e.target.value; render(); };
  document.getElementById('days').appendChild(seg([[7, '7 дней'], [30, '30 дней'], [90, '90 дней']], trafficDays, (v) => { trafficDays = v; render(); }));
}

let incFilter = 'open';

async function incidents() {
  tabs('incidents');
  const d = await api('/api/incidents');
  let list = d.incidents || [];
  if (incFilter === 'open') list = list.filter((i) => !i.resolved);
  app.innerHTML = `<h1>Проблемы</h1><p class="sub">Всё, о чём Дозор писал в Telegram. Заглушить можно кнопкой здесь, под алертом или командой /mute.</p>
    <div class="toolbar" id="flt"></div>
    ${(d.mutes || []).length ? `<div class="card"><div class="card-head"><h2>Заглушено</h2></div>${d.mutes.map((m) => `<div class="incident"><div class="body"><span class="mono">${h(m.pattern)}</span> <span class="small muted">до ${when(m.until)} · ${h(m.reason)}</span></div><div class="actions"><button class="btn" data-act="unmute" data-key="${h(m.pattern)}">Снять</button></div></div>`).join('')}</div>` : ''}
    <div class="card">${list.length ? list.map((i) => incidentHtml(i)).join('') : `<div class="empty">${incFilter === 'open' ? 'Открытых проблем нет' : 'Проблем ещё не было'}</div>`}</div>`;
  document.getElementById('flt').appendChild(seg([['open', 'Открытые'], ['all', 'Все за год']], incFilter, (v) => { incFilter = v; render(); }));
  bindIncidentActions(app, render);
}

async function infra() {
  tabs('infra');
  const d = await api('/api/infra');
  const now = Date.now();
  const days = (t) => Math.floor((t - now) / 86400000);
  const certs = Object.entries(d.certs || {}).sort((a, b) => a[1] - b[1]);
  app.innerHTML = `<h1>DNS, домены, сертификаты, бэкапы</h1><p class="sub">DNS проверяется каждые 5 минут у авторитетных серверов и публичных резолверов, домены раз в 6 часов</p>
    <div class="grid cols-2">
      <div class="card"><div class="card-head"><h2>Домены</h2></div><table><thead><tr><th>Домен</th><th>Оплачен до</th><th class="num">Осталось</th><th>Регистратор</th></tr></thead><tbody>
        ${(d.domains || []).map((x) => `<tr><td>${h(x.name)}</td><td class="small">${x.expires ? new Date(x.expires).toLocaleDateString('ru-RU') : h(x.err || '—')}</td><td class="num"><span class="status ${x.expires ? (days(x.expires) < 7 ? 'critical' : days(x.expires) < 30 ? 'warning' : 'ok') : 'unknown'}">${x.expires ? days(x.expires) + ' дн' : '—'}</span></td><td class="small muted">${h(x.registrar)}</td></tr>`).join('')}
      </tbody></table></div>
      <div class="card"><div class="card-head"><h2>Сертификаты</h2><span class="hint">по последним замерам</span></div><table><thead><tr><th>Хост</th><th class="num">Осталось</th></tr></thead><tbody>
        ${certs.map(([host, dd]) => `<tr><td>${h(host)}</td><td class="num"><span class="status ${dd < 5 ? 'critical' : dd < 14 ? 'warning' : 'ok'}">${dd} дн</span></td></tr>`).join('')}
      </tbody></table></div>
      <div class="card"><div class="card-head"><h2>Бэкапы баз</h2></div><table><thead><tr><th>База</th><th>Последний</th><th class="num">Размер</th><th class="num">Всего</th></tr></thead><tbody>
        ${(d.backups || []).map((b) => `<tr><td>${h(b.db)}</td><td class="small">${b.last ? when(b.last) + ' · ' + ago(b.last) : '—'}</td><td class="num">${bytes(b.size)}</td><td class="num">${b.count}</td></tr>`).join('')}
      </tbody></table></div>
      <div class="card"><div class="card-head"><h2>Heartbeat</h2><span class="hint">фоновые задачи стучатся в /api/ping/&lt;id&gt;</span></div>${(d.beats || []).length ? `<table><tbody>${d.beats.map((b) => `<tr><td>${h(b.name)}</td><td class="small">${b.last ? ago(b.last) : 'ещё не было'}</td><td class="small muted">раз в ${b.period} мин</td></tr>`).join('')}</tbody></table>` : '<div class="empty">Не настроены</div>'}</div>
    </div>
    <div class="card"><div class="card-head"><h2>DNS</h2></div><div class="table-scroll"><table><thead><tr><th>Имя</th><th>Тип</th><th>Кто ответил</th><th>Ответ</th><th>Проверено</th></tr></thead><tbody>
      ${(d.dns || []).map((x) => `<tr><td>${h(x.name)}</td><td>${h(x.type)}</td><td class="small">${h(x.source)}</td><td><span class="status ${x.ok ? 'ok' : 'warning'}"><span class="mono">${h(x.answer)}</span></span></td><td class="small muted">${ago(x.checked)}</td></tr>`).join('')}
    </tbody></table></div></div>`;
}

const routes = [
  [/^#?\/?$/, overview, true],
  [/^#\/check\/(.+)$/, checkPage, true],
  [/^#\/servers$/, servers, true],
  [/^#\/server\/(.+)$/, serverPage, true],
  [/^#\/seo$/, seoPage, false],
  [/^#\/seo\/(.+)$/, seoSite, false],
  [/^#\/traffic$/, traffic, false],
  [/^#\/visits$/, visits, true],
  [/^#\/incidents$/, incidents, true],
  [/^#\/infra$/, infra, false],
];

async function render() {
  hideTip();
  clearTimeout(timer);
  const hash = location.hash || '#/';
  const changed = hash !== current;
  current = hash;
  for (const [re, fn, live] of routes) {
    const m = hash.match(re);
    if (!m) continue;
    try {
      if (changed) app.innerHTML = '<div class="empty">Загружаю…</div>';
      const y = window.scrollY;
      await fn(decodeURIComponent(m[1] || ''));
      if (!changed) window.scrollTo(0, y);
      setUpdated();
      if (live) timer = setTimeout(render, 30000);
    } catch (e) {
      if (e.login) loginScreen();
      else app.innerHTML = `<div class="card">Ошибка: ${h(e.message)}</div>`;
    }
    return;
  }
  location.hash = '#/';
}

window.addEventListener('hashchange', render);
let resizeTimer;
window.addEventListener('resize', () => { clearTimeout(resizeTimer); resizeTimer = setTimeout(render, 250); });
render();
