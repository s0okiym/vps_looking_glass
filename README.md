# Looking Glass

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)

支持单机和双节点的 Linux 内核观测工具，面向同时运行网站、SSH 隧道和本地推理服务的小型服务器。后端用 Go 和 SQLite，内核探针用 C 与 libbpf CO-RE，中文界面使用内嵌的 HTML、CSS 与原生 JavaScript。

- **系统总览**联动展示资源压力、TCP 往返时延、服务用量和探针状态。
- **网络分析**按公网、回环服务和隧道分组，分开看 TCP 重传事件、SYN-ACK 重传、连接状态和主机 TCP 段计数。
- **CPU 调度**对照虚拟机 steal、服务权重、限流、CPU 压力与短时唤醒等待直方图。
- **磁盘与内存**查看系统盘吞吐、请求等待、换页和深度诊断期间的块请求延迟分布。
- **AI 服务**切换语音、音效和语言模型服务，查看各个进程组的资源压力。单次模型推理时间需要另行提供应用计时。
- **双机对比**在相同时间轴上叠加两台主机的指标，按节点区分实时、过期和离线缓存。

## 部署

目标环境为使用 systemd、cgroup v2、内核 BTF 的 Linux。实测 Debian 13、Linux 6.12、x86-64。先确认存在 `/sys/kernel/btf/vmlinux`。安装目标机需要允许使用 BPF 与 perf 相关能力。维护时建议在同版本环境构建。

构建需要 Go 1.23 或更新版本、C 编译器、带 BPF 后端的 Clang、bpftool、pkg-config 和相应开发库。测试另外使用 Python 3 和支持 ES 模块的 Node.js 22.7+。Debian 示例命令如下。

```bash
sudo apt-get install --no-install-recommends build-essential pkg-config clang bpftool \
  libbpf-dev libelf-dev zlib1g-dev libsqlite3-dev golang-go openssl iproute2
go mod download
make build
sudo ./deploy/install.sh  # 主节点或独立面板。sg 见下文的 --node 模式
systemctl status vlg-agent vlg-web
```

安装脚本在本地创建两个系统账号，安装二进制、服务单元和随机口令，并启用开机启动。更新时重新构建、再运行安装脚本，保留原口令和数据库。仅重启这两个服务。安装前请检查服务名称和端口映射是否适合当前主机。

### 使用面板

首次访问采用浅色主题。右上角的日月按钮可在明暗主题间切换，选择保存在当前浏览器中，面板和文档共用。趋势图右上角可放大单图，方向键联动查看采样，按 Esc 关闭。点击顶部“技术文档”可打开[实现说明](web/guide.html)，其中包含数据流和调度等待的 SVG 图、指标解释、排查示例与源码链接。

### 登录

Web 端仅监听服务器的 `127.0.0.1:19090`。在工作电脑上将 `my-server` 换为自己的 SSH 别名。

```bash
ssh -N -o ExitOnForwardFailure=yes -L 127.0.0.1:19090:127.0.0.1:19090 my-server
```

保持该终端连接，在另一个终端通过 `ssh -t my-server 'sudo /usr/local/bin/vlg password'` 获取口令，打开 [本地面板](http://127.0.0.1:19090/)。若本地端口已占用，可以改变转发参数中的第一个端口。口令不放进 URL。默认只接受本机 Host 和同源表单，使用 HttpOnly、SameSite=Strict 会话，12 小时到期。重启 Web 服务会清空本地口令会话。

### 可选的 HTTPS 公网入口

适用于同机 Nginx 和已有有效证书的域名。优先使用独立域名，其他同源站点的脚本可以在已登录浏览器中请求监控数据。保留回环监听和 SSH 转发，无需开放 19090 端口。以下示例使用 `monitor.example.org`，部署前应将其替换为实际域名。

1. 备份现有配置，确认站点没有使用 `/looking-glass/`。在 `/etc/vlg/web.env` 中写入 `VLG_PUBLIC_HOST=monitor.example.org`，域名使用小写，无端口和路径。文件应由 root 持有，权限 0600。执行 `sudo systemctl restart vlg-web`。
2. 将 [限速配置](deploy/nginx/vlg-limits.conf) 安装到 Nginx 的 `http` 上下文中，例如 `/etc/nginx/conf.d/vlg-limits.conf`。将 [路由配置](deploy/nginx/vlg-location.conf) 中的示例域名全部替换，保存为 `/etc/nginx/snippets/vlg-location.conf`。只在对应的 HTTPS `server` 块中添加 `include /etc/nginx/snippets/vlg-location.conf;`。代理必须固定 Host 和 HTTPS 协议头，保留原始请求路径。
3. 执行 `sudo nginx -t && sudo systemctl reload nginx`。用无痕窗口访问 `https://monitor.example.org/looking-glass/`，应进入口令页。确认匿名访问 `/looking-glass/api/history` 返回 401，登录后可查历史，退出后再次返回 401。
4. 关闭公网入口时删除该站点的 include，检查配置后重载 Nginx。若已启用下文的链接授权，先移除对应的 systemd 配置片段并执行 `sudo systemctl daemon-reload`。移除 `VLG_PUBLIC_HOST` 并重启 `vlg-web`，即可只保留本机访问。确认没有其他引用后可移除两个 Nginx 配置文件。

默认口令模式下，公网和本机共用同一个随机口令，各自管理会话和失败次数。公网会话有效期为 2 小时，Cookie 启用 Secure、HttpOnly 和 SameSite=Strict。口令泄露会暴露内核版本、服务负载和历史指标，请及时轮换。网页仅提供查看功能，诊断命令仍需在服务器上运行。模板针对无法可靠识别访客 IP 的环境，对全站面板和登录请求分别设置共享限额。大量请求可能让正常登录也收到 429，此时可通过 SSH 入口访问。

### 可选的链接授权

如需在公网通过专属链接授权浏览器，先配置上面的 HTTPS 入口及最新限速模板，再执行下列步骤。SSH 本地入口继续使用原有口令。服务器仅在启用配置片段且能读取独立凭据时启用此模式。

```bash
sudo sh -ec 'umask 077; set -C; openssl rand -hex 32 > /etc/vlg/link-key'
sudo install -Dm644 deploy/link-access.conf /etc/systemd/system/vlg-web.service.d/link-access.conf
sudo systemctl daemon-reload
sudo systemctl restart vlg-web
```

在可信终端中打印专属链接，替换下面的示例域名。链接可重复授权，请妥善保管，不要写入仓库或日志。

```bash
sudo sh -c 'printf "https://monitor.example.org/looking-glass/#key=%s\n" "$(cat /etc/vlg/link-key)"'
```

- 首次打开链接时，浏览器移除地址栏的片段，通过同源 HTTPS POST 将 key 交给 `api/session/claim`。后续收藏普通面板地址即可。无会话的浏览器只能看到引导页，历史 API 返回 401。
- 每个浏览器的授权固定为 400 天。Cookie 使用 Secure、HttpOnly、SameSite=Strict，路径为 `/looking-glass/`。服务器按最初的截止时间校验，不随访问延长。清除 Cookie、退出、授权到期或更换浏览器后需再次使用链接。
- `/var/lib/vlg/sessions.db` 保存令牌与凭据的摘要和过期时间，最多保留 64 个会话，重启后仍可使用。点击退出仅撤销当前会话。链接授权的面板隐藏主机名、内核版本和未列入展示清单的诊断目标，仍会展示服务资源、告警和网络趋势。
- 链接泄露时，执行下列命令轮换 key 并使旧会话失效，再分发新链接。切回公网口令模式时移除 `link-access.conf`，重新加载 systemd 配置并重启 Web 服务。若将来再次启用，先更换 key 避免恢复旧授权。

```bash
sudo sh -ec 'umask 077; openssl rand -hex 32 > /etc/vlg/link-key.next && mv /etc/vlg/link-key.next /etc/vlg/link-key'
sudo systemctl restart vlg-web
```

### 可选的双节点部署

默认只启用本机。双节点模式下，在 mira 的节点选择器中切换 **mira**、**sg** 或 **双机对比**。可收藏 `?node=mira`、`?node=sg` 或 `?node=compare` 的面板地址，仍需浏览器授权。各节点的历史库、告警与基线相互独立。浏览器继续使用 mira 的登录会话，不能直接访问 sg 的内部数据接口。数据路径和回环时延的解释见[技术文档](web/guide.html#nodes)。

| 访问方向 | 回环端口 | SSH 类型 | 监听进程与用途 |
|---|---|---|---|
| mira → sg | 29100 | LocalForward | mira 端 SSH 客户端接收只读查询，sg 端 vlg-node 提供本地统计与历史数据 |
| sg → mira | 28100–28103 | RemoteForward | 可选的业务端口，依次为语音合成、音色设计、音效和语言模型。sg 端仅观测到本地转发段 |

先确认有一条从 mira 发起的 SSH 连接，配置含 `LocalForward 127.0.0.1:29100 127.0.0.1:29100`。对应端口在 mira 应由 SSH 持有，在 sg 部署前应空闲。已有映射时不要再启动第二条隧道。sg 的 BTF、动态库和内核能力要求与本机一致。两端应保持时钟同步。

1. 生成独立的 32 字节随机令牌，编码为 64 位小写十六进制，通过受信 SSH 安全复制到对端。两台主机都保存为 `/etc/vlg/peer-token`，root 持有，权限 0600。它与访问链接及本地口令相互独立。首次安装可在 mira 的 root 终端运行下面的命令，先确认 sg 是正确的 SSH 别名。

```bash
(umask 077; set -C; openssl rand -hex 32 > /etc/vlg/peer-token)
ssh sg 'set -euC; install -d -m0700 /etc/vlg; umask 077; cat > /etc/vlg/peer-token' < /etc/vlg/peer-token
```

2. 在 sg 构建同版本程序，或从兼容的构建环境复制 `bin/vlg`、`bpf/build/vlg-probe` 和 `deploy/`。运行 `sudo ./deploy/install.sh --node` 并检查 `systemctl status vlg-node vlg-agent`。脚本设置 `VLG_PROFILE=sg`，让采集器向本机数据服务发送 Unix 数据报。只有采集器持有探针权限。sg 不安装公网页面入口，不需要 mira 的登录凭据。
3. 在 mira 更新面板程序后执行以下命令。已有面板启用节点查询只需要重启 Web 服务，首次切换到带新服务清单的采集器版本时也需要重启采集器。

```bash
sudo install -Dm644 deploy/sg-peer.conf /etc/systemd/system/vlg-web.service.d/sg-peer.conf
sudo systemctl daemon-reload
sudo systemctl restart vlg-web
```

4. 从 mira 执行 `curl -s -o /dev/null -w '%{http_code}\n' 'http://127.0.0.1:29100/v1/history?range=15m'`，无令牌时预期返回 401。经授权打开面板，检查两台主机各自的 CPU 核数、采集时间、网络探针、服务和对比趋势。切换到 sg 的 AI 页查看转发入口统计，模型资源在 mira 查看。各主机的诊断命令只在对应主机本地执行。

只有查看者请求 sg 时，mira 才会通过固定的回环地址查询。首次按所选范围拉取压缩数据，后续重取上次最新样本所在时间桶及之后的部分。各时段有独立的内存缓存，三秒内合并重复查询。请求超时五秒，失败后返回带 `offline` 标记的原时刻缓存。该范围无缓存时返回 503，本机继续提供服务。双机图按相同 Unix 时间桶对齐，缺失样本保持空白。节点服务无诊断命令、浏览器会话或任意代理功能。

需要回退时，移除 mira 的 `sg-peer.conf`，执行 `systemctl daemon-reload` 和 `systemctl restart vlg-web`。如需停止 sg 采集，在 sg 执行 `systemctl disable --now vlg-agent vlg-node`。保留数据库和现有 SSH 转发。令牌轮换时安全替换两端令牌并分别重启 sg 的 vlg-node 和 mira 的 vlg-web。

### 诊断

下列命令在服务器上运行，命令在收到第一条数据后返回。面板按选择的时间范围显示诊断样本。调度与块设备诊断互斥，60 秒后自动结束。指定的 system.slice 服务必须正在运行。

```bash
sudo vlg diagnose sched mira-tts.service
# 等上一次诊断结束，再启动块设备分析
sudo vlg diagnose block
```

如需在任务执行前取样，先启动诊断，收到 OK 后再运行任务。调度图中“抢占”也包含仍可运行的线程主动让出 CPU 的情况。观察目标是服务及其子组。在终端直接运行的命令行推理进程不会被常驻服务的过滤器捕获。

### 停用、回滚与口令轮换

仅保留基础采集时，在 `/etc/vlg/agent.env` 中设置 `VLG_SYSTEM_ONLY=1`，重启 `vlg-agent`。重新启用时移除该项后再次重启。仅停止采集器即可卸载其持有的探针。程序不固定 BPF 对象到文件系统。

```bash
sudo systemctl disable --now vlg-agent.service vlg-web.service
sudo bpftool prog show | grep vlg_   # 正常情况下没有本项目残留
```

恢复时用 `sudo systemctl enable --now vlg-web vlg-agent`。回退代码时在单独的检出目录构建选定版本，执行该版本安装脚本。保留数据库前请确认格式兼容，备份运行中的数据库可用 SQLite 的在线备份功能。不要单独复制打开的主库文件。

轮换口令会注销已有的口令会话。链接授权使用独立凭据，轮换方法见上节。只在主机上执行，避免记录口令。

```bash
sudo sh -ec 'umask 077; openssl rand -hex 18 > /etc/vlg/password.next && mv /etc/vlg/password.next /etc/vlg/password'
sudo systemctl restart vlg-web
```

## 架构与维护

```text
vlg-probe (C / libbpf)  ── 每秒 JSON ─┐
procfs、cgroup v2、SOCK_DIAG ─────────┴── vlg-agent
                                              │ 单向 Unix 数据报
                                              ▼
                                   vlg-web ── SQLite (WAL)
                                      │
                               本机 127.0.0.1:19090
```

| 目录 | 职责 |
|---|---|
| [bpf](bpf/README.md) | TCP、调度、块设备探针，编译及数据协议 |
| [internal/metrics](internal/metrics/README.md) | 内核基础指标、TCP 套接字诊断、systemd 服务分组 |
| [internal/agent](internal/agent) | 管理探针生命周期、重试、命令校验、按窗口输出 |
| [internal/record](internal/record) | 数据模型、时间加权、直方图与分位数 |
| [internal/store](internal/store) | SQLite 事务、保留和降采样 |
| [internal/panel](internal/panel) | 登录鉴权、采样健康、告警、历史 API、节点间增量查询 |
| [web](web) | 中文面板、联动 SVG 趋势图、登录、移动端布局 |
| [deploy](deploy) | systemd 权限和资源约束、安装脚本、Nginx 模板 |

更换服务时同步检查 `internal/metrics/service.go` 和 `web/views.js`。调整网络分组时同步修改 `bpf/protocol.h`、`internal/metrics/diag_linux.go` 与 `web/views.js`。隧道临时端口每 30 秒校验一次，变化时重建网络探针。新增直方图区间需一起更新 C、Go 与前端的桶上界和相关测试。

### 数据口径与资源

- 常驻采集每 5 秒上报，深度诊断期间每秒上报。原始数据保留 24 小时，1 分钟与 15 分钟汇总保留 14 天。查询范围有 15m、1h、6h、24h、7d 和 14d。无样本时保留缺口。
- 库位于 `/var/lib/vlg/history.db`，默认 4 KiB 页，主库上限 384 MiB，给 WAL 和维护留出余量。写入失败时继续展示实时数据并在面板提示。告警记录最近 64 次状态变化，驻留在 Web 服务内存。
- 用户态网络采集从活跃连接读取平滑 RTT。时间汇总为快照分位数的时间加权平均。深度诊断先合并直方图再计算分位数。TCP 重传事件与线路丢包率不可互换。判断某一运营商的情况需要相应的客户端观测。
- CPU、I/O、可用内存以及 RTT 与重传共同升高的告警要求持续 30 秒。公网 RTT 初始门槛 350 ms，积累足够的 24 小时完整样本后引入历史基线。无业务请求时 RTT 为空。
- 采集服务使用 CAP_BPF 与 CAP_PERFMON。启用该单元的 [IOAccounting](https://man7.org/linux/man-pages/man5/systemd.resource-control.5.html) 会让同级 cgroup 可以提供 I/O 计数，没有为业务服务设置 I/O 权重或限额。Web 服务无 BPF 能力，不能下发诊断命令。服务不采集包体、请求参数、语音文本或提示词，地址与内核指针不写入数据库。

### 开发与验收

```bash
make check           # go vet 和模块完整性
make test            # Go、C 助手参数、前端测试
make race            # Go 竞态检测
VLG_LIVE=1 go test -count=1 -tags libsqlite3 ./internal/metrics
sudo make smoke      # 在受控环境实际短时加载三个模式
```

实机测试需要 cgroup v2 子组和块设备支持的构建目录。上线后检查 `journalctl -u vlg-agent -u vlg-web`，确认前端探针状态、数据新鲜度和认证。对外部站点发出少量正常请求，观察建立与关闭事件。先用健康检查验证调度数据，避免在有真实用户的机器上并发压测模型。

如需复盘 AI 并发问题，选维护窗口，固定输入、参考音色、种子、模型、线程和热身条件。依次交错比较单独合成、同时分析音色、同时运行语言模型。将各次应用耗时和相同时间段的调度等待、服务 PSI、steal 与换页对照。小样本报告中位数、最大值和样本数，不把相关性当成因果关系。

## 许可协议

本仓库采用 **MIT + NO CLAUDE License（`MITNC-1.0` / `LicenseRef-MITNC-1.0`）**，完整条款见 [LICENSE](LICENSE)。

`bpf/common.bpf.h` 中的 `char LICENSE[] SEC("license") = "GPL";` 仅为满足 Linux 内核 eBPF verifier 的加载要求而保留，未作改动。
