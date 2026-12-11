const NS = 'http://www.w3.org/2000/svg';

export const SERIES = ['--series-1', '--series-2', '--series-3', '--series-4', '--series-5', '--series-6', '--series-7', '--series-8'];

function svg(tag, attrs = {}, parent) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  if (parent) parent.appendChild(el);
  return el;
}

function niceStep(v) {
  if (v <= 0) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

function niceMax(v) {
  const step = niceStep(Math.max(v, 1e-9) / 4);
  return Math.max(step, Math.ceil(v / step) * step);
}

function ticks(max) {
  const step = niceStep(max / 4);
  const out = [];
  for (let v = 0; v <= max + step / 1000; v += step) out.push(v);
  return out;
}

const tip = (() => {
  let el;
  return {
    show(html, x, y) {
      if (!el) {
        el = document.createElement('div');
        el.className = 'viz-tip';
        document.body.appendChild(el);
      }
      el.innerHTML = html;
      el.style.display = 'block';
      const r = el.getBoundingClientRect();
      let left = x + 14;
      if (left + r.width > window.innerWidth - 8) left = x - r.width - 14;
      let top = y - r.height / 2;
      top = Math.max(8, Math.min(top, window.innerHeight - r.height - 8));
      el.style.left = left + 'px';
      el.style.top = top + 'px';
    },
    hide() { if (el) el.style.display = 'none'; },
  };
})();

export function hideTip() { tip.hide(); }

export function fmtTime(t, span) {
  const d = new Date(t);
  if (span > 3 * 86400000) return d.toLocaleDateString('ru-RU', { day: '2-digit', month: '2-digit' });
  return d.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
}

function fmtFull(t) {
  return new Date(t).toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
}

function legend(container, series) {
  if (series.length < 2) return;
  const lg = document.createElement('div');
  lg.className = 'viz-legend';
  for (const s of series) {
    const item = document.createElement('span');
    item.className = 'viz-legend-item';
    item.innerHTML = `<i style="background:var(${s.color})"></i>${escapeHtml(s.name)}`;
    lg.appendChild(item);
  }
  container.appendChild(lg);
}

export function escapeHtml(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

function frame(container, height, yMax, yFmt, xs, span) {
  container.innerHTML = '';
  container.classList.add('viz');
  const width = Math.max(280, container.clientWidth || 600);
  const m = { l: 52, r: 12, t: 10, b: 24 };
  const root = svg('svg', { width, height, viewBox: `0 0 ${width} ${height}`, role: 'img' });
  const plot = { x: m.l, y: m.t, w: width - m.l - m.r, h: height - m.t - m.b };
  for (const v of ticks(yMax)) {
    const y = plot.y + plot.h - (v / yMax) * plot.h;
    svg('line', { x1: plot.x, x2: plot.x + plot.w, y1: y, y2: y, class: v === 0 ? 'viz-base' : 'viz-grid' }, root);
    const t = svg('text', { x: plot.x - 8, y: y + 4, 'text-anchor': 'end', class: 'viz-tick' }, root);
    t.textContent = yFmt(v);
  }
  if (xs.length) {
    const count = Math.min(6, xs.length);
    for (let i = 0; i < count; i++) {
      const idx = Math.round((i * (xs.length - 1)) / Math.max(1, count - 1));
      const x = plot.x + (idx / Math.max(1, xs.length - 1)) * plot.w;
      const t = svg('text', { x, y: height - 6, 'text-anchor': i === 0 ? 'start' : i === count - 1 ? 'end' : 'middle', class: 'viz-tick' }, root);
      t.textContent = fmtTime(xs[idx], span);
    }
  }
  container.appendChild(root);
  return { root, plot, width };
}

export function lineChart(container, { xs, series, height = 220, yFmt = (v) => Math.round(v), yMin = 0, refs = [], fails = null, valueFmt }) {
  const vf = valueFmt || yFmt;
  let max = yMin;
  for (const s of series) for (const v of s.values) if (v != null && v > max) max = v;
  refs = refs.filter((r) => r.value <= max * 2.5);
  for (const r of refs) if (r.value > max) max = r.value;
  const yMax = niceMax(max * 1.08);
  const span = xs.length > 1 ? xs[xs.length - 1] - xs[0] : 0;
  const { root, plot } = frame(container, height, yMax, yFmt, xs, span);
  const X = (i) => plot.x + (i / Math.max(1, xs.length - 1)) * plot.w;
  const Y = (v) => plot.y + plot.h - (v / yMax) * plot.h;
  if (fails) {
    fails.forEach((f, i) => {
      if (!f) return;
      const w = Math.max(2, plot.w / xs.length);
      svg('rect', { x: X(i) - w / 2, y: plot.y, width: w, height: plot.h, class: 'viz-fail' }, root);
    });
  }
  for (const r of refs) {
    const y = Y(r.value);
    svg('line', { x1: plot.x, x2: plot.x + plot.w, y1: y, y2: y, class: 'viz-ref' }, root);
    const t = svg('text', { x: plot.x + plot.w - 4, y: y - 5, 'text-anchor': 'end', class: 'viz-ref-label' }, root);
    t.textContent = `${r.label} ${yFmt(r.value)}`;
  }
  for (const s of series) {
    let d = '';
    let pen = false;
    s.values.forEach((v, i) => {
      if (v == null) { pen = false; return; }
      d += `${pen ? 'L' : 'M'}${X(i).toFixed(1)},${Y(v).toFixed(1)}`;
      pen = true;
    });
    if (s.area) {
      const first = s.values.findIndex((v) => v != null);
      let last = -1;
      s.values.forEach((v, i) => { if (v != null) last = i; });
      if (first >= 0 && d) svg('path', { d: `${d}L${X(last)},${Y(0)}L${X(first)},${Y(0)}Z`, fill: `var(${s.color})`, 'fill-opacity': 0.1, stroke: 'none' }, root);
    }
    svg('path', { d, fill: 'none', stroke: `var(${s.color})`, 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }, root);
    let lastIdx = -1;
    s.values.forEach((v, i) => { if (v != null) lastIdx = i; });
    if (lastIdx >= 0) svg('circle', { cx: X(lastIdx), cy: Y(s.values[lastIdx]), r: 4, fill: `var(${s.color})`, class: 'viz-dot' }, root);
  }
  const cross = svg('line', { y1: plot.y, y2: plot.y + plot.h, class: 'viz-cross', visibility: 'hidden' }, root);
  const dots = series.map((s) => svg('circle', { r: 4, fill: `var(${s.color})`, class: 'viz-dot', visibility: 'hidden' }, root));
  const hit = svg('rect', { x: plot.x, y: plot.y, width: plot.w, height: plot.h, fill: 'transparent' }, root);
  const move = (ev) => {
    const box = root.getBoundingClientRect();
    const px = ev.clientX - box.left;
    const i = Math.max(0, Math.min(xs.length - 1, Math.round(((px - plot.x) / plot.w) * (xs.length - 1))));
    cross.setAttribute('x1', X(i));
    cross.setAttribute('x2', X(i));
    cross.setAttribute('visibility', 'visible');
    let rows = '';
    series.forEach((s, k) => {
      const v = s.values[i];
      if (v == null) { dots[k].setAttribute('visibility', 'hidden'); return; }
      dots[k].setAttribute('cx', X(i));
      dots[k].setAttribute('cy', Y(v));
      dots[k].setAttribute('visibility', 'visible');
      rows += `<div class="tip-row"><i style="background:var(${s.color})"></i><span>${escapeHtml(s.name)}</span><b>${vf(v)}</b></div>`;
    });
    if (fails && fails[i]) rows += `<div class="tip-row tip-bad">Неудачных замеров: ${fails[i]}</div>`;
    tip.show(`<div class="tip-title">${fmtFull(xs[i])}</div>${rows || '<div class="tip-row">нет данных</div>'}`, ev.clientX, ev.clientY);
  };
  hit.addEventListener('pointermove', move);
  hit.addEventListener('pointerleave', () => {
    tip.hide();
    cross.setAttribute('visibility', 'hidden');
    dots.forEach((d) => d.setAttribute('visibility', 'hidden'));
  });
  legend(container, series);
}

export function stackedBars(container, { xs, labels, keys, rows, height = 220, yFmt = (v) => Math.round(v), labelFmt }) {
  let max = 0;
  rows.forEach((r) => {
    let sum = 0;
    for (const k of keys) sum += r[k.key] || 0;
    if (sum > max) max = sum;
  });
  const yMax = niceMax(max * 1.05);
  const span = xs && xs.length > 1 ? xs[xs.length - 1] - xs[0] : 0;
  container.innerHTML = '';
  container.classList.add('viz');
  const width = Math.max(280, container.clientWidth || 600);
  const m = { l: 52, r: 12, t: 10, b: 24 };
  const root = svg('svg', { width, height, viewBox: `0 0 ${width} ${height}` });
  const plot = { x: m.l, y: m.t, w: width - m.l - m.r, h: height - m.t - m.b };
  for (const v of ticks(yMax)) {
    const y = plot.y + plot.h - (v / yMax) * plot.h;
    svg('line', { x1: plot.x, x2: plot.x + plot.w, y1: y, y2: y, class: v === 0 ? 'viz-base' : 'viz-grid' }, root);
    svg('text', { x: plot.x - 8, y: y + 4, 'text-anchor': 'end', class: 'viz-tick' }, root).textContent = yFmt(v);
  }
  const n = rows.length;
  const band = plot.w / Math.max(1, n);
  const bw = Math.max(2, Math.min(24, band - 2));
  const Y = (v) => (v / yMax) * plot.h;
  const every = Math.max(1, Math.ceil(n / 7));
  rows.forEach((r, i) => {
    const cx = plot.x + band * i + band / 2;
    let base = plot.y + plot.h;
    const visible = keys.filter((k) => (r[k.key] || 0) > 0);
    visible.forEach((k, j) => {
      const h = Y(r[k.key]);
      const top = j === visible.length - 1;
      const gap = j > 0 ? 2 : 0;
      const hh = Math.max(0, h - gap);
      if (hh <= 0) { base -= h; return; }
      const x = cx - bw / 2;
      const y = base - h;
      if (top && hh > 4) {
        const rr = Math.min(4, bw / 2);
        svg('path', { d: `M${x},${y + hh}V${y + rr}Q${x},${y} ${x + rr},${y}H${x + bw - rr}Q${x + bw},${y} ${x + bw},${y + rr}V${y + hh}Z`, fill: `var(${k.color})` }, root);
      } else {
        svg('rect', { x, y, width: bw, height: hh, fill: `var(${k.color})` }, root);
      }
      base -= h;
    });
    if (i % every === 0 || i === n - 1) {
      const lbl = labels ? labels[i] : fmtTime(xs[i], span);
      svg('text', { x: cx, y: height - 6, 'text-anchor': 'middle', class: 'viz-tick' }, root).textContent = lbl;
    }
    const hit = svg('rect', { x: plot.x + band * i, y: plot.y, width: band, height: plot.h, fill: 'transparent' }, root);
    hit.addEventListener('pointermove', (ev) => {
      let rowsHtml = '';
      let sum = 0;
      for (const k of [...keys].reverse()) {
        const v = r[k.key] || 0;
        sum += v;
        rowsHtml += `<div class="tip-row"><i style="background:var(${k.color})"></i><span>${escapeHtml(k.name)}</span><b>${yFmt(v)}</b></div>`;
      }
      if (keys.length > 1) rowsHtml += `<div class="tip-row tip-sum"><span>Всего</span><b>${yFmt(sum)}</b></div>`;
      const title = labelFmt ? labelFmt(i) : labels ? labels[i] : fmtFull(xs[i]);
      tip.show(`<div class="tip-title">${escapeHtml(title)}</div>${rowsHtml}`, ev.clientX, ev.clientY);
    });
    hit.addEventListener('pointerleave', () => tip.hide());
  });
  container.appendChild(root);
  legend(container, keys);
}

export function uptimeStrip(container, days) {
  container.innerHTML = '';
  container.classList.add('strip');
  for (const d of days) {
    const b = document.createElement('span');
    let cls = 'nodata';
    if (!d.no_data) cls = d.uptime >= 99.9 ? 'good' : d.uptime >= 99 ? 'warning' : 'critical';
    b.className = 'strip-bar ' + cls;
    b.addEventListener('pointermove', (ev) => {
      const date = new Date(d.day).toLocaleDateString('ru-RU', { day: 'numeric', month: 'long' });
      const body = d.no_data ? 'нет данных' : d.down_min > 0 ? `доступность ${d.uptime.toFixed(2)}%, простой ${Math.round(d.down_min)} мин` : 'без простоев';
      tip.show(`<div class="tip-title">${date}</div><div class="tip-row">${body}</div>`, ev.clientX, ev.clientY);
    });
    b.addEventListener('pointerleave', () => tip.hide());
    container.appendChild(b);
  }
}

export function sparkline(values, { width = 96, height = 24 } = {}) {
  const vals = values || [];
  const max = Math.max(1, ...vals.filter((v) => v > 0));
  const n = vals.length;
  let d = '';
  let pen = false;
  vals.forEach((v, i) => {
    if (!v) { pen = false; return; }
    const x = (i / Math.max(1, n - 1)) * (width - 4) + 2;
    const y = height - 3 - (v / max) * (height - 6);
    d += `${pen ? 'L' : 'M'}${x.toFixed(1)},${y.toFixed(1)}`;
    pen = true;
  });
  return `<svg class="spark" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" aria-hidden="true"><path d="${d}" fill="none" stroke="var(--series-1)" stroke-width="1.5" stroke-linejoin="round" stroke-linecap="round"/></svg>`;
}

export function meter(value, warn, crit) {
  const v = Math.max(0, Math.min(100, value || 0));
  const cls = v >= crit ? 'critical' : v >= warn ? 'warning' : 'ok';
  return `<span class="meter ${cls}"><span style="width:${v.toFixed(1)}%"></span></span>`;
}
