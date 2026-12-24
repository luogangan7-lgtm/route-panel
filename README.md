# RoutePanel

管理多条订阅，用订阅池分流，在真实路径上测带宽。面向 ASUS RT-AX82U V2 的中文管理界面。

**[软件中心版](docs/engineering/CENTER.md)** 从路由器管理页直接打开，无需浏览器配对；可预览单条订阅、选择节点、启停和回退；路由模式下「订阅管理」可录入多条订阅链接（`router_source_add`/`router_source_remove`；来源可加入节点池）。`engine_memory` / `network_conflict` 页面有一键前置按钮（`router_memory_fix`、`router_conflict_fix`）。本机代理默认关闭。实机试装、家庭终端接管和多来源写回分别验收。

**[独立运行版](docs/engineering/STANDALONE.md)** 在 Linux 本机直接管理 Mihomo。可预览多来源和分流规则，确认后启动、读取流量及实际出口、回退或停止。自用 ARMv7 包独立校验，默认仅回环，未开放接管家中终端。

**[华硕访问验证版](internal/telemetry/CONTRACT.md#华硕只读插件)** 仅用于核对登录保护与卸载回退。私有采样已关闭，无需选择查看凭证。路由器上的内核读数和实际出口尚未开放。

**[本地仪表盘](internal/telemetry/CONTRACT.md#只读仪表盘)** 可打开华硕网络地图摘要或 [Mihomo 采样](internal/telemetry/CONTRACT.md#只读命令)。用 `-active` 查看内核上下行、实际节点、来源和连接数。获授权的 [Linux 本机采集](internal/telemetry/CONTRACT.md#linux-本机采集)连续读取后，在「连接与来源」查看每个出口的可比连接数和收发均速。采集不探测公网 IP，内核进程变化时停采。下方 Figma 原型使用示例数据。

在仓库根目录运行 `go run ./cmd/routepanel dashboard > /路径/新文件.html`，双击生成的网页，点「打开采样」。使用新的私有文件，别覆盖已有快照。Mac 上可[从已登录的网络地图采样](internal/telemetry/CONTRACT.md#华硕网络地图)。

[总体架构与约束](docs/architecture/BASELINE.md) · [桌面交互](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=5-2&starting-point-node-id=5%3A2&scaling=scale-down&content-scaling=fixed) · [手机交互](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=22-149&starting-point-node-id=22%3A149&scaling=scale-down&content-scaling=fixed) · [Figma 设计源文件](https://www.figma.com/design/nELfoiFKIoc7X8sO98kBVR/RoutePanel)

[![桌面总览，显示默认池出口、流量和切换记录](docs/design/previews/overview.png)](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=5-2&starting-point-node-id=5%3A2&scaling=scale-down&content-scaling=fixed)

## 在交互原型中试试

1. [订阅池](docs/design/previews/pool.png) 中取消家庭订阅，预览后只用旅行订阅。回到总览，查看节点数和来源。
2. [订阅管理](docs/design/previews/sources.png) 中添加第三条示例订阅。导入后有 9 个节点，默认池仍是 7 个。确认加入后再查池内清单。
3. [从链接添加规则](docs/design/previews/rule-source.png)，选择每天检查，预览并确认。模拟次日检查，查看[同一来源的更新](docs/design/previews/rule-update.png)。

[场景与设计参考](docs/design/PROTOTYPE.md) · [交互核对记录](docs/design/VALIDATION.md) · [测量样例](docs/design/previews/measurement.png)

## 开发入口

- [项目决策](docs/adr/0001-control-plane.md) · [一手依据](docs/references/PRIMARY.md) · [开发规范](docs/engineering/DEVELOPMENT.md)
- 在仓库根目录执行 `scripts/dev/verify`。需要 Go 1.26、Node.js 22 或 24、Python 3、POSIX shell 和 OpenSSL。覆盖架构约束、领域样例、只读采集、仪表盘数据、导出交互关系及华硕安装与回退。
- `go run ./cmd/routepanel --help` 查看用法。`go test -count=1 ./internal/telemetry/... ./cmd/routepanel` 只用本机合成数据，无需设备或真实凭据。
- [交付使用入口与当前交付态](docs/engineering/BUILD14-DELIVERY-BOOTSTRAP.md#7--交付使用入口面向使用者)（访问、一键前置、六页导航、已知边界与证据索引）。
- [设备对照的范围](internal/telemetry/CONTRACT.md#实机对照范围) · [交付门槛](docs/architecture/BASELINE.md#交付门槛)。实机内核接入与部署已在 ASUS RT-AX82U V2（固件 3004.388.10_2）上完成多轮闭环验证，证据见[真机实测记录](docs/engineering/REAL-DEVICE-AX82U-TAKEOVER.md)；整机重启后的注册/配置保留与页面状态读取已实测（不自动开机），IPv6、DNS/WebRTC 泄漏与多终端并发等仍为 UNKNOWN。
