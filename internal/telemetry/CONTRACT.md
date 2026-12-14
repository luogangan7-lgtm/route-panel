# 观测 · OBS

对应 [RP-02、03、05](../../docs/architecture/BASELINE.md)。RuntimeSnapshot 是读模型，不持有配置写入口、数据库表或测速会话。窗口在进程内有界存放，刷新不触发代理重启。

- ObserveRuntime 输入设备身份和已有游标。返回采集时间、启动代号、来源、当前模式、配置指纹、池标识、成员版本、来源、组链及实际出口。页面开启时共享采样，多个观察者不倍增采样请求。
- ObserveTraffic 分开对待瞬时速率与累计字节。对于累计计数器，仅在同一启动代号、时间前进、计数未回退时计算差值。缺口用断线表示，不补零。图例标清内核、接口或终端范围。
- ObserveSwitch 按来源和节点的组合身份记录切换前后、观测区间和证据来源。有明确内核事件才记录原因，轮询只表明观察到变化。采样空窗不扩写成完整历史。
- HealthSummary 将管理访问、内核、可达性、规则状态和终端隐私检测分别建模。附 evidenceAt / source / stale。状态为 unknown、observed 或 unavailable。隐私结论另带测试环境、时间和归属，不能从策略开关推断。
- 输出只含不透明标识和许可的统计数据，不保存目标清单、家庭 IP 或浏览记录。设备级详情尚无授权和留存策略时不采集。

**验收**　监控端口关闭但数据面正常、零速率、计数重置、长连接切换、断线后首次采样、离开页面、同一时刻多个浏览器。

## 只读命令

A02 的 [命令行入口](../../cmd/routepanel/main.go) 只直接连接同一主机上已授权的 Mihomo v1.19.35。它不监听端口，不连接华硕远程域名，不处理 MC2 管理会话。华硕设备读数走[独立的可见页面采样](#华硕网络地图)。Figma 原型仍用示例。[实机交付门槛](../../docs/architecture/BASELINE.md#交付门槛)保持不变。

```sh
go run ./cmd/routepanel --help
go test -count=1 ./internal/telemetry/... ./cmd/routepanel
```

以上步骤无需控制器。下列命令只用于可信隔离环境。调用方应先确认本机端口确由获准的控制器占用，再由进程环境注入 `ROUTEPANEL_MIHOMO_TOKEN`。凭据不进入命令行、查询串、仓库和输出。端口没有默认值，示例的 9090 只代表测试端口。构建产物放在仓库外的临时目录。

```sh
go run ./cmd/routepanel snapshot -port 9090 -samples 2
```

每次打印一行 JSON。省略 `-samples` 时只读一次，最多 30 次。直接执行编译后的程序时，退出码 0 表示这批请求的六类读数均已取得，1 表示读取不完整或输出失败，2 表示参数或认证材料无效，130 表示用户中断。组内某个节点归属仍可能未知。退出码不表示网络连通。

### 读取什么

| GET 入口 | 保留的证据 | 无法据此证明 |
|---|---|---|
| `/version` | 先不带凭据请求，要求 401 和预期的 JSON 拒绝响应，再在同一连接上携带认证读取版本。仅识别带 Meta 标志的目标版本 | 接口要求认证不证明进程身份。版本号不能充当启动代号 |
| `/configs` | 仅保留 rule、global 或 direct 模式 | 配置内容、版本指纹、跨重启持久性 |
| `/group` 与 `/providers/proxies` | 组类型、报告的成员数、来源及节点数。单一匹配时可关联下一层组或来源内的节点。重名、多次出现、缺失来源或负载均衡保留未知 | 订阅地址、稳定的业务池身份、检测存活率或某条长连接的出口。Compatible 集合不单独计算为订阅 |
| `/providers/rules` | 内核报告的集合数与条目数之和 | 规则生效顺序、首条命中或隐私保护 |
| `/traffic` | 首个完整换行样本中的上传、下载字节每秒与累计字节。数值按十进制字符串输出 | 主动带宽实测、订阅扣费量、特定节点或设备流量 |

一次采集只连 `127.0.0.1` 的指定端口，同一 TCP 连接中依次发送七次 GET。连接中断不在本轮重连。上游配置可能在两次请求之间变化，组的选择仅是本轮报告，不能作为配置写入依据。不会调用日志、连接详情、健康检查、主动延迟、更新或重载接口。组查询可能触发内核自身的选择缓存计算。

### 不确定性与资源

- `observed` 表示取得该项读数，`unknown` 表示证据不足，`unavailable` 表示采集不可用。空数组和 0 可被明确观察到。缺字段、非预期格式、请求失败或权限拒绝不会补成 0。认证中断时整轮丢弃，停止后续采集。来源与组使用每个客户端随机生成的密钥计算不透明标识，不跨客户端拼接历史。
- `evidenceAtMs` 是本轮完成时的 Unix 毫秒。超过三个正常周期或时钟倒退，使用方按 `Snapshot.Stale` 视为过期。直接 API 无可信启动代号，省略 `bootId`、差值及切换记录。仅具备可靠代号的输入在连续区间比较累计计数和来源内的选择变化。MC2、转发、真实出口、互联网可达性和终端隐私独立保持未知。
- 每轮 4 秒。响应头限制 16 KiB。版本和流量单行各 1 KiB，配置 64 KiB，组和规则各 256 KiB，节点来源 512 KiB。禁止跨主机、重定向、代理和压缩。只保留白名单字段，丢弃原始名称、地址、配置、连接及错误正文。
- 每个 [Stream](adapters/polling/stream.go) 限一个受信控制器和授权上下文，订阅者共用两秒一次的采样。缺少控制器或流量读数时退避至最多 30 秒。只向慢消费者保留最新一帧。最后一个订阅者离开会取消在途采集。不同命令行进程不共享凭据或窗口。
- [观测用例](application/observe.go) 在内存保留最近一分钟，最多 30 个点。无有效速率的点留空，计数器回退、启动变化、长缺口或失去授权时断开历史。命令行只输出当前帧。

### 依据与复验

2026-12-14 UTC 对照 [官方 API](https://wiki.metacubex.one/api/) 和 [Mihomo v1.19.35](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.35) 的 [认证与流量响应](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/hub/route/server.go)、[统计窗口](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/tunnel/statistic/manager.go)、[组列表](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/hub/route/groups.go)、[提供方](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/hub/route/provider.go) 与 [自动优选](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/adapter/outboundgroup/urltest.go)。目标内核支持的读取能力不代表 MC2 已经提供可安全接入的入口。

在 macOS ARM64 的隔离测试中，只允许本机入站，使用临时配置和两个 inline 代理来源、一个含两条域名的规则集。分别用不同名称和重复名称核对每轮两次输出、未知出口和命令退出后的内核存活。CI 使用 [回环服务](adapters/mihomo/client_test.go) 和 [虚拟时间](adapters/polling/stream_test.go)，不下载内核。华硕上的鉴权、可用接口、CPU、内存和关闭页面后的实际转发均需另验。

## 只读仪表盘

从仓库根目录执行以下命令。输出目录仅限本人访问。新文件可直接在本地浏览器打开，无需安装 Web 服务或加载线上资源。

```sh
umask 077
view=$(mktemp -d)
go run ./cmd/routepanel dashboard > "$view/RoutePanel.html"
printf '%s\n' "$view/RoutePanel.html"
```

- **打开已有采样**　点「打开采样」→「打开文件」，选择下节的华硕 JSONL 或上文的 `snapshot` 输出。单个文件最多 8 MiB、30 帧且只能有一种来源。不会同时展示两个设备或两次采样的状态。「返回原页」恢复初始视图。遇到坏文件保留上次打开的内容。
- **跟随采样**　支持文件选择句柄的浏览器会显示「跟随文件更新」。选择正在写入的同一份 JSONL，每两秒读取一次完整行。隐藏页面暂停，恢复后重新读取，超过 6 秒或本机时间倒退标记过期。「停止跟随」停止读取，保留快照。文件读取与外部采样进程相互独立。浏览器不支持时可等命令结束再打开文件。
- **查看图表**　点「明细」查看每帧时间和速率，也可在图表聚焦后用方向键查看。零是观测值，横线是没有读数。最多展示最近 60 秒内的 30 帧，断线、计数回退和重启分隔窗口。小于 0.01 的正值单独标出。所有时间按查看者的本地时区显示。
- **内核快照**　只在具备上文控制器权限的本机执行 `go run ./cmd/routepanel dashboard -port 9090 -samples 3 > "$view/kernel.html"`，读取同一观测用例的最后状态与有效窗口。也可将 `snapshot` 标准输出保存到新的 JSONL。速率用十进制 Mbps，累计字节与规则条目数保留精度。组内选择是该次读取的来源或下一层组，实际连接出口保持未知。
- **边界**　页面禁止联网，不写浏览器持久存储。私有文件包含时间和汇总数值，仍需妥善保管。文件格式检查无法证明原始设备身份。内联脚本的 CSP 摘要随生成内容计算，不能代替对文件来源的信任。

### 华硕网络地图

[Mac 采样脚本](../../scripts/dev/asus-map.cjs) 只适用于已经授权的 Orca 远程标签页。先在该页自行登录，停在「网络地图」并等待读数稳定。Mac 的 `ROUTEPANEL_ASUS_HOST` 设为已核实的主机名，不含协议、路径、凭据和端口。默认只选当前标签页一次，可用 `ROUTEPANEL_ASUS_PAGE` 指定已有页面 ID。脚本使用 Orca 的绝对可执行路径，不扫描其他标签页。

```sh
umask 077
capture=$(mktemp -d)
printf '%s\n' "$capture/map.jsonl"
node scripts/dev/asus-map.cjs > "$capture/map.jsonl"
```

- 限 HTTPS、指定主机与 `/index.asp`，每轮核对 Orca 返回的页面和地址。仅读取同源状态框内可见的型号、固件、CPU、RAM、接收与发送。页面不匹配、无法读取必要字段时停止。不自动导航、登录、调用插件或提交操作。每次最多 30 次，可在终端按 Ctrl+C 提前结束。
- 支持后台型号 `RT-AX82U`、固件 `3004.388.10_2`。按页面的 KB/s 原样显示设备速率，含管理流量，其他单位留空。取数时间是 Mac 读取页面的时刻，页面自身数据可能滞后。设备字段不补全内核、节点或终端有效性。
- **独立核对报告**　要把已有的多次观察合成单个 HTML，使用 `go run ./cmd/routepanel dashboard -asus < report.json > "$capture/comparison.html"`。这是另一种输入，接收最多 64 KiB 的单个 [deviceReport](adapters/dashboard/router.go)。`samples` 为 60 秒内递增的设备读数，`at` 为 Unix 毫秒。选填的 `plugin` 是两次 MC2 观察及第二次的运行状态，`terminal` 是带时间的用户反馈。缺一项即不显示该项。不要提交真实报告、浏览器截图、配置或密钥。

### 实机对照范围

2026-12-14 UTC，使用现有远程入口。华硕后台版本与 A02 指定的内核版本一致。离开 MC2 页面后，网络地图的设备读数仍有变化，两次 MC2 查看时主进程均正常，启动时间相同，守护进程显示未运行。接入设备的用户反馈国内、海外网站都能访问。未运行主动检测，未证明全程无丢包、实际代理出口或终端隐私。设备读数、插件状态和用户反馈各有独立时间。

核对[原版安装包](../../docs/references/PRIMARY.md)后，跳过会写临时文件的详细状态和在链接中传递控制密钥的跨源面板。未把控制密钥交给浏览器或把适配器暴露到网络。设备本机 API 鉴权、内核流量逐项对照、资源开销和转发影响仍待验证。未部署到路由器。

[桌面总览](https://www.figma.com/design/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=5-2)与[手机总览](https://www.figma.com/design/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=22-149)提供布局、图标和[令牌](../../docs/design/tokens.json)。只读阶段以核对记录、设备资源和明确的来源替代未观测到的默认出口、切换事件、计费量及写操作。手机保留曲线和可展开明细。
