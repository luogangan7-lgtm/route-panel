# MC2 逆向能力对照与 RoutePanel 系统不足（2026-12-22）

目标上下文：`/goal` 追加「可以逆向之前的 mc2，然后补足整个系统的不足，最终交付整个系统可用」。本文只登记可核验的一手事实，不据哈希倒推内容，不把官方文档能力当作本机已实现。

## 1 · 逆向入口与权威边界

| 来源 | 核对内容与日期 | 能证明什么 |
| --- | --- | --- |
| [MC2 订阅管理](https://mcreadme.gitbook.io/mc/base/subscribe) | 2026-12-22 读取全文 | 订阅方式、节点覆写、定时更新间隔、基础配置默认值 |
| [MC2 旧版订阅文档](https://mcreadme.gitbook.io/mc/mcold/base/subscribe) | 2026-12-22 检索 | 「定时订阅」可设每隔/每天/每周/每月，定时订阅后自动重启插件应用新配置 |
| [Magic Catling2 (MC2) v1.3.2 教程](https://besnow.org/koolcenter.html) | 2026-12-22 检索 | MC2 = Merlin Clash 更名；ARM32/ARM64 安装包形态、订阅页字段、启动总开关、ZashBoard 面板、DNS/UDP/IPv6 排查 |
| [docs/references/PRIMARY.md](../references/PRIMARY.md) | 仓内 2026-12-14 UTC 核对结论 | MC2 1.3.1 ARM32 原件 `install.sh` 与 `scripts/clash_config.sh`；后者第 19、33、522–533、595–617 行确定运行配置、控制器绑定与启动方式；原件 SHA-256 `db4fd17c587b0a133b87b3c15f195622d3a14bac95311c33d6cdecd65ab7a4fb` |
| [internal/telemetry/CONTRACT.md](../../internal/telemetry/CONTRACT.md) | 2026-12-14/15 UTC 隔离对照 | 以 MC2 1.3.1 的 ARM32 内核做合成流量对照；明确「不计入华硕实机验收」 |
| [docs/engineering/EVIDENCE-RECOVERY.md](EVIDENCE-RECOVERY.md) | 2026-12-19 UTC | 12-17 本机 data 盘误擦除后，原件、清单、报告、日志不可复算；只保留哈希编号 |

**边界**：MC2 原件已不在本机（全盘按文件名与 SHA-256 查找均无命中），不能重新打开 `clash_config.sh` 逐行复核；本轮「逆向」以官方文档 + 仓内已登记的 2026-12-14 原件核对结论为权威。不移植 MC2 的脚本、二进制、品牌资源或密钥；`scripts/merlin/verify.py` 仍断言 ARM 控制器不含 `merlinclash` / `routepanel_mc2_` / `bin/clash`。

## 2 · 能力对照表

| # | MC2 能力（一手来源） | RoutePanel 现状（仓内代码/文档） | 匹配与处置 |
| --- | --- | --- | --- |
| M1 | http/https 订阅、多订阅用 `\|` 合并、自定义机场名、每订阅 UA | 版本 2 路由模式多来源（`http`/`inline`），URL 由浏览器加密传入、私有目录保存、不回显；版本 1 支持 HTTPS/HTTP 明文双重同意 | 部分：无 `\|` 合并、无自定义 UA。需新订阅解析契约 |
| M2 | 节点覆写（Emoji / skip-cert-verify / udp / TFO）、包含/排除节点正则筛选 | 版本 2 编译器只保留受限白名单字段；`skip-cert-verify` 与 `fast-open` 仅按兼容口径保留，不提供页面开关 | 未覆盖：属于订阅内容加工，与现有编译/校验契约冲突 |
| M3 | 定时更新：每天 86400s / 三天 259200s / 一周 604800s；AP_* 每日凌晨 5 点；旧版可设每隔/每天/每周/每月且自动重启插件 | 版本 2 `sources[].interval` 300–86400 交给 Mihomo proxy-provider 自动更新；`observe_refresh` 可按来源触发一次 `PUT /providers/proxies/<name>`；页面本轮新增「检查更新」按钮 | 部分：内核侧自动更新已有；无 cron 档位选择、无「更新后自动重启插件」 |
| M4 | 配置上传 `*.yaml`、下载/删除/更新配置、重命名（20 位数字字母）、当前配置不可删 | 预览→确认→版本链→回退（`router_preview`/`router_apply`/`router_rollback`）；版本 1 可导入本地配置；页面不回显文件名/URL | 部分：无配置文件下载/删除/重命名入口 |
| M5 | 启动总开关、保存&启动、重启&保存、运行状态、ZashBoard 面板切节点/改模式 | 配对后 `router_start`/`router_stop`、一键内存修复、冲突修复、六页只读面板、`observe_select`/`observe_auto`/`observe_delay`/`observe_measure` | 部分：无独立 Dashboard 面板；动作走 AES-GCM 加密 RPC |
| M6 | DNS 设置（清除路由自定义 DNS 开关）、DNS 污染处理、fake-ip | 版本 2 DNS 监听/模式/默认/上游/代理/直连 DNS/策略；接管只把 LAN 53 DNAT 到自有监听器，**不改 dnsmasq** | 部分：无「清除路由自定义 DNS」开关（设计上不动固件 DNS 配置） |
| M7 | 自定规则、访问控制、高级设置、附加功能、日志记录、当前配置 页签 | 六页 IA（总览/订阅池/订阅管理/分流规则/带宽实测/隐私检查）+ 事件流（`Events` 固定码） | 部分：无访问控制与独立日志页 |
| M8 | 开机由软件中心插件机制拉起 | `SetBoot(true)` 只登记 `services-start` 标记块与固定 `exit 1` helper；**开机不拉起内核、不改防火墙**（CENTER.md §169、REMAINING-C-DISPOSITION.md C1） | 未覆盖：架构性不做，需新常驻入口与开机复核设计 |
| M9 | 安装包内含内核（建议 Mihomo ≥1.19.35），ARM32 机型包 | 官方 Mihomo v1.19.35 Linux ARMv7 原件离线校验，不从第三方插件提取执行文件（PRIMARY.md、STANDALONE.md）；engine cache 卸载保留 | 已覆盖但形态不同：内核走官方原件 + 固定摘要 |

## 3 · 本轮实际补齐与依据（≤3 条理由）

1. **订阅更新与真实状态读数是最高频日常路径，且后端早已有数据**：`domain.CenterProvider.UpdatedMS`、`Nodes`、`Health` 与 `CenterAct("refresh")` 都在仓内；`center-parity.js` 却把「最近同步」「可用·全部」写死为「未采集」，总览用量卡同样写死。这是纯前端缺口，无需新后端契约，故本轮直接补齐。
2. **Figma 六页 IA 已要求订阅管理页呈现来源状态**（`docs/design/FIGMA-PARITY-REVIEW.md`、`UI-PARITY-IMPLEMENTATION.md`），而 MC2 的订阅管理页同样以来源为单位展示与更新；按来源给「检查更新」按钮与 MC2 M3 对齐，且复用已验证的白名单动作，不扩大攻击面。
3. **分流规则页原按钮名「检查规则更新」与实际动作不符**：`observe_refresh` 只支持 `vehicle=HTTP` 的 proxy provider（`mihomo/center.go` 的 `refresh()`），不支持 rule-provider。本轮把按钮改为「检查订阅更新」，避免把订阅刷新误报成规则集刷新；规则集仍按自身 `interval` 更新。

**未采纳的改动（避免无证据外推）**：曾假设 `CenterAct` 前置 `readCenter` 的 400ms `readCtx` 会让 `observe_refresh` 在真机恒失败，并写了一条慢 `/traffic` 帧的 Go 红测；该红测在改动前即为绿——`readCenter` 的 `out.State` 已置 `Observed`，`/traffic` 只影响可选 `Traffic` 字段，不会阻断前置状态读。故**删除该红测、不改后端超时**，把「真机 `observe_refresh` 是否受 2s actCtx / 2.5s observeAct 预算限制」留作设备复核项。

## 4 · 交付证据与本轮改动

- 红测：`scripts/merlin/center.test.cjs` 的 `Figma parity: 订阅管理 shows real sync reading and a per-source update action` 先红（65/66）后绿（66/66）；断言真实 `UpdatedMS`（3 分钟前）、健康/节点读数（1 / 12）、按 HTTP 来源触发 `observe_refresh`（`ObserveProvider:"feed"`）、内联来源无更新按钮、总览用量卡同步显示。
- `scripts/merlin/center-parity.js`：新增 `providerMap` / `ago` / `latestSync`；`subs()` 用观测读数填「可用·全部」「最近同步」并加「检查更新」；`overview()` 的「最近同步」改用最新 `UpdatedMS`；`rules()` 按钮改名「检查订阅更新」。「本期用量」「订阅到期」仍是「未采集」（后端无字段，不补造零值）。
- 权威 gate：`scripts/dev/verify`（`golang:1.26.11` + linux-arm64 Node v22.23.4）`EXIT=0`，Node **135/135**，配对包 `6144d3dcba07280a6bcd33c28002df7044cb9fb612648856f1cc317f1e51cf1e` / 2673220 B；ASP 内联页与 CSP hash 未变（改动落在外部 parity 脚本）。
- 安装包：`/private/tmp/rp-device-mc2gap/routepanel.tar.gz`，md5 `48ff1931cb81ece1200e0689b0ba34eb`；设备 parity 脚本应为 SHA-256 `2e1d5273732b378025447f7d7a9bc00722fa26aac0b1bcf72120fe0a6ded7716`。

## 5 · 诚实边界（UNKNOWN / 待设备复核）

- ddnsto 远程通道自上一轮起持续 503（宿主机 `curl -k` 同样 503），新包**尚未在真机安装**；本节 gate 与单测只证明本地代码，不证明设备可用。
- 真机 `observe_refresh` 端到端（按钮 → 加密 RPC → `PUT /providers/proxies/<name>` → 页面回读刷新后的 `UpdatedMS`）未复核；2s `actCtx` 与 2.5s 非 measure `observeAct` 预算在设备订阅下载耗时下是否足够为 UNKNOWN。
- M1 合并订阅/UA、M2 节点覆写筛选、M4 配置文件管理、M7 访问控制/日志页、M8 开机自启仍为未覆盖；其中 M8 是「重启后整个系统可用」的最大架构性缺口，需新的常驻入口与真机断电/重启演练，不能靠页面文案补齐。
- MC2 原件已丢失，本节 M1–M9 以官方文档 + 仓内 2026-12-14 核对结论为据；不声称重新打开了 `clash_config.sh` 原件。
- **2026-12-22 07:33 PST 用户明确「并没有网络」**：设备侧外网不可用，ddnsto 客户端无法回连，远程通道没有自行恢复条件。宿主机在线（`en1` 192.168.51.73，可到达 ddnsto 边缘 FakeIP 198.18.3.53 并收到 1676 B 的 503 错误页），但本机不在设备 LAN（`192.168.50.1/32` 走 `utun8`，`ping` 100% 丢包、TCP/80 不通），不存在绕过 ddnsto 的直连替代路径。故部署与真机全链复核只能等现场恢复设备网络/在 ddnsto 管理后台确认设备在线。

## 6 · 通道恢复后的复核清单

**前置（WAITING_APPROVAL）**：ddnsto 网关 503 正文明确列出「您的设备连接未知原因已下线，请在管理后台确认您的设备是否还在线」，且宿主机 `curl -k` 对 `/`、`/index.asp`、`/Module_routepanel.asp`、`/_temp/soft_log.txt` 全为 503，浏览器上下文 `fetch` 挂起。等待远超其建议的 10–50 秒仍未恢复，说明是设备侧或 ddnsto 客户端下线，**远程无法自行恢复**，需用户在 ddnsto 管理后台确认设备在线（亮色并有连接速度），必要时重启设备/ddnsto 客户端。这是本轮「最终交付整个系统可用」的唯一硬阻塞。

通道恢复后按序执行（脚本在 `/private/tmp/`，不入库；均通过 `ego-browser nodejs < 脚本` 或 `rp_diag.js` 离线诊断包运行）：

1. `cd /private/tmp/rp-device-tools && python3 build_diag.py rpdiagresume diag_delivery_overcommit1.sh <pkg>.tar.gz && printf '%s' '<绝对路径>' > diag-target.txt && ego-browser nodejs < rp_diag.js`：把 `vm.overcommit_memory` 设回 1（固件默认 2 下软件中心 fork 不稳）。
2. `cd /private/tmp && ego-browser nodejs < rp-redeploy-mc2gap.js`：卸载并安装 `6144d3dc…` 新包，日志应出现 `RoutePanel 0.4.0 已安装`；回读设备 `/koolshare/webs/Module_routepanel_parity.js` SHA 应为 `2e1d5273732b378025447f7d7a9bc00722fa26aac0b1bcf72120fe0a6ded7716`。
3. `rp-delivery-resume.js`（在 `rp-device-tools/`）重载插件页、核对状态并按需自举到运行中；随后 `rp-ui-check.js` / `rp-click-check.js` / `rp-final-e2e.js` 复核六页 UI、点击不跳、带宽测速，`diag_final_tap.sh` 复核路由模式四链 TAP。
4. `cd /private/tmp && ego-browser nodejs < rp-mc2gap-subs-check.js`：订阅管理页应显示真实「最近同步」与按来源「检查更新」按钮；点击后抓 `crypto.subtle.decrypt` 明文回执确认 `refreshed`，并回读「最近同步」是否变化、总览用量卡是否同步。
5. 保持运行态交付；停止/还原只作为验收动作。

**值守已就位（2026-12-22 07:2x PST）**：`/private/tmp/rp-device-tools/rp-channel-watch.sh` 作为后台进程每 25 秒探测一次 `/Module_routepanel.asp`，判据为 HTTP 200、正文 > 20000 B 且含 `routepanel`（排除 1676 B 的 DDNSTO 503 错误页）；一旦恢复即自动执行 `rp-resume-all.sh`（上述 1–4 步全链 + parity SHA 回读 + 最终运行态回读），日志写 `/private/tmp/rp-channel-watch.log` 与 `/private/tmp/rp-resume-all.log`。这是「有进程句柄的已验证等待」，不是空等轮询；进程结束前不会宣称复核完成。

恢复链另补两个可靠性环节：通道若是靠**重启设备**恢复，`/tmp` 会被清空，故在四链复核前用 `rp-probe-upload.js` 重新上传 `rpu`/`rpprobe_tap` 探针（`diag_final_tap.sh` 的 PREP 从 `/tmp/upload` 拷贝）；链末用 `rp-resume-verdict.py` 对 13 项字面证据逐条判定，全通过才打印 `VERDICT: DELIVERY_READY`，否则 `VERDICT: INCOMPLETE missing=…`，避免把「脚本跑完」误当成「交付达标」。链首再留 20 秒稳定缓冲并二次确认 ASP 可达（通道刚恢复时常见抖动）；判定器支持传入日志路径，`rp-resume-verdict.test.py` 回归验证「13 项齐全 → DELIVERY_READY」与 12 组单项缺失 → INCOMPLETE（`PASS verdict regression: full=DELIVERY_READY, 12 single-removal=INCOMPLETE`），排除判定器恒假阴性的可能。

同时排除两处疑似缺陷（未改代码）：`observe_refresh` 回执经 `viewFrom → attachRuntime` 必带 `Observe`，满足 `center.js` `K(t)` 的重渲染条件；`p.router` 是待确认的 `*routerDraft`，已确认运行态为 nil，故 `observeAct` 的 `conflict` 分支不会拦掉「检查更新」。这两点仍需真机端到端证实。

**值守常驻化（2026-12-22 07:37 PST）**：用户确认设备无网络后，值守从「240 次 × 25s 上限」改为**常驻无限循环**（`while :`）+ 单实例锁 `/private/tmp/rp-channel-watch.lock`（`mkdir` 原子创建、`trap` 清理）+ 日志追加不覆盖；旧值守 `KSXmZP`（13m52s，try=1..24 全 503）已停，新后台任务 `ozz2R2` 于 07:37:29 启动，07:37:39 `try=1 http=503`。理由是设备侧无外网属于现场处置项，任意超时都会让「通道恢复后自动跑 `rp-resume-all.sh` 12 步链」的接续链消失；无限循环 + 锁既不误并发也不丢自动接续能力。恢复链 13 项脚本已逐项核齐。

**本轮本地复核（HEAD `ff5a9de`）**：权威 Docker gate（`golang:1.26.11` + linux-arm64 Node v22.23.4）`EXIT=0`、Node **135/135**、配对包摘要 `6144d3dc…` / 2673220 B 一致；`rp-resume-verdict.test.py` 回归 `PASS verdict regression: full=DELIVERY_READY, 12 single-removal=INCOMPLETE`；当前 `rp-resume-verdict.py` 为 `VERDICT: INCOMPLETE`（13 项字面证据全缺）。这些只是本地代码与判定器证据，**不外推设备可用**；`6144d3dc…` 仍未部署真机，真机全链复核与运行态交付仍为 UNKNOWN。

**值守三重加固（2026-12-22 07:4x PST，均不依赖设备）**：
1. 恢复链体检：15 个 JS/sh 脚本 `node --check` / `sh -n` 全通过，`rp-resume-verdict.py` 与 `build_diag.py` `py_compile` 通过，`ego-browser` 在 `PATH`（`/Users/luolimo/.local/bin/ego-browser`）。4 个 `JS_FAIL` 来自 `/private/tmp/*pretty*.js` 等无关临时美化脚本，不在链内。
2. 判定驱动有限重试：旧逻辑「通道恢复只跑一次 `rp-resume-all.sh` 就退出」，任一瞬态失败（上传抖动、重启清 `/tmp`、ASP 未就绪）会让 `VERDICT: INCOMPLETE` 永久化、自动接续链消失。新增 `rp-resume-with-retry.sh`：每次跑链后以真判定器读 `rp-resume-all.log` 抓 `VERDICT:`，最多 3 次，逐次留存 `resume.log.attempt<N>`，成功写 `rp-delivery-ready.flag` 并退出，失败退避 30s；值守在 3 次仍 INCOMPLETE 时 `sleep 300` 后继续常驻。`rp-resume-with-retry.test.sh` 用真判定器 + 完整/缺项字面日志做 24 项断言，全 PASS（首次成功、第 3 次成功、3 次全失败、单项缺 `LAN_HTTP_OK` 永不误报）。测试自身 `&&`/`||` 优先级写错造成的假阴性已修正，与被测脚本无关。
3. 孤儿锁自愈：`TaskStop` 杀掉值守父进程后 `trap` 未执行，残留 `/private/tmp/rp-channel-watch.lock`，导致下一值守打印 `WATCH ALREADY RUNNING, exit` 而**真正活着的仍是旧逻辑**。现 `rp-channel-watch.sh` 在锁内写 `pid` 文件并用 `kill -0` 判定：持有者已死则 `rm -rf` 回收锁重启，存活则拒绝第二实例；`INT/TERM` trap 显式 `exit 0`（否则被 kill 的脚本会继续跑、测试 `wait` 永不返回）。`rp-watch-lock.test.sh` 10 项断言全 PASS（孤儿锁回收、pid 文件匹配、退出清理、活实例不被抢占）。`rmdir` 在沙箱临时目录下被拒（`Operation not permitted`），故清理用 `rm -rf`。

**当前已验证活句柄**：后台任务 `SH61Xv`，日志 `08:10:20 STALE LOCK pid=3230, reclaim`（旧任务 `LleVqk`/pid 3230 运行 21m22s 后停止，pid 文件自愈生效）→ `WATCH START 2026-12-22 08:10:20 PST pid=12074 persistent no-try-cap retry-runner` → `08:10:30 try=1 http=503`，`kill -0 12074` 存活且 `lock/pid` 内容一致；`NOT_RECOVERED` / `NOT_READY`。这满足「有进程句柄的已验证等待」，但**不是真机交付证据**。

**13 项证据契约交叉验证（2026-12-22 07:5x PST）**：把判定器 13 条正则逐项对照恢复链脚本的实际输出，确认 `install_pkg`（软件中心 `soft_log`）、`overcommit1`（`diag_delivery_overcommit1.sh`）、`parity_sha`（`diag_final_check.sh` 的 `sha256sum`）、四链 `*_OK`（设备探针 `/tmp/rpu`、`/tmp/rpprobe_tap`）、`measure`（`rp-final-e2e.js` 回执 `"Code": "measured"`）、`ui_six_pages`（`rp-ui-check.js` `"id": "navPrivacy"`）、`no_jump`（`"afterStatus": 200` / `"y": 200`）、`subs_refresh`（`subs-refresh-` / `refreshed`）都有明确产生点，判定器缩进容忍 `\s*` 与 `JSON.stringify` 输出一致。

由此发现并修掉一个会让「真机全链成功却永远 INCOMPLETE」的真实缺陷：`rp-final-state.js` 把 `parity` 放在 `FINAL_STATE` JSON 最后且 `note`/`lan` 不截断，而判定器用 `FINAL_STATE[\s\S]{0,400}` 窗口，长文案会把 `"parity":true` 切到窗口外。红测 `rp-final-state-window.test.py` 先红（`FIELD_ORDER=live,badge,toggle,note,lan,parity`；`parity_loaded` FAIL、`parity_precedes_long_text` FAIL），把 `parity`/`live` 移到最前后转绿（`FIELD_ORDER=parity,live,...`；3 项 PASS），未改动采集内容本身。

另外两处余量加固（不改判定器）：历史真机安装回执 `/private/tmp/rp-install-final.log`（1740 B）中 `RoutePanel 0.4.0 已安装` 距尾部仅 778 B，故 `rp-redeploy-mc2gap.js` 的 `slice(-1800)` 提到 `slice(-6000)`；`rp_diag.js` 的 `slice(-6000)` 提到 `slice(-20000)`，避免 `sha256sum` 与四链标记被尾部截断冲掉。`rp-real-receipt.test.py` 用**真实历史回执文本** + 其余字面串喂真判定器得到 `VERDICT: DELIVERY_READY`，去掉真实回执则为 `INCOMPLETE missing=install_pkg`（负控）。

**自动接续链端到端集成演练（2026-12-22 08:0x PST，DRY-RUN，无设备依赖）**：此前只验证了各脚本语法、判定正则与值守存续，**「通道恢复 → 重试器 → 12 步链 → `DELIVERY_READY`」这段最关键分支从未跑过**。为此给生产脚本加默认不变的环境注入（`rp-channel-watch.sh`：`RP_PROBE_BODY` / `RP_RECOVERED_FLAG` / `RP_LONG_BACKOFF`；`rp-resume-all.sh`：`RP_RESUME_LOG` / `RP_STABILITY_URL` / `RP_STABILITY_BODY` / `RP_STABILITY_WAIT` / `RP_VERDICT_BIN`），并新增 `rp-stub-ego-browser.sh`（按 stdin 特征与 `diag-target.txt` 分发 13 项字面证据）与 `rp-resume-chain-integration.test.sh`（本地 HTTP stub 提供 >20000 B 且含 `routepanel` 的恢复页面）。演练跑的是**同一批生产脚本**，所有路径注入临时目录，不写任何真机证据。

结果：`INTEGRATION_FAILS=0`，**21 项断言全 PASS**。正控 14 项含 `CHANNEL RECOVERED`、`RESUME ATTEMPT=1/3`、`RESUME VERDICT attempt=1 VERDICT: DELIVERY_READY`、`RETRY RUNNER EXIT=0`、`RESUME CHAIN FINISHED`、12 个链步骤 `EXIT=0`、真判定器对链日志输出 `DELIVERY_READY` 且无 `MISS`、recovered/ready flag 落盘；并断言**生产默认判定器仍为 INCOMPLETE**，证明演练隔离、未伪造真机证据。负控 7 项（`RP_STUB_DROP=LAN_HTTP_OK`）：2 次尝试均 INCOMPLETE、`RESUME CHAIN STILL INCOMPLETE`、无 ready flag、`attempt2` 日志留存、判定 `INCOMPLETE missing=tap_tcp`。另把 `sleep 300` 长退避改为 `RP_LONG_BACKOFF` 注入，回归耗时由 5m7s 降到 **10s**。

**恢复就绪度审计（2026-12-22 08:1x PST，无设备依赖）**：此前检查的是「脚本是否存在且语法正确」，未检查**链运行时读取的输入**是否还在——若 `/private/tmp` 被清理导致包或探针丢失，通道恢复后 12 步链必失败，重试 3 次也无用。新增 `rp-resume-readiness.test.py`：从 `rp-resume-all.sh` 的 `run "..."` 行自动推导 12 步与 14 个脚本引用（在 `cd` 对应的两个目录下解析），并只扫描**链实际调用的 JS** 中的 `readFile` 字面量，加两个变量路径探针；再校验包 SHA/大小、9 个 tar 成员、包内 `Module_routepanel_parity.js` SHA、ASP 字节预算、两个探针为 ARM32 ELF、`ego-browser` 与判定器可用、生产判定仍 INCOMPLETE。

结果 `READINESS: INPUTS_READY all_12_step_dependencies_verified`，**16 项全 PASS**：包 `6144d3dc…` / 2673220 B 精确匹配、9 个成员齐全、包内 parity SHA `2e1d5273…` 与判定器 token 一致、ASP 65491 B ≤ 65536 B 预算、`rpu` 与 `rpprobe_tap` 均为 `ELF 32-bit LSB ARM` 静态 Go 二进制、`rpu` 2293922 B / `rpprobe_tap` 3781689 B。负控 `RP_READINESS_PKG=/private/tmp/does-not-exist.tar.gz` 返回 rc=1 且精确列出 6 项包相关缺失，不误报其他依赖。审计脚本自身 3 个假阴性（`${RP_VERDICT_BIN:-/...}` 的前导 `-` 被正则吃掉、glob 扫描了 8 个历史重部署包、`readFile('/…/' + fn)` 拼接目录被当成文件）已定位修复，并加 `audit covers package + 2 probes` 断言防止「提取到空清单而假绿」。

**发现并修复真实缺陷：ego-browser 任务空间已被回收（2026-12-22 08:2x PST）**：本轮整体梳理时直接调用 `useTaskSpace("routepanel-final-verify")` 得到明确错误 `Task space "routepanel-final-verify" was not found (it may have been closed or deleted)`。恢复链的**每一步**都以 `useTaskSpace` 开头，长时间设备下线后该空间被关闭，意味着「通道恢复 → 值守自动跑链」实际上会在第一步就崩，且重试 3 次也无法自愈——这是 DRY-RUN 集成演练用 stub `ego-browser` 绕过、就绪度审计只查文件/工具而未查**运行时会话状态**留下的最后一个盲区。另核对 `scripts/merlin/verify.py`：`Paired edition ... OK <digest> <size>` 是从当前 HEAD 代码现场重建包后计算的摘要，故 gate 的 `6144d3dc… / 2673220` 同时证明**当前代码与待部署包一致**（E3）；网络侧复查仍无替代路径（`192.168.50.1/32` 走 utun8、100% 丢包、TCP/80 不通，域名解析到 FakeIP `198.18.3.53`）。

修复：新增 `rp-ensure-taskspace.js`（幂等——`useTaskSpace` 成功则复用，失败才 `createTaskSpace`，随后 `p1.goto` 回同源 ASP 页并打印 `TASKSPACE_READY`），插到 `rp-resume-all.sh` 稳定缓冲之后、原第 1 步之前作为**第 0 步**；链由 12 步变为 **13 步**。真实通路验证：`createTaskSpace` / `page.goto` 可用，创建后新 round `useTaskSpace` 重开成功且 `p1.evaluate` 为 function（当前 p1 显示 ddnsto 503 错误页，属预期，设备恢复后第 0 步会重新导航）。新增 `rp-taskspace.test.sh` 用**真实** ego-browser 跑自举脚本并验证跨 round 重开，4 项断言全 PASS；`rp-resume-readiness.test.py` 步数断言改 13 且自动推导会纳入新脚本，`rp-resume-chain-integration.test.sh` 加 `TASKSPACE_READY` 断言与 13 步 `EXIT=0`。

至此本地共**九套回归全绿**：`rp-resume-verdict.test.py`、`rp-resume-with-retry.test.sh`、`rp-watch-lock.test.sh`、`rp-final-state-window.test.py`、`rp-real-receipt.test.py`、`rp-resume-chain-integration.test.sh`、`rp-resume-readiness.test.py`、`rp-taskspace.test.sh`、`rp-local-ui.test.sh`。第九套是当前 HEAD 的真实浏览器渲染验证（预览 parity SHA `2e1d5273…` 与交付包逐字节一致），覆盖六页 `RPParity` 渲染、点击不跳（`scrollTo` 零调用）、EMPTY 三步引导与两 CTA，详见 [UI-PARITY-IMPLEMENTATION.md](../design/UI-PARITY-IMPLEMENTATION.md) §7。这些只证明恢复链在通道恢复后能正确编排、采集与判定证据，且输入依赖、运行时会话与待部署 UI 代码齐备，**不替代真机部署与全链测试**。

**2026-12-22 08:4x 追加：全项目缺口梳理与真机实测尝试**：新增 [PROJECT-GAP-INVENTORY-2026-12-22.md](PROJECT-GAP-INVENTORY-2026-12-22.md)，按「可否自行实现」六层归并全部缺口并绑定代码级证据（`internal/telemetry/domain/center.go:150` 的 `Bandwidth is the unimplemented transfer measurement`、`:159` `NotMeasured()`、`CenterProvider` 无用量/到期、`network_linux.go:47` boot helper `exit 1`、25 条动作白名单无 `rule_source_add`、parity 中 15 处 `未采集`）。真机实测尝试从 ego-browser 真实浏览器导航到设备 ASP：浏览器内 `fetch` 15s 超时，无 fetch 的只读回读得到 `title=DDNSTO 错误提示` / 1256 B / 正文「您的设备连接未知原因已下线」，与 curl 503/1676 B 一致——设备侧外网断开仍是唯一硬阻塞。为让恢复后的实测直接对照缺口清单，新增 `rp-gap-readback.js`（设备侧只读 DOM 回读）作为 `rp-resume-all.sh` 第 13 步，链 13→**14 步**；就绪度步数断言改 14、集成演练加 `GAP_INVENTORY_READBACK` 断言（`INTEGRATION_FAILS=0`、23 项全 PASS），九套回归全绿。L1 授权边界（M8）与 L4 真机 UNKNOWN 均不外推为已实现。

## 7 · M8 补齐方案（待授权，未实现）

现行契约明确**不授权**注册开机项/常驻入口：`docs/adr/0002-standalone.md`「把这份配置应用到设备、改写路由或注册开机项仍须单独授权和验证。本决定不授权这些动作」；`docs/architecture/BASELINE.md`「设备接管、重刷固件、重配远程入口、常驻外置盘…均不在本次权限内」；`docs/engineering/CENTER.md` §169「软件中心的管理程序只在处理配对命令时解到内存盘，没有可以在开机时复核并重新套用已确认规则的常驻入口，所以开机项只做安全登记和撤销」。按冲突优先级（gate/契约 > 原话），即使 `/goal` 要求「补足整个系统的不足」，也不能越过 ADR 直接写开机拉起逻辑。

若后续单独授权，最小可验证路径为：

1. 新增常驻入口：在已确认的私有状态目录 `/jffs/routepanel-center` 下保存开机复核所需的最小规格（沿用 `routernet` marker 的接口/LAN/端口），由 `/jffs/scripts/services-start` 的标记块调用一个**只复核不猜写**的 helper；helper 先校验已保存的已确认版本与内核原件摘要，再调用现有 `listenPanel`/`networkLifecycle` 路径，禁止直接 iptables/nvram。
2. 保持现有安全性质：`InstallBootHook` 的备份/加锁/字节比对不变；helper 失败即 `exit 1`，不半套接管、不改 dnsmasq、不回显凭据。
3. 验收需真机断电/重启演练：重启后核对 `overcommit_memory` 固件默认值、engine cache 是否需重传、已确认版本是否自动生效、规则是否完整（marker + 链 + 集合 + ip rule 159 全项一致）；未通过则回退到「开机只登记，用户手动点启动」的现行形态。

在授权与演练证据出现前，M8 保持 UNKNOWN，不宣称「重启后整个系统可用」。

## 2026-12-22 09:0x · 状态更新
**09:0x 状态更新（覆盖上文旧句柄/步数）**：再次真机实测（`rp-live-probe.js`，08:54 PST）仍得 `title=DDNSTO 错误提示`/1256 B/`parityLoaded:false`/`navIds:[]`，同源 `/_api/` 4s 超时，值守 `try=90 http=503 size=1676`；`VERDICT: INCOMPLETE`（13 项全缺），L4 全 UNKNOWN，**真机实测未完成**。梳理恢复链时定位并修复 P0 缺陷：值守 curl 未带 `asus_token` cookie，固件返回 22340 B 且 0 处 `routepanel` 的 `Main_Login` 登录页，原判据（200 + >20000 B + 含 `routepanel`）**即使通道恢复也永不触发**；现带 cookie 且接受「登录页=后端可达」，新增链第 0b 步 `rp-login-readback.js` 只读取证登录/验证码态，链 14→**15 步**。红测 `rp-watch-auth.test.sh` 先红（CASE A 4 FAIL）后绿（`WATCH_AUTH_REGRESSION_FAIL=0`）；十套回归 `SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`（24 项 PASS）、就绪度 `all_15_step_dependencies_verified`。旧值守 pid 12074 已停，修复后值守 `WATCH START 2026-12-22 09:02:52 PST pid=45075`（句柄 `dyEALR`）常驻。详见 [PROJECT-GAP-INVENTORY-2026-12-22.md](PROJECT-GAP-INVENTORY-2026-12-22.md) §7（权威）。

## 2026-12-22 10:0x · 状态更新
**10:0x 状态更新（覆盖上文旧句柄/步数）**：真机实测仍被阻断，且已升级为设备侧直证 —— Tailscale peer `RT-AX82U-8FD0` `Online=False`、`LastSeen=2026-12-21T17:54:31.1Z`、发布 `192.168.50.1/32`；ddnsto 返回「设备连接未知原因已下线」。两次 `rp-live-probe.js`（17:53:36Z / 18:01:24Z）均 `DDNSTO 错误提示` 1256 B、`parityLoaded:false`、`/_api/` `AbortError`；`VERDICT: INCOMPLETE`（13 项全缺）。本轮新增 `rp-device-presence.py` + `rp-device-presence.test.sh`（18 项 PASS）把控制面状态写入值守日志，**十五套**回归 `SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`、就绪度 `all_16_step_dependencies_verified`，权威 gate `EXIT=0`/Node 135/135/配对包 `6144d3dc…`/2673220 不变。值守 `pid=91166` 与监督器 `pid=75163` 存活，凭据 env 就绪。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §12（权威）；现场恢复设备后 16 步链才能给出 `VERDICT: DELIVERY_READY`。

## 2026-12-22 10:1x · 状态更新
**10:1x 状态更新**：真机实测仍被目标设备断电阻断（Tailscale `Online=False`、ddnsto 503/1676、`VERDICT: INCOMPLETE` 13 项全缺）。本轮修恢复链 P0：第 0 步过滤 `#` 开头行导致读不到第 0a 步写回的 `#HttpOnly_` cookie（真实回执 `AUTH no-token-in-jar`），改为 Netscape 7 列解析 + 域校验；红测 6 FAIL → 绿测 8 项 PASS（真实 ego-browser 实测请求带 token）。十六套回归 `SUITE_FAILS=0`、集成 `INTEGRATION_FAILS=0`、就绪度 `all_16_step_dependencies_verified`、权威 gate `EXIT=0`/Node 135/135/`6144d3dc…` 2673220 不变。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §13（权威）。

## 2026-12-22 10:2x · 状态更新
**10:2x 状态更新**：真机实测仍被目标设备断电阻断（`DEVICE_OFFLINE`、ddnsto 503/1676、`VERDICT: INCOMPLETE` 13 项全缺）。本轮给出路由级排除证据：Tailscale 全 peer 中仅离线的 `rt-ax82u-8fd0` 发布 `192.168.50.1/32`，在线节点无子网路由，宿主机侧无备用路径。并审计 13 项字面证据的真实产出方（含 `UDP123_OK` 动态格式），新增 `rp-evidence-emitters.test.sh` 29 项 PASS；十七套回归、集成、就绪度、权威 gate（`EXIT=0`/Node 135/135/`6144d3dc…` 2673220 不变）全绿。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §14（权威）。

## 2026-12-22 10:2x · 状态更新
**10:2x 状态更新**：真机实测仍被目标设备断电阻断（`DEVICE_OFFLINE`、ddnsto 503/1676、10:26 新鲜 `DEVICE_REALTIME_PROBE` 1256B/parity=false/`AbortError`、`VERDICT: INCOMPLETE` 13 项全缺）。本轮修判定层 P0：`no_jump` 的 `"y": 200` 备选会被链第 9 步刷新前基线快照满足，跳顶回归也能 PASS；收紧为 `rp-final-e2e.js` 的 `"afterStatus": 200`。红测 2 FAIL → 绿测 14 PASS；十八套回归、集成、就绪度、权威 gate（`EXIT=0`/Node 135/135/`6144d3dc…` 2673220 不变）全绿。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §15（权威）。

## 2026-12-22 10:3x · 状态更新
**10:3x 状态更新**：真机实测仍被目标设备断电阻断（`DEVICE_OFFLINE`、ddnsto 503/1676、10:36 新鲜 `DEVICE_REALTIME_PROBE` 1256B/parity=false/`AbortError`、`VERDICT: INCOMPLETE` 13 项全缺）。本轮修第二个判定层 P0：`subs_refresh` 裸 `subs-refresh-` 备选可由点击前 `buttons` 数组满足，未点击/无 RPC 回执也 PASS；收紧为 `"clicked": true` + 成功回执（`observeCode` → `refreshed` 或 `来源已检查更新`）。§6/前文「`subs_refresh`（`subs-refresh-` / `refreshed`）」口径以 §16 为准。红测 6 FAIL → 绿测 17 PASS；十九套回归、集成、就绪度、权威 gate（`EXIT=0`/Node 135/135/`6144d3dc…` 2673220 不变）全绿。详见 `PROJECT-GAP-INVENTORY-2026-12-22.md` §16（权威）。
