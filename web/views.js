// Display names belong here. The JSON keys follow the collector contract.
export const pages = {
  overview: ['系统总览', 'grid'],
  network: ['网络分析', 'network'],
  cpu: ['CPU 调度', 'cpu'],
  disk: ['磁盘与内存', 'disk'],
  ai: ['AI 服务', 'ai']
};

export const links = {
  edge: '公网 443',
  tunnel: 'SSH 隧道',
  stream: '分流 8443',
  web: '网站 8444',
  studio: '工作台 18086',
  tts: '语音合成 28100',
  design: '音色设计 28101',
  sfx: '音效 28102',
  llm: '语言模型 28103',
  other: '其他连接'
};

export const services = {
  tts: ['语音合成', 'mira-tts'],
  llm: ['千问 9B', 'llama-qwen9b'],
  design: ['音色设计', 'mira-voicedesign'],
  sfx: ['音效生成', 'mira-sfx'],
  studio: ['语音工作台', 'voice-design-studio'],
  nginx: ['Nginx', 'nginx'],
  xray: ['Xray', 'xray'],
  tunnel: ['SSH 隧道', 'mira-sg-tunnel'],
  ssh: ['SSH 服务', 'ssh'],
  docker: ['Docker', 'docker']
};

export const models = ['tts','llm','design','sfx'];
export const aiServices = [...models,'studio'];

export function nodeServices(id, m) {
  if (id === 'sg') return ['studio','nginx','xray','ssh','docker'];
  const list = [...aiServices,'nginx','xray','tunnel'];
  if (Object.keys(m).some(k => k.startsWith('svc.ssh.'))) list.push('ssh');
  return list;
}

export function nodeLinks(id) {
  return Object.keys(links).filter(k=>id !== 'sg' || k !== 'tunnel');
}

export const ranges = {
  '15m': 900,
  '1h': 3600,
  '6h': 21600,
  '24h': 86400,
  '7d': 604800,
  '14d': 1209600
};
const stat = (title, key, icon, color, detail, note) => ({title, key, icon, color, detail, note});
const chart = (title, unit, series, note) => ({title, unit, series, note});
const line = (name, key, color = 'blue') => ({name, key, color});
const cpu = stat('CPU 使用率', 'cpu.busy', 'cpu', 'blue', 'load.1', '1 分钟负载');
const memory = stat('内存使用率', 'mem.used_pct', 'memory', 'mint', 'mem.available', '可用');
const traffic = chart(
    '网络吞吐', 'B/s', [line('接收', 'net.rx_bps'), line('发送', 'net.tx_bps', 'mint')], '主机外部网卡合计');
const pressure = chart(
    '资源等待压力', '%',
    [
      line('CPU', 'psi.cpu_some'), line('内存', 'psi.memory_some', 'purple'),
      line('I/O', 'psi.io_some', 'amber')
    ],
    'PSI · 至少一个任务等待资源的时间占比');
const rtt = id => chart(
    'TCP 往返时延', 'ms',
    [line('P50', 'rtt.' + id + '.p50_ms'), line('P95', 'rtt.' + id + '.p95_ms', 'mint')],
    '活跃连接 SRTT · ' + links[id] + ' · 汇总时取各次快照分位数的时间加权均值');
const serviceCPU = key => chart(
    '服务 CPU 用量', '%',
    [line('CPU', 'svc.' + key + '.cpu'), line('CPU 压力', 'svc.' + key + '.cpu_some', 'amber')],
    services[key][0] + ' · 单核满载为 100%');
const diskSpeed = chart(
    '磁盘吞吐', 'B/s', [line('读取', 'disk.read_bps'), line('写入', 'disk.write_bps', 'mint')],
    '系统盘 · 读写字节速率');
const latency = (key, title, first, second) => chart(
    title, 'ms',
    [
      line(first + ' P95', key + '.p95'),
      line(second + ' P95', (key === 'sched.wake' ? 'sched.preempt' : 'block.write') + '.p95', 'amber')
    ],
    '仅显示深度诊断期间的样本');

// The remote node has a local forwarding socket and a studio process.
// A socket sample measures neither model execution nor end-to-end inference.
function remoteAI(target) {
  const net='net.'+target+'.', tcp='rtt.'+target+'.';
  const port=links[target];
  return {
    select:'remote',
    stats:[
      stat('转发入口连接数',tcp+'count','network','blue',tcp+'samples','有效 RTT 样本'),
      stat('入口 TCP 重传',net+'retrans','repeat','amber',net+'synack','握手重传'),
      stat('工作台 CPU','svc.studio.cpu','cpu','mint','svc.studio.cpu_some','CPU 压力'),
      stat('工作台内存','svc.studio.memory','memory','purple','svc.studio.tasks','任务数')
    ],
    charts:[
      chart('入口 TCP 连接','',[line('已建立',tcp+'count')],port+' · sg 本地回环连接快照'),
      chart('连接状态变化','次/s',[
        line('建立',net+'established'),line('关闭',net+'closed','mint')
      ],port+' · 连接复用时不等于请求次数'),
      chart('工作台 CPU 用量','%',[
        line('CPU','svc.studio.cpu'),line('CPU 压力','svc.studio.cpu_some','amber')
      ],'sg · 语音工作台，单核满载为 100%'),
      chart('工作台内存用量','B',[line('内存','svc.studio.memory','mint')],'sg · voice-design-studio.service')
    ],
    footer:['remote']
  };
}

export function view(page, link, svc, id='mira', target='tts') {
  const net = 'net.' + link + '.', s = 'svc.' + svc + '.';
  switch (page) {
    case 'overview':
      return {
        stats: [
          cpu, memory,
          stat('公网 RTT P95', 'rtt.edge.p95_ms', 'pulse', 'purple', 'rtt.edge.samples', '有效样本'),
          stat('公网 TCP 重传', 'net.edge.retrans', 'repeat', 'amber', 'net.edge.synack', '握手重传')
        ],
        charts: [
          id==='sg' ? rtt('edge') : chart(
              'TCP 往返时延', 'ms',
              [
                line('公网 P50', 'rtt.edge.p50_ms'), line('公网 P95', 'rtt.edge.p95_ms', 'purple'),
                line('隧道 P50', 'rtt.tunnel.p50_ms', 'mint')
              ],
              '公网 443 与 SSH 隧道分别采样。没有活跃连接时保留空缺。'),
          pressure
        ],
        footer: ['services', 'status']
      };
    case 'network':
      return {
        stats: [
          stat('已连接及待关闭', 'tcp.established', 'network', 'blue', 'tcp.passive_ps', '被动打开'),
          stat('全机 TCP 重传', 'tcp.retrans_ps', 'repeat', 'amber', 'tcp.out_ps', '发出段'),
          stat('接收速率', 'net.rx_bps', 'down', 'mint', 'net.rx_drop_ps', '接收丢弃'),
          stat('发送速率', 'net.tx_bps', 'up', 'purple', 'net.tx_drop_ps', '发送丢弃')
        ],
        charts: [
          rtt(link),
          chart(
              '重传事件', '次/s',
              [line('TCP 重传', net + 'retrans', 'amber'), line('SYN-ACK', net + 'synack', 'purple')],
              links[link] + ' · eBPF 事件速率'),
          traffic,
          chart(
              '连接状态变化', '次/s',
              [line('建立', net + 'established'), line('关闭', net + 'closed', 'mint')],
              links[link] + ' · eBPF 事件速率'),
          chart(
              'TCP 收发', '段/s', [line('接收', 'tcp.in_ps'), line('发出', 'tcp.out_ps', 'mint')],
              '主机 TCP 协议栈'),
          chart(
              'TCP 重传与复位', '段/s',
              [line('重传', 'tcp.retrans_ps', 'amber'), line('复位', 'tcp.resets_ps', 'purple')],
              '主机 TCP 协议栈')
        ],
        footer: ['links'],
        select: 'network'
      };
    case 'cpu':
      return {
        stats: [
          cpu, stat('CPU 等待压力', 'psi.cpu_some', 'pulse', 'amber', 'load.5', '5 分钟负载'),
          stat('虚拟机 Steal', 'cpu.steal', 'clock', 'purple', 'cpu.iowait', 'I/O 等待'),
          stat('系统态用量', 'cpu.system', 'layers', 'mint', 'cpu.user', '用户态')
        ],
        charts: [
          chart(
              '主机 CPU 用量', '%',
              [
                line('用户态', 'cpu.user'), line('系统态', 'cpu.system', 'mint'),
                line('Steal', 'cpu.steal', 'purple')
              ],
              '整机满载为 100%'),
          pressure, serviceCPU(svc), latency('sched.wake', '线程等待时间', '唤醒', '抢占')
        ],
        footer: ['sched', 'services'],
        select: 'service'
      };
    case 'disk':
      return {
        stats: [
          stat('系统盘使用率', 'disk.used_pct', 'disk', 'blue', 'disk.available', '可用空间'),
          stat('磁盘繁忙度', 'disk.util', 'pulse', 'amber', 'disk.await_ms', '平均等待'), memory,
          stat('交换区用量', 'mem.swap_used', 'layers', 'purple', 'mem.majfault_ps', '大缺页')
        ],
        charts: [
          diskSpeed,
          chart(
              '读写延迟', 'ms', [line('读等待', 'disk.read_ms'), line('写等待', 'disk.write_ms', 'amber')],
              '每个采样区间的平均等待'),
          chart(
              '每秒 I/O 操作', 'IOPS',
              [line('读取', 'disk.read_iops'), line('写入', 'disk.write_iops', 'mint')],
              '系统盘 · 读写完成速率'),
          latency('block.read', '请求延迟', '读取', '写入'),
          chart(
              '内存与 I/O 压力', '%',
              [line('内存', 'psi.memory_some', 'purple'), line('I/O', 'psi.io_some', 'amber')],
              'PSI · 至少一个任务等待资源的时间占比'),
          chart(
              '内存换页', 'B/s', [line('换入', 'mem.swap_in_bps'), line('换出', 'mem.swap_out_bps', 'mint')],
              '主机交换区流量')
        ],
        footer: ['block']
      };
    case 'ai':
      if (id==='sg') return remoteAI(target);
      return {
        stats: [
          stat('服务 CPU 用量', s + 'cpu', 'cpu', 'blue', s + 'weight', '调度权重'),
          stat('服务内存占用', s + 'memory', 'memory', 'mint', s + 'tasks', '任务数'),
          stat('CPU 等待压力', s + 'cpu_some', 'clock', 'amber', s + 'throttled_ms_ps', '限流时间'),
          stat('I/O 等待压力', s + 'io_some', 'disk', 'purple', s + 'majfault_ps', '大缺页')
        ],
        charts: [
          serviceCPU(svc),
          chart('服务内存用量', 'B', [line('内存', s + 'memory', 'mint')], services[svc][1] + '.service'),
          chart(
              '服务资源压力', '%',
              [
                line('CPU', s + 'cpu_some'), line('内存', s + 'memory_some', 'purple'),
                line('I/O', s + 'io_some', 'amber')
              ],
              '服务 cgroup · PSI 部分等待时间'),
          chart(
              '服务磁盘吞吐', 'B/s', [line('读取', s + 'read_bps'), line('写入', s + 'write_bps', 'mint')],
              '服务 cgroup · 块设备 I/O')
        ],
        footer: ['services', 'ai'],
        select: 'ai'
      };
  }
}

// Never turn nulls, missing keys or non-finite numbers into measured zeroes.
export function unitFor(key) {
  const k = key.split('.').pop();
  if (k.endsWith('_bps')) return 'B/s';
  if (k.endsWith('_ms_ps')) return 'ms/s';
  if (['tcp.out_ps', 'tcp.in_ps', 'tcp.retrans_ps'].includes(key)) return '段/s';
  if (k.endsWith('_ps') || key.startsWith('net.')) return '次/s';
  if (k.endsWith('_ms')) return 'ms';
  if (['busy', 'system', 'user', 'steal', 'iowait', 'cpu', 'used_pct', 'util'].includes(k) ||
      k.endsWith('_some'))
    return '%';
  if (['available', 'swap_used', 'memory', 'total', 'used'].includes(k)) return 'B';
  return '';
}

export function formatted(n, unit = '', digits = 2) {
  if (!Number.isFinite(n)) return ['—', ''];
  if (unit === 'B' || unit === 'B/s') {
    const labels = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
    const i = Math.min(labels.length - 1, Math.floor(Math.log(Math.max(1, n)) / Math.log(1024)));
    n /= 1024 ** i;
    unit = labels[i] + unit.substring(1);
  }
  if (unit === 'ms' && n > 0 && n < 1) {
    n *= 1000;
    unit = 'µs'
  }
  if (unit === 'ms' && n >= 1000) {
    n /= 1000;
    unit = 's'
  }
  const prec = n >= 100 ? Math.min(digits, 1) : digits;
  const text = n > 0 && n < 10 ** (-prec) ? '<' + 10 ** (-prec) : String(Number(n.toFixed(prec)));
  return [text, unit];
}
export function format(n, unit, digits) { return formatted(n, unit, digits).join(' ').trim() }
export function clock(sec, date = false) {
  const d = new Date(sec * 1000), pad = n => String(n).padStart(2, '0');
  if (!Number.isFinite(d.getTime())) return '—';
  return (date ? pad(d.getMonth() + 1) + '/' + pad(d.getDate()) + ' ' : '') +
      [d.getHours(), d.getMinutes(), d.getSeconds()].map(pad).join(':');
}
