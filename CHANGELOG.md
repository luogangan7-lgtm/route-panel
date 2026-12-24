# Changelog

本文件记录 RoutePanel 各版本的可观察变化。版本号遵循语义化版本：主版本、次版本、修订号。

## 未发布（Unreleased）

自 0.4.0 以来的功能增量与真机验证闭环，尚未打 tag。核心变化：软件中心路由模式端到端接管、运行观测读数、以及多轮真机实测暴露并修复的生产缺陷。下一版本号（0.5.0 或 0.4.1）待确认 A05 剩余项后决定。

### 修复

- **管理登录过期误报与慢操作撞锁（稳定性 P0-1/P0-2）**：未登录访问 `/Module_routepanel.asp` 返回 `HTTP 200 / 88 B` 的 `Main_Login.asp` 跳转页、`/_api/` 返回 `-403`，此前页面统一误报「请使用受信任的 HTTPS 管理地址打开插件。」或「结果未确认」。现 `center.js` 的 `k()` 识别登录跳转页、`x()` 识别 `-403`，以「会话过期」提示重新登录路由器后台并保留当前视图；显式操作撞 `rp2.locked` 改为「已有操作正在进行，请重新核对状态」，周期采样仍静默跳过不闪「待核对」。后端 `access.go` 的 `Direct` 改为按命令分类锁：纯 `status` 使用 `LOCK_SH` 可与并发只读共存，写动作仍用 `LOCK_EX` 且立即拒绝并发轮询，不阻塞 35 秒派发。红测先红后绿（Node 3 例、Go `TestDirectStatusSharesTheRunLockAndWritesStayExclusive`），权威 `scripts/dev/verify` EXIT=0、Node 179/179、包 `af1bfe18…` / 2715316 B；真机包 `a4c72451…` / 2715350 B 已部署 RT-AX82U V2，会话过期提示与恢复按预期（见 [PROJECT-GAP-INVENTORY §29](docs/engineering/PROJECT-GAP-INVENTORY-2026-12-22.md)）。
- **取消浏览器配对，改为路由器管理页直接使用**：用户明确要求「能够通过路由器后台进入，还需配对什么浏览器」。移除邀请、挑战、owner、IndexedDB 密钥和页面配对界面；管理页经固定方法 `routepanel_center.sh` 的 `direct` 动作直接传递 base64url JSON 命令，固件 `/_api/` 对未登录请求返回 `-403` 作为授权边界。旧 owner 文件不再读取并保留作回退；HTTP 管理地址仍先转到已开启的 HTTPS 端口。页面 ASP 缩至约 56 KB，Node 测试 104/104，`scripts/dev/verify` 通过。
- **HTTP 管理地址打开插件被 HTTPS 限制拦住**：从 `http://` 路由器管理页打开插件时，页面因非安全上下文停在「请使用受信任的 HTTPS 管理地址打开插件。」现读取路由器的 `https_lanport` 与 `http_enable`，HTTPS 管理已开启时转到同一主机的 HTTPS 插件页。另一处 HTTPS 管理地址可以单独配对，原配对保留；HTTP 原点仍被拒绝。命令与邀请仍只走 HTTPS 与 WebCrypto。
- **路由预览页误报「停止后不恢复 / 未接管」**：`panel.decorate` 在预览态只填 `pub.Boot = p.router.boot`，没有带出已保存一代的 `Applied`/`Wired`，前端 `fe()` 便把预览文档的 `Applied=false` 当成已保存状态。现 `panelView` 增加 `SavedBoot`/`SavedApplied`/`SavedWired`（无论预览态还是已保存态都从已保存记录读取，`Wired` 只调用一次）；前端 `fe(e,s)`/`ve(e,s)` 预览摘要与总览统一优先读取已保存状态。Go 红测 `TestRouterPreviewKeepsSavedBootAndApplied` 与前端红测均先失败（缺字段 / 断言不符）后转绿；完整 gate EXIT=0、Node 168/168、配对包 `cfe9d56d…` / 2717265 B。提交 `aec725c`；真机复验待并行车道释放其后 `faf3ba8` 真机作业后进行（当前真机仍处于该包运行中且曾出现「待核对」态，不贸然重装破坏现场）。
- **防火墙重载后自动装回接管规则（真机 E2E 通过）**：防火墙重建会清掉 RoutePanel 自有链，而旧包只挂 `services-start`；manager 与内核仍在运行、`Applied` 仍为 true 时，开机恢复不会重装规则，`Apply` 也会返回 `busy`。`8a8a58d..faf3ba8` 新增 `firewall-start` 钩子与 `/jffs/scripts/routepanel.fw`，面板在「已套用且内核仍运行」时执行 `Restore`（规则完整则不动，缺失则清理残留并装回）；页面 `Wired` 只在规则完整时为真，`Applied` 仅表示套用记录，不再把记录当作家庭 Wi-Fi 已接管。真机 `/sbin/service restart_firewall` 返回 0，采样见 NAT 6→0→6、mangle 5→0→5、DNS 23453，manager PID 25812 与内核 PID 26159 未变，SSH 保持关闭。
- **重启与手动启动恢复已套用服务（真机 E2E 通过）**：`8a8a58d` 让已套用的一代在重启后自行恢复（用户停止的保持停止），`9afee48` 防止 `services-start` 会话退出挂断恢复，`056a69c` 在重启清空 `/tmp` 后先重建本机工作目录再恢复，`5f67404` 在手动启动内核缓存缺失时先从 `/jffs` 已保存缓存恢复。真机删除 `/tmp` 缓存后启动、以及整机重启（打开页面前 `boot-enter`/`boot-spawned`/`prepare-ok`/`restore-ok`）均回到「路由器模式运行中」，无需再点启动、内存调整或冲突关闭；`/tmp` 与 `/jffs` 缓存 21064406 B / SHA-256 `d25c9304…`。
- **节点页当前出口优先与空分组卡（真机复核）**：`0b0a5fa` 把当前出口提到节点页顶部，且无国家分组的订阅不再显示空分组卡；`6d5b834` 修正隔离接管实验室 DNS 转发以跟随代理规则。真机核对 `sub_dpdns` 国家分组（日本 10 / 美国 10，香港与狮城唯一成员 DIRECT 不显示），选日本节点 19（已测延迟 428 ms）后确认切回 `sub`，三条订阅与已套用状态均保留。
- **订阅删除闭环与订阅/可视化可读化（真机 E2E 通过）**：用户 Wi-Fi 实测可用后反馈「不能删除订阅、UI 像内嵌节点看不懂、可视化看不懂」。后端 `routerSourceRemove` 删除来源后把剩余来源传给 `routerDropSource`，池变空时自动补齐，不再被 `router_pool` 卡住；删最后一条走 `routerSourceClear`（停核心 + `Files.ClearRouter`）返回 `cleared` 回到添加订阅空态。前端 `center-parity.js` 重写 `subs(c)`：两步导语、三步操作前置、删除需「确认删除」卡片并说明还需「确认切换」、明确区分「订阅链接」与「本地节点」、说明「加入的节点池为无」不参与出口；`flowCard` 改为「① 订阅链接 → ② 节点池 → ③ 当前出口 → ④ Wi-Fi 终端」四步箭头链路，直连解释为「直连（未走订阅）/ 内核运行中 · 未选订阅节点」并提示「订阅链接外 X 条未加入节点池」；`statCard` 加刻度进度条；`center.js` 订阅页重渲染不再误清提示。红测先红（`got router_pool`）后绿；`scripts/dev/verify` EXIT=0、Node 139/139、Docker Go 全绿；最终包 `7c63664c2508abb0bc359e9f2e4cd7595c7dc2a0480a5445e83ca9e1d44dcc06`/2676659 B 在 RT-AX82U V2 实测：删池唯一来源 `sub` 自动补入 `sub_dpdns`/`sub_clmi`，删其中一条预览正常，删最后一条返回 `cleared`，四步箭头与 Plain 文案一致，同页状态刷新不跳；测试后已恢复用户原有 3 条订阅与运行中套用态。
- **订阅管理页读数写死与更新入口缺失（MC2 对标补齐）**：`center-parity.js` 原先把「最近同步」「可用·全部」与总览用量卡固定写成「未采集」，但后端 `domain.CenterProvider` 已有 `UpdatedMS` / `Nodes` / `Health`，`CenterAct("refresh")` 已支持按 HTTP 来源刷新订阅。现用真实读数填充（缺值仍显示未采集，不补造零值），订阅管理页对每条 HTTP 来源新增「检查更新」按钮，分流规则页误导性的「检查规则更新」改名「检查订阅更新」。红测先红（65/66）后绿（66/66），gate `EXIT=0`、Node 135/135；详见 [MC2-REVERSE-AND-GAP.md](docs/engineering/MC2-REVERSE-AND-GAP.md)。
- **严格内存承诺下冷启动自举死锁（交付态）**：固件默认 `vm.overcommit_memory=2` 时，`router_start` 先 `holdCore` 再报告 `engine_memory`，而 launch 本身会阻塞到 `panelRequestBudget=15s` 耗尽，页面只收到 `unknown`，一键修复按钮永不出现；`panel_linux.go` 改为在 `holdCore` 前快速检查并返回 `engine_memory`。红测 `TestRouterStartStrictMemorySkipsCoreLaunch` 先复现「进入内核启动」再转绿；真机见 [BUILD14-DELIVERY-BOOTSTRAP.md](docs/engineering/BUILD14-DELIVERY-BOOTSTRAP.md)。
- **带宽实测读数丢失（真机 `unknown` → `timeout` → `measured`）**：`panel_linux.go` 拆出 `viewFrom` 让只读观测复用动作前已验证的 status，避免测速窗口期间二次 `inspect()` 失败把成功读数变成 `unknown`；`center_linux.go` 增加 `panelRequestBudget=15s`（`sendPanel` context 与 `listenPanel` deadline，原 4s 会截断 `observe_measure` 回执）；`observe_linux.go` measure 动作超时 3s→6s；`internal/telemetry/adapters/mihomo/center.go` `readCtx` 400ms→1s、`windowCtx` 2s→4s（真机 `/traffic` 两帧约 1s 间隔）。新增 `TestPanelObserveMeasureKeepsReadingWhenStatusRereadFails`、`TestPanelRequestBudgetCoversObserveWindow` 回归测试。
- **带宽实测页面不显示 0 读数**：`center-parity.js` 数值守卫兼容十进制字符串（后端回执 `DownloadBPS:"0"`），页面从「本次读数未知」改为「本次读数 0 B/s」；先写红测复现再修，`center.test.cjs` 新增对应用例。
- **HEX-COVERAGE 被 Python 字节码污染**：`architecture/boundaries_test.go` 跳过 `__pycache__` 目录，`.gitignore` 增加 `__pycache__/` 与 `*.pyc`。
- **控制页点击跳动 / HTTP 双同意路径崩溃**：`center.js` 修正 `voidFo`→`void Fo` 笔误（此前在 HTTP 双同意路径抛 `voidFo is not defined`）；section 切换才滚顶、同 section 状态更新保持滚动位置且不折叠面板；`center.css` 滚动条稳定槽。新增 center.test 用例覆盖，Node 测试 125/125，真机复核通过（见 PROJECT-PROGRESS 深夜收口段）。
- **回环 apply 残留路由规则**：`panel_linux.go` 在回环配置 apply 前清理旧接管规则，清理失败即停内核返回 `network_unavailable`；新增两条单测（正常清理 / 清理失败停内核）。

### 新增

- **对标 ProjectClash：订阅自动命名、默认 AUTO 与代理页可读性（真机部署与 E2E 通过，留空命名反馈记 P2）**：核对 `ProjectClash/Clash-Client` `58383bdd`（2026-12-18）一手源码后落地四项。`provider/name.go` 按 `Content-Disposition` `filename*`/`filename` → URL host 推导候选展示名，严格白名单清洗（≤48 字、拒绝 URL/token/长 hex/base64/控制字符），`SourceReading.SuggestedName` 与 `pendingView.SuggestedName` 透传到导入预览；`routerSourceAdd` 在来源 ID 留空时复用已授权的 HTTPS 下载读取响应头，生成不含名称与地址的稳定私有 ID `sub-<8hex>`，并仅在预览态显示「已自动识别订阅名称」，不持久化、不回显订阅 URL/节点原名。新添加订阅且配置尚无 `url-test` 池时 `routerDefaultAuto` 自动建立 `AUTO`（url-test 300s/0ms/5000ms）与 `entry` 策略组，已有自动池不覆盖；代理页新增「全部测速」「取消固定（恢复自动最快）」、分组卡片显示成员数与「最快 N ms」，侧栏导航分为「日常使用 / 检查与工具」并统一延迟高亮令牌。Go `TestSuggestedNameFromContentDisposition` / `TestAutoSourceNameDerivesStablePrivateID` / `TestRouterDefaultAutoAddsURLTestOnlyWhenMissing` 与前端 3 例先红后绿；权威 `scripts/dev/verify` EXIT=0、Node 179/179、包 `af1bfe18…` / 2715316 B。真机包 `a4c72451…` / 2715350 B 已在 RT-AX82U V2 部署并做 E2E：六页可达、`auto` url-test 池出口生效（`Exit.Group=auto`）、「全部测速」串行 5 次 `observe_delay` 刷新 5 个节点延迟、清空名称经公网源预览得到 `SuggestedName=httpbin.org` 与来源 `sub-4abf7484` 后放弃恢复、内网地址被 `feed_address` 拒绝；遗留 P2：添加订阅后跳「路由预览」并隐藏侧栏，识别名称只在「订阅链接」待确认卡片可见、预览摘要只显示哈希来源 ID（默认预填 host 路径不受影响），入 `review/p2`；重启演练仍未做。
- **总览 2 秒采样的 ASP 完整性校验降频（真机量化优化）**：优化前每次 2 秒状态采样都全量 `GET /Module_routepanel.asp`（54,420 B HTML）做页面一致性校验，真机 500.2 秒内 245 次；改为周期采样复用 30 秒内已通过校验的结果，显式「重新核对状态」、配对、写操作与分块上传仍强制全量核验。真机 62 秒实测降至 2 次（降幅 93.5%），安全边界不降。先红测再绿测（Node 102/102），权威 `scripts/dev/verify` EXIT=0，配对包 `c324b3f2…` / 2719095 B 已真机部署并完成 E2E。详见 [PROJECT-GAP-INVENTORY §27](docs/engineering/PROJECT-GAP-INVENTORY-2026-12-22.md)。
- **本期用量与订阅到期读数（RP-P2-01，本地 gate 通过，真机待复验）**：一手核对 Mihomo v1.19.35 `adapter/provider/subscription_info.go` 与 `/providers/proxies` 的 `subscriptionInfo`（`Upload`/`Download`/`Total`/`Expire`），确认内核已自行解析 `Subscription-Userinfo` 且覆盖 proxy-provider 自动更新路径；据此以严格投影替代 §25 草案的落盘 `QuotaRecord` 方案。`domain.CenterProvider` 增可空 `Usage *CenterUsage`（`UsedBytes`/`TotalBytes` 十进制字符串、`ObservedMS`）与 `Expires`（Unix 毫秒，0 未知）；`mihomo/center.go` 仅对 HTTP provider 严格解码（≤512 B、禁止未知字段、Upload/Download 同时存在、非负且防溢出、Expire 防毫秒溢出），全零或非法值保持缺失，不补造零值、不跨源相加、不推算本地流量。`center-parity.js` 总览「本期用量/订阅到期」与订阅页逐行按 sourceID 渲染已观测值，无记录保持「未采集」。Go 红测 `TestCenterSubscriptionQuota` 7 例、前端 2 例先红后绿，权威 `scripts/dev/verify` EXIT=0、Node 101/101、配对包 `82e3fa36…` / 2719070 B（含 P1 `aec725c` 修复）；真机复验待 coord `d24b1ff3` 释放。详见 [PROJECT-GAP-INVENTORY §26](docs/engineering/PROJECT-GAP-INVENTORY-2026-12-22.md)。
- **MC2 逆向能力对照与系统不足清单**：docs/engineering/MC2-REVERSE-AND-GAP.md（M1–M9 能力对照、一手来源与日期、原件丢失边界、本轮补齐理由、通道恢复后复核清单）；GAP-REGISTER 的 A7/A8/B1/B2 状态同步更新。
- **六页 UI 按 Figma 对标实现**：总览/订阅池/订阅管理/分流规则/带宽实测/隐私检查补信息层级与控件；新增 `webs/Module_routepanel_parity.js` 承载渲染逻辑以守住 65536 B 页面预算；CSP script-src 放开 `'self'`；Node 131/131、gate EXIT=0（见 docs/design/UI-PARITY-IMPLEMENTATION.md）。
- **全项目缺口收口报告**：docs/engineering/GAP-CLOSURE-2026-12-21.md（退出条件核对表 + 已完成/未实现清单）。
- **A7 部分**：订阅池来源行加「所属节点池」（如 池 manual / 池 auto）；精简订阅池描述腾预算；测试更新；页面 65535/65536 B，47/47，verify EXIT=0。
- **A11 完成**：DNS 高级字段中文化（默认 DNS/上游 DNS/代理 DNS/直连 DNS/DNS 策略/尊重规则），新增 A11 测试；页面 65482/65536 B，47/47，verify EXIT=0。
- **A10 部分**：engine_memory 文案对齐 Figma：说明点「自动调整内存并重试」会设为 1 并重试（重启后恢复）；测试加断言；页面 65512/65536 B，46/46，verify EXIT=0。
- **Phase 2 第三批（A7 部分）**：订阅池来源行显示 http 来源节点数（Nodes 已知时）；精简分流规则文案；center.test 46/46；页面 65524/65536 B。
- **Phase 2 第二批（A6 部分）**：运行中网络总览的「选用节点」显示观测到的实际出口，「内核运行中」后带 ↓/↑ 实时流量（observed 才显示，未知不伪造）；center.test 45/45；页面 65498/65536 B。
- **Phase 2 文案清理**：路由配置里的「来源 ID / 池 ID / 策略组 ID / 规则集 ID」改为「名称」，间隔标签中文，加入门导语；center.js terser 再压缩；页面 65324/65536 B，43/43 tests，verify EXIT=0。
- **六页导航 UI（Phase 1）**：顶部导航改为 网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查；新增 4 个只读页面（池/来源、规则/规则集/策略组/兜底、运行观测观测值与带宽测速、隐私检查的事实项），并保留编辑路由配置入口；`center.test.cjs` 43/43、verify EXIT=0；页面 65472/65536 B。
- UI 缺口分析（docs/design/UI-GAP-ANALYSIS.md）+ 4 个新 Figma 设计 Frame（PV 隐私检查 59:251、SM 订阅链接管理 59:322、PRM 内存承诺 59:405、PRC 冲突功能 59:458）；项目推进总览 docs/engineering/PROJECT-PROGRESS-2026-12-21.md。

- 多订阅链接管理：订阅管理页（路由器模式）列出已保存来源，可追加 HTTP 订阅链接（SourceID/SourceURL/间隔，可指定加入哪些节点池）或删除来源；新增 `router_source_add` / `router_source_remove` 按当前已确认路由器文档合并后进入同一预览确认流程（#160 一部分）。含 Go/JS 单测。HTTP 来源在来源列表显示「订阅」而非「0 个节点」。

- 软件中心运行观测只读后端（#173）：`status` 附带 `Observe`，从本机控制器读取内核版本、模式、实际出口、来源、策略组与最近延迟。
- 运行观测面板（#174）：压缩前端腾出页面预算，展示观测读数。
- 真实内核路由模式端到端接管判定（#196）：LAN TCP/DNS/UDP 经 SOCKS5 节点出入，含接管前/bypass 负对照与归还；支持 SOCKS5 UDP 显式启用。
- 观测只读带宽测速窗口（#183）：`observe_measure` 只读回环 `/traffic` 窗口，不发起主动下载。
- 接管规则改由 `routernet.actions()` 生成并加 golden 断言（#182）；UDP 非 53 TPROXY 端到端判定补齐第四链（#180）。

### 真机验证

- **HEAD `faf3ba8` 真机闭环（2026-12-23，运行中）**：安装包 SHA-256 `bce892f6bb1f7558b40f241757727a90892218ca94002946e326561ca2b914b6`、内层 packed `09cec0ca94c57fd59f487f44e94f4078dd6ea47118fa41d6a3e111cf886dcb4e`、ASP 58909 B；权威 gate `EXIT=0`、Node 167/167。真机实测防火墙重载自动恢复接管规则、重启与手动启动恢复已套用服务、国家分组与节点页出口优先；收尾 manager 25812、Applied true、NAT 6 / mangle 5、DNS 23453、SSH 0、IPv6 disabled、三条订阅保留、当前订阅 `sub`。隐私页仍待家庭 br0 终端复测，本期用量与到期仍为未采集。
- **MC2 对标补齐包 `6144d3dc…`（2026-12-22，仅本地 gate）**：配对包 2673220 B / md5 `48ff1931cb81ece1200e0689b0ba34eb`，权威 gate `EXIT=0`、Node 135/135；设备 parity 脚本应为 SHA-256 `2e1d5273…`。ddnsto 通道持续 503（宿主机直连同 503），**新包尚未在真机安装**，不宣称设备验收通过；`observe_refresh` 端到端、六页/点击/测速/四链复核留待通道恢复后按 MC2-REVERSE-AND-GAP.md §6 执行。
- **交付态自举包 `dc16e615…`（2026-12-22，部分）**：把上一轮「停止 + 现场还原」的验收态恢复为可用运行态；离线安装成功（md5 与 gate 一致），从固件默认 nvram 冲突前置按页面按钮「启动 → 一键关闭冲突功能 → 运行中」，得到 `路由器模式运行中 / lan=已记录套用 / exitName=sub:0`，回执无 `unknown`；gate `EXIT=0`、Node 134/134。后续为验证内存前置修复把 overcommit 改回 2 时 ddnsto 远程通道断开（宿主机直连同 503），新包的六页/测速/四链复核未执行，见 [BUILD14-DELIVERY-BOOTSTRAP.md](docs/engineering/BUILD14-DELIVERY-BOOTSTRAP.md) §5-6，不宣称该包全链验收通过。
- **最终包 `661f5dbee…` 完整 E2E（2026-12-22，通过）**：离线安装 → 启动 → 六页 UI 对标 Figma（含 `EMPTY` 空态）→ 点击不跳 → 带宽实测 `measured` → 路由模式四链 TAP 接管（节点出口 `d64ec95317e2aad0`、DNS53/UDP123/bypass、计数器从 0 增长）→ 停止 → 现场还原。设备 parity JS SHA 与仓内一致，代理取回 100,000 B；权威 gate `EXIT=0`、Node 134/134。见 [BUILD13-FINAL-DEVICE-E2E.md](docs/engineering/BUILD13-FINAL-DEVICE-E2E.md) 与 [UI-PARITY-IMPLEMENTATION.md](docs/design/UI-PARITY-IMPLEMENTATION.md) §4。
- **build12 UI 烟测（通过）**：e4ee5e5 build12 2668288；中文 DNS 标签、来源池成员文本、engine_memory 新文案、运行中/带宽实测页均正常；重试后待核对问题解除（瞬态）。
- **build11 第二时段吞吐采样**：08:14–08:16，代理 16,201 B/s（90s 超时，1.46/3MB）vs 直连 846,855 B/s（3.54s）；对比 04:14 的 25,891 / 370,459 B/s。C9 部分（多节点未测）。
- **build11 卸载残留核对（C7 部分）**：ks_app_remove 后 jffs free 26420KB；仅留 /jffs/routepanel-center config 与 /tmp engine 缓存；boot hook、koolshare bin、scripts 无残留；重装成功回版本6。见 BUILD11-UNINSTALL-RESIDUE.md。
- **build11 15 分钟长稳 + 3 客户端并发**：07:42–07:58，MemFree ~131MB / Committed_AS ~356MB / load ~0.6–1.0；3/3 TAP 成功（前后各一次）；停止后 r7restore。见 BUILD11-STABILITY-15MIN-3CLIENT.md。
- **build11 engine 缓存保留**（653fd35，2668273 B，d83dcc73…）：build11 卸载后 engine 仍在 → 重装 → 启动直接 engine_memory，无「首次准备内核」等待；r7restore 还原。
- **build10 六页导航真机实测**（main 1506dc6，2668515 B，sha baf87b12…）：卸载→重装→页面六导航 → 启动前置 chain → 带宽实测观测读数（Mihomo v1.19.35/PID 12058/rule/sub:0）→ TAP 四链通过 → 停止还原。详见 docs/engineering/BUILD10-SIX-PAGE-DEVICE-TEST.md。
- 整套 E2E（build9，06:12–06:15）：启动前置一键（engine_memory→内存修复→network_conflict→冲突修复）→ 录入用户订阅链接为来源 e2e（版本 5）→ 四链 TAP 通过 → 删除 e2e（版本 6）→ 停止还原。

- build9 真机验证 router_conflict_fix（main 67927cd，f31fc05a…）：engine_memory → 内存一键 → network_conflict → 「关闭冲突功能并重试」→ nvram 回读 bwdpi=0/fc_disable=1 → 启动成功；停止后还原。

- build8 真机验证 router_memory_fix（main 589457e，d5ef35d2…）：engine_memory → 「自动调整内存并重试」→ overcommit=1 → 重试启动 → network_conflict → 设 nvram 前置 → 运行中；停止后还原。

- build7 真机验证 engine_memory（main 29db44c，8f5c8543…）：overcommit=2 点启动服务 → 页面显示「严格内存承诺…请将 vm.overcommit_memory 设为 1」新文案；events fail 05:15:51。

- build6 真机验证多订阅链接管理（main e637f28，772223c0…）：订阅管理页追加 sub2（含 pool 成员）→ 预览 → 确认切换 → Revision 3；删除 sub2 → 预览确认 → Revision 4；测试后停止并还原。

- `DEVICE-A05-READINESS.md` 增加「2026-12-21 后续更新」：整机重启闭环、DNS 泄漏、资源/吞吐/并发验证结果与剩余 UNKNOWN。

- 多客户端并发 TAP 复测（build5）：192.168.50.250 / .251 两客户端同时 DNS（均 DNS53_OK）与 TCP（均 LAN_HTTP_OK 节点出口 d64ec95317e2aad0）；计数器 DNAT udp53 2/118、REDIRECT tcp 2/80。

- 主动吞吐对比（build5）：经 mixed 28741 的 3MB Cloudflare 下载 90s 超时 2.33MB → 25,891 B/s；同 URL 直连 3,000,000 B / 8.098s → 370,459 B/s（单目标单次）。

- 外部 DNS 泄漏 + IPv6 面（build5）：ipv6_service=disabled、br0 无 v6 地址 → 无 v6 泄漏面；LAN TAP 向 8.8.8.8:53 / 114.114.114.114:53 的明文 UDP DNS 被 DNAT 到 192.168.50.1:23453，DNS53_OK（nat DNAT udp53 2/118）。

- 10 分钟 idle 常驻资源采样（build5，overcommit=1 + nvram 前置）：VmRSS 42.6MB / VmHWM 46.2MB、Threads 7–8、444 USER_HZ ticks/600s（≈0.74% 单核）、Committed_AS 297–302MB、MemAvailable 186–187MB 稳定；结束仍运行，停止后清理还原。

### 修复

- 复核「待核对」：ASUS 登录会过期（页面有提示）→ 重新登录即可；重新登录后点启动 9s 到 engine_memory，60/120s 超时已足够。另：重启后 engine 缓存截断 18,919,424 B 造成 engine_failed，重放完整 21,064,406 B 后启动成功（运行中）。
- **首次启动 3s 超时 → 待核对**：`center.js` 的 `/_api/` 超时 3s→30s、外层 18s→60s（含上传分段），`center.test.cjs` timer mock 同步；新增 docs/engineering/PLUGIN-RUNTIME-CHAIN.md（运行链路 + 最新版本核对）。
- **卸载保留 engine 缓存**：`removeCenter` 不再 ForgetCache（/tmp，重启清空）；同版本重装后第一次启动直接 verifyCache 复用，不再卡「首次准备内核」下载。新增 Go 测试。
- network_conflict 后新增「关闭冲突功能并重试」按钮与 `router_conflict_fix` 动作（写 nvram wrs/qos/bwdpi=0、fc_disable=1、commit 后重试 router_start；失败 precondition_failed）。Go/JS 测试。

- engine_memory 后新增「自动调整内存并重试」按钮与 `router_memory_fix` 动作：写 `/proc/sys/vm/overcommit_memory=1` 后直接重试 `router_start`（写失败 `precondition_failed`）。Go/JS 测试。

- 严格内存承诺下启动失败改报 `engine_memory`（提示把 `vm.overcommit_memory` 设为 1 后重试），不再笼统 `engine_failed`；Go/JS 测试补充（overcommit 探针用 TestMain 固定为 0，避免依赖 CI 环境）。

- 路由模式通配监听就绪判定与旧固件 iptables `-w` 兼容（#186，真机实测）。
- 运行观测读取 core-* 工作区内的实际配置路径（#187，真机实测）。
- 软件中心命令共享锁忙时无拒绝回传（#140）。
- 路由网络套用因 nvram 冲突设置（bwdpi_enable 空/1、QoS/AiProtection 开启、fc_disable 0）失败时，新增 `network_conflict` 结果码与明确提示（替代笼统的 network_unavailable）：提示关闭冲突功能/硬件加速后重试。含 Go/JS 单测。 build5 真机复验通过（d675e06 包，页面显示 network_conflict 文案；设 nvram 前置后启动成功→停止→还原）。
- 接管判定用生产适配器真实内核生命周期并修真实内核分类不一致（#184）。
- 按归属标记回收遗留工作区并适配真实内核残留（#194/#195，#131）。
- 候选预检与最终编译对齐并核对多地址重选（#191，相关 #128）。
- 按已核对读回收敛私有来源列表，缩短未生效链接保留（#190，相关 #130）。
- 实验页区分明确登录页与未知页面或 RPC 回执（#192，相关 #114）。
- 软件中心观测覆盖内核流量流首帧等待，修复流量/连接恒未知（#197）。
- 软件中心观测并行读取并避免失败帧缓存（#198）。
- 软件中心 memo 回收改用可注入时钟，避免空闲条目滞留（#199）。
- ARMv7 设备构建用 Go `-overlay` 把 FIPS entropy `ScratchBuffer` 从 32 MiB 缩到 1 MiB，并在 `verify.py` 增加可写 PT_LOAD ≤ 4 MiB 断言，修复严格 overcommit 路由器整机重启后 manager OOM 无法启动（真机实测）。详见 `docs/engineering/ARMv7-GO-FIPS-OVERCOMMIT.md`。
- 再去掉 center manager 的 Go 32-bit 512 MiB arena 预占（仅 `center_env` 的 overlay），修复整机重启后真实浏览器 status RPC 仍 OOM（真机实测；panel VSZ 527 MB→16,060 kB）。

### 真机实测

- ASUS RT-AX82U V2（固件 3004.388.10_2，软件中心 1.9.67，ARMv7）上完成多轮闭环：LAN TCP REDIRECT、UDP 53 DNAT、UDP 非 53 TPROXY、bypass 负对照、停止清理、再次接管，以及运行观测读数（内核/模式/出口/来源/延迟/上下行/活跃连接）。详见 `docs/engineering/REAL-DEVICE-AX82U-TAKEOVER.md`。
- 2026-12-21 在 main `a3a3514` 上完成整机重启回读：重启后注册、文件、状态与配对保留；页面路径可重新取出 manager，`rp2.locked`（非法载荷）与无参 `manager` rc=1 均回读（BSS 修复后）。

### 已知限制（仍为 UNKNOWN）

- 开机自启（当前配置「不自动开机」；整机重启后注册/配置/配对保留、页面路径可启动 manager 已实测）。
- 整机重启后「启动服务」：两次实测 engine_failed（21MB tmpfs core 缓存 + mihomo 32-bit arena 预占耗尽 strict overcommit 预算）；重启后状态读取正常。后续：`vm.overcommit_memory=1` + nvram 前置（`bwdpi_enable=0, fc_disable=1`） + `ulimit -v` panel 后「启动服务」成功（页面内核运行中，events network→start），停止归还后恢复现场；默认 overcommit=2 仍失败。随后在 overcommit=1 + nvram 前置下完成重启后四链 TAP 复测：TCP 节点出口（hash d64ec95317e2aad0）、DNS53_OK、UDP123_OK、BYPASS_DONE；停止归还并还原现场。
- IPv6 流量。
- DNS/WebRTC 防泄漏。
- 多终端并发与真实浏览器/视频对照。
- CPU/RSS/JFFS 高峰量测与主动带宽测速。

## 0.4.0（2026-12）

- 路由模式页面、接线与文档（#176）。
- 把真实 `routernet` 接到软件中心 `networkLifecycle`（#171）。
- 软件中心路由模式页面并完善输入与摘要校验（#172，相关 #167）。
- 流量接管适配器（#168，相关 #159）。
- 软件中心路由器模式后端（#169）。
- 配置编译器支持软路由模式与多来源策略（#165）。
- 软件中心 0.3.x 直接导入订阅、分享链接和本地配置（#148 等）。

