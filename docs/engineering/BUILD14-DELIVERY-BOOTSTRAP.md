# 交付态自举与冷启动前置修复（2026-12-22）

> 设备：ASUS RT-AX82U V2 / 固件 `3004.388.10_2` / 软件中心 1.9.67 / ddnsto 远程管理地址。
> 代码基线：`580dd3d` 之后的本轮改动树；安装包 SHA-256 `dc16e6159947ec879eecc914a63a00fa156268a88dab1f92d42beab9098acee7`（2,672,954 B，md5 `d0ddcefdb4a5599a0f0029dfc6342fd5`）。
> 口径：结论只取设备侧回执、权威 gate 输出与宿主机直连探测；订阅地址、出口 IP、登录凭据不入库。

## 1 · 目标与起点

`/goal` 追加「最终交付整个系统可用」后，上一轮 [BUILD13-FINAL-DEVICE-E2E.md](BUILD13-FINAL-DEVICE-E2E.md) 的收口态是**验收后停止并现场还原**：`内核已停止 / 已配对 / 未接管`，`overcommit=2`、`nvram` 原值、规则全清。这是干净的验收态，不是用户可直接使用的交付态。本轮要把设备恢复到可用运行态，并补齐交付证据。

## 2 · 诊断：严格内存承诺下的冷启动自举死锁

在固件默认前置（`vm.overcommit_memory=2`）下：

1. 页面点「启动服务」，抓 `crypto.subtle.decrypt` 明文回执：`{"Code":"unknown","Known":false,...}`，`/_api/` 请求耗时 **15.4 s**，恰好撞上 `panelRequestBudget=15s`（`cmd/routepanel/center_linux.go`）。`unknown` 来自 `rpcPanel` 失败路径，不是产品状态。
2. 页面的一键修复按钮只在状态回执 `Code=engine_memory` / `network_conflict` 时出现（`center.js` 的 `prep` / `conflictfix`）。旧实现在 `router_start` 里**先** `holdCore(false)` 启动内核、失败后才由 `engineFailureCode()` 给出 `engine_memory`；这台设备在严格承诺下 `holdCore` 会阻塞到 RPC 预算耗尽，于是 actionable 引导永远到不了页面。
3. 连隐藏 `prep` 按钮触发的 `router_memory_fix` 也返回 `unknown`（该动作修完 overcommit 会立刻继续 `router_start`，同样被截断），回读 `/proc/sys/vm/overcommit_memory` 仍为 `2`：自举死锁成立。
4. 同一状态下 `/_api/` 的 `ks_tar_install.sh` 安装最终包被软件中心判为「插件安装包名：routepanel.tar.gz错误！」，是严格承诺下外部命令 fork 不稳的表现；把 overcommit 调回 1 后同名安装立即成功。

既有权威证据 [ARMv7-GO-FIPS-OVERCOMMIT.md](ARMv7-GO-FIPS-OVERCOMMIT.md) 已记载同一设备 `CommitLimit 254704 kB`、`Committed_AS 236–239 MB`、严格承诺下 Go 32-bit runtime 的 commit charge 会让「真实浏览器的一次 status 调用（rpc manager + 冷启动 panel）」OOM，第三层用 `center_env` overlay 去掉 512 MiB arena 预占后整机重启默认 sysctl 下页面才能直接读状态。本轮现象与该文档的「严格承诺下 RPC 链路余量只剩几 MB」一致；`dc16e615…` 的修复不是取代 overlay，而是避免 launch 阻塞把已有的 `engine_memory` 引导变成 `unknown`。

**代码层放大点**：`engine_memory` 是启动前置条件，不该等内核启动失败后才报告。

## 3 · 修复（红测先行）

- 红测 `TestRouterStartStrictMemorySkipsCoreLaunch`（`cmd/routepanel/router_linux_test.go`）：注入 `launchFn` 记录是否进入内核启动，断言 strict overcommit 下 `router_start` 返回 `engine_memory` 且**不调用** `launchFn`。首跑失败：`strict overcommit start entered core launch; on device the launch blocks until the RPC budget expires and the page only sees unknown`。
- 实现（`cmd/routepanel/panel_linux.go`，`case "router_start"` 在 `holdCore` 之前）：
  ```go
  if overcommitMemory() == "2" {
      return "engine_memory"
  }
  ```
  注释说明：RT-AX82U V2 在 overcommit=2 下 launch 本身会阻塞，等待它失败会把可操作的引导变成 `unknown`。`router_memory_fix` 把 overcommit 写成 1 后继续 `router_start`，因此不会误拦修复动作。
- 回归：`go test -tags=routepanel_center,routepanel_router -run '^(TestPanel|TestRouter)' ./cmd/routepanel` 通过；权威 gate `golang:1.26.11` + linux-arm64 Node v22.23.4 执行 `scripts/dev/verify` **EXIT=0**，Node **134/134**，`Paired edition … OK dc16e615… 2672954`。
- 构建：`python3 -B scripts/merlin/center.py` 产出与 gate 同摘要、同 md5 的 `dc16e615…`。页面/JS 未改，ASP 仍 65,491/65,536 B，设备 parity JS SHA `1a2244eb…b6806cc` 与仓内一致。

## 4 · 真机：交付态自举链（成功部分）

1. 诊断包 `echo 1 > /proc/sys/vm/overcommit_memory`（固件默认策略不持久，重启会恢复 2）：`BEFORE 2 / AFTER 1`，`Committed_AS 241392 kB < CommitLimit 254704 kB`。
2. 离线安装 `dc16e615…`：`RoutePanel 0.4.0 已安装…完成！离线安装插件成功`，安装包 md5 与构建一致；dbus `install=1 version=0.4.0`。
3. 诊断包把前置还原成固件默认（overcommit=2、nvram 原值、无进程、nat/mangle 0、NO_SET、NO_RULE159），用于验证新包能否靠页面按钮自举。
4. 恢复运行前置 overcommit=1 后重载页面，按**用户真实可点的按钮**走：
   - 初始：`内核已停止 / 已配对 / 启动服务 / liveTitle 路由器模式`。
   - 点「启动服务」→ note「路由器有冲突功能未关闭或状态未知（AiProtection / QoS / 流量分析 / 硬件加速）。没有改成直连。请关闭后重试。」，`conflictfix` 按钮出现（`network_conflict`）。
   - 点「关闭冲突功能并重试」（`router_conflict_fix`）→ `内核运行中 ↓0 B/s ↑0 B/s`、`路由器模式运行中`、`lan=已记录套用`、`exitName=sub:0`、note「已启动。尚未接线时不会改成直连。」
   - 解密回执序列 `working → working → …`，无 `unknown`，证明修复包在真机上完成了从固件默认 nvram 冲突状态到运行中的自举。

## 5 · 中断边界（不宣称完成）

为单独验证 §3 修复的「strict overcommit 但 center 存活」场景，我在运行态把 overcommit 改回 2；随后：

- `/Module_routepanel.asp` 请求挂起（7 s AbortError），`/_temp/soft_log.txt` 返回 **503 DDNSTO 错误提示**「您请求的地址的连接已断开」；`/_upload`、`/_api/` 同样 503，诊断包无法下发。
- 已加载页面内点「停止服务」也得到「结果未确认。请重新核对状态，避免重复提交。」，说明 RPC 通道断开而非产品状态变更。
- 宿主机 `curl -k https://<ddnsto 管理地址>/Module_routepanel.asp` 与 `/index.asp` 均 `HTTP=503`、返回同一 ddnsto 网关错误页，等待 10 s / 20 s / 45 s / 75 s / 90 s 后复测仍 503：是远程通道到设备后端断开，不是 ego-browser 上下文问题。
- 因此**新包上的六页 UI / 点击跳动 / 带宽测速 / 四链 TAP 复核未完成**，§3 修复特有场景的真机验证也停在通道断开处。按「产物变旧证据作废」口径，BUILD13 在 `661f5dbee…` 上的全链证据不能直接外推到 `dc16e615…`；本轮只能证明安装、页面自举到运行中、以及 gate 与红测。

## 6 · 恢复后待执行清单（下次接续）

远程通道恢复后，按序执行（脚本在 `/private/tmp/`，不入库；已备好 `rp-device-tools/rp-delivery-resume.js` 作为通道探测 + 页面自举的一键入口）：

1. 诊断包 `diag_delivery_overcommit1.sh` 把 overcommit 设回 1（若设备重启过，固件默认又是 2），再跑 `rp-delivery-resume.js` 确认页面可用。
2. 重载插件页 → 「重新核对状态」→ 必要时走 `conflictfix` / `prep` 一键修复 → 运行中。
3. `rp-final-e2e.js`（六页 / 点击 / 测速）、`rp-ui-check.js`、`rp-click-check.js`、`diag_final_tap.sh` 四链与计数器、`curl --proxy 127.0.0.1:28741` 代理取回。
4. 在 center 存活时把 overcommit 改回 2，停服务 → 启服务，确认快速返回 `engine_memory` 且 `prep` 出现，再点 `prep` 恢复运行中（§3 修复的设备侧验收）。
5. 保持运行态交付；停止/还原只作为验收动作，不再是最终状态。

## 7 · 交付使用入口（面向使用者）

- **访问**：在已登录的路由器管理页从软件中心进入 **RoutePanel**（`/Module_routepanel.asp`），使用受信任的 HTTPS 管理地址与已配对的常用浏览器；配对数据保存在该浏览器的网站数据中，重装保留原配对，其他浏览器需十分钟内首次配对（详见 [CENTER.md](CENTER.md)「从安装到使用」）。
- **启动**：点「启动服务」。若设备处于固件默认前置，页面会给出明确提示与**一键修复按钮**：`自动调整内存并重试`（`vm.overcommit_memory` 设为 1，重启后恢复固件值）与 `关闭冲突功能并重试`（关闭 AiProtection / QoS / 流量分析 / 硬件加速）。本轮 `dc16e615…` 已把严格内存承诺改成启动前的快速前置检查，避免提示被 RPC 预算截断成 `unknown`。
- **六页导航**：网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查；切换页面滚顶，同页刷新保持滚动位置，点当前页不跳。无路由器配置时显示 Figma `EMPTY` 帧设计的三步引导与两颗 CTA。
- **核对与测速**：「重新核对状态」只读；「带宽测速」为控制器固定窗口的只读读数，页面不提供档位切换，未知如实显示「未知 / 未采集」。
- **停止**：「停止服务」保留订阅与配置，不改成直连；现场还原（nvram / overcommit / 规则）只是验收动作，不是日常使用步骤。
- **已知边界**：不自动开机启动（重启后需在页面点启动）；真实 OS 终端、>2 终端并发、IPv6、DoH/DoT/WebRTC、长稳多时段吞吐、后端用量/到期/规则顺序/测速档位字段仍 UNKNOWN（见 [BUILD13](BUILD13-FINAL-DEVICE-E2E.md) §6 与 [DEVICE-A05-READINESS.md](DEVICE-A05-READINESS.md)）。
- **证据索引**：权威 gate 输出 `/private/tmp/rp-gate-committed-b2e4f74.log`（临时，不入库）；设备自举回执 `/private/tmp/rp-delivery-bootstrap2.json`；安装包 `/private/tmp/rp-device-delivery/routepanel.tar.gz`（`dc16e615…`）；代码提交 `b2e4f74`。
