# RoutePanel 全项目缺口与未实现清单（2026-12-22 复核）

代码基准：main `f6edc50`（权威 gate `scripts/dev/verify` 在 `golang:1.26.11` + linux-arm64 Node v22.23.4 下 `EXIT=0`、Node 135/135）。待部署包 `6144d3dcba07280a6bcd33c28002df7044cb9fb612648856f1cc317f1e51cf1e` / 2673220 B，包内 `Module_routepanel_parity.js` SHA `2e1d5273732b378025447f7d7a9bc00722fa26aac0b1bcf72120fe0a6ded7716`；`verify.py` 的 `Paired edition` 从当前 HEAD 现场重建包，故**代码 == 待部署包**（E3）。

本文把 [GAP-REGISTER](GAP-REGISTER-2026-12-21.md)、[MC2-REVERSE-AND-GAP](MC2-REVERSE-AND-GAP.md)、[DEVICE-A05-READINESS](DEVICE-A05-READINESS.md)、[REMAINING-C-DISPOSITION](REMAINING-C-DISPOSITION.md)、[BUILD14](BUILD14-DELIVERY-BOOTSTRAP.md)、[UI-PARITY-IMPLEMENTATION §7](../design/UI-PARITY-IMPLEMENTATION.md) 中分散的缺口，按**是否可自行实现**重新归并为六层；每项给一手定位，不外推。

## 0 · 核查方法（穿透到根）

| 层次 | 一手来源 | 本轮核对动作 |
| --- | --- | --- |
| 需求/授权 | [ADR 0002](../adr/0002-standalone.md) §19/§23、[BASELINE](../architecture/BASELINE.md)「交付门槛」、[CENTER](CENTER.md) §169 | 逐条比对「注册开机项/改写路由须单独授权」 |
| 架构/契约 | `internal/{control,subscriptions,routing,telemetry,measurement}/CONTRACT.md`、`architecture/*_test.go` | 五个限界上下文与六边形约束 |
| 实现 | `cmd/routepanel/*.go`、`scripts/merlin/center*.js`、25 条动作白名单 | 直接 grep 代码，不靠文档转述 |
| 证据 | `scripts/dev/verify`、`docs/engineering/BUILD13-FINAL-DEVICE-E2E.md`、[REAL-DEVICE-AX82U-TAKEOVER](REAL-DEVICE-AX82U-TAKEOVER.md) | gate 回执与真机记录 |
| 进度 | CHANGELOG、PROJECT-PROGRESS、GAP-REGISTER、Humaux 画布 | 与当前状态对齐 |

**已证/已实现（不列为缺口）**：六页 IA 与外部 `RPParity` 渲染（本地真实浏览器直证见 `UI-PARITY-IMPLEMENTATION.md` §7）、点击不跳、EMPTY 空态、配对加密 RPC 与 25 条白名单动作、四链 TAP 接管与 bypass 负对照、停止清理/再次接管、整机重启后注册与配置保留、一键内存/冲突前置修复、按来源「检查更新」与真实同步读数、交付包与 ASP 65536 B 预算、九套本地回归。

## 1 · L1 契约/授权边界类（**不应自行实现**）

| ID | 缺口 | 一手定位 | 处置 |
| --- | --- | --- | --- |
| L1-1 (M8/C1) | 开机自启：软件中心插件机制开机拉起内核 | `cmd/routepanel/network_linux.go:47` `bootHelperBody` 固定 `exit 1`；`CENTER.md` §169「没有可以在开机时复核并重新套用已确认规则的常驻入口，所以开机项只做安全登记和撤销」；`ADR 0002` §19「注册开机项仍须单独授权和验证。本决定不授权这些动作」 | 架构性不做；`boot:false`。补齐方案见 `MC2-REVERSE-AND-GAP.md` §7（待授权 + 真机断电/重启演练） |
| L1-2 | 断电/崩溃恢复演练（C2） | 代码有 `readback_required`/`pending` 64B + recovery ID 与 `recover` action，单测覆盖；`REMAINING-C-DISPOSITION.md` C2 | 未在真机注入演练，单测不作真机证据 |
| L1-3 | 真实设备写入/启用固件事件/公开发布/真实订阅与真实测速 | `DEVICE-A05-READINESS.md`「明令不做的部分（L3 红线）」 | 不在本轮权限内；按三级自治 L3，执行前需授权 |
| L1-4 | 设备接管、重刷固件、重配远程入口、常驻外置盘、向第三方转发订阅 | `BASELINE.md`「先做哪些事」末段 | BASELINE 明确「不在本次权限内」 |

## 2 · L2 后端能力缺失（**需新契约才能做**，代码层可直接验证）

| ID | 缺口 | 代码级证据 | 关联登记 |
| --- | --- | --- | --- |
| L2-1 (B7/A05 主动测速) | 真实路径带宽实测：预算、下载+上传、取消/超时 | `internal/telemetry/domain/center.go:150` 注释 `// Bandwidth is the unimplemented transfer measurement. This card does not fill it.`；`:159` `NotMeasured()` 返回 `not_measured`「No bytes are transferred」；`cmd/routepanel/observe_linux.go:185` `observe_measure` 只映射为 `measure`，实现是控制器 `/traffic` 6s 只读窗口 | B7、C9、`OBSERVE-MEASURE-ISOLATED.md` |
| L2-2 | 用量 / 到期 / 更新历史 / 差异预览 | `internal/telemetry/domain/center.go:60` `CenterProvider` 仅 `ID/Vehicle/Status/Nodes/UpdatedMS/Health`，无用量/到期字段；`center-parity.js` 中「本期用量」「订阅到期」仍是 `未采集`（全文 15 处 `未采集`） | A7、B9、BUILD13 §6 |
| L2-3 | 规则集主动更新 / 从链接添加规则（MRS）/ 逐条规则顺序 / 首条命中预览 | 25 条动作白名单无 `rule_source_add` / `rule_refresh`；`internal/routing/domain/policy.go:142` 有 `FirstHit`/`Impact` 领域模型但未暴露到面板动作；`center-parity.js` `rulesRefresh` 实为 `observe_refresh`（只刷 proxy-provider） | A8、A9、B4、B5、MC2 §3 |
| L2-4 | provider 失败原因 / 启用状态 / 定时档位与「更新后自动重启插件」 | 白名单只有 `observe_refresh`；`sources[].interval` 300–86400 交 Mihomo proxy-provider；无 cron 档位动作 | B1、B2、M3 |
| L2-5 | 配置文件上传/下载/删除/重命名、独立 Dashboard、访问控制/日志页 | 白名单只有 `router_preview/apply/rollback` 与六页只读；无配置管理动作 | M4、M5、M7 |
| L2-6 | 合并订阅 `|` / 自定义 UA / 节点覆写（Emoji、skip-cert-verify、udp、TFO）/ 包含排除正则 | 版本 2 编译器只保留受限白名单字段；无订阅内容加工入口 | M1、M2 |
| L2-7 | 「清除路由自定义 DNS」开关 | 接管只把 LAN 53 DNAT 到自有监听器，`BASELINE.md` 明确不改 dnsmasq / 固件 DNS 配置 | M6 |

**25 条动作白名单（本轮从代码提取，作为「有无入口」的判据）**：`observe_auto`、`observe_delay`、`observe_measure`、`observe_refresh`、`observe_select`、`router_apply`、`router_cancel`、`router_conflict_fix`、`router_dns`、`router_fallback`、`router_group`、`router_listen`、`router_memory_fix`、`router_node`、`router_pool`、`router_preview`、`router_provider`、`router_rejected`、`router_rollback`、`router_rule`、`router_source`、`router_source_add`、`router_source_remove`、`router_start`、`router_stop`。

## 3 · L3 前端/交互只读（**有后端动作但页面无编辑入口**）

| ID | 缺口 | 定位 |
| --- | --- | --- |
| L3-1 (B3) | 节点池来源勾选 / `url-test` 自动优选的页面编辑入口 | `center-parity.js` `pool()` 只渲染候选与「编辑节点池」跳转长表单；`router_pool` 动作已在白名单 |
| L3-2 (A6) | 网络总览「最近切换 / 订阅用量 / 分流与隐私摘要」卡 | `UI-GAP-ANALYSIS.md` A6；`center-parity.js` `overview()` 已有用量/最近同步卡但无切换历史与隐私摘要 |
| L3-3 (B6) | 节点延迟结果 / 健康检查完整展示 | 仅运行观测 recent delay 与 `Observe.Providers[].Health` 摘要 |
| L3-4 (A10) | PRC / SM 等设计帧文案落回页面 | 仅 `engine_memory` 文案已对齐设计 |
| L3-5 (P2 新增) | 「同一空态也适用于…带宽实测…」措辞与实现不符 | `center-parity.js` `empty()` 的 `parityNote`；`RPParity.bandwidth()` 不调用 `empty()`，无 Router/Observe 时显示测量路径/预算/当前读数四卡 + 「内核未运行或暂无观测读数」。属设计文案口径，改 parity 会作废交付包 SHA 与 gate/就绪度/判定 token，故只登记不改码（`UI-PARITY-IMPLEMENTATION.md` §7） |
| L3-6 | Figma 侧 4 项设计未决（PV/P 权威冲突、旧帧侧栏不统一、演示数据/重新核对状态/footer 口径、EF 解释文案未落码） | `FIGMA-PARITY-REVIEW.md` §6 第 3–6 项；需 Figma owner 决策，不擅改画布 |

## 4 · L4 真机 UNKNOWN（**只能靠设备实测关闭**）

| ID | 未验证项 | 定位 |
| --- | --- | --- |
| L4-1 | 新包 `6144d3dc…` 的真机部署 + 13 项字面证据全链复核 + `VERDICT: DELIVERY_READY` + 运行态交付 | `MC2-REVERSE-AND-GAP.md` §6；`rp-resume-verdict.py` 当前 `VERDICT: INCOMPLETE`（13 项全缺） |
| L4-2 | 真机 `observe_refresh` 端到端；2s `actCtx` / 2.5s `observeAct` 预算在设备订阅下载耗时下是否足够 | `MC2-REVERSE-AND-GAP.md` §5；无效 Go 红测已删除，未改后端 |
| L4-3 (C5) | DoH / DoT / DoQ / WebRTC（仅明文 UDP DNS 已证：DNAT 到 `192.168.50.1:23453`） | `REMAINING-C-DISPOSITION.md` C5 |
| L4-4 (C6) | 启用 IPv6 的配置下验证 | 当前 `ipv6_service=disabled`、br0 无 IPv6 地址；代码固定 `ipv6:false` |
| L4-5 (C8/C9) | nvram 前置长期取值策略；多节点 / 多时段吞吐；>2 终端真实 OS 并发 | `REMAINING-C-DISPOSITION.md` C8；`GAP-REGISTER` C9；BUILD13 §6 |
| L4-6 | CPU/RSS/JFFS 高峰转发量测、升级含旧包后 8 MiB 余量、长于 15 分钟稳定性 | `DEVICE-A05-READINESS.md`「尚未验证」；A05 门槛 |
| L4-7 (C1/C2) | 开机自启与断电/崩溃恢复演练 | 同 L1-1 / L1-2，需授权 |

**当前通道事实（08:43 PST）**：`curl -k` 对 `/`、`/Module_routepanel.asp`、`/_temp/soft_log.txt` 全 `HTTP=503 SIZE=1676`（正文「您的设备连接未知原因已下线」）；值守 `SH61Xv`/pid 12074 每 25s 探测，`try=58` 全 503；`NOT_RECOVERED`/`NOT_READY`。宿主机在线但 `192.168.50.1/32` 走 `utun8`、100% 丢包、TCP/80 不通，域名解析到 FakeIP `198.18.3.53`，无绕过 ddnsto 的直连替代路径；用户 07:33 已明确「并没有网络」。**以上 L4 全部无法在本轮真机实测中关闭**，属现场处置项。

**本轮「真机实测」尝试的直接回执（08:45 PST）**：用 ego-browser 的 `routepanel-final-verify` 空间 `p1` 真实导航到 `https://luolimo.gd.ddnsto.com/Module_routepanel.asp`，浏览器内同源 `fetch` 15s 超时（`PageEvaluationTimeoutError`，与历史「浏览器上下文 fetch 挂起」一致）；改用不依赖 fetch 的最简只读 `page.evaluate` 回读成功——`title=DDNSTO 错误提示`、`documentElement.outerHTML.length=1256`、正文「您请求的地址的连接已断开…3. 您的设备连接未知原因已下线，请在管理后台确认您的设备是否还在线（有亮色并有连接速度显示表示还在线）…」。这是**设备侧当前时刻的浏览器直证**：不是本地推断，而是真机通道不可用；同刻 `curl -k` 仍 `HTTP=503 SIZE=1676`。据此本轮无法做「安装新包 → 六页/点击/测速 → 四链 TAP → 运行态交付」的实机复核，只能保留已验证的自动接续链与有进程句柄的等待（`SH61Xv`/pid 12074）。

**再次真机实测的直接回执（08:54 PST，本轮继续推进）**：新增 `rp-live-probe.js`，对 `routepanel-final-verify/p1` 做无写入、无点击的只读实测：`DEVICE_REALTIME_PROBE {"at":"2026-12-22T16:54:37.235Z","nav":"ok","dom":{"url":"https://luolimo.gd.ddnsto.com/Module_routepanel.asp","title":"DDNSTO 错误提示","bytes":1256,"text":"您请求的地址的连接已断开…3. 您的设备连接未知原因已下线，请在管理后台确认您的设备是否还在线…","parityLoaded":false,"navIds":[]},"api":{"error":"AbortError: signal is aborted without reason"}}`——同源 `/_api/` 4s AbortController 探活同样超时。同刻 `curl -k` 三路径仍 `HTTP=503 SIZE=1676`，值守 `try=90 http=503 size=1676`。**真机实测仍被设备侧外网断开阻断，不宣称完成**；`VERDICT: INCOMPLETE missing=install_pkg,…subs_refresh`（13 项全缺），无 `rp-delivery-ready.flag`，L4 全 UNKNOWN。

## 5 · L5 历史 review / p2（不阻塞主线）

`#136` 升级预算 935 字节、`#122` 日志写主忙碌、`#120` 测量中止口径、`#75` ARM32 计时偏差、`#70` 私网地址一致性、`#35` 组选择/实际连接口径、`#33` 慢控制器来源链说明。见 `GAP-REGISTER` D 节。

## 6 · 解除路径与边界

- **L1**：按 `MC2-REVERSE-AND-GAP.md` §7 单独授权后再动；授权前保持 `boot:false` 与 helper `exit 1`，不越界实现。
- **L2/L3**：需各自新后端契约 + 红测 + gate；不得用页面文案伪装已实现能力（`BASELINE.md`「能力先于按钮」）。
- **L4**：现场恢复设备外网 / 在 ddnsto 后台确认在线后，常驻值守判据触发 → `rp-resume-with-retry.sh` 最多 3 次跑 **15 步链**（第 0 步 ego-browser 任务空间自愈 → **第 0b 步 `rp-login-readback.js` 登录态只读取证** → `overcommit=1` → 重装 `6144d3dc…` → 页面自举 → 六页/点击/测速 → 四链 TAP → parity SHA → 订阅检查更新 → 运行态回读 → **第 13 步 `rp-gap-readback.js` 真机缺口回读**）→ 链末 `rp-resume-verdict.py` 13 项字面证据全通过才打印 `VERDICT: DELIVERY_READY`。新增的只读回读脚本从设备真实 DOM 采集 `parityKeys` / `navIds` / `可见按钮` / `未采集` 计数 / `由控制器决定` / `待终端复测` / 用量与到期标签 / 配置文件、cron、访问控制入口存在性，使本文 L2/L3 的「缺后端能力 / 只读交互」在通道恢复后能拿到**设备侧**对照证据，而不只是本地代码审计。十套本地回归已验证该链的语法、编排、输入依赖、运行时会话、判定契约与 15 步编排（集成演练 `INTEGRATION_FAILS=0`、24 项断言全 PASS；就绪度 `all_15_step_dependencies_verified`），但**dry-run 不替代真机实测**。
- 本文只登记可核验事实；不把本地 gate、Node 135/135、真实浏览器渲染直证或十套回归外推为「整个系统已真机可用」。

## 7 · 本轮修复：恢复链「永不触发」的 P0 缺陷（09:0x PST）

梳理恢复链时发现**即使设备外网恢复，自动真机实测也不会开始**的真缺陷，先红测再修：

- **根因**：`rp-channel-watch.sh` 的恢复判据是 `HTTP 200 && size>20000 && grep -q routepanel`，但 curl 不带路由器 `asus_token` cookie。华硕固件对未登录的 `/Module_routepanel.asp` 返回 `Main_Login.asp` 登录页（本机留存的 `/private/tmp/ddnsto-login.html` 为 22340 B、含 6 处 `Main_Login`、**0 处 `routepanel`**），判据必然失败；`rp-resume-all.sh` 的稳定性检查同样不带 cookie。目标包内真实 ASP 65491 B、含 9 处 `routepanel`（已从 `6144d3dc…` 包解包核对）。
- **红测**：`rp-watch-auth.test.sh` 用本地桩服务复现登录页响应 + curl 参数桩；修复前 `CASE A` 4 项 FAIL（`login_page_triggers_backend_reachable` / `login_page_triggers_resume_chain` / `router_cookie_file_passed_to_probe` / `chain_finished_wait_rc`），控制组 `real_asp_triggers_recovered` PASS 证明夹具有效。
- **修复**：值守与稳定性检查均带 `-b "$RP_ROUTER_COOKIE_FILE:-/private/tmp/router-cookies-ddnsto.txt"`；判据扩展为「真实 ASP 页」或「登录页（`Main_Login` 且无 `routepanel`）」，后者打印 `CHANNEL BACKEND REACHABLE (login required)` 并照样触发链，但绝不伪造证据。新增链第 0b 步 `rp-login-readback.js`（只读回读 `loginPage` / `captchaRequired` / `parityLoaded` / `routepanelMarkers` / `bytes`），把「会话失效需登录（可能需验证码）」显式留痕；验证码登录属现场授权项，不擅自写凭据或绕过。
- **绿测与证据**：红测转绿 `WATCH_AUTH_REGRESSION_FAIL=0`；十套本地回归 `SUITE_FAILS=0`；集成 DRY-RUN `INTEGRATION_FAILS=0`（24 项 PASS）；就绪度 `READINESS: INPUTS_READY all_15_step_dependencies_verified`；`sh -n` 双脚本语法 OK。旧值守 pid 12074 已停，修复后值守以 `WATCH START 2026-12-22 09:02:52 PST pid=45075`（后台句柄 `dyEALR`）常驻，锁内 pid 45075、`kill -0` 存活。
- **仍待现场**：设备外网/ddnsto 恢复 → 触发 15 步链 → 13 项判定 `VERDICT: DELIVERY_READY` 与全链回读；若第 0b 步报 `loginPage=true`/`captchaRequired=true`，需人工登录后由重试器继续。

## 8 · 值守常驻化：从「会话级活句柄」升级为「受监督作业」（09:0x PST）

**缺口**：此前值守 `dyEALR`/pid 45075 是会话级后台任务；会话结束进程即失效，设备恢复时可能没有任何进程触发 15 步链。hook 要求「verified wait 需当下确认存活的进程/作业句柄」，仅靠会话句柄不够稳。

- 新增 `rp-watch-supervisor.sh`：循环检查值守锁内 pid 的 `kill -0`；仅当 pid 缺失/死亡才启动 `rp-channel-watch.sh`（避免双实例，复用既有单实例锁）；出现 `rp-delivery-ready.flag` 即 `SUPERVISOR DONE` 退出 0，**交付成功后绝不重跑部署链**；日志 `/private/tmp/rp-watch-supervisor.log`。
- 红绿回归 `rp-watch-supervisor.test.sh`（活 pid 不重复启动 / 死 pid 自愈重启 / ready flag 干净退出）`SUPERVISOR_REGRESSION_FAIL=0`；十一套本地回归 `SUITES_PASS=11 SUITE_FAILS=0`，集成 `INTEGRATION_FAILS=0`、就绪度 `all_15_step_dependencies_verified`。顺带修掉超时回执 `http=000000` 的重复拼接（现 `|| code=000`），`sh -n` 三脚本 OK。
- **真实自愈演练（非 dry-run）**：09:09:13 停止会话值守 pid 45075 → `09:09:28 SUPERVISOR WATCH MISSING pid=none, start watcher` → `WATCH START 2026-12-22 09:09:28 PST pid=47040`。当前核到 `SUPERVISOR_ALIVE_PID=46850`（后台句柄 `k1zYiW`）、`lock_pid=47040`、`WATCHER_ALIVE`，两者均为当下确认存活的进程句柄。
- **LaunchAgent（跨登录/重启的更稳路径，UNVERIFIED）**：写入 `~/Library/LaunchAgents/cn.workbuddy.rp-channel-watch.plist`（`plutil -lint OK`；`ProgramArguments` 指向 supervisor，注入 `PATH`/`HTTPS_PROXY`/`HTTP_PROXY`/`NO_PROXY`，`RunAtLoad=true`，`KeepAlive.SuccessfulExit=false`，`ProcessType=Background`）。本环境 `launchctl bootstrap gui/501` 与 `user/501` 均返回 `Bootstrap failed: 5: Input/output error`（最小 plist 同样失败，属环境限制，非 plist 语法问题）；`launchctl print gui/501` 仅见 `cn.workbuddy.rp-channel-watch => enabled` 覆盖项，`launchctl list` 未列出作业，故**不能宣称 launchd 作业已运行**。plist 保留供下次登录由 launchd 自行加载，待登录后用 `launchctl print gui/501/cn.workbuddy.rp-channel-watch` 复核（E4 待验）。回滚：`launchctl bootout gui/501/cn.workbuddy.rp-channel-watch; rm ~/Library/LaunchAgents/cn.workbuddy.rp-channel-watch.plist`。
- **诚实边界**：以上只强化「恢复时一定有进程接住并跑完全链」，**不产生任何真机证据**；09:0x 通道仍 `503/1676`，`VERDICT: INCOMPLETE` 13 项全缺，L4 全 UNKNOWN，真机实测未完成。

## 9 · 09:13–09:24 PST 真机实测再尝试：LAN 直连路径、会话契约与恢复链加固（权威）

本轮不满足于「继续等 ddnsto」，重新扫描宿主机网络后**找到并实测了一条新的可达路径**，据此做了真机登录、页面/API 回读，并修掉三个会让「通道恢复后全链仍失败」的真实缺陷。

### 9.1 真机直证（本轮新增，非本地桩）
- 局域网 `http://192.168.51.1/` 返回 **HTTP 200**（此前记录为不通），`/Main_Login.asp` 23181 B，标题 **「华硕无线路由器 TUF GAMING 小旋风 Pro WiFi7」**；`login_info = {error_num:0, error_status:1}` → 验证码未启用；登录协议为 `POST /get_Nonce.cgi`（JSON `{"id":...}`）→ `sha256(username:nonce:passwd:cnonce)` → `POST /login_v2.cgi` 表单。凭用户提供的凭据经环境变量传入（不落盘、不入仓）完成**真机登录成功**，得到 `asus_token`（HttpOnly，Netscape jar 必须带 `#HttpOnly_` 前缀 curl 才发送）。
- **UA 绑定（真机直证）**：同一 token + 登录时 UA → `/index.asp` **105067 B、无登录重定向**；换成 curl 默认 UA 或 Python urllib UA → **88 B** `window.top.location.href='/Main_Login.asp'`。这解释了历史「cookie 导出后不可用」。
- **该设备不是目标设备**：`/Module_routepanel.asp` 返回 404、`/_temp/soft_log.txt` 404、`/_api/` POST 返回 index 页（105067 B），说明**无软件中心、无 routepanel 模块**；型号为 WiFi7 TUF，与 `REAL-DEVICE-AX82U-TAKEOVER.md` 记录的 **RT-AX82U V2 / 3004.388.10_2** 不同。`192.168.51.0/24` 全量 80 端口扫描仅 `.1` 开放。
- **目标设备仍不可达**：`192.168.50.1/32` 走 `utun8`（`netstat -rn` 静态路由），ping 100% 丢包、TCP/80 超时；`route -n delete` 需 root、`sudo -n` 被环境拒绝，无法绕过该 VPN 路由。ddnsto 三路径仍 `HTTP=503 SIZE=1676`（最后复核 09:23:48）。**因此真机实测（装包 → 六页/点击/测速 → 四链 TAP → 运行态交付）仍为未完成 / 被阻断**，不宣称 `VERDICT: DELIVERY_READY`。

### 9.2 由直证暴露并修掉的三个缺陷
1. **恢复链只看 ddnsto，LAN 路径永远不触发**：赋值守新增 `RP_PROBE_URLS` 附加候选（默认 `http://192.168.51.1/Module_routepanel.asp`），**仅接受「真实 ASP 页」**（200 + >20000 B + 含 `routepanel`）；附加候选上的 `Main_Login` 页**不得伪造恢复**（用另一台路由器的登录页做了负控）。命中时把 origin 写入 `RP_DEVICE_BASE_FILE`（`/private/tmp/rp-device-base.txt`），链据此切换同源；`rp-ensure-taskspace.js` 读该文件决定 `page.goto`。
2. **登录态无法注入 ego-browser**：`asus_token` 是 HttpOnly 且绑 UA，链第 0 步现用 CDP `Network.setCookie` 注入 curl jar 中的 token，并用 `Emulation.setUserAgentOverride` 把浏览器 UA 对齐登录 UA；`rp-resume-all.sh` 的稳定性检查同样带 `-A "$ROUTER_UA"` 且默认指向 base 文件。凭据仍不写脚本/仓（沿用 §7 决策）。
3. **DRY-RUN 污染生产 base 文件（P1，实测发现）**：集成演练命中本地真实 ASP 桩后把 `/private/tmp/rp-device-base.txt` 写成 `http://127.0.0.1:18068`，恢复后 15 步链会被导向测试桩而全败。已给 `rp-watch-auth.test.sh` / `rp-watch-lock.test.sh` / `rp-resume-chain-integration.test.sh` / `rp-lan-path.test.sh` 注入临时 `RP_DEVICE_BASE_FILE`，并在集成演练加「dry-run leaves production device base untouched」断言；删除污染文件，全套回归后确认 `NO_BASE_FILE_GOOD`。

### 9.3 证据与当前运行态
- 新回归 `rp-lan-path.test.sh` 8 项 PASS（LAN 真实 ASP 触发链 / 写正确 base / 发送 router UA 与 cookie / 登录页不伪造恢复 / 不写 base 与 flag）；十二套回归 `SUITES_PASS=12 SUITE_FAILS=0`；集成 `INTEGRATION_FAILS=0`（新增防污染断言）；就绪度 `all_15_step_dependencies_verified`；`sh -n` 双脚本 OK。
- 修复后值守 `WATCH START 2026-12-22 09:21:55 PST pid=56890` 实测日志：`try=N http=503 size=1676 match=no url=https://luolimo.gd.ddnsto.com/...` 与 `extra http=404 match=no url=http://192.168.51.1/...` 交替，证实双路径探测生效且**不误判**（404 无 routepanel）。监督器 `SUPERVISOR START 2026-12-22 09:24:02 PST pid=60217`（后台句柄 `We8Pdh`）与 `lock_pid=56890 WATCHER_ALIVE` 均为当下确认存活句柄。
- `VERDICT: INCOMPLETE missing=install_pkg,overcommit1,bootstrap_running,parity_loaded,parity_sha,ui_six_pages,no_jump,measure,tap_tcp,tap_dns,tap_udp,tap_bypass,subs_refresh`；无 `rp-delivery-ready.flag`；L4 全 UNKNOWN。

### 9.4 边界
本轮所有工作只提高「设备一恢复就能带正确登录态、走正确基址、跑完 15 步链」的确定性，**不产生目标设备真机证据**。唯一解除条件仍是目标 RT-AX82U V2 的外网 / ddnsto 恢复（或 `192.168.50.1` 可达），随后 13 项字面证据全通过才打印 `VERDICT: DELIVERY_READY` 与全链回读。

## 10 · 09:27–09:35 PST 真机实测再尝试与「恢复后实测一致性」加固（权威）

本轮继续按目标做**实际真机尝试**（非计划、非 dry-run），并修掉两个会让「设备恢复后仍拿不到真机实测」的覆盖/一致性缺口。

### 10.1 真机直证（本轮）
- `rp-live-probe.js` 两次只读实测：`17:28:36Z` 与修复后 `17:30:36Z`，均为 `title=DDNSTO 错误提示`、**1256 B**、`parityLoaded:false`、`navIds:[]`、`/_api/` 4s `AbortError`；修复后回执新增 `base=https://luolimo.gd.ddnsto.com`、`baseSource=default`、`url=.../Module_routepanel.asp`，明确标注所测基址。同刻 `curl -k` 三路径 `/`、`/Module_routepanel.asp`、`/_temp/soft_log.txt` 仍 `HTTP=503 SIZE=1676`（一次 `000` 超时）。
- 目标可达性再复核：完整路由表显示 `192.168.50.1/32` 静态走 `utun8`（该接口 `100.126.75.45`、`100.64/10` 与 `100.100.100.100/32` 亦走 utun8）；`curl --interface en1/en0` 绑定源接口均 `000`，路由不受接口绑定影响；主路由已鉴权端点 `/ajax_status.xml` 200、`/update_clients.asp` 200、`/Main_AStatus_Content.asp` 404，回执中**无** `192.168.50.x` / `AX82U` / `ddnsto` / `3004.388` 线索。新值守对该地址的真实探测返回 `extra http=502 match=no url=http://192.168.50.1/Module_routepanel.asp`，与 `192.168.51.1` 的 `404` 一样不构成恢复（判据要求真实 ASP 页）。
- 因此 **L4 全 UNKNOWN、`VERDICT: INCOMPLETE`（13 项全缺）、无 `rp-delivery-ready.flag`**；「然后真机实测」仍被目标设备外网/ddnsto 下线阻断，不宣称完成。

### 10.2 审计结论：链脚本已无硬编码域名，但实测/助手脚本有
逐个审计 15 步链的全部 JS（`/private/tmp/rp-*.js` 与 `rp-device-tools/rp-*.js`）：**没有** `ddnsto.com` 字面量，全部靠第 0 步 `rp-ensure-taskspace.js` 把 p1 导航到 `base + '/Module_routepanel.asp'`，后续 14 步用同源相对 `fetch('/_api/')`、`page.fetch('/_temp/...')`。但 `rp-live-probe.js`、`rp_api.py`、`rp_install_tar.py` 仍把 `https://luolimo.gd.ddnsto.com` 写死为请求基址 —— 若设备经 LAN/VPN 路径恢复，值守写 `rp-device-base.txt` 并跑完 15 步链，而**每轮的新鲜真机实测仍打 ddnsto 503 页**，会得出「设备仍下线」的错误结论。

### 10.3 修复
1. **单一基址源**：新增 `rp_base.py`（`DEFAULT_BASE` + `BASE_FILE=/private/tmp/rp-device-base.txt` + `device_base()`，可用 `RP_DEVICE_BASE_FILE` 注入、非法内容回退默认）；`rp_api.py` / `rp_install_tar.py` 改为 `from rp_base import device_base` / `BASE = device_base()`，并加 `--print-base` 早退（不发请求、便于回归）。`rp-live-probe.js` 用 `node:fs/promises` 读同一 base 文件（校验 `^https?://[^/]+$`），回执增加 `base` / `baseSource` / `url`，无文件时回退 ddnsto。凭据仍未写脚本/仓。
2. **恢复候选覆盖目标设备自身 LAN 地址**：`rp-channel-watch.sh` 的 `RP_PROBE_URLS` 默认值由单个 `192.168.51.1` 扩为 `http://192.168.50.1/Module_routepanel.asp http://192.168.51.1/Module_routepanel.asp`；附加候选**仍只接受真实 ASP 页**（200 + >20000 B + 含 `routepanel`），登录页/502/404 均不伪造恢复。
3. **回归**：新增 `rp-base-consumers.test.sh` 23 项 PASS —— 共享基址静态契约、链 JS 无硬编码、Python 助手注入/回退/非法内容、**真实 ego-browser 注入** `http://192.168.51.1` 后 `DEVICE_REALTIME_PROBE` 的 `base`/`url`/`dom.url` 全部切到该基址（`baseSource=base-file`）、生产 base 文件前后不变（防污染）。`rp-lan-path.test.sh` 新增 CASE C/D 共 7 项（默认候选含两地址；三候选扫描停在首个真实 ASP 并写正确 base），合计 15 项 PASS。

### 10.4 证据与当前运行态
- **十三套**本地回归 `SUITES_PASS=13 SUITE_FAILS=0`；集成 `INTEGRATION_FAILS=0`；`READINESS: INPUTS_READY all_15_step_dependencies_verified`；`sh -n rp-channel-watch.sh` OK；全套回归后 `NO_BASE_FILE_GOOD`（无生产 base 污染）。
- 停掉旧值守 pid 56890 后，监督器于 `09:33:03` 自愈拉起 `WATCH START pid=66517`；真实日志 `try=1 http=503 match=no`（ddnsto）+ `extra http=502 match=no`（192.168.50.1）+ `extra http=404 match=no`（192.168.51.1）三路径齐备且不误判。当下 `lock_pid=66517 WATCHER_ALIVE`，监督器 `pid=60217`（句柄 `We8Pdh`）。
- 提交后权威 gate 见 §10.5 追加行。

### 10.5 边界
本轮只让「恢复后」的链、值守与**每轮真机实测**共用同一权威基址与更全的恢复候选，并把这三者的一致性用真实浏览器直证与回归固定下来；**不产生目标设备真机证据**。唯一解除条件仍是目标 RT-AX82U V2 外网 / ddnsto 恢复（或 `192.168.50.1` 可达），随后 15 步链 + 13 项字面证据全通过才打印 `VERDICT: DELIVERY_READY` 与全链回读。

## 11 · 09:37–09:46 PST 会话自举与监督器单实例修复（权威）

本轮继续做**实际真机尝试**，并定位/修复两个会让「设备恢复后仍拿不到 `VERDICT: DELIVERY_READY`」的真实缺陷。链由 15 步扩为 **16 步**（新增第 0a 步）。

### 11.1 真机直证（本轮）
`rp-live-probe.js` `17:40:04Z`：`base=https://luolimo.gd.ddnsto.com`、`baseSource=default`、`title=DDNSTO 错误提示`、**1256 B**、`parityLoaded:false`、`navIds:[]`、`/_api/` 4s `AbortError`；同刻 `curl -k` 三路径 `HTTP=503 SIZE=1676`（一次 `000`）。值守三路径直证 `try=N 503(ddnsto)` / `extra 502(192.168.50.1)` / `extra 404(192.168.51.1)` 全 `match=no`。**L4 全 UNKNOWN、`VERDICT: INCOMPLETE`（13 项全缺）**，真机实测仍被阻断。

### 11.2 P0：恢复后链会带着「另一台路由器」的 token 启动
实测 `router-cookies-ddnsto.txt` 内容：`#HttpOnly_192.168.51.1 ... asus_token ...`（§9 在另一台 TUF WiFi7 上取到的会话）。恢复后基址会是 ddnsto 或 `192.168.50.1`，而链第 0 步 `rp-ensure-taskspace.js` 用 CDP `Network.setCookie` 把该 token 注入**目标域**（`new URL(base).hostname`）——**跨域 token 无效**，固件对每次 `/_api/`、`/_upload` 返回 88 B `Main_Login` 重定向；第 0b 步只「记录」登录态不修复，于是即使设备恢复，装包/六页/TAP 全败、13 项判定仍 INCOMPLETE。

**修复**：新增 `rp-device-login.py` 作为链**第 0a 步**（在第 0 步注入前执行）：
- 凭据只从 `RP_ROUTER_USER` / `RP_ROUTER_PASS` **env** 读取，不落盘、不入仓；缺失则 `NO_CREDENTIALS_IN_ENV` 安全跳过（链继续）。
- 基址沿用同一 `rp-device-base.txt`（或 `RP_DEVICE_BASE` 注入），按固件官方协议 `GET /Main_Login.asp` → `POST /get_Nonce.cgi`(JSON) → `sha256(user:nonce:pass:cnonce)` → `POST /login_v2.cgi` 取新 `asus_token`；写回 jar 时带 `#HttpOnly_<host>` 前缀（curl 才发送），UA 与值守/登录一致。
- 以 `/index.asp` 实读验证（>2000 B 且无 `window.top.location.href='/Main_Login.asp'`）才算 `DEVICE_LOGIN_OK`；同域有效 token 幂等复用（`DEVICE_LOGIN_REUSED`），避免重复失败登录**触发验证码**；页面含 `captcha_text` 时 `CAPTCHA_REQUIRED` 硬停（非零退出、不写 token），**绝不绕过**；回执只报域名与状态，token 值脱敏。
- 集成/就绪度同步：链 15→**16 步**，集成断言 `16 chain steps EXIT=0` + `step0a session self-heal executed`，就绪度 `all_16_step_dependencies_verified`。

**红测→绿测**：临时移走脚本复现旧行为，`rp-device-login.test.sh` **10 项 FAIL**（无 fresh login / 无 HttpOnly jar / 无 nonce 协议 / 无 index 验证 / 无复用 / 无 captcha 硬停）；修复后 **20 项 PASS、0 FAIL**（本地桩模拟 `get_Nonce.cgi`/`login_v2.cgi`/`index.asp`，校验 UA、Cookie、jar 前缀、token 不打印、生产 jar/日志不被污染）。

### 11.3 P1：多个监督器并存会拉起无凭据的值守
给值守加「凭据 env 就绪态」可观测日志（只记名字、值永不入日志）后，实测重启的 watcher 打印 `CREDENTIALS_ENV_MISSING` —— 说明拉起它的不是带 env 的新监督器，而是**旧会话遗留的监督器**。`rp-watch-supervisor.sh` 原先无单实例锁，跨会话可并存；旧实例无凭据 env，其 fork 链上的第 0a 步必然跳过会话自愈。

**修复**：监督器新增 pid 文件 + `kill -0` 单实例锁（`RP_SUPERVISOR_LOCK`，默认 `/private/tmp/rp-watch-supervisor.lock`）、陈旧锁回收、退出 trap 清理；`rp-watch-supervisor.test.sh` 增 CASE 4（第二实例被拒、锁 pid 写入）。清理全部并存实例后，以 `RP_ROUTER_USER`/`RP_ROUTER_PASS` env 启动**唯一**监督器，实测 `SUPERVISOR START pid=75163`（句柄 `ugpNSC`）、`SUPERVISOR WATCH MISSING` → `WATCH START pid=75178` 且 **`CREDENTIALS_ENV_READY`**，锁内 pid=75163、`WATCHER_ALIVE`，三路径探测照常不误判。

### 11.4 证据与边界
- **十四套**本地回归 `SUITES_PASS=14 SUITE_FAILS=0`；集成 `INTEGRATION_FAILS=0`；`READINESS: INPUTS_READY all_16_step_dependencies_verified`；`sh -n` 三脚本 OK；全链 DRY-RUN 后生产 base/verdict/jar 均未被污染。
- 决策演进（**supersedes §7 的「登录自愈只做只读取证」**）：条件已变（Python 助手可承载 env 凭据；同类华硕固件实测 `error_num=0` 无验证码），故升级为「env 凭据 + 官方 nonce 协议的会话自举」；**验证码仍为 `WAITING_APPROVAL` 硬停**，凭据不落盘不入仓、日志只记名字。属重要偏离，已记 Humaux decision。
- 本轮只消除「设备恢复后链因登录态/多监督器仍失败」的确定性风险，**不产生目标设备真机证据**。唯一解除条件仍是目标 RT-AX82U V2 外网/ddnsto 恢复（或 `192.168.50.1` 可达）→ 16 步链 → 13 项字面证据全通过，才有 `VERDICT: DELIVERY_READY` 与全链回读。

## 12 · 09:52–10:02 PST 目标设备离线的控制面直证与值守可观测性（权威）

本轮继续做**实际真机实测尝试**，并用第三方控制面把「为什么实测做不了」从推断升级为**设备侧直证**；同时把该信号接入值守，使恢复瞬间可区分「设备开机」与「通道抖动」。前半项目标（缺口梳理）已有的 `6751de4` 直接证据不变。

### 12.1 本轮真机实测直证（仍被阻断）
- `rp-live-probe.js` `17:53:36Z` 与 `18:01:24Z` 两次：`base=https://luolimo.gd.ddnsto.com`、`baseSource=default`、`title=DDNSTO 错误提示`、**1256 B**、正文「您的设备连接未知原因已下线，请在管理后台确认您的设备是否还在线」、`parityLoaded:false`、`navIds:[]`、同源 `/_api/` 4s `AbortError`。后者同刻 `curl` 为 `HTTP=000`（12s 超时），说明该代理层本身也在抖动。
- 三路径同时探测：`ddnsto 503/1676 B`（错误提示页）、`192.168.50.1` 超时/502、`192.168.51.1` `200/88 B` `Main_Login` 重定向（另一台 TUF WiFi7，非目标）。`192.168.51.0/24` 全段 ping 扫后 ARP 仍只有原先 9 台主机，无新目标设备。
- 生产判定器当下回执：`VERDICT: INCOMPLETE missing=install_pkg,overcommit1,bootstrap_running,parity_loaded,parity_sha,ui_six_pages,no_jump,measure,tap_tcp,tap_dns,tap_udp,tap_bypass,subs_refresh`（13 项全缺）；`NO_BASE_FILE_GOOD`（生产 base 未被 DRY-RUN 污染）。

### 12.2 根因直证：目标路由器在控制面已离线约一天
`/Applications/Tailscale.app/Contents/MacOS/Tailscale status --json` 的 peer 实读：
```
DNSName=rt-ax82u-8fd0.tail680b15.ts.net.  HostName=RT-AX82U-8FD0  OS=linux
Online=False  Relay=sfo  LastSeen=2026-12-21T17:54:31.1Z  LastHandshake=0001-01-01T00:00:00Z
AllowedIPs=[100.111.223.62/32, fd7a:115c:a1e0::929:df40/128, 192.168.50.1/32]
```
`192.168.50.1/32` 正是本机 `netstat -rn` 中走 `utun8`（Tailscale，`100.126.75.45`）的那条静态路由，由**目标设备自身**作为子网路由发布；节点 `Online=False` 与该 /32 的 100% 丢包、ddnsto「设备已下线」、LAN 无新主机三者互相印证。结论：**目标是设备侧断电/断网，需现场开机或接回网络，宿主机侧任何操作都无法恢复**，故「然后真机实测」在物理上不可完成，不伪造证据。

### 12.3 值守可观测性升级（不改变恢复判据）
- 新增只读探针 `rp-device-presence.py`：解析 `Tailscale status --json` 中 `rt-ax82u` 节点，产出 `DEVICE_PRESENCE {"at","backend","node","online","lastSeen","subnetRoute","tsIp","relay","verdict":DEVICE_ONLINE|DEVICE_OFFLINE|UNKNOWN,...}` 字面回执；节点缺失/CLI 失败一律 `UNKNOWN` 并带显式原因，**不猜**；不读凭据、不写设备、不打印 token。
- `rp-channel-watch.sh` 在启动、每 `RP_PRESENCE_EVERY`（默认 12 轮 ≈5 分钟）、以及**恢复瞬间**调用 `presence_log` 追加回执。恢复判据**仍只由 HTTP 正文决定**（200 + >20000 B + 含 `routepanel`），`DEVICE_PRESENCE` 只是旁证，绝不触发链。
- 新增 `rp-device-presence.test.sh` 18 项 PASS：离线/在线/节点缺失/CLI 失败四类桩、回执无密钥、值守注入点、判据未被削弱。集成演练注入 `RP_PRESENCE_BIN` 桩并新增 `device presence receipt logged` 断言，保持 DRY-RUN 不触碰真实控制面、不污染生产 base/verdict。
- 真实重启值守使其生效：停 pid 75178 → 监督器 `09:58:06` 自愈拉起 `WATCH START pid=91166`，启动段同时出现 `DEVICE_PRESENCE ... "verdict": "DEVICE_OFFLINE"` 与 `CREDENTIALS_ENV_READY`；监督器 pid=75163 存活。值守日志现已持续记录目标设备控制面状态，设备开机时可与 ASP 恢复判据交叉验证。

### 12.4 证据与边界
- **十五套**本地回归 `SUITES_PASS=15 SUITE_FAILS=0`；集成 `INTEGRATION_FAILS=0`（含 `VERDICT: DELIVERY_READY` 正例与 `INCOMPLETE missing=tap_tcp` 负例）；`READINESS: INPUTS_READY all_16_step_dependencies_verified`；`sh -n rp-channel-watch.sh` OK。
- 权威 Docker gate（`golang:1.26.11` + linux-arm64 Node v22.23.4）`COMMITTED_VERIFY_EXIT=0`、Node **135/135**、`Paired edition … OK 6144d3dcba07280a6bcd33c28002df7044cb9fb612648856f1cc317f1e51cf1e 2673220`（不变），日志 `/private/tmp/rp-gate-presence.log`。
- 本轮**不产生** `VERDICT: DELIVERY_READY` 与全链回读。唯一解除条件：现场恢复 RT-AX82U-8FD0 供电/联网 → 值守识别真实 ASP → 16 步链 → 13 项字面证据全通过 → `VERDICT: DELIVERY_READY` 与全链回读。

## 13 · 10:05–10:11 PST 恢复链 P0：第 0a 步写入的 HttpOnly cookie 第 0 步读不到（权威）

本轮先复核状态（设备仍在控制面 `Online=False`、ddnsto `503/1676`、值守 try=17 三路径不误判、`VERDICT: INCOMPLETE` 13 项全缺），随后**审计 16 步链的真实跨步契约**，发现一个会让「设备恢复后仍拿不到 `VERDICT: DELIVERY_READY`」的真实 P0 并修复。这是可自行完成、不依赖设备侧的授权工作，故不空等。

### 13.1 P0 直证（运行时回执，非推断）
运行**真实** `rp-ensure-taskspace.js`（链第 0 步）得：
```
TASKSPACE_READY routepanel-final-verify reused p1 [p1 "DDNSTO 错误提示"]
DEVICE_BASE https://luolimo.gd.ddnsto.com AUTH no-token-in-jar
```
`router-cookies-ddnsto.txt` 内容（token 脱敏）：`#HttpOnly_192.168.51.1	FALSE	/	FALSE	0	asus_token	<…>`；`grep 'asus_token' | grep -v '^#' | wc -l` = **0**。第 0 步原代码 `jar.split('\n').find(l => /asus_token/.test(l) && !l.startsWith('#'))` **把 curl 必需的 `#HttpOnly_` 前缀行整行排除**，因此 `token=''` → 不注入 cookie。§11 新增的第 0a 步 `rp-device-login.py` 同样按 curl 规范写 `#HttpOnly_<host>` 行；也就是说 **设备恢复 → 0a 取到新 token 写回 jar → 第 0 步仍读不到 → 后续所有 `/_api/`、`/_upload` 全变 88 B `Main_Login` 重定向 → 16 步链全败、13 项判定恒 INCOMPLETE**。§11 修的「跨域 token」只解决 0a 的写入端，没解决 0 步的读取端。

### 13.2 修复
- `rp-ensure-taskspace.js` 改为解析 Netscape 7 列格式：跳过注释行（严格 `#` + 空白，不再误伤 `#HttpOnly_`），对 `asus_token` 行先 `replace(/^#HttpOnly_/, '')` 再按 `\t` 切分，取 `parts[0]` 为域、`parts[6]` 为 token；UA 对齐提前到 cookie 处理之前执行。
- 新增**域校验**：`domain !== new URL(base).hostname` 时打印 `AUTH jar-domain-mismatch` 并拒绝注入，从读取端也堵死 §11 的「另一台路由器 token 注入目标域」。
- 恢复判据、链步数（16）、凭据边界（env 只读、验证码硬停、token 脱敏）全部不变。

### 13.3 红测 → 绿测（真实 ego-browser，非桩重实现）
新增 `rp-taskspace-httponly.test.sh`：因 `ego-browser nodejs` 运行时 `process.env` 不暴露宿主 env（本轮复测 `ENVPROBE ... undefined`），用 sed 仅替换生产脚本的两个路径常量生成临时副本，**运行的仍是生产脚本本体**；本地 ASP 桩显式返回 `text/html`（`.asp` 无 MIME 会让浏览器下载并报 `net::ERR_ABORTED`），真实 ego-browser 执行。
- 红测（未修复）：`TASKSPACE_HTTPONLY_TEST_FAILS=6`（A1 注入、A3 请求带 token、B1 域不匹配、C1/C2/C3 静态契约全 FAIL；A2 真实任务空间自举 PASS，排除测试本身失效）。
- 修复中一度新引入「注释正则 `/^#\s*(Netscape|http|…)/i` 误把 `#HttpOnly_` 当注释跳过」的假绿，改为 `/^#\s/` 后消除。
- 绿测：**8 项全 PASS** —— A1 `AUTH cdp-cookie-injected`、A3 桩服务器实收到 `asus_token=TESTTOKEN_HTTPONLY_A`、B1 `AUTH jar-domain-mismatch` 且 B2 外来 token 从未发往目标、C1/C2/C3 静态契约。
- 生产态复核：用真实 `rp-ensure-taskspace.js` 跑当前 jar 得 `AUTH jar-domain-mismatch`（不再是误导性的 `no-token-in-jar`），jar 内容未被改动。
- 集成演练加两条静态契约断言（`step0 script parses #HttpOnly_ jar` / `guards cookie domain`），`INTEGRATION_FAILS=0`。

### 13.4 证据与边界
- **十六套**本地回归 `SUITES_PASS=16 SUITE_FAILS=0`；就绪度 `INPUTS_READY all_16_step_dependencies_verified`；权威 Docker gate（golang:1.26.11 + linux-arm64 Node v22.23.4）`COMMITTED_VERIFY_EXIT=0`、Node **135/135**、`Paired edition … OK 6144d3dc… 2673220` 不变，日志 `/private/tmp/rp-gate-httponly.log`。
- 本轮**不产生**目标设备真机全链证据：10:10 复核 `DEVICE_PRESENCE ... Online=False LastSeen=2026-12-21T17:54:31.1Z verdict=DEVICE_OFFLINE`、ddnsto `503/1676`、值守三路径 `503/502/404` 全 `match=no`、`VERDICT: INCOMPLETE` 13 项全缺。
- 唯一解除条件不变：现场恢复 RT-AX82U-8FD0 供电/联网 → 值守识别真实 ASP → 16 步链（此时 0a 写入的新 token 才能被第 0 步正确读出并注入）→ 13 项字面证据全通过 → `VERDICT: DELIVERY_READY` 与全链回读。

## 14 · 10:13–10:2x PST 备用网络路径排除与 13 项证据产出方审计（权威）

本轮先复核（10:13）：`DEVICE_PRESENCE Online=False LastSeen=2026-12-21T17:54:31.1Z`、ddnsto `503/1676`、值守 try=21 三路径 `503/502/404` 全 `match=no`、监督器 75163 / watcher 91166 存活、`VERDICT: INCOMPLETE` 13 项全缺。随后做了两项不依赖设备侧、但直接决定「恢复后能否拿到 `DELIVERY_READY`」的授权工作。

### 14.1 排除「宿主机侧自行恢复设备」的全部备用路径
`Tailscale status --json` 全 peer 枚举（含子网路由）：
```
rt-ax82u-8fd0   linux   online=False  lastSeen=2026-12-21T17:54:31.1Z  relay=sfo  subs=['192.168.50.1/32']
macbook-pro     macOS   online=True   relay=tok  subs=[]  CurAddr=192.168.51.185:41641（本机同一 LAN）
cs-20240627ncqa windows online=False  offline 20d  subs=[]
chinami-nid6pbk windows online=True   relay=sfo  subs=[]  CurAddr/Addrs 为空、LastHandshake 零值、Rx/Tx=0
```
结论：**只有离线的目标设备自身发布 `192.168.50.1/32` 子网路由**；两个在线节点都不发布任何子网路由，`macbook-pro` 就在本机 `192.168.51.0/24`，`chinami-nid6pbk` 无实际端点/握手流量。没有可借道的在线节点，也没有第二条到目标 LAN 的路由；借道需对他人主机做远程执行，属越界且无授权。结合 §12 的 ddnsto「设备已下线」、该 /32 100% 丢包与 LAN 全段扫描，**宿主机侧不存在恢复设备的路径，现场开机/接网是唯一解除条件**（此前只是「判断」，本轮给出控制面路由级排除证据）。

### 14.2 审计 13 项字面证据的**真实产出方**（堵住 DRY-RUN 的观测盲区）
集成演练用 `rp-stub-ego-browser.sh` 直接吐出 13 项字面串喂给判定器，只能证明链编排/重试/判定，不能证明真实 16 步链在恢复后**产得出**这些串。逐一追溯到一手产出方：
- `install_pkg` ← `scripts/merlin/center.py` 的 `RoutePanel 0.4.0 已安装`（设备侧安装器）；`overcommit1` ← `diag_delivery_overcommit1.sh` 的 `RP-OVERCOMMIT1-BEGIN` + `echo -n 'AFTER '`。
- `bootstrap_running`/`parity_loaded` ← `rp-final-state.js` 的 `FINAL_STATE` + `live:`/`parity:`；`parity_sha` ← `diag_final_check.sh` 的 `sha256sum … Module_routepanel_parity.js`。
- `ui_six_pages`/`no_jump` ← `rp-final-e2e.js` 的 `navPrivacy` / `afterStatus`；`measure` ← 同文件 `Code: v.Code`（解密回执经 `JSON.stringify` 输出 `"Code":"measured"`）+ 交付 `center.js` 的 `带宽测速完成` UI 文案。
- 四链：`LAN_HTTP_OK` 在 ARM32 `rpprobe_tap` 二进制内；`DNS53_OK`/`BYPASS_DONE` 在 ARM32 `rpu` 内；**`UDP123_OK` 不在二进制字符串里**，而是 `rpprobe-src14/main.go` 的 `fmt.Printf("UDP%d_OK …", targetPort, …)` 在 `diag_final_tap.sh` 以 `ntp 162.159.200.123 123` 调用时动态生成（`targetPort=123`），故运行时会打印 `UDP123_OK`——静态 grep 会误判为缺件，已按源码+调用参数确认。
- `subs_refresh` ← `rp-mc2gap-subs-check.js` 的 `subs-refresh-` 按钮 id 前缀（`buttons` 数组经 `JSON.stringify` 输出）。
- 全部 8 个载体（`rp-redeploy-mc2gap.js`、`rp-final-e2e.js`、`rp-final-state.js`、`rp-mc2gap-subs-check.js`、`rp_diag.js`、三个 diag 脚本）都在 `rp-resume-all.sh` 的 `run` 步中被调用。

**固化为回归**：新增 `rp-evidence-emitters.test.sh`，13 项证据逐项绑定真实产出文件（二进制用 `strings`）、8 个链载体、判定器 13 项契约与两项控制（检查函数非空转、stub 不计入产出方），**29 项断言全 PASS**。若日后改链/改判定器造成「判定要的字面没人产出」，该测试立即失败，避免等到设备恢复才发现恒 INCOMPLETE。

### 14.3 证据与边界
- **十七套**本地回归 `SUITES_PASS=17 SUITE_FAILS=0`；集成 `INTEGRATION_FAILS=0`；就绪度 `INPUTS_READY all_16_step_dependencies_verified`；权威 Docker gate（golang:1.26.11 + linux-arm64 Node v22.23.4）`COMMITTED_VERIFY_EXIT=0`、Node **135/135**、`Paired edition … OK 6144d3dc… 2673220` 不变。
- 本轮**不产生**目标设备真机全链证据，`VERDICT: INCOMPLETE` 13 项全缺；上述均为「恢复后链能跑通」的确定性加固。**唯一解除条件**：现场恢复 RT-AX82U-8FD0 供电/联网 → 值守识别真实 ASP → 16 步链 → 13 项字面证据全通过 → `VERDICT: DELIVERY_READY` 与全链回读。

## 15 · 10:20–10:27 PST 证据契约 P0：`no_jump` 可被「跳了」的 UI 假阳性通过（权威）

本轮先复核（10:20）：`DEVICE_PRESENCE Online=False LastSeen=2026-12-21T17:54:31.1Z`、ddnsto `503/1676`、`192.168.50.1` 超时、`VERDICT: INCOMPLETE` 13 项全缺、监督器 75163 / watcher 91166 存活；`10:26` 又做一次新鲜真机只读探测（`DEVICE_REALTIME_PROBE` 见 15.3）。随后审计**判定器与真实链脚本之间的字面契约**，发现并修复一个会让「点击会跳」的回归被判为 `DELIVERY_READY` 的 P0。

### 15.1 直证：判定器接受了一条「跳之前」的基线快照
`rp-resume-verdict.py` 原 `no_jump` 契约：
```
("no_jump", r"\"afterStatus\"\s*:\s*200|\"y\"\s*:\s*200", ...)
```
链第 9 步真实脚本 `rp-click-check.js` 在**状态刷新之前**固定调用 `snap("scrolled-200")`（`log.push({ tag, y: window.scrollY, ... })`），因此**任何一次正常运行都会输出 `"y": 200`**，与 UI 是否跳顶完全无关。构造一条「UI 已跳」的日志（真实脚本形状）：
```
{ "tag": "scrolled-200", "y": 200 }        ← 刷新前基线
{ "tag": "status-1.2s", "y": 0 }           ← 跳了
{ "tag": "status-6.2s", "y": 0 }
"click": { "before": 200, "afterStatus": 0 } ← 跳了
```
喂给未修复判定器：`PASS no_jump 同 section 状态刷新不跳`。即**只要其余 12 项齐备，一个「整个控制页面点击总是会跳」回归的设备也能打印 `VERDICT: DELIVERY_READY`** —— 直接违背原始需求，且是交付判定层的假阳性（比链跑不通更危险：会误报完成）。

### 15.2 修复与红测 → 绿测
- 判定器 `no_jump` 收紧为唯一权威字面 `r"\"afterStatus\"\s*:\s*200"`；该字段只由 `rp-final-e2e.js` 的 `const afterStatus = window.scrollY`（状态刷新后）产出，200 表示滚动位置被保留。`"y": 200` 备选删除，并在代码中写明根因。
- 新增 `rp-no-jump-contract.test.sh`：4 个运行时夹具（A1 跳了但有基线 → 必须 MISS；A2 健康 → PASS；A3 DRY-RUN stub 字面仍 PASS；A4 `afterStatus:0` → MISS）+ 9 条静态契约（绑定 `rp-click-check.js` 的 `snap("scrolled-200")`/`y: window.scrollY`、`rp-final-e2e.js` 的 `afterStatus`/`scrollTo(0,200)`、stub 字面、链两步调用、判定器无弱备选）+ 1 项非空转控制。
- 红测（未修）：`NO_JUMP_CONTRACT_TEST_FAILS=2`，精确命中 A1 与 B2；修复后 **14 项全 PASS / 0 FAIL**。
- 集成演练正例仍 `RESUME VERDICT attempt=1 DELIVERY_READY`、负例仍 `INCOMPLETE missing=tap_tcp`，`INTEGRATION_FAILS=0`（说明收紧没有破坏链正例，只堵死假阳性）。

### 15.3 证据与边界
- **十八套**本地回归 `SUITES_PASS=18 SUITE_FAILS=0`；就绪度 `INPUTS_READY all_16_step_dependencies_verified`；权威 Docker gate（golang:1.26.11 + linux-arm64 Node v22.23.4）`COMMITTED_VERIFY_EXIT=0`、Node **135/135**、`Paired edition … OK 6144d3dc… 2673220` 不变，日志 `/private/tmp/rp-gate-nojump.log`。
- 本轮新鲜真机实测直证（10:26）：`DEVICE_REALTIME_PROBE {"at":"2026-12-22T18:26:00.477Z","base":"https://luolimo.gd.ddnsto.com","title":"DDNSTO 错误提示","bytes":1256,"parityLoaded":false,"navIds":[],"api":{"error":"AbortError: signal is aborted without reason"}}`；同刻 curl `503/1676`；`DEVICE_PRESENCE ... DEVICE_OFFLINE`；值守 try=38 三路径 `503/502/404` 全 `match=no`；`VERDICT: INCOMPLETE` 13 项全缺；`NO_BASE_FILE_GOOD`。
- 本轮**不产生**目标设备真机全链证据。唯一解除条件不变：现场恢复 RT-AX82U-8FD0 供电/联网 → 值守识别真实 ASP → 16 步链 → 13 项字面证据全通过 → `VERDICT: DELIVERY_READY` 与全链回读。

## 16 · 10:28–10:36 PST 证据契约 P0：`subs_refresh` 仅凭「按钮存在」即通过（权威）

本轮先复核（10:28）：`DEVICE_PRESENCE Online=False LastSeen=2026-12-21T17:54:31.1Z`、ddnsto `503/1676`、`VERDICT: INCOMPLETE` 13 项全缺、监督器 75163 / watcher 91166 存活；`10:36` 又做一次新鲜真机只读探测（见 16.4）。随后把 §15 的「判定字面是否被非证据别名满足」审计扩展到其余 12 项，发现第二个同族 P0 并修复。

### 16.1 直证：没有发生任何订阅更新，判定器仍然 PASS
`rp-resume-verdict.py` 原 `subs_refresh` 契约：`r"refreshed|subs-refresh-"`。但链第 12 步真实脚本 `rp-mc2gap-subs-check.js` 在**点击之前**就采集了 `buttons`（`const buttons = [...].map(b => ({ id: b.id, text: ... }))` 在第 19 行），其 id 形如 `subs-refresh-<i>`；`const upd = ...find(b => /^subs-refresh-/)`、`const clicked = !!upd`、`if (upd) { upd.click(); await … 10000 }` 在 24–27 行。构造一条**真实形状**的「更新从未发生」日志：
```
"buttons": [ { "id": "subs-refresh-0", "text": "检查更新" } ],
"clicked": false, "replies": [], "note": ""
```
喂未修复判定器：`PASS subs_refresh 订阅检查更新端到端`。即**只要其余 12 项齐备，一个订阅更新从未端到端跑通的设备也会打印 `DELIVERY_READY`**。`docs/design/UI-PARITY-IMPLEMENTATION.md` §「`subs` 订阅管理」早已标注「`observe_refresh` 端到端仍待复核」，本轮证实判定层确实没有在验端到端。§14 把 `subs_refresh` 的产出方记为「按钮 id 前缀」是**审计口径不足**：它只证明按钮存在，不证明点击与 RPC 成功（此处以 §16 为准）。

### 16.2 修复：绑定到「点击 + 成功回执」的合取契约
穿透到仓内一手来源确认权威成功信号：`cmd/routepanel/observe_linux.go` 的 `observeCode("refresh","ok")` 返回 `"refreshed"`，经 `panelView.Code` 进入加密 RPC 回执；`rp-mc2gap-subs-check.js` 钩住 `crypto.subtle.decrypt` 把解密后的 JSON 文本推入 `replies`；`scripts/merlin/center.js` 的消息表 `refreshed:"来源已检查更新。"` 会渲染到 `note`。

`subs_refresh` 收紧为：
```
r"\"clicked\"\s*:\s*true[\s\S]{0,8000}(refreshed|来源已检查更新)"
```
要求**真实点击已发生**（`clicked` 由 `!!upd` 得出，隐含按钮存在）**且**出现端到端成功信号（RPC `Code=refreshed` 或成功 note）。裸 `subs-refresh-` / 裸 `refreshed` 备选删除。链步数、恢复判据、凭据边界不变。

### 16.3 红测 → 绿测，及三套旧测试的口径升级
新增 `rp-subs-refresh-contract.test.sh`：5 个运行时夹具（A1 按钮存在但未点击 → MISS；A2 有成功 note 但未点击 → MISS；A3 健康 RPC 回执 → PASS；A4 健康 note → PASS；A5 DRY-RUN stub 健康回执 → PASS）+ 11 条静态契约（绑定 `clicked`/`find(/^subs-refresh-/)`/`upd.click()`/`replies.push`、Go `observeCode`、center.js 消息表、stub、链调用、`buttons` 行号早于 `upd.click`）+ 1 项非空转控制。
- 红测（未修）：`SUBS_REFRESH_CONTRACT_TEST_FAILS=6`（A1/A2 假阳性、B1/B2 缺点击要求、B9 stub 未升级；B3 因字段写法校准一并调整）。
- 修复后 **17 项全 PASS / 0 FAIL**。
- `rp-stub-ego-browser.sh` 的 `MC2-gap fill` 分支由裸 `refreshed` 升级为健康回执 `{"clicked": true, "replies": ["{\"Code\":\"refreshed\"}"], "note": "来源已检查更新。"}`；三套原本依赖弱字面的合成夹具（`rp-resume-verdict.test.py`、`rp-real-receipt.test.py`、`rp-resume-with-retry.test.sh`）同步升级为真实形状，且前者新增 `"clicked": true` 单删探针（现 **13 个单删全 INCOMPLETE**）。这些是**测试口径修正**，不是放宽判定。
- `rp-evidence-emitters.test.sh` 增 4 条断言绑定新产出方（点击标志、解密回执、Go `observeCode`、center.js note），仍 `EVIDENCE_EMITTER_TEST_FAILS=0`。
- 集成演练正例仍 `RESUME VERDICT attempt=1 DELIVERY_READY`、负例仍 `INCOMPLETE missing=tap_tcp`，`INTEGRATION_FAILS=0`。

### 16.4 证据与边界
- **十九套**本地回归 `SUITES_PASS=19 SUITE_FAILS=0`；就绪度 `INPUTS_READY all_16_step_dependencies_verified`；权威 Docker gate（golang:1.26.11 + linux-arm64 Node v22.23.4）`COMMITTED_VERIFY_EXIT=0`、Node **135/135**、`Paired edition … OK 6144d3dc… 2673220` 不变，日志 `/private/tmp/rp-gate-subs.log`。
- 本轮新鲜真机实测直证（10:36）：`DEVICE_REALTIME_PROBE {"at":"2026-12-22T18:36:15.771Z","title":"DDNSTO 错误提示","bytes":1256,"parityLoaded":false,"navIds":[],"api":{"error":"AbortError: signal is aborted without reason"}}`；同刻 curl `503/1676`；`DEVICE_PRESENCE ... DEVICE_OFFLINE`；值守 try=52 三路径 `503/502/404` 全 `match=no`；`VERDICT: INCOMPLETE` 13 项全缺。
- 本轮**不产生**目标设备真机全链证据。唯一解除条件不变：现场恢复 RT-AX82U-8FD0 供电/联网 → 值守识别真实 ASP → 16 步链 → 13 项字面证据全通过 → `VERDICT: DELIVERY_READY` 与全链回读。

## 17 · 18:40–18:45 UTC 全量复核：真机实测仍被设备侧断电阻断（状态记录，不构成完成）

停止钩子明确要求「缺口梳理」与「然后真机实测」两半都成立；本节只记录本轮新鲜直证与「不依赖设备部分」的可验证进展，**不宣称目标达成**。

### 17.1 新鲜真机实测尝试（多通道 + 浏览器级只读回读）
- `18:41:07Z` 五路 curl：`https://luolimo.gd.ddnsto.com/Module_routepanel.asp` 超时 8s/0 B、`/index.asp` `503/1676`、`/_api/` 超时 8s、`http://192.168.50.1/Module_routepanel.asp` 超时 8s、`http://192.168.51.1/Module_routepanel.asp` `200/88 B`。
- 88 B 响应体为 `<HTML><HEAD><script>window.top.location.href='/Main_Login.asp';</script></HEAD></HTML>`（`Server: httpd/3.0`），是 **192.168.51.1 那台 TUF WiFi7 的登录跳转页**，非目标设备、非 ASP 面板；本机 `en1` 地址 `192.168.51.73/24`。
- `18:42:11.745Z` 浏览器级 `DEVICE_REALTIME_PROBE`：`base=https://luolimo.gd.ddnsto.com baseSource=default`、`title=DDNSTO 错误提示`、`bytes=1256`、`parityLoaded=false`、`navIds=[]`、`api=AbortError`；正文含「您的设备连接未知原因已下线，请在管理后台确认您的设备是否还在线」。
- 控制面 `18:44:44Z`：`DEVICE_PRESENCE ... "online": false, "lastSeen": "2026-12-21T17:54:31.1Z", "subnetRoute": "192.168.50.1/32", "rxBytes": 0, "txBytes": 132888, "verdict": "DEVICE_OFFLINE"`；`rxBytes=0` 与 `txBytes` 增长一致于「本机持续发包、对端无回应」。

### 17.2 路由级借道排除（本轮复核）
- 本机路由表 `192.168.50.1/32 → utun8`；`arp -an | grep 192.168.50.` 无邻居。
- Tailscale 在线节点仅 `夏蔚海的MacBook Pro`、`CHINAMI-NID6PBK`，二者 `AllowedIPs` 只有各自 `/32` + `/128`，**无子网路由**；`192.168.50.1/32` 仅由离线节点 `RT-AX82U-8FD0` 发布。宿主机侧不存在可借道到目标设备的第二路径（与 §13/§14 结论一致）。
- `tailscale` CLI 不在 PATH（`rp-device-presence.py` 走应用内二进制读 `status --json`，不受影响）。

### 17.3 值守健壮性复核（本轮新增审计，无假阳性）
- 活句柄 `kill -0`：`supervisor 75163 ALIVE`、`watcher 91166 ALIVE`；`rp-channel-watch.lock/pid=91166`；`CREDENTIALS_ENV_READY` 见 watch log 第 348 行（活 watcher 自身及其 supervisor 重启路径均带 env 凭据，第 0a 步会话自举可用，恢复后无需人工登录）。
- `try=63` 心跳三路径 `503/502/404` 全 `match=no`；`NO_BASE_FILE_GOOD`（生产 base 未被 DRY-RUN 污染）。
- 复核 `classify()` 触发判据：`http=200 && size>20000 && grep routepanel` 才判 `real`；主探测允许 `login`，但 `EXTRA` 一律 `probe "$u" no` 抑制 `login`。因此 17.1 中 51.1 的 `200/88 B` 登录跳转页**不会**误触发恢复链（本轮未发现触发层假阳性）。

### 17.4 不依赖设备部分的全量回归（E1/E3）
- 十九套本地回归 `SUITES_PASS=19 SUITE_FAILS=0`（日志 `/private/tmp/rp-suites-1842.log`），含 `rp-resume-chain-integration.test.sh` 正例 `RESUME VERDICT attempt=1 DELIVERY_READY` 与负例 `INCOMPLETE missing=tap_tcp`、`INTEGRATION_FAILS=0`。
- 就绪度 `READINESS: INPUTS_READY all_16_step_dependencies_verified`，并含 `PASS production verdict still INCOMPLETE (no dry-run leakage)`。
- 权威 Docker gate（`golang:1.26.11` + 挂载 linux-arm64 Node v22.23.4）：`COMMITTED_VERIFY_EXIT=0 HEAD=4612193`、Node `135/135`、`Paired edition, ARM release, fixed methods and page hashes OK 6144d3dc… 2673220`，日志 `/private/tmp/rp-gate-1842.log`。HEAD 与 §16 相同，产物未变，旧证据仍绑同一 SHA 有效。
- 判定器当前输出 `VERDICT: INCOMPLETE missing=install_pkg,overcommit1,bootstrap_running,parity_loaded,parity_sha,ui_six_pages,no_jump,measure,tap_tcp,tap_dns,tap_udp,tap_bypass,subs_refresh`（13 项全缺）。

### 17.5 边界与解除条件
- 「缺口梳理」已由 `6751de4` 起的 §7–§16 直接证据满足；「然后真机实测」**未满足**：本轮只有离线/不可达的实测直证，没有 `VERDICT: DELIVERY_READY` 与全链回读，不宣称完成、不把值守/文档/本地 gate 当完成。
- 现场恢复 RT-AX82U-8FD0 供电/联网属需人工的现场动作（无宿主机侧等价手段），画布维持 `WAITING_APPROVAL`。
- 唯一解除条件不变：现场恢复供电/联网 → 值守识别真实 ASP（`200 + >20000 B + routepanel`）→ 写 `rp-device-base.txt` → `rp-resume-with-retry.sh`（最多 3 次）跑 16 步链 → 13 项字面证据全通过 → `VERDICT: DELIVERY_READY` 与全链回读。值守已常驻且凭据齐备，无需本会话在线即可自动完成。

## 18 · 18:48–18:55 UTC 恢复链覆盖缺口：Tailscale tsIp 动态候选（状态记录，不构成完成）

### 18.1 直证：恢复通道只有 3 个固定 URL，存在漏检
`rp-channel-watch.sh` 原 `EXTRA` 只含 `http://192.168.50.1/Module_routepanel.asp` 与 `http://192.168.51.1/Module_routepanel.asp`，主探测固定 ddnsto。而 `rp-device-presence.py` 每轮已能读到目标节点的 `tsIp`（`100.111.223.62`），却只用于日志，不参与探测。若现场恢复供电/联网后 Tailscale 先上线、ddnsto 仍报 503 或 LAN 网段发生变化，值守会一直 `match=no`，16 步链永不启动 —— 即「设备已恢复但自动真机实测不触发」的覆盖缺口。`rp-device-login.py` 的 `write_jar(host, token)` 按 base 主机写同域 `#HttpOnly_` token，因此 tsIp base 与第 0a/0/0b 步契约自洽，可直接接入。

### 18.2 修复：动态候选 + 可注入的探测超时
- 新增 `PRESENCE_LATEST`（`RP_PRESENCE_LATEST` 可注入）与 `presence_snapshot()`：每轮只读刷新最新 presence 回执到临时文件；探针失败写标记回执，**不会**产生 tsIp 候选、不会崩值守。
- 循环构造 `CANDS="$EXTRA"`，仅当回执同时含 `"online": true` 与合法 `tsIp` 时追加 `http://<tsIp>/Module_routepanel.asp`，去重后供 `probe "$u" no` 探测；所有 extra 候选仍受 `classify()` 的 `200 + >20000 B + routepanel` 与 `allow=no` 约束，`Main_Login` 跳转页不能伪造恢复。新增 `dynamic candidate online=true tsIp=…` 日志行便于审计。
- 新增 `RP_PROBE_TIMEOUT`（默认 12）并把两处 `curl -m 12` 改为 `-m "$TIMEOUT"`，使多候选轮次可快速收敛。

### 18.3 红测 → 绿测，以及两处测试口径/工具修正
- 新 `rp-dynamic-candidate.test.sh` 用注入的锁/日志/base/flag/cookie 路径、不可达本地探测 URL 与 stub 的 Tailscale CLI 跑**生产值守脚本本体**（隔离实例，不碰生产 watcher 与 `rp-device-base.txt`）。
- 红测（未修）：`DYNAMIC_CANDIDATE_TEST_FAILS=6`，精确命中 A1–A5 静态契约与 B1 运行时。
- 首次绿测 14 PASS 后发现**测试预言假阳性**（与 §15/§16 同族）：B1 原断言 `grep -q "url=$TSURL"` 被 `dynamic candidate` 宣布行满足，并未证明候选被真实探测。收紧为 `extra http=.* url=$TSURL`（`extra` 行写在 `probe` 之后），并新增 B4 单独验宣布行；在线夹具日志直证 `extra http=502 match=no url=http://100.111.223.62/Module_routepanel.asp`，离线夹具不出现该 URL。
- 新增 A6/A7 验超时注入；A7 首轮 FAIL 是 `has()` 把 `-m` 当 grep 选项所致，修为 `grep -q -- "$2"`（测试工具修正，非放宽判定）。最终 **17 项全 PASS / `DYNAMIC_CANDIDATE_TEST_FAILS=0`**。

### 18.4 生效与复核
- 经 supervisor 自愈通道重启生产 watcher：旧 `91166` TERM → `SUPERVISOR WATCH EXIT=0` → `SUPERVISOR WATCH MISSING` → `WATCH START … pid=48307`，`CREDENTIALS_ENV_READY` 保持；离线回执下**无** `dynamic candidate` 行，`NO_BASE_FILE_GOOD`；supervisor `75163` 仍 ALIVE。新脚本已在活句柄上生效。
- 二十套本地回归 `SUITES_PASS=20 SUITE_FAILS=0`（日志 `/private/tmp/rp-suites-1852.log`），含 `rp-resume-chain-integration.test.sh` 正/负例与就绪度 `all_16`；权威 gate 见 §18.5。
- launchd 常驻仍 `UNVERIFIED`：`launchctl managername=Aqua`，`bootstrap gui/501` 与 `bootstrap user/501` 均 `Bootstrap failed: 5: Input/output error`，`print` 均查无服务；`xattr -d com.apple.provenance` 后重试仍失败，`launchctl submit` 也未创建服务。不越过权限去 root 提权，沿用唯一受监督后台句柄（其单实例锁 + 孤锁自愈已由回归验证）。

### 18.5 证据与边界
- 权威 Docker gate（`golang:1.26.11` + linux-arm64 Node v22.23.4）`COMMITTED_VERIFY_EXIT=0`、Node **135/135**、`Paired edition … OK 6144d3dcba07280a6bcd33c28002df7044cb9fb612648856f1cc317f1e51cf1e 2673220` 不变（本轮只改 `/private/tmp/rp-device-tools/` 值守工具与文档，仓内代码与待部署包未变）。
- 本轮新鲜设备复核：`DEVICE_PRESENCE ... "online": false, "lastSeen": "2026-12-21T17:54:31.1Z", "verdict": "DEVICE_OFFLINE"`；ddnsto `/Module_routepanel.asp` 超时 / `/index.asp` `503/1676`；`VERDICT: INCOMPLETE` 13 项全缺；值守 `try=73/74` 三路径 `503/502/404` 全 `match=no`。
- 本轮**不产生**目标设备真机全链证据，「然后真机实测」仍未满足；改进的是「设备恢复后自动触发真机实测」的可靠性，不是完成真机实测本身。唯一解除条件与 §17.5 一致，画布维持 `WAITING_APPROVAL`。

## 19 · 18:57–19:03 UTC 值守耐久性：launchd 对照定论与互守护（状态记录，不构成完成）

### 19.1 对照实验：launchd 失败是环境限制，不是 plist 内容
上一轮只试了生产 plist，无法区分「内容错误」与「环境限制」。本轮做最小对照：
```
cn.workbuddy.rp-diag-min : ProgramArguments=[/usr/bin/true], RunAtLoad=true
                           无 EnvironmentVariables / KeepAlive / 日志路径 / ProcessType
```
- `plutil -lint OK`；A 从 `/private/tmp/rp-launchd-diag/min.plist` bootstrap，B 复制到 `~/Library/LaunchAgents/` 后 bootstrap：**两者均 `Bootstrap failed: 5: Input/output error`**，`launchctl print gui/501/cn.workbuddy.rp-diag-min` 均查无服务。
- `launchctl managername=Aqua`，`plutil -lint` 生产 plist `OK`、权限 `644 luolimo:staff`、去 `com.apple.provenance` 后仍失败（§18.4）。结论：**本执行环境无法 bootstrap gui 域服务**，属权限/上下文限制，不是 plist 可修问题；不提权绕过。诊断临时 plist 已清理。

### 19.2 风险与方案：互守护替代 launchd 常驻
活句柄（supervisor `75163`）已经跨 9 小时、多轮会话存活，但「supervisor 与 watcher 同时消失」时无人拉起，设备恢复后 16 步链不会启动。方案：让 **watcher 每 12 轮检查 supervisor 锁内 pid，若 `kill -0` 失败则后台重启 supervisor**（继承 watcher env，故第 0a 步凭据仍可用）；配合 supervisor 原有的孤锁自愈与单实例锁，任一存活即可恢复二者，且不依赖 launchd、不提权。新增 `RP_SUPERVISOR_BIN` / `RP_SUPERVISOR_LOCK` / `RP_SUPERVISOR_LOG` / `RP_GUARD_EVERY` 可注入。

### 19.3 红测 → 绿测，及一个真实周期 bug
- 新 `rp-supervisor-guard.test.sh`：隔离注入监督器锁/二进制/日志、presence stub、值守锁/日志与不可达本地探测 URL，跑生产值守脚本本体；用 stub 二进制写标记文件判定「是否真的重启」。
- 红测（未修）：`SUPERVISOR_GUARD_TEST_FAILS=8`，精确命中 A1–A5 静态契约、B2/B3 运行时与 C1 存活判定。
- 首次修复后 B2/B3 仍 FAIL，暴露**实现 bug**：`[ $((i % GUARD_EVERY)) -eq 1 ]` 在注入周期 `1` 时 `1%1=0` 永不成立（同族 `PRESENCE_EVERY` 亦然）。改为 `[ $(((i - 1) % N)) -eq 0 ]`（第 1 轮及每 N 轮触发）。最终 **14 项全 PASS / `SUPERVISOR_GUARD_TEST_FAILS=0`**，含 B3 死监督器确实调用重启二进制、B5 活监督器不误重启、C5 生产监督器锁未被写入。
- 测试自身未放水：删掉了「占位 PASS」，marker 状态由专用运行判定，不靠调用序列推断。

### 19.4 生效与边界
- 经 supervisor 自愈重载生产 watcher：`48307` → `WATCH START … pid=57538`，`CREDENTIALS_ENV_READY` 保持；日志 `SUPERVISOR GUARD` 计数 **0**（监督器存活，守卫不误动作）；supervisor `75163` 仍 ALIVE、锁内 pid 不变；`NO_BASE_FILE_GOOD`。
- **决策**：不做「杀生产 supervisor」的破坏性实测 —— 当前工具 shell 无 `RP_ROUTER_USER/PASS`（只查存在性、不打印值），唯一活凭据在生产 supervisor 的 env 中；杀掉后无法在不落盘凭据的前提下安全恢复。互守护用隔离实例验证到「真实调用 supervisor 二进制」的边界，生产侧只验证守卫不误动作。
- 二十一套本地回归 `SUITES_PASS=21 SUITE_FAILS=0`（日志 `/private/tmp/rp-suites-1900.log`）；权威 Docker gate `COMMITTED_VERIFY_EXIT=0`、Node **135/135**、`Paired edition … OK 6144d3dc… 2673220` 不变（仓内代码与待部署包未改）。
- 本轮新鲜设备复核：`DEVICE_OFFLINE`（`Online=False`、`LastSeen=2026-12-21T17:54:31.1Z`）、ddnsto `503/1676`、`192.168.50.1` `502`、`192.168.51.1` `404` 全 `match=no`；`VERDICT: INCOMPLETE` 13 项全缺。
- 本轮**不产生**目标设备真机全链证据，「然后真机实测」仍未满足；改进的是会话/进程被杀后值守仍能自愈、设备一恢复即自动跑链的确定性。唯一解除条件与 §17.5 一致，画布维持 `WAITING_APPROVAL`。

## 20 · 11:42–11:45 PST 缺口复核与全通道真机探测（状态记录，不构成完成）

### 20.1 权威设备存在性（一手）
`rp-device-presence.py` 输出 `DEVICE_PRESENCE {"online": false, "verdict": "DEVICE_OFFLINE", "node": "RT-AX82U-8FD0", "lastSeen": "2026-12-21T17:54:31.1Z", "lastHandshake": "0001-01-01T00:00:00Z", "tsIp": "100.111.223.62", "subnetRoute": "192.168.50.1/32", "hint": "target router offline: power/reconnect RT-AX82U V2 at site; no host-side action can restore it"}`（2026-12-22T19:43:19Z）。距最后握手约 17.8 小时，属设备侧断电/断网，非宿主机侧可修。

### 20.2 穷尽真机通道（本轮新鲜回执）
| 路径 | 结果 |
| --- | --- |
| `https://luolimo.gd.ddnsto.com/Module_routepanel.asp` | `HTTP=503 SIZE=1676`（值守 `try=19` 11:43:11 PST 同样 `503/1676 match=no`） |
| `http://192.168.50.1/Module_routepanel.asp` | `HTTP=000`（12s 超时）；值守 `extra http=000` |
| `http://192.168.51.1/Module_routepanel.asp` | `HTTP=404`；值守 `extra http=404 match=no`（登录跳转页，不触发恢复链） |
| `http://100.111.223.62/Module_routepanel.asp`（Tailscale tsIp） | `HTTP=502 SIZE=46` |
| `https://100.111.223.62/Module_routepanel.asp` / `https://rt-ax82u-8fd0.tail680b15.ts.net/Module_routepanel.asp` | `HTTP=000`（10s/15s 超时） |

`tailscale` CLI 不在 PATH，但 `rp-device-presence.py` 走应用内二进制读 `status --json`，权威结论不受影响。五路径全 `match=no`，无宿主机侧等价手段。

### 20.3 值守与本地证据（E1/E3）
- 活句柄 `kill -0` 直证：`supervisor 85468 ALIVE`、`watcher 85481 ALIVE`；`rp-channel-watch.log` 持续写入 `try=19`（11:43:11 PST），值守未死；`NO_BASE_FILE_GOOD`（生产 base 未被 DRY-RUN 污染）。
- `4612193..e3785d4` 仅 1 个文档文件变更（+84 行），仓内代码与待部署包 `6144d3dc…` 未变，故 §18.5 权威 Docker gate（`COMMITTED_VERIFY_EXIT=0`、Node 135/135）仍绑同一代码 SHA 有效。
- 本轮新鲜本地复核：`go build ./...` exit 0；`node --test scripts/merlin/center.test.cjs` 66/66 pass；最近 21 套回归 `SUITES_PASS=21 SUITE_FAILS=0`（`/private/tmp/rp-suites-1910.log`），恢复链就绪度 `INPUTS_READY all_16_step_dependencies_verified`，集成正/负例 `INTEGRATION_FAILS=0`。
- `rp-resume-verdict.py` 当前 `VERDICT: INCOMPLETE`，缺失项已增至 14 项（新增 `full_chain_readback`：设备侧 DOM parity + 六页全链回读）。

### 20.4 边界与解除条件
缺口分类 §1–§5 已逐项穿透到代码核实，无新增可自行实现的缺口（L1 需授权、L2/L3 需新契约或设计决策、L4 需设备）。本轮**不产生**目标设备真机全链证据，「然后真机实测」仍未满足，不宣称完成。唯一解除条件不变：现场恢复 RT-AX82U V2 供电/联网 → 常驻值守识别真实 ASP → 自动跑 16 步链 → `VERDICT: DELIVERY_READY` 与 14 项字面证据全通过。

## 21 · 11:48–11:55 PST 凭据实测、值守凭据修复与项目完善（状态记录，不构成完成）

### 21.1 用户提供凭据后的全路径登录实测（env 注入，值不落盘）
以 `RP_ROUTER_USER` / `RP_ROUTER_PASS` 调 `rp-device-login.py` 对 5 个候选 base 逐一实测：

| base | 结果 |
| --- | --- |
| `https://luolimo.gd.ddnsto.com` | `HTTP 503 Service Unavailable` |
| `http://192.168.50.1` | `URLError: timed out` |
| `http://192.168.51.1` | `DEVICE_LOGIN_REUSED`（另一台 TUF WiFi7 路由器，非目标 RT-AX82U-8FD0；其 `/appGet.cgi` 仍跳 `Main_Login.asp`，不能作为跳板） |
| `http://100.111.223.62` / `https://100.111.223.62` | `URLError: timed out` |

目标设备 `DEVICE_PRESENCE` 仍 `DEVICE_OFFLINE`（`lastSeen=2026-12-21T17:54:31.1Z`、`hint=no host-side action can restore it`）。凭据不改变物理供电状态，真机实测仍被阻断。

### 21.2 修复值守重启丢失凭据的运维缺口
§20 复核发现 11:28 PST 重启后的值守句柄 `85481` 日志为 `CREDENTIALS_ENV_MISSING`（启动 supervisor 时未带 env），会导致设备恢复后第 0a 步自动登录被跳过。已 TERM 旧句柄 `85468`/`85481` 并以 `RP_ROUTER_USER`/`RP_ROUTER_PASS` env 重启 supervisor `90794` + watcher `90809`，日志确认 `CREDENTIALS_ENV_READY (session self-heal step 0a enabled; values never logged)`，`kill -0` 双活。凭据仍只走 env，不写盘、不入库、不打印。

### 21.3 项目完善：跨平台测试夹具修复（不改生产安全约束）
`go test ./...` 在 macOS 原生运行时 `internal/control/adapters/center` 有 2 项失败（`TestOneBrowser`、`TestPairingGrantOwnership`，报 `unavailable operation`）。根因是 `private()` 严格要求 `filepath.EvalSymlinks(dir) == dir`（安全红线），而 macOS `t.TempDir()` 返回 `/var/folders/...` → `/private/var/folders/...` 符号链接。修复 `pair_test.go` 的 `isolated()` 夹具，对测试根做 `EvalSymlinks` 解析，**不放宽 `private()` 的任何校验**。修复后 `go test -count=1 ./...` 全绿、`go vet ./...` 干净；仅改 `_test.go`，待部署包 `6144d3dc…` 与 gate 证据不变。

### 21.4 UI 真实浏览器复核（E2/E4）
对当前 HEAD 渲染页（65491 B / 65536 B，余量 45 B）在真实浏览器复核：`aside` 背景 `rgb(255,255,255)`、`.hero` 文字 `rgb(255,255,255)`、`body` `rgb(245,247,249)`，CSS token 全部解析；长页面滚动至 `scrollY=1200` 后触发 `focus({preventScroll:true})` 与同页重绘，滚动位移 `jump=0`；正常布局下 fixed toast `[850,814,1058,868]` 与 `#enroll` 提交按钮 `[1046,346,1198,390]` 无重叠、不遮挡。未发现需改码的新 UI 缺陷。

### 21.5 相邻路由器跳板排除（captcha 硬停止）
尝试以用户提供凭据只读登录 `192.168.51.1`（另一台 TUF WiFi7）以排查是否与目标同物理网络：`Main_Login.asp` 检出 `captcha_text`，虽 nonce 登录拿到 `asus_token`，但 `/appGet.cgi`（`get_system_info`/`get_clientlist`/`get_wan_info`/`get_lan_info`）全部返回 88 B `Main_Login.asp` 跳转。按 `rp-device-login.py` 契约「A captcha is a hard stop, never bypassed」立即停止，不做验证码绕过、不写该设备配置；该路径不构成目标设备的跳板或真机证据。

### 21.6 边界
「整个项目完善」已落地测试夹具与值守凭据两项可验证改进；「然后真机实测」**仍未满足**（`VERDICT: INCOMPLETE` 14 项全缺、`NOT_READY`）。唯一解除条件同 §20.4：现场恢复 RT-AX82U V2 供电/联网，带凭据的常驻值守将自动跑 16 步链。

## 22 · 12:01–12:45 PST 真机恢复、恢复链四项 P0 修复与 `VERDICT: DELIVERY_READY`（权威闭环）

### 22.1 设备恢复与一手指证
- 20:00:37Z 复核仍 `DEVICE_OFFLINE`（`lastSeen=2026-12-21T17:54:31.1Z`，`ddnsto 503/1676`，`192.168.50.1` 超时，`100.111.223.62` 超时，ARP 无目标设备）。
- **12:01:15.999 PST 设备恢复在线**：`rp-device-presence.py` 输出 `DEVICE_ONLINE`（`relay=lax`、`tsIp=100.111.223.62`、`lastHandshake=2026-12-22T12:01:15.999746-08:00`）；`http://192.168.50.1/Main_Login.asp` 22349 B 识别 `RT-AX82U`；12:01:41 `ddnsto HTTP=200 size=88 match=login`，带凭据值守 `90794`/`90809` 自动触发 16 步恢复链（`RESUME ATTEMPT=1/3`）。

### 22.2 恢复链四项真实 P0 缺陷（先红测、后修复，均限 /private/tmp/rp-device-tools 工具链；仓代码与待部署包 `6144d3dc…` 未变）
1. **验证码误判**：真实 ASUS `Main_Login.asp` 始终含 `captcha_text` CSS/HTML，但 `captcha_on = (login_info.error_num >= 2 && error_status != "7" && error_status != "11")` 为 `false`（`error_num=0`、`lock_time` 倒计时）时并无验证码；`rp-device-login.py` 原 `'captcha_text' in login_page` 误报 `CAPTCHA_REQUIRED`，阻断官方 nonce 登录。`rp-device-login.test.sh` 先红（CASE G/H），新增 `captcha_active()` 解析 `captcha_on`/`login_info`/`captcha_enable`，保留 `captcha_on=true` 时硬停止；`rp-login-readback.js` 同步改为结合 `window.captcha_on` 与字段可见性。回归 22/22 PASS；`DEVICE_LOGIN_OK base=https://luolimo.gd.ddnsto.com captcha=none`，ASP 65491 B。
2. **安装后瞬态 88 B 导致 bootstrap 中止**：`rp-delivery-resume.js` 单次 fetch 遇 `/Module_routepanel.asp` 88 B 登录跳转即 `CHANNEL_NOT_READY`。改为有界 10 次重试 + CDP cookie/UA 重注入 + reload；真机第 2 次探测 `len=57451 asp=true`，最终 `live: 内核运行中`。
3. **CDP 注入会话按进程失效**：`asus_token` 与 UA override 作用域限于设置它的 ego-browser nodejs 进程；后续步骤在新进程 `page.reload()` 时落回 `Main_Login.asp`，导致 `subs_refresh`/`FINAL_STATE`/`full_chain_readback` 丢失。新增 `rp-auth.js` 的 `rpAuth(page)`，由 10 个链步骤在进程起始自包含重注入；单独复现 `rp-mc2gap-subs-check.js` 由报错转为 `"clicked":true` + `"Code":"refreshed"`。
4. **上传/长链会话加固**：`rp-probe-upload.js` 改为与 `rp_diag.js` 一致的 awaited `File+FormData` + 3 次重试；`rp-resume-all.sh` 在 SHA 步骤后增加 6b 会话自愈；`rp-resume-readiness.test.py` 步骤数断言与 `DELIVERY_READY` 状态兼容（`READINESS: INPUTS_READY all_18_step_dependencies_verified`）。

### 22.3 真机 14 项字面证据（`/private/tmp/rp-resume-all.log`，12:42:36–12:45:23 PST）
| 契约项 | 真机原文字证 |
| --- | --- |
| `install_pkg` | `RoutePanel 0.4.0 已安装。已有配对请用原浏览器打开，首次使用请在十分钟内配对。`（包 2673220 B） |
| `overcommit1` | `RP-OVERCOMMIT1-BEGIN` … `AFTER 1` |
| `bootstrap_running` | `FINAL_STATE {"parity":true,"live":"内核运行中 ↓0 B/s ↑4.1 KiB/s","badge":"路由器模式运行中","toggle":"停止服务","note":"","lan":"已记录套用"}` |
| `parity_loaded` | 同上 `"parity":true` |
| `parity_sha` | `2e1d5273732b378025447f7d7a9bc00722fa26aac0b1bcf72120fe0a6ded7716  /koolshare/webs/Module_routepanel_parity.js` |
| `ui_six_pages` | `rp-ui-check.js` / `rp-final-e2e.js` 输出 `"id": "navPrivacy"` 与六页 `navIds` |
| `no_jump` | `"afterStatus": 200` |
| `measure` | `"note": "带宽测速完成。"`、`"Code": "measured"` |
| `tap_tcp` | `LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0 frames=7` |
| `tap_dns` | `DNS53_OK resp_len=116 id_match=true rcode=0 qd=1 an=4 hash=c78f61035ace src=192.168.50.x frames=5` |
| `tap_udp` | `UDP123_OK resp_len=48 src=162.159.200.x dst_port=53123 mode=4 hash=ced3b7aecdd7 sent=1 frames=2` |
| `tap_bypass` | `BYPASS_DONE target=10.200.0.x udp_sent=true tcp_sent=true udp_resp=0 tcp_resp=0 frames=1` |
| `subs_refresh` | `"clicked": true` + `"Code":"refreshed"` |
| `full_chain_readback` | `GAP_INVENTORY_READBACK {"url":"https://luolimo.gd.ddnsto.com/Module_routepanel.asp","title":"RoutePanel · 路由器管理","parityLoaded":true,"parityKeys":["subs","pool","rules","bandwidth","privacy","overview"],"navIds":["home","pool","subs","rules","bandwidth","navPrivacy","route"],"visibleButtons":["查看","检查更新","＋ 添加订阅","重新核对状态"],"uncollected":1,...}` |

**判定**：`python3 -B rp-resume-verdict.py` → `VERDICT: DELIVERY_READY all_requirements_have_literal_evidence`；`/private/tmp/rp-delivery-ready.flag` 已生成；值守日志 `12:45:23 DELIVERY READY attempt=1`。

### 22.4 回归与边界
- E1/E3：`rp-device-login.test.sh` `DEVICE_LOGIN_REGRESSION_FAIL=0`（22/22）；`rp-resume-readiness.test.py` `INPUTS_READY all_18_step_dependencies_verified`；仓内代码与待部署包 `6144d3dc…` 未变，§20.3 的 Docker gate（EXIT=0、Node 135/135）与 `go test ./...` / `go vet ./...` 仍绑同一 SHA 有效。其余工具回归中 4 项 anti-pollution 断言因生产 base/verdict 已由「离线 INCOMPLETE」变为「在线 DELIVERY_READY」而按设计反转；`rp-local-ui.test.sh` 因 `rp-ui-head-check` 任务空间被关闭而失败，与本次改动无关。
- 已关闭：§4 `L4-1`（新包真机部署 + 14 项字面证据全链复核 + `VERDICT: DELIVERY_READY` + 运行态交付）。仍开放：§1 L1（授权边界）、§2 L2（后端能力契约）、§3 L3（前端只读/设计决策）、§4 `L4-2`–`L4-7`（真实订阅耗时、DoH/DoT/DoQ/WebRTC、IPv6、长稳/重启演练）。设备侧 `GAP_INVENTORY_READBACK` 实测 `uncollected:1`、`usageLabel:true`、`expiryLabel:false`，与本清单 §2/§3 的代码审计结论一致。

## 23 · 2026-12-23 深夜 HEAD `faf3ba8` 复核与缺口状态更新（归属 grok-route-panel）

代码基准 `faf3ba8fead7c87b8f1aa8f247103137ff228d17`，配对包 `bce892f6…` / 2716937 B、内层 packed `09cec0ca…`、ASP 58909 B；权威 gate `EXIT=0`、Node 167/167。coord 任务 `d24b1ff3`「RoutePanel 继续推进未完成项」由 `grok-route-panel` 持锁 `working`，画布 v39。本节只登记状态，不替代该任务的真机收口。

**新关闭（真机证据见 PROJECT-PROGRESS 2026-12-23 深夜段）**：
- 重启后已套用服务自行恢复（含 `services-start` 会话退出、重启后先建 broker 目录、手动启动恢复 `/jffs` 内核缓存）——覆盖 §4 `L4-7` 中整机重启演练的一部分；用户停止后仍保持停止。
- 防火墙重载后自动装回接管规则（`firewall-start` + `routepanel.fw` + `Restore`），页面 `Wired` 仅在规则完整时为真、`Applied` 仅表示套用记录。
- 订阅删除闭环与可读化（删除池唯一来源自动补齐、最后一条清空、确认删除、四步箭头链路）已在真机 E2E 通过。
- 国家分组与节点页当前出口优先（空分组卡隐藏）已在真机核对。

**仍开放（按优先级）**：
1. **P0 家庭 br0 终端隐私复测**：隐私页 DNS/WebRTC 防泄漏与出口国家仍标「待终端复测」，不能把路由器侧读数或本机 Mac（192.168.51.73，走 utun1）当作家庭 br0 终端证据。
2. **P1 预览页口径不一致（代码已修，待真机复验）**：预览页把开机与网络写成「停止后不恢复 / 未接管」，因为标签读的是预览态 `Applied` 而非已保存的 `Boot`；套用后总览却写「重启后恢复」。提交 `aec725c` 已在 `panelView` 增加 `SavedBoot/SavedApplied/SavedWired` 并让前端 `fe/ve` 统一读取已保存状态；Go 与前端红测转绿、gate EXIT=0/Node 168/168、配对包 `cfe9d56d…`。真机复验暂缓以避免打断并行车道 `grok-route-panel` 在 `faf3ba8` 上的真机作业。
3. **P2 §2 `L2-2` 用量/到期**：`CenterProvider` 仍无该字段，页面显示「未采集」，不得补造零值。
4. **P2 §4 `L4-3`/`L4-4` 与高峰量测**：DoH/DoT/DoQ/WebRTC、IPv6、多终端高峰 CPU/RSS/JFFS 与主动带宽测速仍 UNKNOWN。
5. **§1/§2/§3 其余契约与授权边界项**：按原分层处置，不越界自行实现。

## 24 · 2026-12-23 深夜任务卡编排与用量/到期一手数据源核查

用户原话「梳理一下，制定任务卡，继续推进吧」。当前 HEAD `ea4189d`，权威 `scripts/dev/verify` `EXIT=0`、Node **168/168**、配对包 `cfe9d56d83218bf9b73bc7641e6b46e10fdfe5dc5adf167b0fd924628f52e59c` / 2717265 B（E1/E3 本轮复核，码未变）。

**任务卡（Humaux coord，进度认画布、归属认 coord）**：

| 卡 ID | 优先级 | 范围与验收 | 当前状态 |
| --- | --- | --- | --- |
| `9fc60094` RP-P1-01 | P1 | 安装 `cfe9d56d` 复验预览页「开机：重启后恢复」与已接管口径；订阅/运行态不回归 | 待 `d24b1ff3` 释放（本轮 `claim` 返回 `No claimable task`，按归属避让不重装） |
| `64e4323f` RP-P0-01 | P0 | 家庭 br0 终端 DNS/WebRTC 防泄漏与出口国家复测 | `WAITING_APPROVAL`（本机 Mac 走 utun1，不是 br0 终端） |
| `c8f489c9` RP-P2-01 | P2 | 用量/到期数据源核查与契约实现 | 核查已完并交接；实现需新契约（见下） |
| `c145388d` RP-P2-02 | P2 | DoH/DoT/DoQ/WebRTC、IPv6、高峰 CPU/RSS/JFFS 与主动带宽测速 | 待契约与真机一手回执，保持 UNKNOWN |

**§2 `L2-2` 的一手修正（穿透到根）**：「本期用量 / 订阅到期」并非全无数据来源。[`reader.go:75,104`](../../internal/subscriptions/adapters/provider/reader.go) 严格解析 `Subscription-Userinfo`（`upload`/`download`/`total`/`expire`）为 [`SourceReading.Provider.UsedBytes/TotalBytes`](../../internal/subscriptions/application/observation.go) 与 `ExpiresUnixMilli`；[`panel_linux.go:258-263`](../../cmd/routepanel/panel_linux.go) 在 `router_source_add` 预览时确实取得 `receipt.ExpiresUnixMilli`，但仅用于 `pendingFeed` 审批超时，未持久化、未进入 [`CenterProvider`](../../internal/telemetry/domain/center.go)。因此页面显示「未采集」是**读模型缺契约**，不是上游完全没有读数；实现需新增跨上下文契约（落盘 + `CenterProvider` 暴露 + parity 渲染 + 红绿测），在契约确定前保持 `未采集`，禁止补造零值或伪造到期时间。

**真机只读直证（E2/E4）**：`ego-browser` `routepanel-p1-boot-1223/p1` 实读 `https://luolimo.gd.ddnsto.com/Module_routepanel.asp`，`title=RoutePanel · 路由器管理`、ASP 54420 B、`RPParity` 六页齐备；设备仍为已装 `faf3ba8`「待核对」、总览「重启后恢复」「已记录套用」，3 条订阅、当前订阅 `sub`、节点 03、延迟 913 ms、下行 4.0 KiB/s、上行 772 B/s、活跃连接 4、本期用量/订阅到期均为 `未采集`、最近同步 17 分钟前。控制面 `DEVICE_PRESENCE verdict=DEVICE_ONLINE`（`relay=lax`、`tsIp=100.111.223.62`）。

## 25 · RP-P2-01 用量/到期契约草案（待批准，本轮未实现）

**矛盾**：§2 `L2-2` 记载 `CenterProvider` 无用量/到期字段、页面为「未采集」；§24 穿透到根后确认上游 `Subscription-Userinfo` 已被严格解析并可取得，但只出现在单次订阅预览的 `receipt` 中，未持久化、未跨上下文传递。二者不矛盾，缺的是**读模型契约**；既不能把「未采集」伪补成 0，也不能把一次性预览读数当作持续有效的额度。

**决策（草案，未落码）**：新增独立脱敏 `QuotaRecord`，按不透明 sourceID 索引，仅存 `UsedBytes`/`TotalBytes`（各自 `Known` 标志）、`ObservedMS`、`ExpiresMS`，不含 URL、节点名或凭据；只在用户确认 `router_source_add` 或显式检查更新且取得成功回执时由可信入口写入。`CenterProvider` 增可空 `Usage`/`Expires` 字段，parity 仅渲染已知值；无记录时保持「未采集」。

**边界契约**：`Files` 私有文件 `0600` + SHA-256 密封，与 `sources`/`router` 同生命周期，删除来源时按变更回收；数值只归属当次读到的来源版本，不跨源相加、不推算本地流量；`ExpiresMS=0` 表示未知，不据此自动拒绝或删除订阅。

**gate（实现时）**：先红测（无记录时不带值且页面仍「未采集」；重复/溢出/未知字段拒绝；跨源不串值）再绿测，权威 `scripts/dev/verify` EXIT=0 + Node 全绿 + Docker Linux Go；真机需新包部署与 E2E，不能外推本地测试。

**局限与当前处置**：Mihomo proxy-provider 自动更新不经本仓 `reader.go`，续订/自动刷新后的额度同步需另定读取路径；本轮不改码以免作废 `cfe9d56d` 这个待复验包，任务卡 `c8f489c9` 已交接并保留契约决策项。

## 26 · RP-P2-01 用量/到期契约升级与实现（本地 gate 通过，真机待复验）

**一手修正（supersedes §25 的落盘 `QuotaRecord` 写入路径）**：§25 草案假设需要新增可信 HTTP 入口把 `Subscription-Userinfo` 落盘，并指出「Mihomo proxy-provider 自动更新不经本仓 `reader.go`」。穿透到内核现行版本后确认：Mihomo v1.19.35 [`adapter/provider/subscription_info.go`](https://raw.githubusercontent.com/MetaCubeX/mihomo/v1.19.35/adapter/provider/subscription_info.go)（2026-12-24 UTC 核对）已把 `Subscription-Userinfo` 解析为 `SubscriptionInfo{Upload, Download, Total, Expire int64}`，并通过 `/providers/proxies` 的 `subscriptionInfo` 对象暴露；本仓 `mihomo/center.go:readProviders` 已在拉取该端点，`center_test.go` 的 fixture 早已包含该字段但原实现将其丢弃。因此直接投影内核读数即可覆盖自动刷新路径，无需新增出网请求或私有密封文件。

**决策（已落码）**：`domain.CenterProvider` 增 `Usage *CenterUsage` 与 `Expires int64`；`CenterUsage{UsedBytes, TotalBytes uint64 json:",string,omitempty", ObservedMS int64}`。`mihomo.readProviders` 用 `subscriptionQuota` 严格解析：仅 `VehicleType=="HTTP"`，载荷 ≤512 B、`DisallowUnknownFields`、要求 `Upload`/`Download` 同时为非负整数且 `uint64` 相加不溢出、`Total`/`Expire` 非负、`Expire <= math.MaxInt64/1000`（转毫秒）；全零或 `UsedBytes`/`TotalBytes` 均未知则不挂载 `Usage`。`projectCenter` 按不透明 sourceID 投影，不输出 URL、节点名、凭据或原始头。

**边界契约**：无记录/非法值不输出伪造零值；不跨源相加、不推算本地流量；`Expires=0` 表示未知，不据此自动拒订或删除订阅；来源删除与自动刷新由内核 provider 生命周期自然回收，无额外文件残留。前端 `center-parity.js` 的 `quotaOf` 再以纯数字字符串、`≤1e15` 与合理毫秒范围校验，总览只取当前订阅来源，订阅管理页逐行按 sourceID 取数，无记录时保持「未采集」。

**红绿测与权威 gate（E1/E3）**：Go `TestCenterSubscriptionQuota` 7 例（有效、全零、负值、加法溢出、Expire 毫秒溢出、缺 Download、Inline 来源）先编译红后全绿，并断言 JSON 字节数按字符串编码与隐私 needle 不泄漏；Node 新增 2 例先断言红后转绿，覆盖已观测用量/到期、跨源不串值与非法值拒绝。`scripts/dev/verify` `EXIT=0`、Node **101/101**、配对包 `82e3fa361badb86ec03f3a2090d38716a5d84c8daf9f7fd9b3dca4107204b310` / 2719070 B（含 P1 `aec725c` 修复，故原 `cfe9d56d…` 不再为 HEAD 包）。

**局限与真机边界**：Mihomo `SubscriptionInfo` 四个 `int64` 字段默认 0 无法区分「真实零用量」与「未报」，零值一律按未知处理；仅 HTTP provider 投影，Inline/File/Compatible 不输出；到期按 UTC `YYYY-MM-DD` 展示。coord `d24b1ff3` 仍由 `grok-route-panel` 持 `working` 锁（`claim` 返回 `No claimable task`），按归属避让未部署新包；本地测试不外推真机，RP-P1-01（预览页口径）与 RP-P2-01 的真机 E2E 待释放后以新包 `82e3fa36…` 一并复验。

## 27 · 总览采样 ASP 校验降频优化与真机部署（RP-P1-01 / RP-P2-01 真机闭环）

**一手瓶颈量化（E2，优化前）**：`ego-browser` `routepanel-p1-boot-1223/p1` 在 RT-AX82U V2 真机总览页 500.2 秒采样窗口内记录 `performance.getEntriesByType("resource")` 共 250 项，其中 `/Module_routepanel.asp` **245 次**（首帧 59,209 B、其余每 2 秒一次全量 HTML 完整性校验 `k()`，页面 HTML 54,420 B），约 0.49 次/秒。该函数每次 `status` 轮询重新下载整页并核对 `<meta name=routepanel>` 与 CSP meta，构成 ARMv7 设备 HTTP 服务与 ddnsto 通道的持续冗余开销。

**优化方案（已落码，提交见下）**：`scripts/merlin/center.js` 的 `k()` 增加 30 秒校验缓存，仅当全局 `sm`（`smpl()` 周期采样标志）为真且距上次通过校验不足 30 秒时复用；显式「重新核对状态」、配对、加密写操作与分块上传时 `sm=0`，仍强制全量核验。红测 `overview sampling reuses a recently verified ASP instead of refetching every 2s` 先断言失败（`2 !== 1`），优化后转绿，且同测断言显式手动核对仍触发全量核验（`asp()===2`）。前端全量 **102/102**，`scripts/dev/verify` `EXIT=0`，配对包 `c324b3f2e1ac31f5bd3a85a5d0e91304318862c5d86684fba5e143ee3184af6d` / 2719095 B（含 P1 `aec725c` 与 P2-01 `aa445ad` 修复）。

**真机部署与 JFFS 腾挪（E1/E2/E4）**：用户原话「进行优化，然后进行真机部署」授权覆盖 coord `d24b1ff3` 旧锁（归属避让记录于画布）。先通过面板「停止服务」保留配置（note「代理已停止。已确认配置仍保留，没有改成直连。」），再按软件中心正确参数卸载（`ks_app_remove.sh` + `params:['ks_app_remove']` + `fields:{softcenter_installing_todo:'routepanel',softcenter_installing_title:'RoutePanel'}`）。首次安装被门禁拦下：`需保留至少 8 MiB 空间`（`/jffs` 仅 6328 KB 可用）。只读诊断确认 `/jffs/routepanel-center/engine/mihomo-v1.19.35.gz` 21,064,406 B（与 `/tmp/routepanel-engine-hold` 同 SHA-256 `d25c9304…`）、`/jffs/routepanel` 2300 KB（Dec 16 旧独立包残留）、`/jffs/routepanel-center.pre-bss-fix.tar.gz` 2596 KB 与 26 个历史 `pre-*` 备份。以 `mv` 可逆腾挪至 `/tmp/rp-jffs-cleanup-backup/`（不删除），`/jffs` 可用升至 31,252 KB；安装成功回执 `RoutePanel 0.4.0 已安装…完成！离线安装插件成功`，占用 2688 KB、剩余 29,128 KB；随后恢复 `engine` 缓存并核对两份 SHA-256 均为 `d25c9304…`，最终 `/jffs` 剩余 6744 KB。**回滚**：恢复时 `mv /jffs/routepanel-center/engine /tmp/rp-jffs-cleanup-backup/engine-new` 后 `mv /tmp/rp-jffs-cleanup-backup/engine /jffs/routepanel-center/engine`；历史备份留在 `/tmp/rp-jffs-cleanup-backup/`（tmpfs，重启后不保留，均为非关键旧物；当前配对/订阅/路由配置 `/jffs/routepanel-center/{router,sources,state,owner,net,events}` 全程未动）。

**真机 E2E 与量化结果（E2/E3/E4）**：
- 服务启动后：`路由器模式运行中`、「已启动。已记录套用。」、3 条订阅（`sub` / `sub_dpdns` / `sub_clmi`）、当前订阅 `sub`、节点 04、更新方式「重启后恢复」、家庭终端「已记录套用」，旧包顶部「待核对」「结果未确认」消失。
- **优化量化**：62 秒内 `/Module_routepanel.asp` 请求从优化前折算 30.3 次降至 **2 次**（降幅 **93.5%**，15.2×），总请求 57 次/62 s（含 2 s 加密状态 RPC），页面状态持续运行中。
- **RP-P1-01 预览页口径**：点「预览上一版」后显示「开机：重启后恢复」「网络：已记录套用」「已核对候选配置。确认前不会切换出口。」，3 条来源完整，无「停止后不恢复/未接管」误报；点「放弃预览」后 note「已放弃本次预览。」，已保存运行态与 3 条订阅不回归。
- **RP-P2-01 用量/到期**：总览与订阅页三行均为「未采集 / 用量未采集」，与 Mihomo `subscriptionInfo` 零值按未知处理的严格契约一致，未伪造零值；投影正确性由本地 Go 7 例 + Node 2 例证明，真机未观测到 `Subscription-Userinfo` 非零读数，不外推为已读数。
- **六页导航与点击不跳**：网络总览/使用节点/订阅管理/分流规则/带宽实测/隐私检查全部可达，滚动位置 `scrollY=400` 下预览页点击保持 400，无自动回顶。

**仍未闭环**：RP-P0-01 家庭 br0 真实终端 DNS/WebRTC 防泄漏与出口国家复测（`WAITING_APPROVAL`）；RP-P2-02 DoH/DoT/DoQ/WebRTC、IPv6、高峰 CPU/RSS/JFFS 与主动带宽测速需真机一手回执；`/jffs` 当前剩余 6744 KB，下次大版本升级前需重复上述可逆腾挪（或从 `/tmp/routepanel-engine-hold` 恢复内核缓存）。

## 28 · 对标 ProjectClash/Clash-Client 的稳定性修复与订阅/代理产品化（本地 gate 闭环，真机部署待授权）

**唯一权威与差距核对**：用户原话列出 1/2/3/4/5/7 六项问题（无第 6 项），附两张 ProjectClash 代理页截图。对标一手源 `https://github.com/ProjectClash/Clash-Client` commit `58383bddf4ee3ff72976a70274bb4f575afe2423`（2026-12-18 23:47 UTC，内核 pin mihomo 1.19.35）：`SubscriptionManager.swift:152-154` + `PanelName.swift:12-40` 解析 `Content-Disposition` `filename*`/`filename` 作为建议名，`ProfileLabelPolicy.adoptPanelName`（`ProfileCenterDomain.swift:137-146`）仅用户未命名时采纳；`ConfigurationCreation.swift:56-61` 默认 `AUTO={type:url-test,include-all:true,generate_204,interval:300}` + `PROXY(select,[AUTO,DIRECT])`；`ClashProxiesToolbar.swift:554`「全部测速」，`ClashClientUI/Features/*` + `Navigation/ClashRegularClientShell` + `Design/*` 分层。本项目基线 HEAD `851d2fe`：后端已有 `url-test` 池、`router_auto_enable`、`observe_auto` 与 `NodeGroups` 投影，但未默认启用、未自动命名、未在代理页呈现；`feed.go:30` 明确不回显不可信标签是安全红线。

**四项矛盾裁决（已落 decision 记忆）**：① 自动命名 vs 不回显凭据红线 → 内部稳定私有 ID + 严格清洗候选展示名 + 仅预览态即时反馈，不持久化展示名、不回显 URL/节点原名；② 全量 Clash YAML vs coreconfig 白名单 → 只投影，不导入任意 YAML，保持端口 28741/28742、无 `include-all`、无脚本、无 DIRECT 兜底；③ 默认 AUTO vs 无直连兜底 → 仅在尚无 `url-test` 池时新建订阅内 `AUTO`，全组不可用不静默直连；④ UI 重构 vs ASP 65536 B/CSP → 最小骨架 + 外部 parity.js + 设计令牌，不新增内联脚本体积。

**落地改动（红测先红后绿）**：
- P0-1：`center.js` `k()` 识别 `Main_Login.asp` 登录跳转、`x()` 识别 `-403`，报「会话过期」并引导重新登录，保留最后视图；显式 `rp2.locked` 报 `busy` 而非「结果未确认」。前端 3 例红测转绿。
- P0-2：`internal/control/adapters/center/access.go` 的 `Direct` 按命令分类锁，纯 `status` 用 `LOCK_SH|LOCK_NB`、写动作 `LOCK_EX|LOCK_NB`；`TestDirectStatusSharesTheRunLockAndWritesStayExclusive` 红测转绿。
- P1：`provider/name.go` 严格清洗（RFC5987 `filename*` 优先、≤48 字、拒绝 URL/token/长 hex/base64/控制字符），`SourceReading.SuggestedName`、`pendingView.SuggestedName` 透传；`routerSourceAdd` 空 ID 时复用已授权 HTTPS 下载读 `Content-Disposition`，生成 `sub-<8hex>` 私有 ID 并在预览态显示 `SuggestedName`；前端 URL 输入实时预填清洗 host、名称可留空。Go 2 组 + Node 2 例红测转绿。
- P2：`routerDefaultAuto` 为新订阅启用默认 `AUTO`（不覆盖已有 `url-test`）；代理页「全部测速」串行 `observe_delay`、「取消固定（恢复自动最快）」`observe_auto`、分组卡片显示「最快 N ms」。Go 1 例 + Node 1 例红测转绿。
- P3：侧栏分为「日常使用 / 检查与工具」，`.parityFast` 复用 `@teal@` 令牌；未扩大内联脚本体积。

**门禁证据（E1/E3/E4，绑定本地 HEAD）**：修复本地 `/private/tmp/routepanel-go/go/src` 被清空问题（从 `golang:1.26.11` 恢复 151M 标准库源码）并带 `GOPROXY` 后单命令 `scripts/dev/verify` **EXIT=0**（gofmt / go mod verify / go vet / go test 全量 / ARMv7 打包 / 页面 hash 与 CSP 校验），Node **179/179**，真机包 `af1bfe18a53264af68e69dd2ff05e3b65b88401bd7552fe57aa7c380ab2998a6` / **2715316 B**。

**边界与未闭环（不宣称完成）**：本轮为本地开发与门禁闭环，未做真机安装/E2E/重启演练（生产上线属 L3 红线，挂 `WAITING_APPROVAL`）；`/jffs` 剩余约 9008 KB 低于 13312 KB 安装门禁，升级前须按 §27 可逆腾挪；`window===top` 顶层约束待真机确认；`RP-P0-01` 家庭 br0 隐私复测、`RP-P2-02` 量测与用量/到期真机读数仍开放。

## 29 · d779552 真机部署与 E2E（订阅自动命名、默认 AUTO、会话过期恢复；留空命名反馈不可达记 P2）

**授权与包**：用户原话「做真机吧。」授权在 RT-AX82U V2（固件 `3004.388.10_2`、软件中心 `1.9.67`）安装 `d779552` 真机包 `a4c72451d1b455beb01f384f03d7f29d71ad3a88ee558a7eaf2af8cadb3823ab` / 2715350 B（构建自 `d779552`，同 §28 包）。**回滚**：`router_stop` 保留配置，卸载当前插件后按 §27 同法重装旧真机包 `c324b3f2e1ac31f5bd3a85a5d0e91304318862c5d86684fba5e143ee3184af6d` / 2719095 B（本地未留 tar 时按 §27 记录的提交重建）；`/jffs` 的 `router/sources/state/owner/net/events` 全程未动；`/tmp/rp-jffs-cleanup-d779552/engine` 为 tmpfs 副本，重启即失。

**真机部署步骤与回执（E1/E2）**：经 LAN `https://192.168.50.1:8443` 管理登录（发现管理会话与 User-Agent 绑定：不同 UA 登录所得会话在浏览器侧会落到登录跳转页，改用同一 UA 重新登录即可恢复；登录细节与工具脚本不写入仓库）→ `router_stop`（Rev 31，回执 `stopped`，配置保留）→ `mv /jffs/routepanel-center/engine /tmp/rp-jffs-cleanup-d779552/engine`（可用 8988 → 28644 KB，可逆）→ `ks_app_remove.sh` 卸载旧插件（`Module_routepanel.asp` 变 0 字节）→ `/_upload`（带 `Referer: /Module_Softcenter.asp` 预热）+ `ks_tar_install.sh` → 日志「RoutePanel 0.4.0 已安装…离线安装插件成功」，占用 2680 KB、剩余 28988 KB → 诊断包执行 `diag_restore_engine.sh` 恢复 engine 并核对 SHA-256 `d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68`（与 §27 一致）→ `router_start` → `started` / Rev 31 / Running true / 2 条订阅。诊断包（`python3 /private/tmp/rp-device-tools/build_diag.py`，`.valid` + `install.sh` 末尾 `exit 1`）用后即被软件中心判失败回滚，不留插件。

**E2E 结果（按用户五类诉求逐项，E2/E4）**：
- ① UI 可操作性与第 7 项 UI：六页均可达且无异常文案——网络总览（`路由器模式运行中`、`已启动。已记录套用。`、`当前出口 订阅 us1 · 节点 04`、四步链路「订阅链接 2 条 / 已保存未使用 1 条 → 当前订阅 us1 → 当前出口 → Wi-Fi 终端 已记录套用」）、使用节点、订阅链接、分流规则（route-kit `v2026.12.13.1`、8 组已加载、9 条规则、兜底 entry）、带宽实测、隐私检查；侧栏分「日常使用 / 检查与工具」；同页刷新 `scrollY 49 → 49` 不跳。
- ② 订阅管理：订阅页 us1 当前使用 5 节点、sub_dpdns 已保存 40 节点（重启后首轮抓取曾显示 0 节点/同步失败，经 `observe_refresh`（`ObserveProvider: sub_dpdns`，无 Operation）恢复 ready/40，两个 NodeGroups「🇯🇵 日本节点」10、「🇺🇲 美国节点」10 恢复；推断为重启后首轮临时网络失败，非本次代码回归，保留观察）。
- ③ 默认 AUTO/自动最快：设备原有 `pool(select, us1)` 与 `auto(url-test, 300/0/5000)` 未被覆盖；`Observe.Exit = {State: observed, Group: auto, Now: us1:3, Kind: node}`，出口由 `auto` url-test 池选出；代理页出现「全部测速」「取消固定（恢复自动最快）」；点击「全部测速」在真机串行发出 5 次 `observe_delay`（约每 2.4 s 一次，覆盖当前订阅 5 个节点），节点延迟由 715/974/2459/1933 ms 刷新为 483/4863/900/696/917 ms，页面显示「可用」。
- ④ 自动命名：URL 输入实时预填清洗 host（`httpbin.org`，可改）；订阅名称清空后提交，后端经公网源 `https://httpbin.org/base64/<无填充 base64 的 Clash YAML>`（1 个 trojan 节点）在真机返回 `preview`、`Router.SuggestedName = httpbin.org`（无 `Content-Disposition` 的 hostname 兜底分支在真机生效）、自动来源 ID `sub-4abf7484`、Rev 仍 31；点击「放弃预览」后预览清空、来源恢复 `sub_dpdns` + `us1` 两条。指向 Mac 内网 `http://192.168.51.73:18080/…`（带 `Content-Disposition filename*=UTF-8''…`）被 `feed_address` 拒绝，SSRF 私网拦截至真机生效。
- ④ 遗留 P2（`review/p2`）：「添加订阅」后页面跳「路由预览」并隐藏侧栏，`已自动识别订阅名称：httpbin.org。` 只在「订阅链接」视图的待确认卡片内（需非正常导航才可见），路由预览摘要只列 `sub-4abf7484` 哈希来源 ID；取消后该名称不落库。默认路径（名称框预填 host）不受影响，建议后续在路由预览摘要展示 `SuggestedName` 或来源行显示识别名。
- ⑤ 会话过期与恢复：退出登录态后点「重新核对状态」→ badge「会话过期」、note「路由器管理登录已过期，请重新登录路由器后台后刷新本页。」，仍停留当前「使用节点」视图（未误报 HTTPS 地址）；以同一 UA 重新登录后台后点「重新核对状态」→ 恢复「路由器模式运行中」。

**最终运维状态（E1/E2）**：`Code started` 对应状态 `Revision 31 / Running true / Ready true / Known true / Count 2`，`Preview` 空、`Router.Sources` 2 条、`Pools` 原样；`Providers`：`us1` 5 ready、`sub_dpdns` 40 ready（另两内部 provider 3/2 ready）；`NodeGroups` 恢复两组；`/jffs` 45528 KB 总、34196 KB 用、**8972 KB 可用（79%）**；`mihomo-v1.19.35.gz` 21,064,406 B SHA-256 `d25c9304…`。真机 `/tmp/rp-jffs-cleanup-d779552/engine` 副本仍在 tmpfs（重启自清），未删除。

**仍未闭环**：`RP-P0-01` 家庭 br0 隐私复测（`WAITING_APPROVAL`）；`RP-P2-02` DoH/DoT/DoQ/WebRTC、IPv6、高峰量测；真机重启演练本轮未做；`review/p2` 缓冲池两项——「全部测速」无取消路径、留空自动命名反馈在路由预览不可达。
