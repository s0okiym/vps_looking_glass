import {clock, format} from './views.js';

const NS = 'http://www.w3.org/2000/svg';
const svg = (tag, attrs = {}, label) => {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  if (label !== undefined) el.textContent = label;
  return el;
};

function ceiling(n, unit) {
  if (n <= 0) return unit === '%' ? 1 : 0.1;
  const factor = 10 ** Math.floor(Math.log10(n));
  const top = factor * ([1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10].find(v => v * factor >= n) ?? 10);
  return top;
}

// A gap in timestamps and a missing metric both break the path. Single samples
// get dots so a one-bucket capture is visible before a second point arrives.
function plot(root, id, points, metric, frame, fill) {
  const {x, y, bottom, step} = frame;
  const lines = [], areas = [], dots = [];
  let path = '', start, end, length = 0, previous;
  function flush() {
    if (length === 1) dots.push(svg('circle', {cx: start, cy: y(previous.m[metric.key]), r: 2.5}));
    if (length >= 2) {
      lines.push(path);
      if (fill) areas.push(path + 'L' + end + ',' + bottom + 'H' + start + 'Z');
    }
    length = 0;
    path = '';
  }
  for (const p of points) {
    const n = p.m[metric.key];
    if (!Number.isFinite(n)) {
      flush();
      continue
    }
    if (previous && p.t - previous.t > step * 1.6) flush();
    end = x(p.t).toFixed(2);
    if (!length) start = end;
    path += (length ? 'L' : 'M') + end + ',' + y(n).toFixed(2);
    previous = p;
    length++;
  }
  flush();

  const group = svg('g', {class: metric.color + ' series'});
  if (areas.length) {
    const gradient = svg('linearGradient', {id, x1: '0%', x2: '0%', y1: '0%', y2: '100%'});
    gradient.append(
        svg('stop', {offset: '0%', 'stop-color': 'currentColor', 'stop-opacity': 0.22}),
        svg('stop', {offset: '100%', 'stop-color': 'currentColor', 'stop-opacity': 0.01}));
    group.append(gradient, svg('path', {d: areas.join(''), fill: 'url(#' + id + ')'}));
  }
  if (lines.length)
    group.append(svg('path', {
      d: lines.join(''),
      fill: 'none',
      stroke: 'currentColor',
      'stroke-linecap': 'round',
      'stroke-linejoin': 'round',
      'stroke-width': 1.85
    }));
  if (dots.length) {
    const points = svg('g', {fill: 'currentColor'});
    points.append(...dots);
    group.append(points);
  }
  const latest = points.at(-1);
  if (latest && Number.isFinite(latest.m[metric.key]) && frame.end - latest.t <= step * 1.6) {
    group.append(svg('circle', {
      cx: x(latest.t), cy: y(latest.m[metric.key]), r: 3.2,
      stroke: 'var(--surface)', 'stroke-width': 1.3, fill: 'currentColor'
    }));
  }
  root.append(group);
}

export function spark(points, metric, id, frame) {
  const node = svg('svg', {class: 'spark', viewBox: '0 0 118 42', 'aria-hidden': 'true'});
  let min = Infinity, max = -Infinity;
  for (const p of points) {
    const value = p.m[metric.key];
    if (Number.isFinite(value)) {
      min = Math.min(min, value);
      max = Math.max(max, value);
    }
  }
  if (min === Infinity) return node;
  const base = Math.max(0, min - (max - min) * .3);
  const x = t => 4 + (t - frame.start) * 110 / frame.width;
  const y = v => max === min ? 25 : 35 - (v - base) / (max - base) * 30;
  plot(node, 'spark' + id, points, metric, {x, y, bottom: 40, step: frame.step, end: frame.start + frame.width}, true);
  return node;
}

function seriesChart(entry, id, points, frame, expanded) {
  const {series, unit, targetUnit} = entry.spec;
  // Preserve the time axis and gaps while excluding samples of other units.
  if (targetUnit) points = points.map(p => p.unit === targetUnit ? p : {t: p.t, m: {}});
  const host = entry.graph;
  const width = Math.max(220, host.clientWidth);
  const left = width < 390 ? 64 : 77;
  const right = width - 9;
  const height = host.clientHeight || 200;
  const top = 14, bottom = height - 33;
  let max = 0, available = 0;
  const counts = series.map(() => 0);
  for (const point of points) {
    for (let i = 0; i < series.length; i++) {
      const n = point.m[series[i].key];
      if (!Number.isFinite(n)) continue;
      max = Math.max(max, n);
      available++;
      counts[i]++;
    }
  }
  const cap = ceiling(max, unit);
  const x = t => left + (right - left) * (t - frame.start) / frame.width;
  const y = n => bottom - n / cap * (bottom - top);
  const root = svg('svg', {
    class: 'chart',
    viewBox: '0 0 ' + width + ' ' + height,
    role: 'img',
    tabindex: '0',
    'aria-label': entry.spec.title + '。使用左右方向键查看采样，按 Esc 返回最新值。'
  });
  const count = width < 360 ? 3 : width < 540 ? 4 : width > 850 ? 8 : 5;
  for (let i = 0; i <= 4; i++) {
    const value = cap * i / 4, label = format(value, unit, value > 1 ? 2 : 3);
    root.append(svg('line', {x1: left, x2: right, y1: y(value), y2: y(value), class: 'gridline'}));
    root.append(svg('text', {x: left - 9, y: y(value) + 4, 'text-anchor': 'end'}, label));
  }
  for (let i = 0; i < count; i++) {
    const t = frame.start + i * frame.width / (count - 1);
    const label =
        frame.width >= 172800 ? clock(t, true).slice(0, 5) : clock(t).slice(0, frame.width >= 300 ? 5 : 8);
    root.append(
        svg('text',
            {x: x(t),
             y: height - 8,
             'text-anchor': i === 0 ? 'start' :
                 i === count - 1    ? 'end' :
                                      'middle'},
            label));
  }
  if (available) {
    const bounds = {x, y, bottom, step: frame.step, end: frame.start + frame.width};
    series.forEach((s, i) => plot(root, (expanded ? 'zoom' : 'chart') + id + '-' + i, points, s, bounds, i === 0));
  } else {
    root.append(
        svg('text', {x: (left + right) / 2, y: height / 2 - 10, class: 'no-data', 'text-anchor': 'middle'},
            '所选时段暂无样本'));
  }
  const guides = svg('g', {'pointer-events': 'none'});
  root.append(guides);
  host.replaceChildren(root);

  function highlight(point) {
    guides.replaceChildren();
    const raw = point || points.at(-1);
    const p = targetUnit && raw?.unit !== targetUnit ? null : raw;
    series.forEach((s, i) => {
      entry.legend[i].textContent = format(p?.m[s.key], unit);
      entry.legend[i].parentNode.title = s.name + ' · ' + counts[i] + ' 个有效时间桶';
    });
    if (!point) {
      entry.label.textContent = Math.max(...counts) + ' / ' + points.length + ' 桶';
      entry.label.title = '有效时间桶最多的曲线 / 收到的时间桶';
      return;
    }
    entry.label.textContent = clock(point.t, frame.width >= 86400);
    entry.label.title = '本地时间';
    const cx = x(point.t);
    guides.append(svg('line', {x1: cx, x2: cx, y1: top, y2: bottom, class: 'cursor-line'}));
    for (const s of series) {
      const v = p?.m[s.key];
      if (Number.isFinite(v))
        guides.append(svg('circle', {
          cx,
          cy: y(v),
          r: 3.6,
          class: s.color,
          fill: 'currentColor',
          stroke: 'var(--surface)',
          'stroke-width': 1.4
        }));
    }
  }
  return {
    root,
    highlight,
    position(ev) {
      const box = root.getBoundingClientRect();
      const portion = ((ev.clientX - box.left) * width / box.width - left) / (right - left);
      return frame.start + Math.max(0, Math.min(1, portion)) * frame.width;
    }
  };
}

export function timeFrame(points, seconds, step, now) {
  const end = Math.max(points.at(-1)?.t || 0, now);
  const start = Math.min(end - Math.min(seconds, Math.max(30, step * 5)), points[0]?.t ?? end - seconds);
  return {start, width: Math.max(end - start, 1), step};
}

// All panels on screen share the same cursor. Keep this isolated from data
// fetching so moving a pointer never re-renders paths or issues requests.
export function linkCharts(entries, points, frame, expanded = false) {
  const charts = entries.map((entry, i) => seriesChart(entry, i, points, frame, expanded));
  let index = null;
  function move(i) {
    index = i;
    charts.forEach(c => c.highlight(points[i]));
  }
  function hover(t) {
    if (!points.length) return;
    let lo = 0, hi = points.length - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (points[mid].t < t)
        lo = mid + 1;
      else
        hi = mid;
    }
    if (lo > 0 && t - points[lo - 1].t < points[lo].t - t) lo--;
    if (Math.abs(t - points[lo].t) > frame.step * 1.25) {
      // Timestamp is inside a data gap. Do not snap to a distant point.
      index = null;
      charts.forEach(c => c.highlight({t, m: {}}));
    } else if (index !== lo)
      move(lo);
  }
  for (const c of charts) {
    c.root.onpointermove = e => hover(c.position(e));
    c.root.onpointerdown = e => hover(c.position(e));
    c.root.onpointerleave = () => move(null);
    c.root.onblur = () => move(null);
    c.root.onkeydown = e => {
      if (!points.length) return;
      if (e.key === 'Escape') move(null);
      if (!['ArrowLeft', 'ArrowRight'].includes(e.key)) return;
      e.preventDefault();
      move(Math.max(
          0, Math.min(points.length - 1, (index ?? points.length - 1) + (e.key === 'ArrowRight' ? 1 : -1))));
    };
  }
  move(null);
}
