# RoutePanel 全项目缺口登记（2026-12-21）

基准 main `7deb8b1`；目标：**梳理全部缺口 → 逐项补齐 → 真机实测**。本文件是这一个目标的活清单；每项只有拿到证据才改状态。

## 退出条件（Exit predicate）

1. 本登记表每一项都有明确状态：已证（带 SHA/命令/截图）／未做（写明阻塞）／不再做（写明原因）。
2. Figma 六页 IA 在软件中心页面落地：网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查；`center.test.cjs` 覆盖新页面与入口。
3. `scripts/dev/verify` 全绿（CI verify / armv7 panel / takeover 三 job），PR 合并到 main。
4. 构建新安装包 → 真机安装 → 重新跑一次 E2E：启动前置、订阅、流量接管、停止还原。

## A. UI / Figma 缺口（来自 docs/design/UI-GAP-ANALYSIS.md）

| ID | 缺口 | 现状 | 下一步 |
| --- | --- | --- | --- |
| A1 | 六页侧栏 IA 未落地；实际只有 3 tab（网络总览/订阅管理/路由模式） | **Phase 1 已实现 + build10 真机通过（06:44–06:57）** | 见 BUILD10 文档 |
| A2 | 订阅池页面 | **Phase 1 只读 + build10 真机通过**：池/来源列表 + 编辑节点池入口 | 交互（勾选来源）待后续 |
| A3 | 分流规则页面 | **Phase 1 只读 + build10 真机通过**：规则数/规则集/策略组/兜底 + 去编辑 | 交互待后续 |
| A4 | 带宽实测页面 | **Phase 1 只读 + build10 真机通过**：运行观测读数 + 带宽测速按钮（observe_measure） | — |
| A5 | 隐私检查页面 | **Phase 1 只读 + build10 真机通过**：DNS/明文/DNS 泄漏/IPv6/WebRTC 状态（未测项标「待终端复测」） | — |
| A6 | 网络总览卡（默认池出口、实时流量、最近切换、订阅用量、分流与隐私摘要） | **部分**：运行时「选用节点」改为观测到的实际出口（如 home:01）；「内核运行中」后追加 ↓/↑ 实时流量；缺读数保持原样 | 最近切换/用量/隐私摘要仍待做 |
| A7 | 订阅管理详情（到期/用量/更新历史/更新预览） | **部分（2026-12-22 扩充）**：订阅池来源行显示 http 来源节点数 + 所属节点池；订阅管理页与总览用量卡的「最近同步」改用 `Observe.Providers.Items[].UpdatedMS` 真实读数（红测→绿，见 MC2-REVERSE-AND-GAP.md）；到期/用量/更新历史仍缺数据来源 | 仍需 provider 用量/到期/更新历史 |
| A8 | 订阅更新（检查更新/预览差异/确认） | **部分（2026-12-22 已补主动更新）**：订阅管理页对每条 HTTP 来源提供「检查更新」，复用已存在的白名单动作 `observe_refresh`（`PUT /providers/proxies/<name>`）；分流规则页原「检查规则更新」按钮与实际动作不符，改名「检查订阅更新」。预览差异/确认、规则集主动更新仍缺 | 规则集主动更新需新后端契约 |
| A9 | 从链接添加规则（F1/F2） | 未做 | 需后端 |
| A10 | 4 个新设计 PV/SM/PRM/PRC 落回页面 | **部分**：engine_memory 文案对齐设计（点按钮会设为1并重试，重启后恢复）；其余仍待做 | PRC/SM 文案 |
| A11 | 内部字段名裸露（来源 ID / 节点池 ID / fallback / defaultNameserver） | **完成**：来源/节点池/策略组/规则集改为「名称」，间隔标签中文，路由配置加导语；DNS 字段改为默认/上游/代理/直连 DNS、DNS 策略、尊重规则 | — |

## B. 核心功能未做（来自 #157/#160/#161 与文档）

| ID | 缺口 | 现状 |
| --- | --- | --- |
| B1 | 订阅来源独立状态/刷新时间/失败原因/启用状态 | **部分（2026-12-22）**：状态/最近同步/节点数与可用数由 `Observe.Providers` 真实读数展示；失败原因、启用状态仍缺 |
| B2 | 订阅定时刷新与失败保留上一版、差异预览 | **部分（2026-12-22）**：内核 proxy-provider `interval`（300–86400s）自动更新 + 页面按来源主动刷新；cron 档位选择与「定时更新后自动重启插件」（MC2 能力）、差异预览/失败保留仍缺 |
| B3 | 节点池来源勾选/自动优选 url-test 的页面编辑入口 | 页面只有只读；编辑走长表单 |
| B4 | 规则分组优先序 / 首条命中预览 | 未做 |
| B5 | 从链接获取并校验规则候选（MRS） | 未做 |
| B6 | 节点延迟结果 / 健康检查展示 | 部分（运行观测 recent delay） |
| B7 | 真实路径带宽实测（预算、下载+上传、取消/超时） | 仅有控制器流量计数窗口 observe_measure |
| B8 | 日志与回退 | 事件有（observe events）、rollback 有 |
| B9 | 用量/到期（供应商上报） | 未做 |
| B10 | 异常中断恢复演练/故障切换 | 恢复流程有代码，未真机演练 |

## C. 真机 UNKNOWN（来自 DEVICE-A05-READINESS.md）

| ID | 未验证项 |
| --- | --- |
| C1 | 开机自启（当前 boot:false；boot hook 只登记不拉起） |
| C2 | 断电/崩溃恢复演练 |
| C3 | ~~长于 10 分钟稳定性~~ **已证**：15min 采样（07:42–07:58）+ 末次 TAP |
| C4 | ~~>2 终端并发~~ **已证**：3 个 TAP 客户端并发（3/3） |
| C5 | DoH/DoT/DoQ、WebRTC |
| C6 | 启用 IPv6 的配置下验证 |
| C7 | **部分已证**：卸载后仅留 config + engine cache（new by design）；无散落 scripts/bin；jffs free 26420KB；重装成功。升级旧包余量待做 |
| C8 | nvram 前置长期取值策略 |
| C9 | **部分**：2 个时段的单节点采样（04:14 25.9→16.2 KiB/s 代理；直连 362→827 KiB/s）；多节点未测 |

## D. 其它开放 issue（review/p2，未在本轮范围）

#136 升级预算 935 字节、#122 日志写主忙碌、#120 测量中止口径、#75 ARM32 计时偏差、#70 私网地址一致性、#35 组选择/实际连接口径、#33 慢控制器来源链说明。

2026-12-24 新增（PR #246/#247 真机 E2E 暴露，均不阻塞当前主线）：
- 代理页「全部测速」串行 `observe_delay` 期间没有取消路径，节点多或网络慢时用户只能等待（§29）。
- 订阅链接页名称留空提交后，页面跳「路由预览」并隐藏侧栏，「已自动识别订阅名称：…」只在「订阅链接」待确认卡片可见（常规导航不可达），预览摘要与保存后的来源行只显示哈希 ID `sub-<8hex>`；默认 URL 预填 host 路径不受影响（§28/§29）。

这些属于历史 review/p2，不阻塞本轮「六页 UI + 真机实测」主线。

## 执行顺序

- Phase 1（本轮）：A1/A2/A3/A4/A5——六页导航 + 四个新页面（只读事实 + 去编辑入口），加测试。
- Phase 2：A6/A7/A10/A11——网络总览卡、订阅管理详情、启动前置文案、内部字段名改人话。
- Phase 3：B1/B2/B3/B4/B5——需要新的 controller action / 草稿能力。
- Phase 4：C1–C9——在设备上逐项做（需真机操作）。


## Phase 1 实施记录（本轮）

- `scripts/merlin/center.html`：六导航 `home/pool/subs/rules/bandwidth/navPrivacy`（原 `route` 改为隐藏按钮，供 `ke()` 使用）；新增 `#morePage/#moreBody/#moreActions` 共用页面容器。
- `scripts/merlin/center.js`：视图列表加入 `morePage`；`gPool/gRules/gBand/gPriv` 四个只读页面构建函数 + `pgMore/mrow` 辅助；导航 `aria-current` 对所有六项生效。
- `scripts/merlin/center.test.cjs`：+6 个测试（订阅池、分流规则、带宽实测、隐私检查、缺 Router 时未知、返回总览清除高亮）；43/43 pass。
- 页面构建 65472 / 65536 B（预算只剩 64 B）；`scripts/dev/verify` EXIT=0（TMPDIR=/private/tmp 与 Go PATH）。

- **新暴露（2026-12-21 06:55）**：卸载重装清掉 engine 缓存 → 重装后点启动卡在「首次准备内核」最长 12 分钟（本次 kill manager + 手工放回 mihomo gz 恢复）。**已修并真机验证（build11 653fd35）**：卸载保留 engine 镜像 → 重装后启动不再卡「首次准备内核」，直接 engine_memory。见 BUILD11-ENGINE-CACHE-DEVICE-TEST.md。


### Phase 2 进展（本轮）
- center.js 用 terser 5.51.4 再压缩 362 B → 页面 65110 B；随后文案清理后 65324 / 65536 B（余 212 B）。
- 路由配置文案去技术化：来源 ID→来源名称、池 ID→节点池名称、策略组 ID→策略组名称、规则集 ID→规则集名称、间隔标签改中文、加第一句导语、「DNS 与监听（高级）」。
- center.test.cjs 43/43、verify EXIT=0。


### Phase 2 第二批（本轮）
- A6 部分：`L()` 的 router 分支用 `a.Observe.Exit`/`Traffic` 更新 `active` 和 `live`（只在 `State==="observed"` 时；未知回退原值）。新增 2 个测试（观察到/未知）。
- center.test 45/45；verify EXIT=0；页面 65498/65536 B（余 38）。


### Phase 2 第三批（本轮）
- 订阅池来源行：http 来源在 `Nodes` 已知时显示「订阅 · N 个节点」（内联来源原格式保留）。+1 test → 46/46；页面 65524/65536。
- 顺带精简分流规则导语与空态文案腾预算。


### C 项处置（本轮）
- 新增 docs/engineering/REMAINING-C-DISPOSITION.md：C1 架构性不做；C2 未演练；C5/C6 未验证；C8 定策略（不自动恢复 nvram，只显式按钮改）。


### build12 真机烟测（本轮，部分）
- 新 UI 的中文 DNS 标签 + 来源池成员文本在 build12 真机 textContent 可见；安装成功。
- **已解**：多次待核对是瞬态；稍后重试 → engine_memory 新文案 → prep → network_conflict → conflictfix → 运行中（08:58–08:59 events fail/network/start/stop）；bandwidth 页正常；r7restore。


### 2026-12-21 09:20 起：首次启动「待核对」根因 + 修复
- 根因：`center.js` 对 `/_api/` 只有 3 秒超时，超时后 `/_result/<id>` 只查一次；冷启动 `router_start` 一次可能超过 3 秒 → 页面落「待核对」。稍后「重新核对状态」就正常（实测拿到 engine_memory 新文案）。
- 修复：内层 3s→30s、外层 18s→60s（upload 的 18s 也改 60s）；center.test 的 timer mock 相应调整；详见 docs/engineering/PLUGIN-RUNTIME-CHAIN.md。


### 2026-12-22：MC2 逆向对照与订阅管理补齐（本轮）
- 新增 [MC2-REVERSE-AND-GAP.md](MC2-REVERSE-AND-GAP.md)：以官方订阅文档、MC2 v1.3.2 教程与仓内 2026-12-14 原件核对结论为权威，列 M1–M9 能力对照、未覆盖项与 3 条补齐理由；明确原件已随 12-17 磁盘擦除丢失，不能据哈希倒推。
- A7/A8/B1/B2 状态按上表更新。`center-parity.js` 订阅管理页用 `Observe.Providers` 真实读数填「最近同步」「可用·全部」并新增按 HTTP 来源的「检查更新」按钮（复用 `observe_refresh`）；总览用量卡同步显示真实最近同步；`rules` 按钮改名「检查订阅更新」。
- 红测 `Figma parity: 订阅管理 shows real sync reading and a per-source update action` 先红（65/66）后绿（66/66）；权威 gate `EXIT=0`、Node 135/135、配对包 `6144d3dc…` / 2673220 B。
- **诚实边界**：ddnsto 通道仍 503，新包未部署真机；`observe_refresh` 端到端与 2s/2.5s 预算是否足够为 UNKNOWN。曾假设 `CenterAct` 400ms 前置读会让 refresh 恒失败并写 Go 红测，该红测改动前即绿（`readCenter` 的 `/traffic` 只影响可选字段），故删除红测、不改后端超时。

### 2026-12-22 07:33 起：设备无外网与常驻接续链（本轮）
- 用户明确「并没有网络」：设备侧外网/ddnsto 客户端不可用；宿主机 `curl -k` 对 `/`、`/Module_routepanel.asp`、`/_temp/soft_log.txt` 全 `HTTP=503 SIZE=1676`，值守 try=1..24 连续 503，`192.168.50.1` 走 `utun8` 且 100% 丢包、80 端口不通，无直连替代路径。登记为 **WAITING_APPROVAL**（现场恢复设备在线），不外推本地证据。
- 值守改为常驻无限循环 + 单实例锁（后台任务 `ozz2R2`，07:37:29 启动），去掉 240 次上限以免自动接续链因超时消失；判据仍为 HTTP 200 + >20000 B + 含 `routepanel`。恢复链 13 项脚本逐项核齐。
- 本轮证据：HEAD `ff5a9de`/`6641107` 权威 gate `EXIT=0`、Node 135/135、包 `6144d3dc…`/2673220 B 复核一致；判定器回归 PASS；当前 `VERDICT: INCOMPLETE`（13 项全缺）。不宣称「最终交付整个系统可用」。
- 值守三重加固（不依赖设备）：恢复链 15 脚本 `node --check`/`sh -n` + `py_compile` 全通过、`ego-browser` 在 PATH；新增判定驱动 3 次重试 `rp-resume-with-retry.sh`（24 项断言全 PASS，逐次留存日志 + `rp-delivery-ready.flag`）；值守加 pid 文件 + `kill -0` 孤儿锁自愈与 TERM 显式 exit（10 项断言全 PASS）。当前活句柄 `LleVqk`/pid 3230，`07:49:00 try=1 http=503`，`NOT_RECOVERED`/`NOT_READY`。
- 13 项证据契约交叉验证：逐项确认判定正则在恢复链中都有产生点。修真实缺陷 `rp-final-state.js` 字段顺序（`parity` 在最后会被 `FINAL_STATE[\s\S]{0,400}` 窗口切断），红测 `rp-final-state-window.test.py` 先红后绿；扩大 `rp-redeploy-mc2gap.js` `slice(-1800→-6000)`、`rp_diag.js` `slice(-6000→-20000)`（历史回执 marker 距尾 778 B）；`rp-real-receipt.test.py` 用真实安装回执文本得 `DELIVERY_READY`、去回执为 `INCOMPLETE missing=install_pkg`。五套本地回归全绿，不外推真机。
- Figma/UI 进度收口：新增 [UI-PARITY-IMPLEMENTATION.md](../design/UI-PARITY-IMPLEMENTATION.md) §6「实现↔Figma 帧↔测试↔真机证据」映射表（六页 + EF/WAIT/EMPTY 补帧），并登记 FIGMA-PARITY-REVIEW §6 第 3–6 项设计未决项（PV/P 权威冲突、旧帧侧栏不统一、演示数据/重新核对状态/footer 口径、EF 解释文案未落码）。缺帧层面已由 69:532/69:585/69:733 补齐；剩余属 Figma owner 设计决策，本轮不擅改画布。DSH 本地认证仍可用，但写入需 web 任务投递且需设计授权。
- 自动接续链端到端集成演练（DRY-RUN，无设备）：给生产脚本加默认不变的路径/退避注入（`RP_PROBE_BODY`/`RP_RECOVERED_FLAG`/`RP_LONG_BACKOFF`、`RP_RESUME_LOG`/`RP_STABILITY_*`/`RP_VERDICT_BIN`），新增 `rp-stub-ego-browser.sh` 与 `rp-resume-chain-integration.test.sh`，用本地 HTTP stub 模拟通道恢复、stub 输出 13 项字面证据，跑的是同一批生产脚本。`INTEGRATION_FAILS=0`，21 项断言全 PASS（正控 14：CHANNEL RECOVERED → 12 步 EXIT=0 → DELIVERY_READY → RESUME CHAIN FINISHED，且生产判定器仍 INCOMPLETE 证明隔离；负控 7：缺 `LAN_HTTP_OK` 时 2 次尝试均 INCOMPLETE、无 ready flag）。`RP_LONG_BACKOFF` 注入使耗时 5m7s→10s。六套本地回归全绿。
- 值守活句柄更新：旧任务 `LleVqk`/pid 3230（21m22s，try=1..37 全 503）已停，新任务 `SH61Xv` 于 `08:10:20 STALE LOCK pid=3230, reclaim` 自愈后以 `pid=12074` 启动，`08:10:30 try=1 http=503`，`kill -0 12074` 存活；`NOT_RECOVERED`/`NOT_READY`。仍为 WAITING_APPROVAL，不外推真机交付。
- 恢复就绪度审计（无设备）：新增 `rp-resume-readiness.test.py`，从 `rp-resume-all.sh` 的 `run` 行自动推导 12 步/14 个脚本引用，只扫链实际调用的 JS 的 `readFile` 字面量，校验包 SHA/大小/9 成员、包内 parity SHA `2e1d5273…`、ASP 65491 B ≤ 65536 B、两个 ARM32 ELF 探针、工具与判定器。`READINESS: INPUTS_READY`，16 项全 PASS；缺包负控 rc=1 精确列 6 项缺失。审计脚本自身 3 个假阴性（`${:-` 前导 `-`、glob 扫到 8 个历史包、拼接目录）已修，并加「提取非空」防假绿断言。七套本地回归全绿；仍不外推真机交付。
- **修真实缺陷（08:2x）**：直接调用 `useTaskSpace("routepanel-final-verify")` 报 `not found (may have been closed or deleted)`——长期设备下线后 ego-browser 任务空间被回收，而恢复链每步都依赖它，通道恢复后自动接续链会在首步崩溃且重试无效。这是 DRY-RUN stub 绕过、就绪度审计只查文件的最后盲区。新增 `rp-ensure-taskspace.js`（幂等：复用/`createTaskSpace` + `p1.goto` 回同源 ASP + 打印 `TASKSPACE_READY`）作为 `rp-resume-all.sh` 第 0 步，链 12→**13 步**；`rp-taskspace.test.sh` 用真实 ego-browser 验证自举与跨 round 重开，4 项全 PASS。就绪度步数断言改 13、集成演练加 `TASKSPACE_READY` 断言，八套回归全绿。另确认 gate 的 `Paired edition ... 6144d3dc…` 是 `verify.py` 从当前 HEAD 现场重建包的摘要，即代码与待部署包一致（E3）；网络复查仍无替代路径。仍需现场恢复设备外网，不外推真机交付。
- **当前 HEAD 渲染直证（08:3x，无设备）**：用当前 HEAD 源码重建本地预览（mock `/_api/`，预览 parity SHA `2e1d5273…` 与交付包内文件及判定 token 逐字节一致），在真实 ego-browser 中验证六页 `RPParity` 渲染、无内部术语、同区刷新 `scrollY` 保持 200、**真·当前导航点击 `scrollTo` 零调用**、EMPTY 四页三步引导 + 两 CTA，并留六页截图 `head-ui-<id>.png`。新增 `rp-local-ui.test.sh` / `rp-local-ui-assert.py`（15 项断言 + 去页负控），九套本地回归全绿。这是 UI/Figma/点击在真机之外可取得的直证，**不替代新包真机复核**。
- **新登记 P2 口径不一致（不代码）**：`empty()` 说明与 Figma `EMPTY 69:733` 称共用空态也适用「带宽实测」，但 `RPParity.bandwidth(c)` 不调用 `empty()`；无 Router/Observe 时显示测量路径等四张卡 + 「内核未运行或暂无观测读数」专属呈现。属设计文案/口径决策，改 `center-parity.js` 会作废交付包 `6144d3dc…` 的 SHA 与 gate/就绪度/判定证据，按「越界记画布不修」登记，与 §6 第 3–6 项并列待授权。

## 2026-12-22 08:4x · 全项目缺口全景归并 + 真机实测尝试

- 新增 [PROJECT-GAP-INVENTORY-2026-12-22.md](PROJECT-GAP-INVENTORY-2026-12-22.md)：按「可否自行实现」六层归并本登记表、MC2 §2/§5/§7、DEVICE-A05-READINESS、REMAINING-C-DISPOSITION、BUILD14 §7、UI-PARITY §7 的全部缺口，逐项给代码/文档一手定位；不重复列已证项。代码级穿透示例：`internal/telemetry/domain/center.go:150` 的 `Bandwidth is the unimplemented transfer measurement`、`:159` `NotMeasured()`、`CenterProvider` 仅 6 字段、`cmd/routepanel/network_linux.go:47` boot helper `exit 1`、25 条动作白名单无 `rule_source_add`、15 处 `未采集`。
- 本轮「真机实测」尝试：ego-browser `routepanel-final-verify`/p1 导航到设备 ASP，浏览器内 `fetch` 15s 超时（`PageEvaluationTimeoutError`），改用无 fetch 的只读回读成功——`title=DDNSTO 错误提示`、1256 B、正文「您的设备连接未知原因已下线」。这是设备侧当前时刻直证，不是本地推断；同刻 `curl -k` 仍 503/1676 B。L4 全部 UNKNOWN 无法关闭。
- 为通道恢复后的真机实测补一步：新增 `rp-gap-readback.js`（设备侧只读 DOM 回读 parityKeys/navIds/按钮/未采集/由控制器决定/待终端复测/用量到期标签/配置-cron-访问控制入口），插入 `rp-resume-all.sh` 作为第 13 步，链 13→**14 步**；`rp-stub-ego-browser.sh` 加对应 stub 输出，就绪度断言改 14、集成演练加 `GAP_INVENTORY_READBACK` 断言（`INTEGRATION_FAILS=0`，23 项全 PASS）。九套本地回归全绿。
- 诚实边界不变：`6144d3dc…` 未部署真机，全链复核与运行态交付仍 UNKNOWN；本地审计、DRY-RUN 与浏览器只读回读都不替代真机全链实测。

## 2026-12-22 09:0x · 恢复链 P0 修复与真机实测再尝试
**09:0x 状态更新（覆盖上文旧句柄/步数）**：再次真机实测（`rp-live-probe.js`，08:54 PST）仍得 `title=DDNSTO 错误提示`/1256 B/`parityLoaded:false`/`navIds:[]`，同源 `/_api/` 4s 超时，值守 `try=90 http=503 size=1676`；`VERDICT: INCOMPLETE`（13 项全缺），L4 全 UNKNOWN，**真机实测未完成**。梳理恢复链时定位并修复 P0 缺陷：值守 curl 未带 `asus_token` cookie，固件返回 22340 B 且 0 处 `routepanel` 的 `Main_Login` 登录页，原判据（200 + >20000 B + 含 `routepanel`）**即使通道恢复也永不触发**；现带 cookie 且接受「登录页=后端可达」，新增链第 0b 步 `rp-login-readback.js` 只读取证登录/验证码态，链 14→**15 步**。红测 `rp-watch-auth.test.sh` 先红（CASE A 4 FAIL）后绿（`WATCH_AUTH_REGRESSION_FAIL=0`）；十套回归 `SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`（24 项 PASS）、就绪度 `all_15_step_dependencies_verified`。旧值守 pid 12074 已停，修复后值守 `WATCH START 2026-12-22 09:02:52 PST pid=45075`（句柄 `dyEALR`）常驻。详见 [PROJECT-GAP-INVENTORY-2026-12-22.md](PROJECT-GAP-INVENTORY-2026-12-22.md) §7（权威）。
