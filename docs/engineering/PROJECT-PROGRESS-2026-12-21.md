# RoutePanel 项目推进总览（2026-12-21）

## 一句话

软件中心版 RoutePanel 0.4.0 已从「单订阅回环代理壳」推进到：路由模式多订阅来源/节点池、四链 TAP 真机流量接管、整机重启后可用、启动前置一键修复、多订阅链接管理，并补齐了 Figma 设计与缺口分析。

## 主线代码状态

- main：`0ee699e`（PR #224，整套 E2E 记录）。
- 真机：ASUS RT-AX82U V2 / 3004.388.10_2 / 软件中心 1.9.67 / build9 (`67927cd`) 已安装。内核已停止；`overcommit=2`、`user_reserve=15459`、nvram 原值、配置 Revision 6（来源 sub）。
- 本地 `scripts/dev/verify` EXIT=0；各 PR CI 全绿（见 issue #85）。

## 已完成的里程碑

| 方向 | 结果 | 证据 |
| --- | --- | --- |
| 路由模式真机接管 | LAN TCP REDIRECT、DNS53 DNAT、UDP 非53 TPROXY、bypass 负对照；停止清理/重新接管 | REAL-DEVICE-AX82U-TAKEOVER.md §1–§6 |
| 真机暴露修复 | iptables `-w` 兼容（#186）、观测路径（#187）、通配监听、memo 回收时钟等 | 同上 |
| 整机重启持久化 | ARMv7 Go FIPS entropy 32MiB BSS 缩 1MiB + 32-bit arena 预占去掉（#202/#203），重启后状态读取正常 | ARMv7-GO-FIPS-OVERCOMMIT.md |
| 重启后启动 | 默认 overcommit=2 仍 engine_failed；`overcommit=1` + nvram `bwdpi_enable=0, fc_disable=1` 下成功；四链 TAP 复测通过 | REAL-DEVICE 第四层续/四链复测 |
| 错误提示 | 新 `network_conflict` 结果码与文案（#207）；`engine_memory`（#217） | CENTER.md |
| 启动前置一键 | 「自动调整内存并重试」`router_memory_fix`（#219）；「关闭冲突功能并重试」`router_conflict_fix`（#221）；build8/9 真机验证 | REAL-DEVICE build8/build9 |
| 多订阅链接管理 | 订阅管理页「路由器模式 · 订阅链接」追加/删除；`router_source_add/remove` 走预览确认（#215/#216） | CENTER.md；build6 真机 |
| 观测与测量 | 运行观测、测速窗口、延迟、出口等（#173/#174/#183/#196–#199 等） | REAL-DEVICE 多轮 |
| 其它真机验收 | 10 分钟 idle 资源、DNS 外部解析器泄漏、IPv6 状态、吞吐一次对比、2 客户端并发（#210–#213） | REAL-DEVICE 对应段 |
| 整套 E2E | 06:12–06:15 用用户订阅链接：启动前置一键 → 录入 e2e 来源（版本 5）→ 四链 TAP 通过 → 删除（版本 6）→ 停止还原 | REAL-DEVICE 整套 E2E 段（#224） |
| Figma 设计 | dsh-to-figma 0.5.0 接入 Figma 文件（27 Frame）；补 4 个缺失设计（PV/SM/PRM/PRC）；缺口分析 [UI-GAP-ANALYSIS.md](../design/UI-GAP-ANALYSIS.md) | Figma + docs |

## 当前 UI 缺口（历史记录，已收口）

> 以下为 2026-12-21 初版现状；六页 UI 已按 Figma 补齐并在最终包真机验收，见文末「最终收口」与 [UI-PARITY-IMPLEMENTATION.md](../design/UI-PARITY-IMPLEMENTATION.md)。

- Figma 六页导航（网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查）只实现了一部分；实际只有三个 tab。
- 订阅池、分流规则、带宽实测三个设计页完全未实现；隐私检查缺设计与实现（本轮已补设计）。
- 当前 `路由模式` 仍是长表单，内部字段名裸露；缺 Figma 中的说明、分步和预览流程。

## 仍为 UNKNOWN / 未做

- 开机自启（当前 boot:false，boot hook 只安全登记）；断电/崩溃恢复演练。
- 长于 10 分钟稳定性、多时段/多节点吞吐、>2 终端/真实 OS 终端并发；DoH/DoT/WebRTC。
- 启用 IPv6 的配置下的验证；卸载残留/升级空间长期策略。
- Figma 的 `PV`/`SM`/`PRM`/`PRC` 四帧仍是设计稿，未逐帧做成独立交互页；六页 IA 的信息层级已由 `center-parity.js` 承接（详见最终收口）。

## 关键文档

- [REAL-DEVICE-AX82U-TAKEOVER.md](../engineering/REAL-DEVICE-AX82U-TAKEOVER.md)
- [ARMv7-GO-FIPS-OVERCOMMIT.md](../engineering/ARMv7-GO-FIPS-OVERCOMMIT.md)
- [CENTER.md](../engineering/CENTER.md)
- [DEVICE-A05-READINESS.md](../engineering/DEVICE-A05-READINESS.md)
- [UI-GAP-ANALYSIS.md](../design/UI-GAP-ANALYSIS.md)


## 收口更新（2026-12-21 晚）
- 最新 main b022793；build12 真机烟测通过。
- 全项目缺口收口：docs/engineering/GAP-CLOSURE-2026-12-21.md；剩余开放项在 GAP-REGISTER。

## 收口更新（2026-12-21 深夜 · UI 跳动修复 + 真机复核）

- **UI 点击跳动修复（未提交改动，随本轮提交）**：`center.js` 一处 `void Fo(...)` 被误写成 `voidFo(...)`（缺空格），命中 HTTP 双同意路径会抛 `voidFo is not defined`；已修正。`center.css` 加滚动条稳定槽；`center.js` 改为「section 切换才滚顶、同 section 状态更新保持滚动位置、状态更新不折叠面板」；配套 `center.test.cjs` +142 行新增用例（含 `section changes scroll to top while same-section updates keep the position`）。
- **权威 gate（Go 1.26.11，SHA 986cf78）**：`scripts/dev/verify` EXIT=0，Node 测试 125/125（center 85/85）；配对包 2668383 B、sha `2bb8712d…`。注意 `golang:1.26` 不带补丁版本会因体积差踩 8 MiB 升级预算断言；CI 权威为 1.26.11，必须用精确版本。
- **回环 apply 清理路由规则修复**：`panel_linux.go` 在回环配置 apply 前先 `releaseNetwork(prev.LastChange)` 清理旧接管规则，清理失败则停内核返回 `network_unavailable`；`router_linux_test.go` 新增 `TestLoopbackApplyClearsRouterRules` / `TestLoopbackApplyCleanupFailureStopsCore`。仅逻辑修复，由 gate + 单测保证，**未在当前运行真机上执行破坏性 apply**（避免改动现网路由）。
- **真机复核（2026-12-21 19:4x PST，RT-AX82U V2 / 3004.388.10_2，经 ddnsto 登录）**：RoutePanel 插件页正常加载并已配对（家庭订阅·版本7、节点03 HYSTERIA2、内核 Mihomo v1.19.35）；六页导航全部可用。逐页验证：点击当前页不滚（无跳动）、切换到新页滚顶（scrollY→0）；同 section「重新核对状态」JS 直触发后 scrollY 保持 200 不变（**应用本身不跳**；此前工具点击造成的 200→401 是浏览器把目标按钮滚入视口，非产品缺陷）。结论：用户反馈的「控制页面点击会跳」已修复并在真机确认。
- **Figma 对标现状**：Figma 文件 `nELfoiFKIoc7X8sO98kBVR` 已有 27 原始 Frame + 补的 4 个（PV/SM/PRM/PRC，见 [UI-GAP-ANALYSIS.md](../design/UI-GAP-ANALYSIS.md)）；当前六页 UI 与 Figma IA 一致。**本会话未注入 Figma 写入工具**：dsh 的 `dsh-to-figma@0.5.0` 桥（127.0.0.1:3055，companion 由桌面 Figma 持有）属 DSH 进程内 MCP 工具，WorkBuddy 会话无法直接入队。如需在 Figma 继续补齐新设计，需在 DSH 端执行 `use_figma`；本轮未发现六页 IA 层面的新增缺口，故无新增 Figma 写入。
- **Figma 实时检视复核（图层树，IA 层）**：经 `ego-browser` 打开 Figma 文件并展开 Layers 树直接读取，`01 · RoutePanel` 页共 **44 个顶层 Frame**（DOM `aria-label="Frame"` 计数），六页桌面/手机设计齐全，含 `P · 隐私检查` 与 `PV · 隐私检查`。`route`（路由配置）为 UI 中刻意 `hidden` 的内部按钮，非六页 IA。截图：`docs/design/previews/figma-live-{canvas,layers}-2026-12-21.png`。（注：44 是图层树可见计数；分页 get_metadata 完整值为 89 顶层节点，见下段。）
- **Figma 逐页对标 + 写入（最终复核，权威）**：经用户点名的 DSH 车道（DSH web 登录 → agent 调用已安装的 DSH to Figma 插件 companion v0.5.0）真实执行 `get_metadata`/`get_screenshot`/`use_figma`（带 operationId，见报告第 4 节）。结论纠正：⑥页 IA 齐全但**逐页结构与控件存在 P0 落差**——Figma 是完整产品稿，本地是紧凑只读字段表，不能称 UI parity；此前「六页一致/无缺口」仅 IA 层成立。gap-fill：新增 3 个缺失状态 Frame（`EF` 69:532 / `WAIT` 69:585 / `EMPTY` 69:733），写入后顶层节点 89→92 并回读确认。隐私检查与启动失败四个用户点名帧原本已有，未重复建。未改代码、未动路由器。完整报告 [FIGMA-PARITY-REVIEW.md](../design/FIGMA-PARITY-REVIEW.md)、证据 [FIGMA-PARITY-EVIDENCE.json](../design/FIGMA-PARITY-EVIDENCE.json)、对照截图 23 张于 `docs/design/previews/`。遗留：P0 六页 UI 需按 Figma 补信息层级；P1 内部字段措辞外露；P1 Figma `PV` 与 `P` 结论矛盾需定权威版本。

## 收口更新（2026-12-21 深夜 · P0 UI 对标落地）

- **六页 UI 已按 Figma 补信息层级**：总览（出口/60秒流量/切换/用量/分流隐私入口）、订阅池（候选范围+节点表+延迟检测）、订阅管理（来源总表+协作说明）、分流规则（规则组表+检查更新）、带宽实测（路径预算+预检+流量警告）、隐私检查（三类证据+终端复测）。旧内部字段串改为禁止外露的负向断言；点击不跳动行为保留。完整映射、截图与诚实边界见 [UI-PARITY-IMPLEMENTATION.md](../design/UI-PARITY-IMPLEMENTATION.md)。
- **体积决策**：ASP 硬预算 65536 B，基线仅余 37 B；新增渲染逻辑拆到 `webs/Module_routepanel_parity.js`，CSP 放开 `'self'`，内联页 65289 B（余 247 B）；`verify.py` 包键、`architecture/boundaries_test.go` 覆盖白名单、测试 VM 加载顺序同步更新。
- **权威 gate（Go 1.26.11，改动树）**：`scripts/dev/verify` EXIT=0；Node 131/131（center 62/62，本轮 6 条红测→绿）；配对包 `6711d80f…` / 2672555 B。首批直接内联实现因 76974 B 超限被门禁拦下，已按上述决策重构后转绿。
- **真机状态（当时）**：本轮代码变更尚未部署到 RT-AX82U V2；外部 parity 脚本路径 `/Module_routepanel_parity.js` 的可达性需部署后复核，未复核前不能把本轮 UI 标为设备验收通过。**该待办已由文末「最终收口（2026-12-22）」关闭。**

## 最终收口（2026-12-22 · 真机可用 + UI 对标 Figma + 自动真机测试）

完整回执：[BUILD13-FINAL-DEVICE-E2E.md](BUILD13-FINAL-DEVICE-E2E.md)。

- **最终包**：`661f5dbee2c8f1dd7d7798702db80fcf4c224ef459ef889188bc7a92570bf912` / 2,672,988 B；权威 gate（Go 1.26.11 + linux-arm64 Node v22.23.4）`EXIT=0`，Node **134/134**，ASP 65,491/65,536 B。
- **设备验收**：离线安装成功（dbus `install=1 version=0.4.0`）→ 启动服务 → 六页 UI 逐页对标 → 点击不跳（`APP_NO_JUMP`）→ 带宽测速 `measured` 且显示 `本次读数0 B/s` → 路由模式四链 TAP 接管（`LAN_HTTP_OK hash=d64ec95317e2aad0`、`DNS53_OK`、`UDP123_OK`、`BYPASS_DONE`、计数器从 0 增长）→ 停止 → 现场还原（nvram 原值 / overcommit=2 / user_reserve=15459，规则全清）。代理功能 `curl --proxy 127.0.0.1:28741` 取回 100,000 B。
- **外部脚本**：设备 `/koolshare/webs/Module_routepanel_parity.js` SHA-256 `1a2244eb…b6806cc` 与仓内一致，`window.RPParity` 加载成功；Figma `EMPTY` 空态（三步引导 + CTA）在真机呈现并有截图。
- **本轮修复并回归**：`viewFrom` 复用已验证状态、`panelRequestBudget=15s`、`observeAct` measure 6s、mihomo `readCtx=1s`/`windowCtx=4s`、`center-parity.js` 十进制字符串读数守卫、`__pycache__` 不污染 HEX-COVERAGE。
- **仍为 UNKNOWN**：真实 OS 终端浏览器、>2 终端并发、开机自启/断电恢复、IPv6、DoH/DoT/WebRTC、长稳与多时段吞吐、后端用量/到期/规则顺序/测速档位字段。

## 交付态推进（2026-12-22 · 最终交付整个系统可用）

完整回执：[BUILD14-DELIVERY-BOOTSTRAP.md](BUILD14-DELIVERY-BOOTSTRAP.md)。

- **起点问题**：上一轮收口把设备停在「内核已停止 / 未接管」并还原成固件默认前置（`overcommit=2`、nvram 原值），是验收态不是交付态。
- **根因**：严格内存承诺下 `router_start` 先启动内核才报告 `engine_memory`，launch 阻塞到 15s RPC 预算耗尽，页面只收到 `unknown`，修复按钮不可达；连隐藏 `prep` 触发的 `router_memory_fix` 也被截断。
- **修复**：`panel_linux.go` 在 `holdCore` 前快速返回 `engine_memory`；红测 `TestRouterStartStrictMemorySkipsCoreLaunch` 先红后绿；包 `dc16e615…` / 2,672,954 B，gate `EXIT=0`、Node 134/134。
- **真机自举（成功）**：`overcommit=1` 运行前置 → 安装 `dc16e615…` → 还原固件默认 → 按用户可点按钮「启动 → 关闭冲突功能并重试」→ `内核运行中 / 路由器模式运行中 / lan=已记录套用 / exitName=sub:0`，回执无 `unknown`。
- **中断边界**：为验证内存前置修复把 overcommit 改回 2 后，ddnsto 远程通道断开（页面 `/Module_routepanel.asp` 挂起、`/_upload` `/_api/` 503，宿主机 `curl` 同 503，多次等待未恢复）。新包的六页 UI/点击/测速/四链复核与修复特有场景设备验收**未完成**；按产物变旧证据作废，不外推 `661f5dbee…` 的 BUILD13 全链结论。恢复步骤见 BUILD14 §6。

## 收口更新（2026-12-22 · 逆向 MC2 并补齐订阅管理不足）

完整回执：[MC2-REVERSE-AND-GAP.md](MC2-REVERSE-AND-GAP.md)。

- **逆向入口**：MC2 = Magic Catling2（Merlin Clash 更名），仓内 2026-12-14 已核对 1.3.1 ARM32 原件的 `install.sh` 与 `scripts/clash_config.sh`（运行配置/控制器绑定/启动方式），原件 SHA `db4fd17c…`；原件已随 12-17 磁盘擦除丢失，本轮以官方订阅文档、v1.3.2 教程与仓内登记结论为权威，不移植第三方脚本与二进制。
- **对照结论**：M1–M9 中「订阅定时更新、状态读数」在 RoutePanel 只实现了一半：内核 proxy-provider `interval` 自动更新 + 白名单 `observe_refresh` 都在，但页面写死「未采集」且无入口。开机自启（M8）仍是架构性不做的最大缺口，需新常驻入口与断电/重启演练。
- **本轮补齐**：`center-parity.js` 用 `Observe.Providers` 真实 `UpdatedMS`/`Nodes`/`Health` 填订阅管理页「最近同步」「可用·全部」与总览用量卡；按 HTTP 来源加「检查更新」按钮；`rules` 按钮改名「检查订阅更新」以与后端能力一致。「本期用量/订阅到期」仍保持未采集。
- **证据**：红测先红（65/66）后绿（66/66）；权威 gate `EXIT=0`、Node **135/135**、配对包 `6144d3dc…` / 2673220 B；ASP 内联页与 CSP hash 未变（改动落在外部 parity 脚本）。曾假设 `CenterAct` 400ms 前置读会阻断 refresh 并写 Go 红测，该红测改动前即绿，已删除且**不改后端超时**（无证据外推）。
- **仍为 UNKNOWN / BLOCKED**：ddnsto 通道 503，`6144d3dc…` 未部署真机；`observe_refresh` 端到端与 2s `actCtx`/2.5s `observeAct` 预算在设备上是否足够未复核；M1 合并订阅/UA、M2 节点覆写筛选、M4 配置文件管理、M7 访问控制/日志页、M8 开机自启仍未覆盖。

## 阻塞登记与常驻接续（2026-12-22 07:33 起 · 用户确认设备无外网）

- **用户原话**：「并没有网络」。据此确认 503 不是通道抖动而是设备侧外网/ddnsto 客户端不可用，远程侧无法自行恢复；宿主机在线但不在设备 LAN（`en1` 192.168.51.73；`192.168.50.1` 走 `utun8`、100% 丢包、TCP/80 不通），**没有可绕过 ddnsto 的直连路径**。`curl -k` 三路径仍全为 `HTTP=503 SIZE=1676`。状态：**WAITING_APPROVAL**（需现场恢复设备网络或在 ddnsto 管理后台确认在线）。
- **常驻自动接续**：值守 `rp-channel-watch.sh` 去掉 240 次上限，改为无限循环 + 单实例锁；旧任务 `KSXmZP` 已停，新后台任务 `ozz2R2` 07:37:29 启动并持续 25s 探测。通道一旦满足判据即自动跑 `rp-resume-all.sh` 12 步链：`overcommit=1` → 重装 `6144d3dc…` → 页面自举到运行中 → 六页 UI / 点击不跳 / 测速 → 四链 TAP → parity SHA 回读 → 订阅检查更新 → 最终运行态回读 → 13 项证据判定。详见 [MC2-REVERSE-AND-GAP.md](MC2-REVERSE-AND-GAP.md) §6。
- **本轮复核证据**：HEAD `ff5a9de` 权威 Docker gate `EXIT=0`、Node **135/135**、配对包摘要 `6144d3dc…`/2673220 B 一致；`rp-resume-verdict.test.py` 回归 PASS（13 项齐全→`DELIVERY_READY`，12 组单项缺失→`INCOMPLETE`）；当前判定 `VERDICT: INCOMPLETE`（13 项全缺）。
- **诚实边界不变**：以上均为本地代码与判定器证据；`6144d3dc…` 未部署真机，真机全链复核、UI/Figma/点击、运行态交付与 `VERDICT: DELIVERY_READY` 仍为 UNKNOWN。M8 开机自启按 ADR 0002 / BASELINE / CENTER §169 不越界实现，方案留在 §7 待授权。

### 值守链可靠性加固（2026-12-22 07:4x PST，无设备依赖）
- 恢复链体检：15 个 JS/sh 脚本 `node --check` / `sh -n` 全通过，两个 Python 脚本 `py_compile` 通过，`ego-browser` 在 PATH；4 个无关临时美化脚本的 `JS_FAIL` 不在链内。
- 修真实缺陷「恢复后只跑一次链」：新增 `rp-resume-with-retry.sh`，用真判定器抓 `VERDICT:` 驱动最多 3 次重试、逐次留存 `attempt<N>` 日志、成功写 `rp-delivery-ready.flag`；值守 3 次仍 INCOMPLETE 则长退避后继续常驻。回归 `rp-resume-with-retry.test.sh` 24 项断言全 PASS。
- 修真实缺陷「孤儿锁挡住新值守」：`TaskStop` 后 `trap` 未执行留下锁目录，新值守误报 `WATCH ALREADY RUNNING` 退出，实际活着的是旧逻辑。现以锁内 `pid` 文件 + `kill -0` 自愈回收、`INT/TERM` trap 显式 `exit 0`；`rp-watch-lock.test.sh` 10 项断言全 PASS。
- ~~当前已验证活句柄：`LleVqk`/pid 3230~~ 已由 `SH61Xv`/pid 12074 接管：`08:10:20 STALE LOCK pid=3230, reclaim` → `WATCH START ... pid=12074 persistent no-try-cap retry-runner` → `08:10:30 try=1 http=503`，`kill -0 12074` 存活；`NOT_RECOVERED`/`NOT_READY`。仍是等待证据，不是真机交付证据。
- 13 项证据契约交叉验证：逐项确认判定正则都有产生点；修 `rp-final-state.js` 把 `parity`/`live` 前置（原顺序在长 note/lan 下会被 400 字符窗口切断，导致全链成功却 INCOMPLETE），红测 `rp-final-state-window.test.py` 先红后绿；扩大 `rp-redeploy-mc2gap.js`/`rp_diag.js` 回执尾部余量；`rp-real-receipt.test.py` 用真实历史安装回执文本验证判定器可达 `DELIVERY_READY` 并带负控。五套本地回归全绿，仍不外推真机交付。
- Figma/UI 对标进度：新增 `docs/design/UI-PARITY-IMPLEMENTATION.md` §6 六页实现↔Figma 帧↔`window.RPParity` 函数↔`Figma parity:` 测试↔真机证据映射表，含 EF/WAIT/EMPTY 补帧对应；登记报告 §6 第 3–6 项设计未决项（PV/P 权威冲突、旧帧侧栏、演示数据/重新核对状态/footer、EF 解释文案）。缺帧已补齐，剩余需 Figma owner 决策，本轮不擅改画布；DSH 认证可用但写入需 web 投递与授权。新包 `6144d3dc…` 的 UI 真机复核仍待通道恢复。

### 自动接续链端到端集成演练（2026-12-22 08:0x PST，DRY-RUN）
- 发现覆盖盲区：此前只验证脚本语法、判定正则、值守存续，**「通道恢复 → 重试器 → 12 步链 → DELIVERY_READY」这段最关键分支从未跑过**；且 `rp-resume-all.sh` 日志硬编码、与重试器 `RP_RESUME_LOG` 注入不一致，无法干净演练。
- 可注入性改造（生产默认不变）：watcher 加 `RP_PROBE_BODY`/`RP_RECOVERED_FLAG`/`RP_LONG_BACKOFF` 并给 `size` 加 `${size:-0}` 保护；链加 `RP_RESUME_LOG`/`RP_STABILITY_URL`/`RP_STABILITY_BODY`/`RP_STABILITY_WAIT`/`RP_VERDICT_BIN`，链末判定器改为读注入日志路径。
- 新增 `rp-stub-ego-browser.sh`（按 stdin 特征与 `diag-target.txt` 分发 13 项字面证据）与 `rp-resume-chain-integration.test.sh`（本地 HTTP stub 提供 >20000 B 含 `routepanel` 的恢复页）。演练跑同一批生产脚本，全部路径注入临时目录。
- 结果 `INTEGRATION_FAILS=0`，21 项断言全 PASS：正控 14 项（CHANNEL RECOVERED、12 步 `EXIT=0`、`RESUME VERDICT attempt=1 VERDICT: DELIVERY_READY`、`RETRY RUNNER EXIT=0`、`RESUME CHAIN FINISHED`、真判定器对该日志 DELIVERY_READY 且无 MISS、ready/recovered flag 落盘、**生产默认判定器仍 INCOMPLETE 证明隔离**）；负控 7 项（缺 `LAN_HTTP_OK` → 2 次尝试均 INCOMPLETE、无 ready flag、`attempt2` 日志留存、`missing=tap_tcp`）。`RP_LONG_BACKOFF` 注入使回归 5m7s→10s。六套本地回归全绿。
- **诚实边界**：这是 dry-run 编排证据，合成字面证据不写生产路径；`6144d3dc…` 仍未部署真机，真机全链复核、UI/Figma/点击、运行态交付与 `VERDICT: DELIVERY_READY` 仍 UNKNOWN。

### 恢复就绪度审计（2026-12-22 08:1x PST，无设备依赖）
- 补上此前缺的一类检查：脚本语法与编排之外，**链运行时读取的输入**是否仍在。若 `/private/tmp` 被清理导致交付包或探针丢失，通道恢复后 12 步链必失败，重试 3 次也无法补救。
- 新增 `rp-resume-readiness.test.py`：从 `rp-resume-all.sh` 的 `run "..."` 自动推导 12 步与 14 个脚本引用，只扫描链实际调用 JS 的 `readFile` 字面量，加两个变量路径探针；校验包 SHA/大小/9 个 tar 成员、包内 parity SHA、ASP 字节预算、探针 ELF 格式、工具与判定器、生产判定无 dry-run 泄漏。
- `READINESS: INPUTS_READY`，16 项全 PASS：包 `6144d3dc…`/2673220 B、9 成员齐全、包内 parity SHA `2e1d5273…` 与判定器 token 一致、ASP 65491 B ≤ 65536 B、`rpu`(2293922 B) 与 `rpprobe_tap`(3781689 B) 均为 `ELF 32-bit LSB ARM` 静态 Go 二进制。缺包负控 rc=1 精确列 6 项缺失。
- 审计脚本自身 3 个假阴性（`${RP_VERDICT_BIN:-/...}` 前导 `-` 被正则吃掉、glob 扫到 8 个历史重部署包、`readFile('/…/' + fn)` 拼接目录）已修，并加 `audit covers package + 2 probes` 防「提取空清单而假绿」。**七套本地回归全绿**。
- 诚实边界不变：输入齐备只说明恢复链具备执行条件，`6144d3dc…` 未部署真机，真机全链复核与运行态交付仍 UNKNOWN。

## 本轮整体梳理：需求 × 证据全景矩阵（2026-12-22 08:2x PST）

按最新 `/goal` 原话逐条对照仓内代码、文档、gate 回执与 Humaux 画布，只登记可核验状态；「已闭环」不等于「当前真机可用」。

| 目标条款 | 权威状态 | 直接证据 | 未闭环 / 边界 |
| --- | --- | --- | --- |
| 梳理 + 诊断修复 | 已闭环（代码/文档层） | `BUILD13-FINAL-DEVICE-E2E.md`、`BUILD14-DELIVERY-BOOTSTRAP.md`、`MC2-REVERSE-AND-GAP.md`、`GAP-REGISTER`、CHANGELOG；HEAD gate `EXIT=0` | 新包真机侧复核未做 |
| 达到真机可用 | 旧包已真机验证 / 新包 UNKNOWN | 旧包 `661f5dbee…`（BUILD13：六页 UI/EMPTY/点击不跳/测速 measured/四链 TAP）、`dc16e615…`（BUILD14：页面按钮自举到运行中） | `6144d3dc…` 未部署，不能外推旧包结论 |
| 完善整个项目进度 | 已闭环 | 本文、`GAP-REGISTER`、CHANGELOG、`UI-PARITY-IMPLEMENTATION.md` §6/§7、Humaux 画布、九套本地回归 | 每轮文档提交后均复核 gate |
| 自动完成真机测试 | 链已就绪，待通道触发；本轮已有设备侧只读实测回执 | 值守 `SH61Xv`/pid 12074 每 25s 探测；**14 步**恢复链（末加真机缺口回读）+ 判定驱动 3 次重试 + 13 项字面证据判定；DRY-RUN 集成演练、就绪度审计、任务空间自愈回归；08:45 浏览器直证 `DDNSTO 错误提示` 1256 B | 设备侧外网下线，需现场恢复才会实际执行全链 |
| UI 对标 Figma、缺口在 Figma 补齐 | 缺帧已补、映射已建 | `EF` 69:532 / `WAIT` 69:585 / `EMPTY` 69:733（顶层 89→92）、`FIGMA-PARITY-EVIDENCE.json`、逐帧截图、`UI-PARITY-IMPLEMENTATION.md` §6 六页映射表 | 4 项设计未决项属 Figma owner 决策（PV/P 权威冲突等），不擅改画布 |
| 控制页面点击跳动 | 已修复并真机复核（旧包） | `center.js` 仅 section 切换才 `window.scrollTo(0,0)`、同 section 保持位置；`APP_NO_JUMP`；判定项 `no_jump`（`"afterStatus":200`） | 新包待通道恢复后逐页复核 |
| 逆向 MC2、补足系统不足 | M1–M9 对照完成 + 订阅管理补齐 | `MC2-REVERSE-AND-GAP.md` §2/§3；`center-parity.js` 真实订阅读数与按来源「检查更新」；红测 65/66→66/66；Node 135/135 | M1/M2/M4/M7 部分未覆盖；M8 按 ADR 0002 / BASELINE / CENTER §169 契约不授权，方案留 §7 |
| 最终交付整个系统可用 | **WAITING_APPROVAL** | `VERDICT: INCOMPLETE`（13 项全缺）；三路径 `HTTP=503 SIZE=1676`；值守 try 持续增长、`NOT_RECOVERED`/`NOT_READY` | 唯一硬阻塞：设备侧外网/ddnsto 客户端下线，需现场恢复 |

**一致性核查**：`scripts/merlin/verify.py` 的 `Paired edition ... <digest> <size>` 从当前 HEAD 代码现场重建包并断言固定页面哈希，故 gate 输出 `6144d3dcba07… / 2673220` 同时证明**当前代码 == 待部署包**。网络侧复查无替代路径：`192.168.50.1/32` 走 `utun8`、100% 丢包、TCP/80 不通，域名解析到 FakeIP `198.18.3.53`。

**本轮修掉的真实缺陷**：`useTaskSpace("routepanel-final-verify")` 报 `not found (may have been closed or deleted)`——长期下线后 ego-browser 任务空间被回收，恢复链每步都依赖它，通道恢复后自动接续链会在首步崩溃且重试无法自愈（DRY-RUN 用 stub 绕过、就绪度审计只查文件的最后盲区）。新增 `rp-ensure-taskspace.js` 作为 `rp-resume-all.sh` 第 0 步（幂等复用/`createTaskSpace` + `p1.goto` 回同源 ASP + `TASKSPACE_READY`），链 12→13 步；`rp-taskspace.test.sh` 用真实 ego-browser 验证自举与跨 round 重开，4 项全 PASS；就绪度与集成演练断言同步更新，**八套回归全绿**。值守 `SH61Xv` 无需重启（它每次 `sh "$RETRY"` / `sh "$CHAIN"` 都会读最新脚本）。

**本轮补上的 UI/点击直证（08:3x）**：用当前 HEAD 源码现场重建本地预览（mock `/_api/` 配对后端），预览 parity SHA `2e1d5273…` 与交付包 `6144d3dc…` 内文件及判定器 `parity_sha` token 逐字节一致，故验证对象就是待部署代码。真实 ego-browser 渲染结果：六页 `RPParity` 函数齐备且标题互异、无内部术语泄漏、CSP 存在；同 section 刷新 `scrollY` 保持 200；**真·当前导航点击**（先切 home、滚到 200、再点 home）保持 200 且 `window.scrollTo` spy 记录零次调用；EMPTY 四页有三步引导与两颗 CTA，与 Figma `EMPTY 69:733` 一致；六页截图 `head-ui-<id>.png` 已留存并抽查版式。新增 `rp-local-ui.test.sh` + `rp-local-ui-assert.py`（15 项断言 + 去页负控），**九套本地回归全绿**。另登记一项 P2 口径不一致：`empty()` 的适用范围说明与 Figma EMPTY 帧都写「也适用于带宽实测」，但 `RPParity.bandwidth()` 不调用 `empty()`，而是显示测量路径/预算/读数四卡 + 「内核未运行或暂无观测读数」；属设计文案决策，改代码会作废交付包 SHA 与全部关联证据，故只登记不改码。以上仍是本地渲染直证，不替代新包真机复核。

**全项目缺口梳理（08:4x）**：新增 [PROJECT-GAP-INVENTORY-2026-12-22.md](PROJECT-GAP-INVENTORY-2026-12-22.md)，把 GAP-REGISTER / MC2 / DEVICE-A05-READINESS / REMAINING-C-DISPOSITION / BUILD14 / UI-PARITY §7 中的缺口按「可否自行实现」归并为六层（L1 契约授权边界、L2 后端能力缺失、L3 前端只读、L4 真机 UNKNOWN、L5 历史 p2、L6 已证项），逐项绑定代码位置或文档原文：如 `internal/telemetry/domain/center.go:150` `Bandwidth is the unimplemented transfer measurement`、`:159` `NotMeasured()`「No bytes are transferred」、`CenterProvider` 无用量/到期字段、`network_linux.go:47` boot helper `exit 1`、25 条动作白名单无 `rule_source_add`。同时给自动接续链加第 13 步 `rp-gap-readback.js`（设备侧只读 DOM 回读：parityKeys/navIds/按钮/未采集/由控制器决定/待终端复测等），链 13→**14 步**；就绪度断言改 14、集成演练加回读断言（23 项全 PASS），九套回归全绿。

**解除路径**（无需再发起对话）：现场恢复设备外网 / 在 ddnsto 后台确认在线 → 值守判据（HTTP 200 + >20000 B + 含 `routepanel`）触发 → `rp-resume-with-retry.sh` 最多 3 次跑 14 步链 → 链末 13 项判定全通过才打印 `VERDICT: DELIVERY_READY`，并保持运行态交付。M8 开机自启仍需单独授权与断电/重启演练。

## 2026-12-22 09:0x · 状态更新
**09:0x 状态更新（覆盖上文旧句柄/步数）**：再次真机实测（`rp-live-probe.js`，08:54 PST）仍得 `title=DDNSTO 错误提示`/1256 B/`parityLoaded:false`/`navIds:[]`，同源 `/_api/` 4s 超时，值守 `try=90 http=503 size=1676`；`VERDICT: INCOMPLETE`（13 项全缺），L4 全 UNKNOWN，**真机实测未完成**。梳理恢复链时定位并修复 P0 缺陷：值守 curl 未带 `asus_token` cookie，固件返回 22340 B 且 0 处 `routepanel` 的 `Main_Login` 登录页，原判据（200 + >20000 B + 含 `routepanel`）**即使通道恢复也永不触发**；现带 cookie 且接受「登录页=后端可达」，新增链第 0b 步 `rp-login-readback.js` 只读取证登录/验证码态，链 14→**15 步**。红测 `rp-watch-auth.test.sh` 先红（CASE A 4 FAIL）后绿（`WATCH_AUTH_REGRESSION_FAIL=0`）；十套回归 `SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`（24 项 PASS）、就绪度 `all_15_step_dependencies_verified`。旧值守 pid 12074 已停，修复后值守 `WATCH START 2026-12-22 09:02:52 PST pid=45075`（句柄 `dyEALR`）常驻。详见 [PROJECT-GAP-INVENTORY-2026-12-22.md](PROJECT-GAP-INVENTORY-2026-12-22.md) §7（权威）。

**09:1x 值守常驻化**：新增 `rp-watch-supervisor.sh`（锁内 pid 存活检查、死则自愈启动、ready flag 后干净退出不重跑链）与 `rp-watch-supervisor.test.sh`（3 项 PASS）；真实演练停掉会话值守 pid 45075 后，监督器于 `09:09:28` 自动拉起 `pid=47040`，当前 `SUPERVISOR_ALIVE_PID=46850`（句柄 `k1zYiW`）+ `WATCHER_ALIVE`。LaunchAgent plist 已写（`plutil -lint OK`），但本环境 `launchctl bootstrap` 受限于 `Input/output error`，仅记为下次登录待验（UNVERIFIED），不宣称已运行。十一套本地回归 `SUITES_PASS=11 SUITE_FAILS=0`。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §8。真机通道仍 503/1676、`VERDICT: INCOMPLETE`，实机实测未完成。

## 2026-12-22 10:0x · 状态更新
**10:0x 状态更新（覆盖上文旧句柄/步数）**：目标设备的 Tailscale 控制面实读给出根因直证 —— peer `RT-AX82U-8FD0`（`rt-ax82u-8fd0.tail680b15.ts.net.`）`Online=False`、`LastSeen=2026-12-21T17:54:31.1Z`、`AllowedIPs` 含 `192.168.50.1/32`（即本机走 `utun8` 的静态路由，由目标设备自身发布）；与 ddnsto 503「设备连接未知原因已下线」、该 /32 100% 丢包、LAN 全段扫描无新主机互相印证：**设备侧断电/断网，需现场开机或接回网络**，宿主机侧无法恢复。本轮两次真机实测（`17:53:36Z`/`18:01:24Z`）仍为 `title=DDNSTO 错误提示`/1256 B/`parityLoaded:false`/`navIds:[]`/`/_api/` `AbortError`；`VERDICT: INCOMPLETE`（13 项全缺），**真机实测未完成**。
新增只读 `rp-device-presence.py`（`DEVICE_PRESENCE` 字面回执：online/lastSeen/subnetRoute/verdict，节点缺失或 CLI 失败一律 UNKNOWN 不猜）并接入值守启动、每 12 轮、恢复瞬间；恢复判据仍只由 HTTP 正文决定。`rp-device-presence.test.sh` 18 项 PASS，集成演练注入桩并加断言。**十五套**回归 `SUITES_PASS=15 SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`、就绪度 `all_16_step_dependencies_verified`；权威 Docker gate `COMMITTED_VERIFY_EXIT=0`、Node 135/135、配对包 `6144d3dc…`/2673220 不变。值守重启后 `WATCH START pid=91166` 同时打印 `DEVICE_PRESENCE ... DEVICE_OFFLINE` 与 `CREDENTIALS_ENV_READY`，监督器 pid=75163 存活。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §12（权威）。唯一解除条件：现场恢复设备 → 16 步链 → 13 项全通过 → `VERDICT: DELIVERY_READY` 与全链回读。

## 2026-12-22 10:1x · 状态更新
**10:1x 状态更新**：设备仍在控制面 `Online=False`、ddnsto 503/1676、`VERDICT: INCOMPLETE` 13 项全缺，真机实测仍被设备断电阻断。本轮审计 16 步链跨步契约，定位并修 **P0**：链第 0 步 `rp-ensure-taskspace.js` 用 `!l.startsWith('#')` 过滤掉了 curl 必需的 `#HttpOnly_` cookie 行（真实运行回执 `AUTH no-token-in-jar`），导致第 0a 步会话自举写回的新 token 在设备恢复后仍读不到、全链必然失败。改为解析 Netscape 7 列 + 域校验（`jar-domain-mismatch` 拒注外来 token）。红测 6 FAIL → 绿测 8 项 PASS（真实 ego-browser + 本地 ASP 桩实收 `asus_token`），生产态回执变为 `AUTH jar-domain-mismatch`。**十六套**回归 `SUITES_PASS=16 SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`、就绪度 `all_16_step_dependencies_verified`、权威 gate `EXIT=0`/Node 135/135/配对包不变。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §13（权威）。仍需现场恢复设备才能取得 `VERDICT: DELIVERY_READY`。

## 2026-12-22 10:2x · 状态更新
**10:2x 状态更新**：设备仍 `DEVICE_OFFLINE`、ddnsto 503/1676、`VERDICT: INCOMPLETE` 13 项全缺。本轮枚举全部 Tailscale peer 与子网路由，确认**只有离线的目标设备发布 `192.168.50.1/32`**，两个在线节点均无子网路由（一个在本机 LAN、一个无实际端点/握手），宿主机侧无备用路径可自行恢复设备，现场开机是唯一解除条件。另审计 13 项判定字面证据的**真实产出方**（安装器 center.py、diag 脚本、ARM32 探针二进制/源码、链 JS），特别确认 `UDP123_OK` 由 `UDP%d_OK` + 端口 123 动态生成；新增 `rp-evidence-emitters.test.sh` 29 项断言全 PASS，堵住 DRY-RUN stub 造成的观测盲区。**十七套**回归 `SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`、就绪度 `all_16`、权威 gate `EXIT=0`/Node 135/135/配对包不变。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §14（权威）。真机实测仍被设备断电阻断，不宣称完成。

## 2026-12-22 10:2x · 状态更新
**10:2x 状态更新**：设备仍 `DEVICE_OFFLINE`、ddnsto 503/1676、`VERDICT: INCOMPLETE` 13 项全缺，真机实测仍被设备断电阻断。本轮修**判定层 P0**：`no_jump` 契约原有备选 `"y": 200`，而链第 9 步 `rp-click-check.js` 的 `snap("scrolled-200")` 在刷新前必输出该字面，导致「UI 已跳」（`afterStatus:0`）仍能 PASS，可能在坏 UI 上误报 `DELIVERY_READY`。收紧为唯一权威 `"afterStatus": 200`；新 `rp-no-jump-contract.test.sh` 红测 2 FAIL → 绿测 14 项全 PASS，集成正/负例不变。**十八套**回归 `SUITE_FAILS=0`、就绪度 `all_16`、权威 gate `EXIT=0`/Node 135/135/配对包不变。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §15（权威）。

## 2026-12-22 10:3x · 状态更新
**10:3x 状态更新**：设备仍 `DEVICE_OFFLINE`、ddnsto 503/1676、`VERDICT: INCOMPLETE` 13 项全缺，真机实测仍被设备断电阻断。本轮把 §15 的假阳性审计扩到其余 12 项，修第二个判定层 P0：`subs_refresh` 原契约 `refreshed|subs-refresh-` 会被 `rp-mc2gap-subs-check.js` 点击前采集的 `buttons` 满足，`clicked:false`/`replies:[]` 也 PASS → 订阅更新从未跑通也可能误报 `DELIVERY_READY`（UI-PARITY 早已标注 `observe_refresh` 端到端待复核）。收紧为 `"clicked": true` + (`refreshed` | `来源已检查更新`)，穿透到 `observe_linux.go` 的 `observeCode`、`center.js` 消息表确认权威信号；stub 与三套合成夹具升级为真实形状。新 `rp-subs-refresh-contract.test.sh` 红测 6 FAIL → 绿测 17 PASS；十九套回归 `SUITE_FAILS=0`、集成正/负例不变、就绪度 `all_16`、权威 gate `EXIT=0`/Node 135/135/配对包不变。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §16（权威）。

## 2026-12-23 · 订阅删除闭环与订阅/可视化可读化真机收口
**用户 Wi-Fi 实测后反馈**：代理已可用，但「不能删除订阅」「UI 管理像内嵌节点，看不懂怎么操作」「可视化看不懂」，给两条订阅链接（`7749.luolimo.dpdns.org/sub?token=…`、`35.212.143.144:45371/…/clmi.yaml?name=clmi.yaml`）。

**根因**：① `cmd/routepanel/router_linux.go` 的 `routerDropSource` 在池变空时直接返回 `router_pool`，而真机 `pool` 唯一成员是 `sub`，导致删除该订阅被后端拒绝；② 点击「删除」立即发 `router_source_remove` 并跳到「路由预览」，没有确认与取消；③ 可视化裸显 `DIRECT`、无方向箭头、未说明未加入节点池的订阅。

**修复**：后端删除后按剩余来源补齐池成员；最后一条走 `routerSourceClear`（停核心 + `ClearRouter`）返回 `cleared`。前端 `subs(c)` 两步导语 + 三步操作 + 确认删除卡片 + 订阅链接/本地节点区分；`flowCard` 四步箭头链路 + 「直连（未走订阅）」+ 「订阅链接外 X 条未加入节点池」+ 终端上网说明；`statCard` 进度条；`center.js` 订阅页重渲染不误清提示。红测 `got router_pool` → 绿测，完整 gate EXIT=0、Node 139/139、Docker Linux Go 全绿。

**真机部署与 E2E（RT-AX82U V2，包 `7c63664c…` 2676659 B）**：先定位 `/koolshare` 残留为 build15 且 `/tmp/routepanel-center/manager` 已被换为 build16 哈希，恢复匹配 manager 后用 build15 自带卸载脚本清理残留，再装 build16 完成删除闭环 E2E（删 `sub` 自动补 `sub_dpdns`/`sub_clmi` → 确认切换 → 删其中一条预览 → 删最后一条返回 `cleared` 空态）；随后补可视化文案歧义并重建 build17，干净卸载/重装后实测 parity JS SHA `d6429e6e…` 一致、四步箭头与「内核运行中 · 未选订阅节点」「家庭设备目前直连上网」可读、删除确认与取消、同页状态刷新 `scrollY` 保持 400 无自动置顶。已恢复用户原有 3 条订阅、运行中且「已记录套用」状态，Wi-Fi 代理保持可用。

## 2026-12-23 深夜 · 全项目梳理与文档契约对齐（HEAD `faf3ba8`）

**归属（coord / 画布）**：`d24b1ff3`「RoutePanel 继续推进未完成项」由 `grok-route-panel` 持锁 `working`（v39，2026-12-24 06:38 UTC）；其已装 `bce892f6…`/packed `09cec0ca…`，核对国家分组并把当前订阅切回 `sub`。本轮主车道不抢占该任务的真机与代码改动，只做独立的文档契约对齐与现状登记。

**代码与 gate（E1/E3）**：`c56ab60..faf3ba8` 共 7 个提交、42 文件 +3166/-257，覆盖重启后自动恢复已套用服务（`8a8a58d`）、CI realcore DNS 转发（`6d5b834`）、services-start 退出不中止恢复（`9afee48`）、重启后先建 broker 目录（`056a69c`）、手动启动恢复 `/jffs` 内核缓存（`5f67404`）、节点页当前出口优先与空分组卡隐藏（`0b0a5fa`）、防火墙重载后 `Restore` 装回自有链并区分 `Applied`/`Wired`（`faf3ba8`）。本地权威 `scripts/dev/verify` EXIT=0、Node **167/167**、配对包 `bce892f6bb1f7558b40f241757727a90892218ca94002946e326561ca2b914b6` / 2716937 B。

**真机证据（E2/E4，RT-AX82U V2）**：`/sbin/service restart_firewall` 返回 0，采样 NAT 6→0→6、mangle 5→0→5、DNS 23453，manager 25812 与内核 26159 未变；删除 `/tmp` 缓存后启动及整机重启（打开页面前 `boot-enter`/`boot-spawned`/`prepare-ok`/`restore-ok`）均自行恢复运行中，缓存 21064406 B / SHA-256 `d25c9304…`；`sub_dpdns` 国家分组日本 10 / 美国 10，香港与狮城唯一成员 DIRECT 不显示，选日本节点 19（428 ms）后确认切回 `sub`。收尾：Applied true、NAT 6 / mangle 5、SSH 0、IPv6 disabled、jffs 空闲 3520 KB、三条订阅与当前订阅 `sub` 保留。

**文档对齐**：`CHANGELOG.md` 补 7 项修复与真机验证段；`docs/architecture/BASELINE.md` §交付门槛 A05 现状由 2026-12-21 更新到 2026-12-23；`PROJECT-GAP-INVENTORY-2026-12-22.md` §23 登记已关闭与仍开放缺口。

**仍开放（不宣称完成）**：① 家庭 br0 终端的 DNS/WebRTC 防泄漏与出口国家复测（隐私页仍标待终端复测，本机 Mac 位于 192.168.51.73 走 utun1，不是 br0 终端）；② 预览页开机/网络标签读预览态 `Applied` 而非已保存 `Boot` 的口径不一致；③ 本期用量与订阅到期未采集；④ IPv6、高峰 CPU/RSS/JFFS 量测与主动带宽测速；⑤ `grok-route-panel` 画布 next=4 的后续编排项。

### P1 预览页口径修复（commit `aec725c`，2026-12-23 22:5x PST）
用户原话「做吧，进行推进。」按 §23 P1 直接修：`cmd/routepanel/panel_linux.go` `panelView` 增加 `SavedBoot/SavedApplied/SavedWired`；`cmd/routepanel/router_linux.go` `decorate()` 无论预览态还是已保存态都从已保存记录读取并填视图（`Wired` 只调用一次，避免真机重复 IPC）；`scripts/merlin/center.js` `fe(e,s)`/`ve(e,s)` 与总览/路由预览摘要统一优先读取已保存状态，预览文档本身仍不冒充已套用。红测先红（Go 缺字段→运行期 `boot=false applied=false wired=false`；JS 断言 `开机：重启后恢复` 失败）后绿：Go `TestRouterPreviewKeepsSavedBootAndApplied` 与全部 `TestPanel|TestRouter`、`node --test scripts/merlin/center.test.cjs` 168/168，完整 `scripts/dev/verify` EXIT=0，配对包 `cfe9d56d83218bf9b73bc7641e6b46e10fdfe5dc5adf167b0fd924628f52e59c` / 2717265 B。真机核对：当前仍为 `faf3ba8`/`bce892f6…` 运行中、`已记录套用`、`重启后恢复`、三条订阅、当前订阅 `sub`、出口节点 03、节点延迟 913 ms；页面处于「待核对」，且 `grok-route-panel` 仍持 coord `d24b1ff3` 锁，故未重装真机以免破坏其现场，真机复验列为下一步。
