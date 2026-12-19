// The server advertises its topology. Only these two identifiers can ever
// enter a request. Preferences and query responses are never trusted as IDs.
export const nodes = {
  mira: {place: '德国', color: 'blue'},
  sg: {place: '新加坡', color: 'mint'}
};
export const ids = Object.keys(nodes);
export const modes = [...ids, 'compare'];

// Bookmarks can select a view, but cannot supply a URL or an upstream ID.
export function requestedMode(search) {
  const values = new URLSearchParams(search).getAll('node');
  return values.length === 1 && modes.includes(values[0]) ? values[0] : null;
}

export function nodeName(id) {
  return id === 'compare' ? '双机对比' : id + ' · ' + nodes[id].place;
}

export function latestOf(history) {
  return history?.latest?.t && history.latest.m ? history.latest : history?.points.at(-1);
}

export function snapshotState(history) {
  if (!history) return 'unavailable';
  if (history.offline) return 'offline';
  const last = latestOf(history);
  if (!last) return 'empty';
  if (history.now - last.t > 15) return 'stale';
  if (last.m['probe.net'] === 0) return 'degraded';
  return 'online';
}

export function validateHistory(history, requested) {
  // A legacy response can only represent the local node.
  if (!ids.includes(requested) || (history?.id ?? 'mira') !== requested ||
      !Number.isFinite(history.now) || !(history.step > 0) || !Array.isArray(history.points) ||
      !history.points.every(p => Number.isFinite(p?.t) && p.m)) {
    throw new Error('Invalid history for ' + requested);
  }
  return history;
}

const common = [
  ['CPU 使用率', 'cpu.busy', '%', '各节点按整机容量计算'],
  ['内存使用率', 'mem.used_pct', '%', '已用内存占主机内存的比例'],
  ['虚拟机 Steal', 'cpu.steal', '%', '虚拟机等待宿主机分配 CPU 的时间占比'],
  ['1 分钟负载', 'load.1', '', '系统平均负载，结合 vCPU 数量判断'],
  ['公网 RTT P95', 'rtt.edge.p95_ms', 'ms', '公网 443 · 活跃连接的 SRTT 快照 P95，汇总取时间加权均值'],
  ['公网 TCP 重传', 'net.edge.retrans', '次/s', '公网 443 · eBPF 重传事件速率'],
  ['接收速率', 'net.rx_bps', 'B/s', '外部网卡下行流量'],
  ['发送速率', 'net.tx_bps', 'B/s', '外部网卡上行流量'],
  ['磁盘读等待', 'disk.read_ms', 'ms', '系统盘平均读等待，无完成请求时留空'],
  ['磁盘写等待', 'disk.write_ms', 'ms', '系统盘平均写等待，无完成请求时留空']
];

export const summary = common.map(([title,key,unit]) => ({title,key,unit}));
const groups = {
  overview: common,
  network: [...common.slice(4,8),
    ['公网 TCP 连接', 'rtt.edge.count', '', '采样时已建立的公网 443 连接数'],
    ['公网握手重传', 'net.edge.synack', '次/s', '公网 443 · SYN-ACK 事件速率']],
  cpu: [common[0], common[2], common[3],
    ['CPU 等待压力', 'psi.cpu_some', '%', 'PSI · 至少一个任务等待 CPU 的时间占比'],
    ['用户态用量', 'cpu.user', '%', '含调整过优先级的用户进程'],
    ['系统态用量', 'cpu.system', '%', '内核及中断处理时间占比']],
  disk: [common[8], common[9], common[1],
    ['磁盘繁忙度', 'disk.util', '%', '系统盘有 I/O 请求进行中的时间占比'],
    ['读取速率', 'disk.read_bps', 'B/s', '系统盘读取字节速率'],
    ['写入速率', 'disk.write_bps', 'B/s', '系统盘写入字节速率']],
  ai: [
    ['语音工作台 CPU', 'svc.studio.cpu', '%', '两端工作台进程组 · 单核满载为 100%'],
    ['语音工作台内存', 'svc.studio.memory', 'B', '两端工作台进程组 · 当前内存用量'],
    ...[['语音合成','tts'],['音色设计','design'],['音效生成','sfx'],['千问 9B','llm']].map(([label,id]) =>
      [label + '连接数','rtt.' + id + '.count','', 'mira 为模型服务端，sg 为转发入口，同一调用可能在两端各有一条连接'])
  ]
};

export function comparisonCharts(page) {
  return groups[page].map(([title,key,unit,note]) => ({
    title, unit, note,
    series: ids.map(id=>({name:id, key:id+'.'+key, color:nodes[id].color}))
  }));
}

const chartKeys = [...new Set(Object.values(groups).flat().map(([,key])=>key))];

// Buckets use Unix seconds. Only equal timestamps are joined. In particular,
// do not move a cached remote sample to the time of the latest local poll.
export function compareHistory(sources, seconds, wallTime) {
  const present = ids.filter(id=>sources[id]);
  if (!present.length) return null;
  const live = present.filter(id=>!sources[id].offline);
  const now = Math.max(...(live.length ? live.map(id=>sources[id].now) : [wallTime]));
  const step = Math.min(...present.map(id=>sources[id].step));
  const rows = new Map(), alerts = [];
  for (const id of present) {
    const src = sources[id];
    for (const p of src.points) {
      if (p.t < Math.floor((now-seconds)/step)*step || p.t > now+step) continue;
      if (!rows.has(p.t)) rows.set(p.t,{t:p.t, m:{}});
      const dst = rows.get(p.t).m;
      for (const k of chartKeys) {
        if (Number.isFinite(p.m[k])) dst[id+'.'+k] = p.m[k];
      }
    }
    for (const alert of src.alerts ?? []) {
      alerts.push({...alert,message:id+' · '+alert.message});
    }
  }
  alerts.sort((a,b)=>b.t-a.t);
  const points = [...rows.values()].sort((a,b)=>a.t-b.t);
  return {now,step,points,alerts,readonly:present.every(id=>sources[id].readonly===true)};
}
