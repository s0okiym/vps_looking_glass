import {linkCharts, spark, timeFrame} from './charts.js';
import {clock, format, formatted, links, pages, ranges, services, unitFor, view} from './views.js';

const $ = id => document.getElementById(id);
const icons = {
  book: 'M12 6c-3-2-6-2-10-2v15c4 0 7 0 10 2 3-2 6-2 10-2V4c-4 0-7 0-10 2v15',
  server: 'M3 4h18v6H3z M3 14h18v6H3z M6 7h1M6 17h1',
  expand: 'M4 10V4h6M14 4h6v6M20 14v6h-6M10 20H4v-6',
  sound: 'M3 10v4m4-8v12m5-15v18m5-14v10m4-7v4',
  globe: 'M3 12a9 9 0 1 0 18 0 9 9 0 1 0-18 0m0 0h18M12 3c-5 5-5 13 0 18 5-5 5-13 0-18',
  grid: 'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
  network: 'M9 2h6v5H9z M3 17h6v5H3z M15 17h6v5h-6z M12 7v5M6 17v-5h12v5',
  cpu: 'M5 5h14v14H5z M9 9h6v6H9z M9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3',
  disk: 'M3 13h18v7H3z M3 13l3-9h12l3 9M6 16.5h1M10 16.5h1',
  ai: 'M11 3c-1 6-2 8-8 9 6 1 7 3 8 9 1-6 2-8 8-9-6-1-7-3-8-9ZM19 2v5M16.5 4.5h5',
  bell: 'M9 20q3 4 6 0M3 17c5-5-1-13 9-14 10 1 4 9 9 14z',
  logout: 'M10 3H4v18h6M10 12h11M16 7l5 5-5 5',
  pause: 'M8 5v14M16 5v14',
  play: 'M6 4v16l13-8z',
  reload: 'M20 6v5h-5M20 11A8 8 0 1 0 19 16',
  close: 'M6 6l12 12M18 6 6 18',
  memory: 'M2 6h20v11H2zM5 10v3M10 10v3M15 10v3M19 10v3M6 17v3M12 17v3M18 17v3',
  pulse: 'M2 12h5l4-9 4 18 3-9h4',
  repeat: 'M20 3v5h-5M4 21v-5h5M4 10a8 8 0 0 1 15-2M20 14a8 8 0 0 1-15 2',
  down: 'M12 4v16m-7-7 7 7 7-7',
  up: 'M12 20V4m-7 7 7-7 7 7',
  clock: 'M12 7v5l4 2 M12 3a9 9 0 1 0 .01 0z',
  layers: 'M2 7l10-5 10 5-10 5-10-5z M2 12l10 5 10-5 M2 17l10 5 10-5',
  command: 'M4 6l6 6-6 6M13 18h7'
};
function icon(name) {
  const img = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  img.setAttribute('viewBox', '0 0 24 24');
  img.setAttribute('aria-hidden', 'true');
  img.setAttribute('class', 'icon');
  const path = document.createElementNS(img.namespaceURI, 'path');
  path.setAttribute('d', icons[name]);
  img.append(path);
  return img;
}
function el(tag, cls, ...children) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  node.append(...children);
  return node;
}
function btn(cls, label, fn) {
  const b = el('button', cls, label);
  b.onclick = fn;
  return b;
}
const chip = (label, tone) => el('span', 'chip ' + tone, label);
const metric = (m, k) => format(m[k], unitFor(k));
const pageFromHash = () => Object.hasOwn(pages, location.hash.slice(1)) ? location.hash.slice(1) : 'overview';

let page = pageFromHash(), range = '15m', link = 'edge', svc = 'tts';
let data = null, controller, paused = false, failed = false, refreshTimer, resizeTimer;
const interval = () => ['7d', '14d'].includes(range) ? 60 : range === '24h' ? 30 : range === '6h' ? 15 : 5;
const latest = () => data?.latest?.t && data.latest.m ? data.latest : data?.points.at(-1);
const stale = () => !latest() || data.now - latest().t > 15;

function banner() {
  let note = '';
  if (failed)
    note = data ? '刷新失败，保留上次采样。请检查连接。' : '暂时无法访问监控接口，请检查连接后刷新。';
  else if (data && !latest())
    note = '尚无样本。页面将在采集器上报后自动更新。';
  else if (data && stale())
    note = '采集数据已过期。显示最后一次记录，请检查采集器。';
  else if (latest()?.m['probe.net'] === 0)
    note = '网络探针未挂载。主机基础指标仍在采集，缺失的 eBPF 数据用横线标记。';
  $('warning').textContent = note;
  $('warning').hidden = !note;
  const live = $('live');
  const status = failed ? '连接中断' :
      paused            ? '已暂停' :
      !data             ? '正在连接' :
      !latest()         ? '等待采样' :
      stale()           ? '数据过期' :
                          '实时采集';
  live.textContent = status;
  live.className = 'live ' + (status === '实时采集' ? 'mint' : note ? 'amber' : '');
}

function heading() {
  document.title = pages[page][0] + ' · Looking Glass';
  $('title').textContent = pages[page][0];
  for (const a of $('nav').children) {
    if (a.hash === '#' + page)
      a.setAttribute('aria-current', 'page');
    else
      a.removeAttribute('aria-current');
  }
  for (const b of $('ranges').children) b.setAttribute('aria-pressed', String(b.value === range));
  $('pause').title = paused ? '恢复自动刷新' : '暂停自动刷新';
  $('pause').setAttribute('aria-label', $('pause').title);
  $('pause').firstElementChild.replaceChildren(icon(paused ? 'play' : 'pause'));
  $('interval').textContent = paused ? '继续' : interval() + ' 秒';
  if (!data) return;
  $('node').textContent = data.node || 'Linux';
  $('cores').textContent = data.cpus ? data.cpus + ' vCPU' : '';
  $('kernel').textContent = data.kernel ? 'Linux ' + data.kernel : '';
  $('updated').textContent = latest() ? '更新于 ' + clock(latest().t) : '等待第一条采样';
  const n = data.points.length;
  const span = n ? Math.max(0, data.points.at(-1).t - data.points[0].t) : 0;
  const gaps = Math.max(0, Math.round(span / data.step) + 1 - n);
  $('coverage').textContent =
      n + ' 个时间桶 · 每桶 ' + data.step + ' 秒' + (gaps ? ' · 间断 ' + gaps + ' 桶' : '');
  $('zone').textContent = '本地时间 · ' + Intl.DateTimeFormat().resolvedOptions().timeZone;
}

function alerts() {
  const alerts = data?.alerts || [];
  const count = alerts.filter(a => a.level === 'warn').length;
  $('badge').textContent = String(Math.min(99, count));
  $('badge').hidden = !count;
  $('events').replaceChildren(...alerts.map(a => {
    const warn = a.level === 'warn';
    return el(
        'div', 'event', chip(warn ? '告警' : '通知', warn ? 'amber' : 'blue'),
        el('time', '', clock(a.t, true)), el('p', '', a.message));
  }));
  if (!alerts.length) $('events').append(el('p', 'standby', data ? '暂无告警或事件' : '等待监控接口响应'));
}

function picker(kind) {
  if (!kind) return null;
  const isNet = kind === 'network';
  const select = el('select');
  select.id = 'scope';
  const keys = isNet ? Object.keys(links) : Object.keys(services).slice(0, kind === 'ai' ? 5 : undefined);
  for (const k of keys) {
    const option = el('option', '', isNet ? links[k] : services[k][0]);
    option.value = k;
    select.append(option);
  }
  select.value = isNet ? link : svc;
  select.onchange = () => {
    if (isNet)
      link = select.value;
    else
      svc = select.value;
    render();
  };
  return el(
      'label', 'scope', isNet ? '分析链路' : '目标服务', select,
      el('span', 'muted', isNet ? '按服务端口分组' : services[svc][1] + '.service'));
}

function statsCard(s, i, frame, m) {
  const [digits, unit] = formatted(m[s.key], unitFor(s.key));
  return el(
      'article', 'card stat ' + s.color, el('div', 'kpi-label', el('span', 'stat-icon', icon(s.icon)), el('h2', '', s.title)),
      el('div', 'kpi-main', el('strong', '', digits, el('small', '', unit)), spark(data.points, s, i, frame)),
      el('div', 'detail', s.note, el('span', '', metric(m, s.detail))));
}
// Enlarged charts keep the same range and cursor controls as their source.
// Refresh the open dialog in place so its close button retains keyboard focus.
let enlarged = null;
function showChart(charts, frame) {
  const index = charts.findIndex(c => c.spec.title === enlarged);
  if (index < 0) {
    $('zoom').close();
    return;
  }
  const spec = charts[index].spec;
  $('zoom-title').textContent = spec.title;
  const entry = makeChart(spec, true);
  $('zoom-content').replaceChildren(entry.card);
  if (!$('zoom').open) $('zoom').showModal();
  linkCharts([entry], data.points, frame, true);
}

function makeChart(spec, expanded = false) {
  const graph = el('div', 'graph');
  const legend = spec.series.map(() => el('strong'));
  const label = el('span', 'chart-time');
  const title = el('div', 'title', el('h2', '', expanded ? '采样范围 · ' + range : spec.title), label);
  if (!expanded) {
    const button = btn('expand', icon('expand'), () => {
      enlarged = spec.title;
      render();
    });
    button.title = '放大查看' + spec.title;
    button.setAttribute('aria-label', button.title);
    title.append(button);
  }
  const card =
      el('article', 'card plot', title,
         el('div', 'legend',
            ...spec.series.map((s, i) => el('span', s.color, el('i'), el('span', '', s.name), legend[i]))),
         graph, el('p', 'note', spec.note));
  return {spec, card, graph, label, legend};
}
function table(headers, rows) {
  const tr = values => el('tr', '', ...values.map(v => el('td', '', v)));
  return el(
      'div', 'scroll',
      el('table', '', el('thead', '', el('tr', '', ...headers.map(h => el('th', '', h)))),
         el('tbody', '', ...rows.map(tr))));
}
function groupPanel(kind, m) {
  const isNet = kind === 'links', compact = page === 'overview' || page === 'ai';
  const labels =
      isNet ? ['链路', '连接', '样本', 'RTT P50', 'RTT P95', 'TCP 重传', '握手重传', '建立', '关闭'] : [
        '服务', 'CPU', '内存', 'CPU 压力', 'I/O 压力',
        ...(compact ? [] : ['权重', '线程数', '限流时间', '大缺页'])
      ];
  const rows = Object.keys(isNet ? links : services).filter((k, i) => page !== 'ai' || i < 5).map(k => {
    const id = isNet ? 'rtt.' + k + '.' : 'svc.' + k + '.';
    const name = btn('row-name', isNet ? links[k] : services[k][0], () => {
      if (isNet)
        link = k;
      else
        svc = k;
      if (page === 'overview')
        location.hash = Object.keys(services).indexOf(k) < 5 ? 'ai' : 'cpu';
      else {
        render();
        window.scrollTo(0, 0)
      }
    });
    if (!isNet) {
      name.title = services[k][1] + '.service';
      const glyphs = {
        tts: 'sound', llm: 'ai', design: 'layers', sfx: 'pulse',
        studio: 'grid', nginx: 'globe', xray: 'network', tunnel: 'command'
      };
      name.prepend(icon(glyphs[k]));
    }
    if (page !== 'overview' && k === (isNet ? link : svc)) name.classList.add('selected');
    const keys = isNet ? ['count', 'samples', 'p50_ms', 'p95_ms'] : [
      'cpu', 'memory', 'cpu_some', 'io_some',
      ...(compact ? [] : ['weight', 'tasks', 'throttled_ms_ps', 'majfault_ps'])
    ];
    const row = [name, ...keys.map(field => {
      const key = id + field;
      if (field !== 'memory' || !Number.isFinite(m[key]) || !(m['mem.total'] > 0)) return metric(m, key);
      const meter = el('meter');
      meter.max = m['mem.total'];
      meter.value = m[key];
      meter.title = '占主机内存 ' + format(100 * meter.value / meter.max, '%');
      meter.setAttribute('aria-label', meter.title);
      return el('span', 'usage', meter, metric(m, key));
    })];
    if (isNet)
      for (const field of ['retrans', 'synack', 'established', 'closed'])
        row.push(metric(m, 'net.' + k + '.' + field));
    return row;
  });
  const title = isNet ? 'TCP 链路快照' : '服务资源快照';
  const note = isNet ?
      '短连接可能错过采样。重传为事件速率，无法据此计算丢包率。公网 443 包含网站和代理连接。' :
      '服务 CPU 按单核 100% 计算。压力为 cgroup PSI 部分等待时间占比。';
  return el(
      'article', 'card list' + (compact ? ' compact-table' : ''),
      el('div', 'title', el('h2', '', title), el('span', 'muted', '点击名称查看趋势')), table(labels, rows),
      el('p', 'note', note));
}

function probePanel(m) {
  const guide = el('a', 'probe-link', 'eBPF 技术文档 →');
  guide.href = './guide.html';
  const rows = [
    ['net', 'TCP 网络', '常驻', '未挂载'], ['tunnel', 'SSH 隧道端口', '已识别', '未识别'],
    ['sched', '线程调度', '诊断中', '待命'], ['block', '块设备', '诊断中', '待命']
  ].map(([k, name, yes, no]) => {
    const v = m['probe.' + k], error = k === 'net' || k === 'tunnel';
    return el(
        'li', '', name,
        chip(
            v === 1     ? yes :
                v === 0 ? no :
                          '无数据',
            v === 1              ? 'mint' :
                v === 0 && error ? 'amber' :
                                   'muted'));
  });
  return el(
      'article', 'card list', el('div', 'title', el('h2', '', '采集状态'), guide),
      el('ul', 'probes', ...rows), el('p', 'note', '调度和块设备诊断按需挂载 60 秒，结束后保留历史记录。'),
      btn('link', '查看告警与事件 →', () => $('drawer').showModal()));
}

function aiPanel(m) {
  const base = 'svc.' + svc + '.';
  const labels = {weight: 'CPU 权重', tasks: '任务数', throttled_ps: '限流周期', oom_ps: '内存不足事件'};
  const rows =
      Object.entries(labels).map(([k, label]) => el('li', '', label, el('strong', '', metric(m, base + k))));
  return el(
      'article', 'card list', el('div', 'title', el('h2', '', services[svc][0] + ' · 服务详情')),
      el('ul', 'probes', ...rows),
      el('p', 'note', '显示服务进程组的资源用量。未采集提示词、音频、请求内容及单次推理耗时。'));
}

const bounds = [
  10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 25000, 50000, 100000, 250000, 500000, 1000000, Infinity
];

function distribution(title, bins) {
  const total = bins.reduce((sum, n) => sum + n, 0), max = Math.max(...bins);
  const bars = el('div', 'bars');
  const bound = i => i === bounds.length - 1 ? '> 1 s' : format(bounds[i] / 1000, 'ms');
  let sum = 0, p50 = '—', p95 = '—';
  bins.forEach((n, i) => {
    sum += n;
    if (total && sum >= .5 * total && p50 === '—') p50 = bound(i);
    if (total && sum >= .95 * total && p95 === '—') p95 = bound(i);
    const bar = el('progress');
    bar.max = max || 1;
    bar.value = n;
    const label = (i ? bound(i - 1) : '0') + ' ~ ' + bound(i) + ' · ' + n + ' 次';
    bar.title = label;
    bar.setAttribute('aria-label', label);
    bars.append(bar);
  });
  return el(
      'section', 'hist', el('h3', '', title + ' · ' + total + ' 次'), bars,
      el('div', 'bounds', '10 µs', el('span', '', '1 ms'), el('span', '', '> 1 s')),
      el('div', 'detail', 'P50 ' + p50 + '　 P95 ' + p95));
}

// The selected service gets priority. If only a different unit has samples,
// identify the actual target in the panel and in its chart.
function diagnosticUnit() {
  const preferred = services[svc][1] + '.service';
  const samples = data.points.filter(p => p.unit && (p.h?.['sched.wake'] || p.h?.['sched.preempt']));
  return samples.some(p => p.unit === preferred) ? preferred : samples.at(-1)?.unit;
}

function diagnostics(kind, m) {
  const sched = kind === 'sched';
  const fields = sched ? ['wake', 'preempt'] : ['read', 'write'];
  const labels = sched ? ['唤醒后等待', '抢占后等待'] : ['读取', '写入'];
  const command = sched ? 'vlg diagnose sched ' + services[svc][1] + '.service' : 'vlg diagnose block';
  const targetUnit = sched ? diagnosticUnit() : null;
  const results = data.points.filter(
      p => (!targetUnit || p.unit === targetUnit) &&
          fields.some(f => p.h?.[kind + '.' + f]?.length === bounds.length));
  const recent = results.at(-1);
  const card =
      el('article', 'card list diagnostics',
         el('div', 'title', el('h2', '', sched ? '线程调度诊断' : '块设备诊断'),
            m['probe.' + kind] === 1 ? chip('诊断中', 'mint') : chip('按需采集', 'muted')));
  if (recent) {
    // Limit a scheduling distribution to one target, even if the selected
    // window includes diagnostics of different systemd services.
    const rows = sched ? results.filter(p => p.unit === recent.unit) : results;
    const target =
        sched ? (recent.unit === 'multiple' ? '多服务汇总' : recent.unit || '目标未知') + ' · ' : '';
    card.append(
        el('p', 'note',
           target + '最近诊断桶 ' + clock(recent.t, true) + ' · 所选时段内 ' + rows.length +
               ' 个诊断桶合计，分位数取直方图区间上界。'));
    const group = el('div', 'distributions');
    for (let i = 0; i < fields.length; i++) {
      const bins = bounds.map(() => 0);
      for (const row of rows) {
        const h = row.h[kind + '.' + fields[i]];
        if (h?.length === bins.length) h.forEach((n, j) => bins[j] += n);
      }
      group.append(distribution(labels[i], bins));
    }
    const counters = (sched ? ['misses', 'errors'] : ['misses', 'errors', 'requeues']).map((k, i) => {
      const values = rows.map(p => p.m[kind + '.' + k]).filter(Number.isFinite);
      return ['未配对', '错误', '重排队'][i] + ' ' + (values.length ? values.reduce((a, b) => a + b) : '—');
    });
    card.append(group, el('p', 'note', counters.join(' · ')));
  } else
    card.append(
        el('p', 'note', '所选时段没有诊断样本。管理员可在主机上执行下方命令，采集 60 秒后自动结束。'));
  card.append(el('div', 'command', icon('command'), el('code', '', command)));
  return card;
}

function panel(kind, m) {
  switch (kind) {
    case 'status':
      return probePanel(m);
    case 'ai':
      return aiPanel(m);
    case 'links':
    case 'services':
      return groupPanel(kind, m);
    default:
      return diagnostics(kind, m);
  }
}

function render() {
  heading();
  banner();
  if (!data) {
    alerts();
    $('content').replaceChildren(el('p', 'standby', failed ? '读取失败，请重试。' : '正在读取系统指标…'));
    return;
  }
  alerts();
  const focus = document.activeElement;
  const hadPicker = focus?.id === 'scope';
  const scrolled = document.querySelector('.scroll')?.scrollLeft;
  if (page === 'ai' && Object.keys(services).indexOf(svc) >= 5) svc = 'tts';
  const spec = view(page, link, svc);
  if (page === 'cpu') {
    const chart = spec.charts.find(c => c.series[0].key.startsWith('sched.'));
    chart.targetUnit = diagnosticUnit();
    if (chart.targetUnit)
      chart.note = '诊断目标 · ' + (chart.targetUnit === 'multiple' ? '多服务汇总' : chart.targetUnit);
  }
  const m = latest()?.m || {};
  const frame = timeFrame(data.points, ranges[range], data.step, data.now);
  const stats = el('div', 'stats', ...spec.stats.map((s, i) => statsCard(s, i, frame, m)));
  const charts = spec.charts.map(spec => makeChart(spec));
  const plots = el('div', 'plots', ...charts.map(c => c.card));
  const compact = page === 'overview' || page === 'ai';
  const after = el('div', compact ? 'panels compact' : 'panels', ...spec.footer.map(k => panel(k, m)));
  const parts = [stats, plots, after];
  if (spec.select) parts.unshift(picker(spec.select));
  $('content').replaceChildren(...parts);
  linkCharts(charts, data.points, frame);
  if (enlarged) showChart(charts, frame);
  if (scrolled) document.querySelector('.scroll')?.scrollTo(scrolled, 0);
  if (hadPicker) $('scope')?.focus({preventScroll: true});
}

function schedule() {
  clearTimeout(refreshTimer);
  if (!paused && !document.hidden) refreshTimer = setTimeout(refresh, 1000 * interval());
}

async function refresh() {
  clearTimeout(refreshTimer);
  controller?.abort();
  const current = new AbortController();
  controller = current;
  const timeout = setTimeout(() => current.abort(), 12000);
  $('reload').classList.add('loading');
  try {
    const response = await fetch('./api/history?range=' + range, {cache: 'no-store', signal: current.signal});
    if (response.status === 401) {
      location.replace('./login');
      return;
    }
    if (!response.ok) throw Error('HTTP ' + response.status);
    const result = await response.json();
    if (current !== controller) return;
    if (!result.now || !result.step || !Array.isArray(result.points)) throw Error('Unexpected series');
    data = result;
    failed = false;
    render();
  } catch (error) {
    if (current !== controller) return;
    failed = true;
    banner();
    if (!data) render();
  } finally {
    clearTimeout(timeout);
    if (current === controller) {
      controller = null;
      $('reload').classList.remove('loading');
      schedule();
    }
  }
}

for (const span of document.querySelectorAll('[data-icon]')) span.append(icon(span.dataset.icon));
for (const [id, [name, glyph]] of Object.entries(pages)) {
  const a = el('a', '', icon(glyph), name);
  a.href = '#' + id;
  $('nav').append(a);
}
for (const id of Object.keys(ranges)) {
  const button = btn('', id, () => {
    if (id === range) return;
    range = id;
    failed = false;
    data = null;
    render();
    refresh();
  });
  button.value = id;
  $('ranges').append(button);
}
$('zoom').onclose = () => {
  const button = Array.from(document.querySelectorAll('.expand')).find(b => b.title === '放大查看' + enlarged);
  enlarged = null;
  $('zoom-content').replaceChildren();
  button?.focus({preventScroll: true});
};
$('alerts').onclick = () => $('drawer').showModal();
$('reload').onclick = refresh;
$('pause').onclick = () => {
  paused = !paused;
  heading();
  banner();
  if (paused)
    clearTimeout(refreshTimer);
  else
    refresh();
};
window.addEventListener('hashchange', () => {
  if ($('zoom').open) $('zoom').close();
  page = pageFromHash();
  render();
  window.scrollTo(0, 0);
});
window.addEventListener('resize', () => {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(render, 160);
});
document.addEventListener('visibilitychange', () => {
  if (document.hidden)
    clearTimeout(refreshTimer);
  else if (!paused)
    refresh();
});
render();
refresh();
