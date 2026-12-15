# 一手资料和实机证据边界

未单独标注的资料核对于 2026-12-14 UTC。源码结论仅覆盖所列版本。下方将历史设备状态、仓库事实、设计参考和待验证条件分列。

## 最值得借鉴的客户端

[ProjectClash / Clash-Client](https://github.com/ProjectClash/Clash-Client/tree/eb1a375f04784a7344566765c15e5021b002b2db)，提交 `eb1a375f04784a7344566765c15e5021b002b2db`，2026-12-07。它有多端原生工程、独立内核与适配层。ProjectClash 的内核接口不等同于现有 MC2 的 Mihomo 接口。只借鉴职责与反馈机制，不移植 Swift、品牌资源、第三方二进制或脚本。

| 源码位置 | 读到的事实 | RoutePanel 如何采用 |
|---|---|---|
| [依赖锁](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/Dependencies.lock.json) | 固定了 [内核](https://github.com/ProjectClash/Clash/tree/c00c820731bd5b39a1db77e064e0398fd0ff15fe) 和 [适配组件](https://github.com/ProjectClash/Clash-Adapter/tree/9ba5c2724b68c753d57496c1036f4dfb1587e482) 的提交 | 界面、适配器、设备版本单独登记，能力不能跨版继承 |
| [配置快照](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClient/Sources/AppArchitecture/ProfileSettingsFacade.swift)、[规则草稿](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClient/Sources/AppArchitecture/ProfileRulesDomain.swift#L23-L74) | 变更前可表达草稿、校验和应用 | 订阅变更先进入预览，不能直接覆盖运行策略 |
| [活动配置偏差](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClient/Sources/AppArchitecture/RunningCoreDeviations.swift#L20-L68) | 单独描述运行中与期望值的偏差 | 管理页区分意图、已保存版本与真实回读 |
| [探测调度](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClientKit/Sources/ClashClientKit/LatencyProbeScheduler.swift)、[延迟读数](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClient/Sources/ConfigStore/NodeLatencyResults.swift) | 延迟有调度、来源和新鲜度 | 结果绑定节点版本和时间。并发按小设备预算重测，不照搬桌面参数 |
| [流量快照](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClientUI/Sources/ClashClientUI/Features/Home/ClashTrafficFeed.swift)、[速率单位](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClientUI/Sources/ClashClientUI/Design/ClashThroughputFormatter.swift) | 按秒字节数转换速率，流量单独计量 | 观察内核流量和主动传输测试分别建模，统一用 bit/s 展示速率 |

**10 Gbps 的证据级别**　用户提出的体验参考。核对上述源码、依赖锁与对应内核和适配组件后，尚未取得带设备、路径、传输量、测量窗口和原始样本的可重复 10 Gbps 测试报告。仅凭展示数值、延迟或理论上限都不能验证性能。也不能据关键词检索无结果断言其他发行版没有这项能力。

## 当前设备

| 项目 | 可审计来源 | 使用边界 |
|---|---|---|
| 网口 | [ASUS V2 官方规格](https://www.asus.com/th/networking-iot-servers/wifi-routers/asus-gaming-routers/rt-ax82u/techspec/) | 一个 RJ45 千兆 WAN，四个千兆 LAN。只约束相应路径 |
| 订阅、规则、控制面板 | [MC2 发布入口](https://t.me/merlinclashfile/595)、[订阅](https://mcreadme.gitbook.io/mc/base/subscribe)、[自定义规则](https://mcreadme.gitbook.io/mc/base/custom)、[远程访问](https://mcreadme.gitbook.io/mc/function/remote) | 用户界面能力不证明存在受支持的自动化写入接口 |
| 运行与选路 | [Mihomo 控制 API](https://wiki.metacubex.one/api/)、[1.19.35 自动优选](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outboundgroup/urltest.go#L99-L143)、[顺序回退](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outboundgroup/fallback.go) | 运行状态与 MC2 持久配置分开。主动检测策略不能承诺切换时长 |
| 分流输入 | [route-kit 不可变版本 v2026.12.13.1](https://github.com/humaux/route-kit/releases/tag/v2026.12.13.1) | 按目标版本的 SHA256SUMS 与资产格式验证。既有八组是本机子集，不自动选取全部资产 |

12 月 13 日脱敏记录仅作设计基线，未在本轮发起设备连接。保留原件在所有者本机，以下为 SHA-256 指纹，供授权复核。

- MC2 1.3.1 ARM32 安装包 `db4fd17c587b0a133b87b3c15f195622d3a14bac95311c33d6cdecd65ab7a4fb`
- 迁移模板 `a3738aa6b394a6d6ed48c2368ba977b88a64b291554e6e434aac898cfe9bb9bd`
- 迁移核验记录 `a6e18e6757af9bbdcb5b7fee18c0b692b9473c2e5d230f824c16af670a353d91`

模板由 8 个规则集和 15 个原有位置构成。规则源条数与配置位置数口径不同。真实订阅、真实节点名称和 IP 均不作为公开测试数据。

## 内核与软件中心

2026-12-14 UTC，核对上列 MC2 ARM32 原件中的 `install.sh` 和 `scripts/clash_config.sh`。后者第 19、33、522–533、595–617 行确定运行配置、控制器绑定与启动方式。运行期密钥留在路由器内。

- [Mihomo v1.19.35 连接接口](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/hub/route/connections.go)、[链顺序](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/constant/adapters.go#L90-L96)、[连接追踪](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/tunnel/statistic/tracker.go) 与 [统计快照](https://github.com/MetaCubeX/mihomo/blob/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0/tunnel/statistic/manager.go) 确定单次 GET、出口与来源链的对应关系。空连接列表可编码为 null。
- KoolCenter HND [构建](https://github.com/koolshare/rogsoft/blob/d16cfe1c25a38476d1ec05d655dc1b8eaad6e36e/koolcenter/build.sh)、[公共脚本](https://github.com/koolshare/rogsoft/blob/d16cfe1c25a38476d1ec05d655dc1b8eaad6e36e/softcenter/softcenter/scripts/base.sh)、[离线安装](https://github.com/koolshare/rogsoft/blob/d16cfe1c25a38476d1ec05d655dc1b8eaad6e36e/softcenter/softcenter/scripts/ks_tar_install.sh) 与 [卸载](https://github.com/koolshare/rogsoft/blob/d16cfe1c25a38476d1ec05d655dc1b8eaad6e36e/softcenter/softcenter/scripts/ks_app_install.sh) 用于适配 1.9.67 的目录、方法回执与注册条件。隔离核对的 [ARM32 httpdb](https://github.com/koolshare/rogsoft/blob/d16cfe1c25a38476d1ec05d655dc1b8eaad6e36e/softcenter/softcenter/bin-hnd/httpdb) SHA-256 为 `91857cdcddd20d152555529af006aee914528d023422d58654a0f599a86e772c`。组件测试不证明实机管理会话和远程代理的行为。
- 2026-12-14 UTC，对照 [Merlin 自定义页面](https://github.com/Asuswrt-Merlin/asuswrt-merlin.ng/wiki/Addons-API)、3004.388.10_2 的[内存目录](https://github.com/Asuswrt-Merlin/asuswrt-merlin.ng/blob/28de3aab6aed34ffd160d10e0d70308ddbccbb4d/release/src/router/rc/init.c#L20123)和 [ASP 页面处理](https://github.com/Asuswrt-Merlin/asuswrt-merlin.ng/blob/28de3aab6aed34ffd160d10e0d70308ddbccbb4d/release/src/router/httpd/web.c#L25872)。只读核对[目标固件](https://fw.koolcenter.com/KoolCenter_Merlin_New_Gen_388/RT-AX82U_V2/RT-AX82U_V2_3004_388.10_2_nand_squashfs-20251119-0bd1040.pkgtb)的 SquashFS，确认 `/www/user` 指向 `/tmp/var/wwwext`。镜像 SHA-256 为 `c07455b69a9e3a3ba60a631e69e1cf7b96f9d2e25d90d9296541317e59caa3e3`。上游处理函数与镜像路径只说明设计依据，改版固件和远程入口对两个页面的登录要求须在目标设备另验。

- 2026-12-14 UTC，上述 RT-AX82U V2 固件镜像的 `/www/state.js` 第 2122–2132 行将去点的 `firmver` 与完整 `buildno`、非零 `extendno` 拼成后台版本号。文件 SHA-256 为 `4590c7eeff9f7ee338a0f1ff9ea39e182d7ef83d699ae2db75ac600a32a113ac`。同一设备后台的版本接口读回 `3.0.0.4`、`388.10`、`2`，与页面 `3004.388.10_2` 一致。原先假定的 `buildno=388` 在该设备上不成立。

- 2026-12-15 UTC，实机已安装页显示软件中心 1.9.67 和 Magic Catling2 1.3.1。该版对应 [koolcenter/version](https://github.com/koolshare/rogsoft/blob/9452f155b7386f5ac5912324d7430da015f45c60/koolcenter/version) 和 [koolcenter 更新记录](https://github.com/koolshare/rogsoft/blob/9452f155b7386f5ac5912324d7430da015f45c60/koolcenter/Changelog.txt#L3-L10)。[官方开发指南第 4 节](https://github.com/koolshare/rogsoft/blob/9452f155b7386f5ac5912324d7430da015f45c60/%E5%8D%8E%E7%A1%95%E8%B7%AF%E7%94%B1%E5%99%A8%E8%BD%AF%E4%BB%B6%E4%B8%AD%E5%BF%83%E5%BC%80%E5%8F%91%E6%8C%87%E5%8D%97.md#L101-L117)说明同源相对地址、固定方法、无配置更新时的空字段及回执格式，HTTP 200 也可能携带数字错误码。这些资料没有说明调度器如何在每次执行前确认管理会话和请求来源。正常登录能打开网络地图和软件中心，无法据此确认插件方法的授权范围。

## 多订阅与规则来源

以下为 2026-12-14 UTC 对照结果。官方站点描述功能语义，目标版源码用于判断需要验证什么。两者都不能代替这台设备上的持久化及回读测试。

| 证据 | 对设计的影响 |
|---|---|
| [代理集合](https://wiki.metacubex.one/config/proxy-providers/) 与 [策略组](https://wiki.metacubex.one/config/proxy-groups/)（两页落款均为 2026-08-16） | use 可引用特定来源。include-all-providers 会改变该范围。逐来源核对检查目标、记录新鲜度与节点名隔离 |
| [1.19.35 策略组装](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outboundgroup/parser.go#L111-L168)、[自动优选](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outboundgroup/urltest.go#L96-L143) | 文档提示组检测不覆盖 use 引入的全部来源。目标版解析器在指定目标时另向来源登记测试任务。不能推定检测一定存在或一定缺失，须回读各来源与真实结果。优选还受已有选择、存活状态和容差影响 |
| [自动选择](https://wiki.metacubex.one/config/proxy-groups/url-test/) 与 [顺序回退](https://wiki.metacubex.one/config/proxy-groups/fallback/) | 两种选择方式应分开表达。池中没有候选，与所有节点都测不通分别验收。尤其要检查空集合回退的实际行为 |
| [规则集合](https://wiki.metacubex.one/config/rule-providers/)（2026-06-06）、[内容规范](https://wiki.metacubex.one/config/rule-providers/content/)、[控制 API](https://wiki.metacubex.one/api/) | 支持远程来源、格式与行为组合。原生单组更新不能替代版本预览、保护规则审查和跨重启持久性 |
| [RFC 9110 条件请求](https://www.rfc-editor.org/rfc/rfc9110.html#section-13.1.2) | 允许在有已验证缓存时减少重复下载。验证器和 304 不能代替内容校验或完整性证明 |

## 设计与工程来源

- [Alistair Cockburn 的六边形架构](https://alistair.cockburn.us/hexagonal-architecture/) 和 [DDD 限界上下文](https://learn.microsoft.com/en-us/azure/architecture/microservices/model/domain-analysis) 用于界定应用核心的边界。同一进程可以承载多个业务上下文。
- [Lauren Tan 原帖](https://x.com/poteto/status/2111133080526495985) 与 [逐字收录及回链](https://poteto.fyi/en/prompts/the-inverse-pyramid-of-trusting-agents/) 用于开发约束。原帖链接来自收录页，四层次序按可读的收录正文核对。
- [Go 模块布局](https://go.dev/doc/modules/layout)、[GitHub Actions 安全约定](https://docs.github.com/en/actions/reference/security/secure-use) 用于实现项目约束。
- [测量定义与边界](../architecture/BASELINE.md#带宽实测) 和 [视觉参考](../design/PROTOTYPE.md) 分别管理性能证据与体验证据。

## 独立运行版

2026-12-15 UTC 对照 [Mihomo v1.19.35 官方发布](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.35) 的 Linux ARMv7 原件。上游压缩摘要、解压摘要及离线验证入口见[运行说明](../engineering/STANDALONE.md)。不从第三方插件提取执行文件。

- [内嵌代理集合](https://wiki.metacubex.one/config/proxy-providers/) · [代理组](https://wiki.metacubex.one/config/proxy-groups/) · [规则](https://wiki.metacubex.one/config/rules/) · [本机端口](https://wiki.metacubex.one/config/inbound/port/)
- [Hysteria2 出站](https://wiki.metacubex.one/config/proxies/hysteria2/) · [本地合成收端入口](https://wiki.metacubex.one/config/inbound/listeners/hysteria2/) · [v1.19.35 收端参数](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/listener/inbound/hysteria2.go)
- [VLESS 出站](https://wiki.metacubex.one/config/proxies/vless/) · [TLS 与 REALITY](https://wiki.metacubex.one/config/proxies/tls/) · [v1.19.35 公钥和短 ID 解析](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outbound/reality.go) · [VLESS 测试收端](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/listener/inbound/vless.go)及[收端参数](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/listener/inbound/reality.go)
