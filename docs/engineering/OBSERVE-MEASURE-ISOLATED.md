# 观测带宽测速隔离闭环（observe_measure）— 实现与验证记录

**2026-12-20 UTC** · 分支 `feat/observe-measure-isolated` · 基线 `84b583d`（main）· 归属 #161（#173/#174 后续）

> 本轮把 `observe_measure` 从恒 `unavailable` 的占位补成受限只读测速闭环：只在回环 controller 的 `/traffic` 流上读取两行累计计数，得出下载字节/秒窗口，并附带最新已观测健康延迟。**不打开外联连接、不产生外部流量、不改转发**；真实路径主动带宽实测仍属 L3 授权项（见末尾 WAITING_APPROVAL）。

## 契约与语义（权威：`docs/engineering/CENTER.md`「运行观测」）

- 动作仍为白名单无参 `observe_measure`；未过期预览存在时只读测速仍允许（不清除预览、不进单任务队列、不改 `Operation`）。
- 适配器 `CenterAct` 的 `measure` 分支：先以 400 ms 预算读取一次只读快照拿到最新健康延迟，再在 2 s 预算内对回环 `127.0.0.1:28742` 的 `/traffic` NDJSON 流读取最多两行（单行 ≤1024 B，总计 ≤4096 B）：
  - `Bytes = downTotal₂ − downTotal₁`（必须单调不减，否则 `invalid`）；`Millis` 为两行实测时钟差（1–60000）；
  - `DownloadBPS = Bytes×1000/Millis`（整数）；`Source` 固定 `"controller"`；`DelayMS` 取已观测健康项中 `CheckedMS` 最新者，缺失/超范围省略，不补造；
  - 成功：`CenterResult{Code:"ok", Measure:&{State:observed,...}}`；面板映射为 `Code:"measured"`。
  - 失败：`timeout`/`invalid`/`too_large`/`denied`/`http_status` 透传；连接断开等归 `unavailable`；取消归 `unavailable` 且在 `Measure.Reason` 保留 `canceled`；所有失败 `Measure` 的数值字段保持零值。
  - 并发保护与 `Center` 一致：已有采集在进行时返回 `unavailable/busy`，不阻塞状态读取。
- 事件：成功记 `measure`，失败记 `fail`，取消不记；`KnownEvent` 新增 `measure`。
- 前端：观测卡片在响应带 `Measure` 时显示「带宽测速」（含单位 B/s/KiB/s/MiB/s）、「测速窗口」（毫秒 · 字节 · 来源 `controller`→控制器流量计数 · 本地时间）、可选「测速时延迟」；失败/取消显示「未知（已取消/超时/暂不可用/被拒绝/…）」，不补 0、不显示速率；事件码 `measure` 显示「测速」。

## 改动文件

| 文件 | 改动 |
|---|---|
| `internal/telemetry/domain/center.go` | 新增 `Measure`、`Measured`、`MeasureFailure`、`MeasureSource`；`CenterResult.Measure`；`KnownEvent("measure")`；`EventCode("observe_measure","measured")→"measure"`；失败经既有 `observe_` 前缀映射记 `fail`；`NotMeasured()` 保留为未实现的主动测速 seam |
| `internal/telemetry/adapters/mihomo/center.go` | `CenterAct` 的 `measure` 改走 `measure(ctx)`：回环 `/traffic` 两行窗口 + 最新健康延迟 + 失败分类；`trafficWindow`/`latestDelay`/`measureFail`/`measureCode` |
| `cmd/routepanel/observe_linux.go` | `observeAct` 允许 measure 在有预览草稿时只读执行（预算 3000 ms），把 `Measure` 写入响应；`observeCode("measure","ok")→"measured"`，取消归 `unavailable` |
| `cmd/routepanel/panel_linux.go` | `panelView` 增加 `Measure *domain.Measure` |
| `internal/telemetry/domain/center_test.go` | 更新事件码断言；新增 `TestMeasuredBounds`（合法/零流量/越界延迟裁剪/参数非法/失败态零值） |
| `internal/telemetry/adapters/mihomo/center_test.go` | `TestCenterActions` 断言 measure 仅访问回环白名单路径并核对窗口数值；新增 `TestCenterMeasureFailures`（流提前结束、坏第二行、计数回退、缺 totals、超长行、取消） |
| `cmd/routepanel/observe_linux_test.go` | 更新 `TestPanelObserve`（measure 调用控制器、返回 measured、预览保留、不泄露）；新增 `TestPanelObserveMeasureFailure`（取消/超时/无效不伪造） |
| `scripts/merlin/center.js` | 消息表 `measured`/`timeout`/`invalid`；事件码 `measure:"测速"`；观测卡片绘制测速速率/窗口/来源/时间/延迟与失败原因；观测结果码分支加入 `measured`/`timeout`/`invalid` |
| `scripts/merlin/center.test.cjs` | 新增 4 项异步单测：测速单位/来源/时间/窗口；失败与取消未知不伪造；不完整窗口不补齐；事件测速标注且未知码隐藏 |
| `docs/engineering/CENTER.md`、`OBSERVE-PAGE-174.md`、`TRAFFIC-TAKEOVER-VERIFICATION.md`、`DEVICE-A05-READINESS.md` | 同步契约与窗口/授权边界 |

## 验证证据（E1–E4）

- **E1 编译/lint**：`gofmt -l` 空；`go vet ./...`、`go vet -tags=routepanel_center ./cmd/routepanel`、`go vet -tags=routepanel_center,routepanel_router ./cmd/routepanel`（GOOS=linux）均 PASS；`node --check scripts/merlin/center.js` PASS；`python3 -B scripts/merlin/verify.py` PASS。
- **E2 手工**：未实机/未真实订阅（边界约束）；本地以合成 controller 流与 Node DOM 夹具验证；无 Chrome/Playwright，不做真实浏览器 E2E。
- **E3 测试/gate**：
  - `scripts/dev/verify` **EXIT=0**（本机 darwin；日志 `/tmp/routepanel-verify.log`，SHA-256 `da838cdc0dc9275c143b30a5c8e4d9520d634170db42e3d1879344b753cf813e`）：`go test ./...` 全包 ok；Node **92/92**（`center.test.cjs` 32/32，含新增 4 项）；配对包 `0fb6cc187733fd33068760a4d0defc947b34943a4d18c794d8e380ebe3a00010` / 2648287 B；Merlin ARM包 `a97c8ffed280611cf1d323680949120477c3a1982a8c5fec237a572a13d448603`（见 verify 输出）；
  - 页面体积 **59416 B / 65536 B**，余量 6120 B（`center.page()` 实测）；
  - Linux（离线容器，`--network none`，GOOS=linux/amd64 交叉编译静态测试二进制）：`TestPanel*` **15/15 PASS**；`TestPanel|TestRouter` **34/34 PASS**（含新增 `TestPanelObserveMeasureFailure`）。
- **E4 复核/trace**：作者自测 + 本地门禁 + 两轮 CI 回执（见下节）；跨家族独立复核（E4）仍待另一模型/评审者完成，作者自测不充当 E4。

## CI 回执（GitHub Actions，三 job）

- PR #183（head `1395946`）run `50607832403`：`verify` SUCCESS（Node **92/92** pass，fail 0；配对包 `0fb6cc187733fd33068760a4d0defc947b34943a4d18c794d8e380ebe3a00010` / 2648287 B）、`takeover (real kernel, isolated)` SUCCESS（`RULES_APPLIED=29`、`FORWARDER_READY=1`、`TPROXY_COUNTER_PKTS=1`、`REDIRECT_COUNTER_PKTS=1`、`TAKEOVER_RESULT=PASS` 四条链真实内核收发包）、`armv7 panel (offline QEMU)` SUCCESS（`ARMV7_CENTER_RESULT=PASS (15 tests)`、`ARMV7_BOTH_RESULT=PASS (34 tests)`）。
- 合并提交：squash 至 main `f3187357be21e24ba1a990a8fa642d068e8cb7fe`（tree `7248a5e73b3ee51b22eafa42d4667c46fb8dc441`）。
- main run `50608072476`：`verify` / `takeover (real kernel, isolated)` / `armv7 panel (offline QEMU)` 三 job 全 SUCCESS，日志含同一组 `TAKEOVER_RESULT=PASS`、`ARMV7_*_RESULT=PASS`、Node 92/92 与配对包指纹。
- 判定口径：takeover job 以真实内核 + veth/netns + iptables/ipset + 四链客户端应答/计数器判定「是否接管流量」，任一链失败即 job 失败；本轮改动未触及规则生成，仅扩展只读观测与面板，CI 仍以该硬判定验收。

## 体积预算（硬约束 65536 B）

| 阶段 | 页面字节 |
|---|---|
| 基线 main（#174 后） | 58252 |
| 本轮（新增测速渲染与消息） | **59416**（余 6120） |

## 局限与 WAITING_APPROVAL（未越 L3 红线）

1. **真实路径主动带宽实测（#161 原文要求）— WAITING_APPROVAL**：本轮的 `observe_measure` 只测 controller 自身流量计数窗口，不发起主动下载、不验证真实链路带宽或与延迟的区分度；需要真实设备/真实订阅/现网流量，属 L3 授权红线，未执行。授权后需另行设计固定目标/白名单、限时限字节、可取消的真机主动测速并留回执。
2. **A05/#85 实机项 — WAITING_APPROVAL**：见 `DEVICE-A05-READINESS.md` 未勾选项（真实存储、开机事件、现网切换、#28 恢复演练等）。
3. **ARMv7 隔离端到端场景 — 部分**：离线容器面板测试（15/34 项）由本机与 CI 覆盖；`#85` 清单中的真机/全链路端到端场景需设备授权。
4. **真实浏览器 E2E — 未做**：本机无 Chrome/Playwright，以 `node:test` 异步单测与自建 DOM 夹具替代；不声称浏览器 E2E 通过。
5. **跨家族独审（E4）— 待做**：本轮为同模型实现 + 自测。
6. **主方事项**：仓库免费 plan 无 branch protection（API 403），CI 门禁可见但非合并前强制；若需强制由主方在付费 plan 配置。
