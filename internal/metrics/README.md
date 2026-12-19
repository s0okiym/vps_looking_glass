# Linux 基础指标

采集器只读访问 procfs、sysfs、cgroup v2 与当前网络命名空间的 NETLINK_SOCK_DIAG。初始化一次 `c := metrics.New()`，由一个协程定期调用 `c.Sample()`。输出扁平键值，首帧尚无增量、计数器回退、来源重建、源文件缺失或权限不足时省略相应字段。保留真实零值。统计窗口使用相邻两次调用间的单调时钟间隔。

- 容量用字节，`bps` 表示字节每秒，`ps` 表示每秒，`ms` 表示毫秒。百分数范围 0–100，服务 CPU 每核 100%。
- 以下花括号均表示独立键。服务与网络分组不包含 IP、PID、接口名或动态标签。

| 键 | 含义 |
|---|---|
| `cpu.{busy,user,system,iowait,steal,cores}` | 主机 CPU 使用率、用户态含 nice、系统态含 IRQ 与 softirq、I/O 等待、steal、在线核数。busy 为 user 与 system 之和 |
| `load.{1,5,15}` | 1、5、15 分钟系统负载 |
| `mem.{total,available,used,used_pct,swap_total,swap_used}` | 物理内存与交换空间。已用为 total 减 available |
| `mem.{swap_in_bps,swap_out_bps,majfault_ps}` | 换入换出吞吐和大缺页频率 |
| `psi.{cpu,memory,io}_{some,full}` | 根据 PSI 累计微秒数差值计算时间占比。主机 cpu_full 无定义，省略 |
| `disk.{read_bps,write_bps,read_iops,write_iops,read_ms,write_ms,await_ms,util}` | 根文件系统对应整盘的吞吐、IOPS、读写和合计请求平均耗时、设备繁忙时间占比。无完成请求时省略对应均值 |
| `disk.{total,used,available,used_pct}` | 根文件系统空间。used_pct 按 used / (used + available) 计算，排除预留空间 |
| `net.{rx_bps,tx_bps,rx_drop_ps,tx_drop_ps,rx_err_ps,tx_err_ps}` | 实际设备网卡合计，排除回环、隧道等虚拟接口。无设备网卡时尝试 IPv4 缺省路由接口 |
| `tcp.{in_ps,out_ps,retrans_ps,resets_ps,active_ps,passive_ps,established}` | 主机 TCP 段入、出、重传、发出 RST、主动和被动打开速率，及 CurrEstab 当前值（含 CLOSE_WAIT）。重传段速率不能当作丢包率 |
| `rtt.<组>.{count,samples,p50_ms,p95_ms}` | 活跃 TCP ESTABLISHED 连接数、非零平滑 RTT 样本数、本次快照的最近秩分位数。无有效 RTT 时省略分位数 |
| `svc.<服务>.{cpu,memory,weight,tasks,throttled_ms_ps,throttled_ps}` | 服务 CPU 使用率、内存、CPU 权重、任务数、每秒限流毫秒数、每秒发生限流的周期数 |
| `svc.<服务>.{read_bps,write_bps,majfault_ps,oom_ps}` | 服务读写吞吐、大缺页和 OOM 事件速率 |
| `svc.<服务>.{cpu_some,io_some,io_full,memory_some,memory_full}` | 服务 PSI 压力占比 |

## 分组与部署

采集进程启动时读取 `VLG_PROFILE`，默认采用 mira 的服务清单。SG 端设为 `sg`。两端都根据系统信息识别在线 CPU、网卡和根文件系统所在的磁盘。例如根分区为 `vda3` 时，I/O 取整盘 `vda` 统计，容量取根文件系统。

| 标识 | mira 服务 | sg 服务 | TCP 归类依据 |
|---|---|---|---|
| edge | — | — | 本地 443 |
| stream | — | — | 本地 8443 |
| web | — | — | 本地 8444 |
| nginx | nginx | nginx | — |
| xray | xray | xray | — |
| ssh | ssh | ssh | — |
| docker | — | docker | — |
| studio | voice-design-studio | voice-design-studio | 本地 18086 |
| tts | mira-tts | — | 本地 28100 |
| design | mira-voicedesign | — | 本地 28101 |
| sfx | mira-sfx | — | 本地 28102 |
| llm | llama-qwen9b | — | 本地 28103 |
| tunnel | mira-sg-tunnel | — | 非回环连接的 socket cgroup ID |
| other | — | — | 未匹配连接 |

服务名对应 `system.slice/<服务名>.service`。采集器每次采样重新检查 cgroup，缺失时省略其指标。重建后按新 cgroup 重新计算增量。Docker 的统计仅覆盖该服务的 cgroup，其他 scope 下的容器不在其中。

SG 的 28100–28103 是 SSH 反向转发端口，RTT 只反映本机连接段，无法据此估算跨机时延或模型响应耗时。SG 的 `ssh.service` 同时承载普通登录，因此采集器只在 mira 上通过专用服务定位隧道。SG 不输出 `probe.tunnel`、`net.tunnel.*`、`rtt.tunnel.*` 和 `svc.tunnel.*`。

通过 IPv4 和 IPv6 的 SOCK_DIAG 查询内核 TCP_INFO。仅使用端口、cgroup ID、RTT 和临时回环判断。回环连接保留服务端，未知回环端口保留较小端口方向。每次快照最多处理 65,536 个套接字。遇到截断、超时或超限时丢弃整个快照。短连接可能错过，同一长连接可出现在多次快照。分位数只描述本次采样，不能通过简单平均获得整段时间内所有连接的真实分位数。

systemd 需要允许 AF_NETLINK 并看到目标网络命名空间和 procfs。服务读写优先使用 io.stat，缺失时尝试同一 cgroup 直属进程的 /proc/<pid>/io 差值。后者需要相应的只读权限，可能漏掉短命进程或子组。无需为此打开额外特权。无法可靠读取时省略相应值。

单元测试使用 `go test ./internal/metrics`。附加的 Linux 只读冒烟检查可通过 `VLG_LIVE=1 go test -v -count=1 ./internal/metrics -run TestLive` 执行。
