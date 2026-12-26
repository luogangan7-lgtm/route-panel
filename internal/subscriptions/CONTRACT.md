# 订阅与池 · SUB

对应 [RP-01、RP-02](../../docs/architecture/BASELINE.md#按来源选池)。一个来源对应一条链接，拥有独立的刷新记录和节点目录。一个池引用一组经明确选择的来源。初版无业务表。

| 模型 | 标识与状态 | 禁止混淆 |
|---|---|---|
| SubscriptionRevision | 不透明的 sourceId、不可变 revision、受保护的地址引用、有效期、流量额度、更新时间与结果 | 显示名或完整 URL 都不是主键。额度缺失不代表已用完 |
| SourceNode | sourceId 和来源内稳定 nodeId，绑定当前 revision | 相同显示名可以出现多次。跨源不去重，重命名不得猜测身份 |
| PoolDefinition | 稳定 poolId、成员版本、显式 sourceId 集合、选择方式 | 不持有复制的节点数组。新增来源不得自动获得流量 |
| PoolSnapshot | poolId、成员版本、相关来源版本向量和带来源的候选清单 | 候选资格、探测存活、内核真实使用是三项不同事实 |

## 应用端口

- PreviewSubscription 返回来源及前后版本、节点增减与未变清单、受影响的池。节点身份有歧义时拒绝预览。单来源限额随 S1b 的观察保存，S1c 为有正文的读取补充候选摘要。后续接入新链接时，只在可信入口提交一次，换成不透明引用，仅适配器能读取原始值。只接受节点所需字段，拒绝由来源修改分流、DNS、脚本和控制器。
- PlanPoolMembership 输入池标识、预期成员版本和来源选择。拒绝空选择、重复成员、未知成员和未获授权的来源。解除源前列出被引用的池与规则。若删除会造成悬空引用，先要求重新分配或放弃。
- ResolvePool 接受不可变来源快照，只合并选中来源内的节点。来源身份与节点身份构成唯一键，保持来源内原始顺序，不按显示名合并。不替内核做延迟调度。资格不可确认时不得扩大范围。源有旧清单时，只能在该清单仍符合有效性要求下继续使用。
- 单来源分别保存最近尝试、最近成功和最近失败，以及用量出处。规划中的 QuerySources 与 ObservePool 将汇总各来源的可用节点数和总数。展示池内节点时带来源标签。订阅筛选只改变视图。改变池的成员需要预览与确认。
- 出站端口为读取授权来源、解析受限清单、读取配额和版本。上游超时、空清单、摘要不符或解析失败不替换上一版。自动更新的写主必须唯一。仅在运行控制取得完整回执后推进活动版本。

## 需要验证

- 合成样例中家庭 4 个、旅行 3 个，合并为 7 个。两个“日本 01”分别归属对应来源。只选旅行得到 3 个，来源外同名节点无资格，新增第三条订阅不影响原池。
- 旅行独立更新后，引用它的两个池重算，家庭版本不变，规则仍指向原池。过期预览、并发更新、移除最后来源、全超时和重启分别验证。
- 内核适配必须证明 provider 健康检查、命名隔离、显式来源组合及真实新连接出口。禁止静默改为直连或引入未选来源。失败时不以 UI 状态代替回读。版本 2 由 [coreconfig](../control/adapters/coreconfig/config.go) 把显式 `use`、`url-test` 和来源健康检查写成 Mihomo v1.19.35 配置，字段与明文 HTTP 确认见 [独立运行说明](../../docs/engineering/STANDALONE.md#版本-2回环与路由器)。编译步骤不读取订阅地址。

## RP-01/S1a 离线预览

`application.PreviewSubscription` 接收目标 SourceID、预期基准版本、该来源的当前与候选目录，以及各池的成员版本和显式来源版本向量。调用方提供同一快照中的全部池，目录只携带入口已校验的不透明 NodeID。新增来源用空指针表示无旧目录，基准为 0。刷新要求基准与当前正版本相等，候选版本必须更大。候选为空指针表示获取失败，有目录但节点数为零单独报错。同源身份缺失或重复返回 `ErrAmbiguousNode`，任何拒绝均不返回部分预览。

结果以目标来源及其前后版本限定节点差异。新增和未变按候选顺序，移除按旧目录顺序。只有显式引用目标来源基准版本的池才受影响，按池 ID 排序并附成员版本。第三个来源不会自动入池。该入口仅比较内存快照。

## RP-01/S1b 单来源刷新观察

调用方为每个不透明来源独立持有一份 `application.SourceObservation`，串行调用其 `Refresh`，传入目标来源和预期活动版本、本次检查的截止读数时刻（Unix 毫秒）、活动目录与池快照。`SubscriptionReader` 只读取该授权来源一次，交付已解析、脱敏的目录与元数据。调用方负责授权与标识脱敏。下方 S1c 处理已取得的单份响应。

每次检查时间须递增。观察时间由调用方提供，读取端口交付在该时刻之前或该时刻取得的记录。最近成功观察保留当次目录、成功时间、实际采样时间和到期时间。采样时间须晚于上次成功采样且不晚于本次尝试。旧版本、同一版本的不同节点序列、到期或无效的目录均拒绝。读取失败只记固定错误，保留最近成功记录的原时间与来源。到期时间为零表示未知。`UnexpiredAt` 只在有明示到期时间且位于有效区间时返回真。供应商上报与本地计量分别保留已用和总字节数，`Known` 区分已知零和未知，数值只归属本次读到的来源版本。

新版本按 S1a 交付临时预览，调用方可丢弃。活动版本未变时，只有来源、版本、节点及其顺序完全相同才能更新用量观察。此时前后版本相同，全部节点列为未变，受影响池为空，无需提交。最近成功观察可以领先当前生效版。池成员确认仍走 S2a，活动目录与池只在运行控制核实生效回执后推进。

失败时，`LastFailure` 与 `LastFailureUnixMilli` 一起记录最近一次失败的脱敏原因和检查时间。恢复成功后 `LastAttemptError()` 返回空，历史失败仍保留至下一次失败。尚未尝试时三项时间均为零。来源不匹配或检查时间倒退的请求在读取前拒绝，不改变记录。

## RP-01/S1c 单来源响应读取

[`provider.Reader`](adapters/provider/reader.go) 实现 S1b 的 `SubscriptionReader`。调用方先核准来源和获取路径，限定读取时长与头部大小，提供不透明来源 ID、目录版本、采样时间、单份 Go HTTP 响应及可选的独立可信 SHA-256。一次响应只读一次，由调用方关闭。适配器不接收链接参数、不发起请求、不解析来源外的配置，也不交付可执行节点。仅用于合成响应和离线预览。

- 只接受完整的 200 响应，不接受内容编码、自动解压或部分内容。有长度时须相等，未知长度时必须有独立摘要。正文上限 256 KiB，最多多读 1 个字节判断超限。自算摘要仅标识原始字节，不能证明发布者或用量的真实性。
- 采用 [Mihomo v1.19.35 的 proxies 清单](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/provider/provider.go#L31-L33)的严格 JSON 子集，顶层仅有一个 `proxies` 数组，含 1 至 256 个节点。[独立包节点](../../docs/engineering/STANDALONE.md#节点)中只接收无凭据的 HTTP 与 SOCKS5 回环样例。四个字段须各出现一次，名称按原大小写在来源内唯一且不含替换字符，类型为 `http` 或 `socks5`，服务器为 IPv4 回环地址，端口为 1 至 65535 的整数。拒绝其他字段、重名、嵌套配置、无效 UTF-8 或尾随文档。不会接收规则、脚本、控制器、DNS 或供运行使用的凭据。
- 节点 ID 由来源 ID、名称、类型、服务器和端口的确定性编码取 SHA-256 得到。按清单顺序返回 ID，不返回原值。重排字段不改变节点身份。重命名、端点或协议变更列为移除和新增，不猜测是否同一节点。仅有摘要不意味着匿名化。
- [供应商用量头](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/provider/provider.go#L212-L215) `Subscription-Userinfo` 可省略。只接受一行，最多 1024 字节。[字段](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/provider/subscription_info.go#L18-L46)忽略大小写，以分号分隔，使用非负十进制整数。上传和下载同时提供时相加为已用字节，总量单独记录，已知零与未知分开。到期时间由 Unix 秒转为毫秒，零或未报表示未知。重复、未知字段、非整数或溢出均拒绝。不会据此推算本地计量。以上固定版本依据于 2026-12-16 UTC 核对。
- 有效观察保存 `ContentSHA256`，并将同一摘要交给预览的 `CandidateSHA256`。无正文证据的旧读取端口仍可从全零摘要开始。同一来源版本已知摘要后，不允许换正文或退回未知摘要。用量头可独立变化。正文变化即使只改空白也须递增版本。失败不覆盖最近成功观察或活动池。

## RP-01/S1d 单次 HTTPS 读取

[`provider.HTTPSApproval.Fetch`](adapters/provider/https.go) 只接受受信调用方先核准的来源、目录版本、完整地址 SHA-256、固定目的 IPv4 与有效期，正文摘要可另行提供。调用方从受保护的引用中取出原地址，不得从未核实的链接自行产生批准材料。批准过期或来源、地址不符时不建立连接。本适配器不登记、显示或持久化原地址。

- 首版支持长度不超过 8192 字节、小写 ASCII 域名、443 端口、非空简单路径的 HTTPS 链接。路径段只接受英文字母、数字、点、下划线、波浪号和连字符，拒绝单独的点与双点。不接收用户信息、查询串、片段或百分号转义。只连接已核准的地址，不重新解析 DNS，排除私有和特殊用途地址。按原域名验证 TLS 证书。
- 一次调用只做一笔 GET，不使用环境代理，不跟随跳转、不自动重试、不解压，不携带认证头或 Cookie，不保存服务端 Cookie。响应头上限 16 KiB，拒绝尾部字段。总时限取调用方截止、批准到期、开始后 10 秒三者中最早者。收到响应头时记录取数时间，正文和供应商字段沿用 S1c，未知长度仍须匹配独立摘要。
- 成功只返回可交给 `SourceObservation.Refresh` 的脱敏读取结果。同一次观察只用这份结果，不能再请求一次。校验或传输失败返回空读取器和固定的 `ErrUnavailableCatalog`。调用方以完成时刻和该空读取器记录失败，保留上次成功观察。调用方每次请求前核实当前批准、来源与版本。单次调用不提供跨调用幂等。

2026-12-16 UTC 依据 [Go 1.26.11 单次 HTTP 事务](https://pkg.go.dev/net/http@go1.26.11#RoundTripper)和 [IANA IPv4 特殊用途地址表](https://www.iana.org/assignments/iana-ipv4-special-registry/iana-ipv4-special-registry.xhtml)（2026-12-08）核对。[隔离 TLS 对照](adapters/provider/https_test.go)在拨号边界替换成回环服务。真实来源登记、授权签发、目的地核准、运行接线、用户界面与设备证据均另验。

## RP-01/S1e 路由器上的订阅候选

供软件中心运行版调用的 [FetchFeed](adapters/provider/feed.go) 与 S1d 共享来源版本、完整地址摘要、固定公网 IPv4、截止时间、TLS 和单次请求核验。原 Fetch 的限制不变。软件中心允许小写域名或规范的公网 IPv4、相应协议的默认端口或 1024 至 65535 的十进制端口。沿用简单路径，可带至多 32 个不重复的查询参数，值只接受有限的可见 ASCII 字符与可见字符的百分号编码。

ResolveFeed 只为用户主动请求的预览选定目的地。域名的所有 IPv4 答案均须合格。字面地址免查询，必须与批准的地址一致。由可信调用方绑定链接、目的地、来源、版本和有效期。请求使用原地址的端口及原始查询。HTTPS 按原域名或 IP 验证证书。明确标注所用内核的 Clash.Meta 兼容版本和 RoutePanel 身份，不带设备名。禁止自动跳转、降级或更换客户端标识重试。

[读取器](adapters/provider/reader.go)只接收 200，核对声明长度或读完分块传输的结束块。没有这两种边界时仍须有独立正文摘要。拒绝中断、部分响应和尾部字段。允许未编码正文或单成员 gzip，编码前后都至多 256 KiB。校验 gzip 长度与校验和，拒绝多成员和尾随数据。正文摘要取解除 HTTP 内容编码后的原始字节，先于 Base64 或清单解析。用量和过期核对不变。调用方可接收[固定分类](adapters/provider/online.go)区分网络、证书、订阅服务、格式和候选失败。失败始终返回空结果和固定错误，不暴露地址、服务响应或底层错误。

2026-12-16 UTC 依据 [RFC 9112 §7.1](https://www.rfc-editor.org/rfc/rfc9112.html#section-7.1)、[Go 1.26.11 的 Response](https://pkg.go.dev/net/http@go1.26.11#Response) 和 [gzip.Reader](https://pkg.go.dev/compress/gzip@go1.26.11#Reader.Multistream) 核对。[Clash-Client 的客户端标识](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClient/Sources/ConfigUI/ClientUserAgent.swift#L31-L52)与[订阅读取](https://github.com/ProjectClash/Clash-Client/blob/eb1a375f04784a7344566765c15e5021b002b2db/apple/ClashClient/Sources/ConfigStore/SubscriptionManager.swift#L53-L178)为兼容性对照。

采用 [go.yaml.in/yaml/v3 v3.0.6](https://pkg.go.dev/go.yaml.in/yaml/v3@v3.0.6) 读取一份 UTF-8 Clash/Mihomo 文档。只解析顶层唯一的 `proxies` 序列，最多 256 项；其他顶层字段不传入内核。别名（anchor/alias）、合并键 `<<`、显式标签、重名、重复键、超深或超量结构仍整份拒绝。节点仅因可选字段空值、局部结构不适用、未知字段或暂不支持协议而不适用时，计入排除数量并跳过，不把整份判为格式失败；空值不进入 `PrivateNode` 或编译配置。候选字段与取值预检和控制侧最终编译一致：`sni` 需为合法域名且不能是纯数字点分地址，`alpn` 类型与取值按协议限制，`cipher`、`alterId` 类型受限，VLESS REALITY 校验 43 字节非零公钥与不超过 16 字节的十六进制 shortId 且不能配 `alpn`，UUID 须为规范格式且非全零；不适用节点在候选中跳过，仅保留可用节点供“节点编号 · 协议”列表选择。支持 Hysteria2、TUIC v5、AnyTLS、Shadowsocks AEAD、Trojan TCP/TLS、VLESS/VMess TCP/TLS 与受限 WebSocket。Hysteria2 空 `ports` 按缺失处理；布尔 `fast-open` 仅用于兼容输入，不传入 v1.19.35 内核配置；非空端口范围不支持。TUIC 只接收受限布尔项、拥塞控制器与中继模式。AnyTLS 仅接收密码、SNI、ALPN、布尔 UDP、已知客户端指纹及 0–86400 秒的整数闲置参数。WebSocket 只接受 1–256 字节受限路径（可省略前导 `/`，仍拒绝空串、控制字符/CRLF、空格、`#` 等）和单个大小写不敏感的 `Host` 头；VMess WS 可显式 `tls: false`，VLESS WS 仍要求 TLS。`skip-cert-verify` 接收布尔值，只有显式 `true` 写入内核配置。预览在确认前，对跳过证书验证或未启用传输 TLS 的候选显示固定风险提示；不显示订阅节点原名、地址或凭据。固定字段以 [Mihomo v1.19.35 AnyTLS](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outbound/anytls.go)、[Hysteria2](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outbound/hysteria2.go)、[TUIC](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outbound/tuic.go) 与 [VMess](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outbound/vmess.go) 结构为准，核对于 2026-12-16 UTC。全部节点均不适用时，在线来源报告没有兼容节点分类，本地导入拒绝且不生成来源；用量头已过期仍整份拒绝。节点端口也可用加引号的规范十进制字符串，仍须在 1 到 65535 之间。

本地文件和粘贴内容由 [ImportFeed](adapters/provider/feed.go) 读取。解析时不访问网络，使用与下载正文相同的候选规则。两者都限制在 256 KiB，保留原始字节摘要和来源版本。除 YAML 与 JSON，还可提供单条或每行一条的分享链接，或用一层标准或 URL 安全型 Base64 包装文档。每行最多 8192 字节。相同链接即使备注不同也视为重复，整份拒绝。不同链接允许使用相同备注。备注不进入候选。

2026-12-16 核对了 [Mihomo v1.19.35 链接转换](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/common/convert/converter.go)、[Hysteria 2 URI](https://v2.hysteria.network/docs/developers/URI-Scheme/)、[SIP002](https://shadowsocks.org/doc/sip002.html)、[VMessAEAD 与 VLESS 分享提案](https://github.com/XTLS/Xray-core/discussions/716) 和 [AnyTLS URI](https://github.com/anytls/anytls-go/blob/main/docs/uri_scheme.md)。[分享链接解析器](adapters/provider/share.go) 识别 `hy2`、`hysteria2`、`tuic` v5、`ss`、`trojan`、`anytls`、`vless`、`vmess`。VMess 另接受 Base64 内的扁平 JSON，SS 兼容旧式整体编码；VLESS 与 VMess 另接受受限的 TLS WebSocket URI，VMess Base64 JSON WebSocket 同样接受受限路径和可选 Host。VMess WebSocket 可显式关闭 TLS 并进入风险提示路径。AnyTLS 接受省略端口时的 443 默认值和可选 SNI。未支持的参数组合不会降级为另一种连接方式。最终可用字段以[内核编译契约](../../docs/engineering/STANDALONE.md#节点)和所选节点预检为准。

目录只带不透明编号、来源版本、正文摘要、时间与用量。运行状态可按来源序号返回经显示净化的节点标签和小写协议；无法安全净化时标签留空。原始名称、网址、令牌和凭据不得返回。只允许调用方按序号提取所选节点，域名在提取时绑定一个公网 IPv4 并保留 TLS 名。含凭据的私有字节仅供运行控制校验。必须再通过独立版编译、实际内核预检和明确确认。解析通过不证明可用、入池、已保存或已生效。本层没有用户界面、设备写入或常驻刷新。2026-12-16 UTC 按 [Mihomo 节点清单](https://wiki.metacubex.one/en/config/proxy-providers/) 及固定内核版本核对。

## RP-01/S1f 按次确认的 HTTP 订阅

[明文订阅入口](adapters/provider/plain.go)仅供已配对的使用者主动操作。每次预览和刷新前，界面都须明确提示链接、节点凭据可能被读取，正文也可能被改写。确认只适用于当次命令，不保存。没有本次确认时，ResolveHTTPFeed 和 HTTPApproval.FetchFeed 分别在解析和请求前拒绝。勾选确认也不能替代来源版本、完整地址摘要、受批公网 IPv4 和截止时间的核对。

HTTP 默认端口为 80。公网域名或 IPv4、高端口、简单路径、受限查询、完整响应、大小、用量、过期和候选限制沿用 S1e。只发一次 GET，不重定向、不重试，不把 HTTPS 降到 HTTP。现有两个 HTTPS 入口不接受 HTTP 地址。固定目的地和正文摘要都不代表远端身份可信，仍须预览、校验和确认后才可应用。

2026-12-16 UTC 对照 [RFC 9110 的 HTTP 和 HTTPS](https://www.rfc-editor.org/rfc/rfc9110.html#section-4.2)与 [Go 1.26.11 RoundTripper](https://pkg.go.dev/net/http@go1.26.11#RoundTripper)。[离线测试](adapters/provider/plain_test.go)使用隔离的模拟供应商。

## RP-02/S2a 池成员预览与确认

`application.PlanPoolMembership` 接收目标 `PoolRef`（稳定池 ID、期望成员版本）、一次可信读取的 `MembershipState` 和用户勾选的完整来源列表。入口分别提供池快照、当次已获授权且仍可用的来源集合、各来源的版本化目录。已有成员被选中时，池引用的版本必须等于其目录版本。新增成员直接取自身目录的正版本。每个被选来源都须具备可用资格、匹配来源身份的非空目录及唯一的来源内节点 ID。

`MembershipPlan.View()` 返回目标池、按勾选顺序排列的来源版本和带来源标识的候选副本。各来源独立计版，节点保留目录顺序。调用方保留原计划，取消时直接丢弃。确认调用原计划的 `Confirm`，只传新读取的可信状态。它重新核对目标池、成员版本及原成员集合，再逐项核对所选来源的资格、版本和有序候选。未勾选来源的独立目录或可用资格变化允许确认，新增来源须经勾选才入选。任何不一致均拒绝，返回空结果。

确认成功仅交付可供运行控制读取的结果。预览、取消和确认均无持久写入，活动池的变更及生效回读归运行控制负责。

## RP-06 配置编译交叉引用

`coreconfig` 的 version 2 可以把已经声明的来源编译成 Mihomo `proxy-providers` 的 `inline` 或 `http` 车辆，供后续路由器配置引用。车辆 URL 只进入私有内核配置，编译器不读取订阅，也不把地址写入错误。取数、明文确认和候选过滤仍只走上面的适配器。字段以[版本 2](../../docs/engineering/STANDALONE.md#版本-2回环与路由器)为准。
