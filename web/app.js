import {linkCharts, spark, timeFrame} from './charts.js';
import {
  aiServices, clock, format, formatted, links, models, nodeLinks, nodeServices, pages, ranges, services, unitFor, view
} from './views.js';
import {
  compareHistory, comparisonCharts, ids, latestOf, modes, nodeName, nodes, requestedMode, snapshotState, summary, validateHistory
} from './nodes.js';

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

function recall(key, allowed) {
  try {
    const value = localStorage.getItem('looking-glass:' + key);
    if (allowed.includes(value)) return value;
  } catch {} // Private browsing may disable storage.
  return allowed[0];
}
function remember(key, value) {
  try { localStorage.setItem('looking-glass:' + key, value); } catch {}
}

const bookmark = requestedMode(location.search);
let mode = bookmark || recall('node', modes), hasPeer = mode !== 'mira';
if (bookmark) remember('node', mode);
let page = pageFromHash(), range = recall('range', Object.keys(ranges));
let link = 'edge', svc = 'tts', remoteModel = 'tts';
let data = null, controller, paused = false, refreshTimer, resizeTimer;
let sources = {}, failed = new Set(), pending = new Set();
const interval = () => ['7d', '14d'].includes(range) ? 60 : range === '24h' ? 30 : range === '6h' ? 15 : 5;
const latest = () => latestOf(data);
const selected = () => mode === 'compare' ? ids : [mode];
const state = id => pending.has(id) && !sources[id] ? 'loading' : snapshotState(sources[id]);
const stateLabel = {
  loading:'正在连接', unavailable:'连接中断', offline:'节点离线', empty:'等待采样', stale:'数据过期',
  degraded:'探针异常', online:'实时采集'
};

function banner() {
  const messages = [];
  for (const id of selected()) {
    const t = latestOf(sources[id])?.t;
    const label = id + ' · ';
    switch (state(id)) {
      case 'offline':
        messages.push(label + (failed.has(id) ? '刷新失败' : '节点离线') +
          (t ? '，仅显示最后采样 ' + clock(t, true) + ' 的缓存。' : '，暂无缓存样本。'));
        break;
      case 'unavailable': messages.push(label + '暂时无法访问，未获得数据。请稍后刷新。'); break;
      case 'stale': messages.push(label + '采集数据已过期。显示最后一次记录，请检查采集器。'); break;
      case 'empty': messages.push(label + '尚无样本。页面将在采集器上报后自动更新。'); break;
      case 'degraded': messages.push(label + '网络探针未挂载。主机基础指标仍在采集，缺失的 eBPF 数据用横线标记。'); break;
    }
  }
  $('warning').textContent = messages.join('　');
  $('warning').hidden = !messages.length;
  const live = $('live');
  const status = mode === 'compare' ?
      (messages.length ? '采集异常' : ids.some(id => state(id) === 'loading') ? '正在连接' : '实时采集') :
      stateLabel[state(mode)];
  live.textContent = paused && !messages.length ? '已暂停' : status;
  live.className = 'live ' + (messages.length ? 'amber' : !paused && status === '实时采集' ? 'mint' : '');
}

function heading() {
  const context = hasPeer ? nodeName(mode) + ' · ' : '';
  document.title = pages[page][0] + ' · ' + context + 'Looking Glass';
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
  $('node-switch').hidden = !hasPeer;
  $('node-select').value = mode;
  const dual = mode === 'compare';
  $('node').textContent = dual ? 'mira 与 sg' : hasPeer ? mode : data?.node || mode;
  $('cores').textContent = data?.cpus ? data.cpus + ' vCPU' : '';
  $('kernel').textContent = data?.kernel ? 'Linux ' + data.kernel : '';
  $('updated').textContent = dual ? '按采样时间对齐 · 缺失留空' :
      latest() ? '更新于 ' + clock(latest().t) : '等待第一条采样';
  if (!data) {
    $('coverage').textContent = '';
    return;
  }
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
  const isNet = kind === 'network', remote = kind === 'remote';
  const select = el('select');
  select.id = 'scope';
  const keys = remote ? models : isNet ? nodeLinks(mode) : kind === 'ai' ? aiServices : nodeServices(mode, latest()?.m || {});
  for (const k of keys) select.append(new Option(isNet || remote ? links[k] : services[k][0], k));
  select.value = remote ? remoteModel : isNet ? link : svc;
  select.onchange = () => {
    if (remote) remoteModel = select.value;
    else if (isNet) link = select.value;
    else svc = select.value;
    render();
  };
  return el(
      'label', 'scope', remote ? '远程 AI 调用' : isNet ? '分析链路' : '目标服务', select,
      el('span', 'muted', remote ? 'sg 本地转发 → mira 推理' : isNet ? '按服务端口分组' : services[svc][1] + '.service'));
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
  if (!$('warning').hidden) {
    entry.card.prepend(el('p', 'zoom-warning amber', $('warning').textContent));
  }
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
  const groups = isNet ? nodeLinks(mode) : page === 'ai' ? aiServices : nodeServices(mode, m);
  const rows = groups.map(k => {
    const id = isNet ? 'rtt.' + k + '.' : 'svc.' + k + '.';
    const name = btn('row-name', isNet ? links[k] : services[k][0], () => {
      if (isNet)
        link = k;
      else
        svc = k;
      if (page === 'overview')
        location.hash = mode === 'mira' && aiServices.includes(k) ? 'ai' : 'cpu';
      else {
        render();
        window.scrollTo(0, 0)
      }
    });
    if (!isNet) {
      name.title = services[k][1] + '.service';
      const glyphs = {
        tts: 'sound', llm: 'ai', design: 'layers', sfx: 'pulse',
        studio: 'grid', nginx: 'globe', xray: 'network', tunnel: 'command', ssh: 'command', docker: 'layers'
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
  ].filter(([k]) => mode !== 'sg' || k !== 'tunnel').map(([k, name, yes, no]) => {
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

function remotePanel(m) {
  const rows = models.map(id => {
    const name = btn('row-name' + (id === remoteModel ? ' selected' : ''), links[id], () => {
      remoteModel = id;
      render();
      window.scrollTo(0, 0);
    });
    return [name, metric(m, 'rtt.' + id + '.count'),
            ...['established', 'closed', 'retrans'].map(field => metric(m, 'net.' + id + '.' + field))];
  });
  return el('article','card list',
      el('div', 'title', el('h2', '', '远程 AI 调用'), el('span', 'muted', '点击入口查看趋势')),
      table(['转发入口', '连接', '建立', '关闭', '重传'], rows),
      el('p', 'note', 'sg 经 SSH 隧道调用 mira 的模型。此处仅显示 sg 本地回环连接，推理资源与隧道 RTT 请切到 mira 查看。'));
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
        el('p', 'note', data.readonly ? '所选时段没有诊断样本。' :
              '所选时段没有诊断样本。管理员可在主机上执行下方命令，采集 60 秒后自动结束。'));
  if (!data.readonly) card.append(el('div', 'command', icon('command'), el('code', '', command)));
  return card;
}

function panel(kind, m) {
  switch (kind) {
    case 'remote':
      return remotePanel(m);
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

function compareCard(id) {
  const source = sources[id], current = state(id), last = latestOf(source);
  const m = last?.m || {};
  const name = el('h2', nodes[id].color, icon('server'), nodeName(id));
  const status = chip(stateLabel[current], current === 'online' ? 'mint' : current === 'loading' ? 'muted' : 'amber');
  const items = summary.map(({title,key,unit}) =>
    el('div', '', el('span', '', title), el('strong','', format(m[key],unit))));
  const info = [];
  if (source?.cpus) info.push(source.cpus + ' vCPU');
  if (m['probe.net'] !== undefined) info.push(m['probe.net'] ? 'TCP 探针运行' : 'TCP 探针异常');
  const stamp = last ? el('time', '', clock(last.t,true)) : '';
  return el('article','card node-card', el('div','title',name,status),
            el('div','node-meta note',el('span','',info.join(' · ') || '暂无采样'),stamp),
            el('div','node-grid',...items));
}

function render() {
  heading();
  banner();
  if (!data) {
    alerts();
    $('content').replaceChildren(el('p', 'standby', failed.size && !pending.size ? '读取失败，请重试。' : '正在读取系统指标…'));
    return;
  }
  alerts();
  const focus = document.activeElement;
  const hadPicker = focus?.id === 'scope';
  const scrolled = document.querySelector('.scroll')?.scrollLeft;
  const dual = mode === 'compare', m = latest()?.m || {};
  if (!dual) {
    if (!nodeLinks(mode).includes(link)) link = 'edge';
    const valid = page === 'ai' && mode === 'mira' ? aiServices : nodeServices(mode, m);
    if (!valid.includes(svc)) svc = valid[0];
  }
  const spec = dual ? {charts:comparisonCharts(page)} : view(page, link, svc, mode, remoteModel);
  if (!dual && page === 'cpu') {
    const chart = spec.charts.find(c => c.series[0].key.startsWith('sched.'));
    chart.targetUnit = diagnosticUnit();
    if (chart.targetUnit)
      chart.note = '诊断目标 · ' + (chart.targetUnit === 'multiple' ? '多服务汇总' : chart.targetUnit);
  }
  const frame = timeFrame(data.points, ranges[range], data.step, data.now);
  const charts = spec.charts.map(spec => makeChart(spec));
  const plots = el('div', 'plots', ...charts.map(c => c.card));
  const parts = [];
  if (dual) {
    parts.push(el('section', 'node-pair', ...ids.map(compareCard)), plots);
  } else {
    if (spec.select) parts.push(picker(spec.select));
    const stats = el('div', 'stats', ...spec.stats.map((s, i) => statsCard(s, i, frame, m)));
    const compact = page === 'overview' || spec.select === 'ai';
    const after = el('div', compact ? 'panels compact' : 'panels', ...spec.footer.map(k => panel(k, m)));
    parts.push(stats, plots, after);
  }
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

// Keep data only across polls of the exact same selection. An in-flight
// response must never repaint a new node or a different historical range.
function switchView(nextMode, nextRange) {
  if (mode === nextMode && range === nextRange) return;
  if ($('zoom').open) $('zoom').close();
  if (mode !== nextMode) {
    const url = new URL(location.href);
    url.searchParams.set('node', nextMode);
    history.replaceState(null, '', url.pathname + url.search + url.hash);
  }
  mode = nextMode;
  range = nextRange;
  remember('node',mode);
  remember('range',range);
  data = null;
  sources = {};
  failed.clear();
  refresh();
}

async function loadNode(id, current) {
  try {
    const response = await fetch('./api/history?range=' + range + '&node=' + id,
        {cache: 'no-store', signal: current.signal});
    if (current !== controller) return;
    if (response.status === 401) {
      location.replace('./login');
      return;
    }
    // A preference can outlive the peer configuration.
    if (id === 'sg' && response.status === 400) {
      hasPeer = false;
      switchView('mira',range);
      return;
    }
    if (!response.ok) throw Error('HTTP ' + response.status);
    const result = await response.json();
    if (current !== controller) return;
    if (mode !== 'mira' && !result?.id && !result?.nodes) {
      hasPeer = false;
      switchView('mira',range);
      return;
    }
    validateHistory(result,id);
    hasPeer = Array.isArray(result.nodes) && result.nodes.includes('sg');
    if (!hasPeer && mode !== 'mira') {
      switchView('mira',range);
      return;
    }
    sources[id] = result;
    failed.delete(id);
  } catch {
    if (current !== controller) return;
    failed.add(id);
    if (sources[id]) sources[id] = {...sources[id], offline:true};
  }
  pending.delete(id);
  data = mode === 'compare' ? compareHistory(sources, ranges[range], Math.floor(Date.now()/1000)) :
                              sources[mode] || null;
  render();
}

async function refresh() {
  clearTimeout(refreshTimer);
  controller?.abort();
  const current = new AbortController();
  controller = current;
  const timeout = setTimeout(() => current.abort(), 12000);
  $('reload').classList.add('loading');
  pending = new Set(selected());
  if (!data) render();
  try {
    await Promise.all(selected().map(id => loadNode(id,current)));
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
for (const id of modes) $('node-select').append(new Option(nodeName(id), id));
$('node-select').onchange = () => switchView($('node-select').value, range);
for (const id of Object.keys(ranges)) {
  const button = btn('', id, () => switchView(mode, id));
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
refresh();
