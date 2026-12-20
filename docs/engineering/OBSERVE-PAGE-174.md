# #174 观测运维页面 — 实现与验证记录

**2026-12-19 UTC** · 分支 `feat/observe-page-174` · 基线 HEAD `83008923c3cd31cbfa831bfb76c46d4c247a7198` / tree `617ad2b74578c6bc9529201fa2b394ae093a7c14`

> 本文是 #174 的前端实现记录与独审输入。后端只读观测由 #173 提供（作者分支 `feat/observe-backend-173`，未合并）。本分支只改前端，不改后端、不碰 #173 文件。后端合并前为基于已定数据契约的并行实现，联调待 #173 合并后做。**未报合入通过，未走跨家族独审。**

## 依赖与契约来源

- 父任务 #161/#157，强依赖 #173。契约一手来源：`origin/feat/observe-backend-173` 的 `docs/engineering/CENTER.md`「运行观测」段、`internal/telemetry/domain/center.go`、`cmd/routepanel/panel_linux.go`、`cmd/routepanel/observe_linux.go`。
- `status` 视图在内核运行时带 `Observe`（`domain.CenterStatus`），有事件时带 `Events`（`domain.CenterEvent`）。动作经 `panelCommand` 的 `ObserveGroup`/`ObserveNode`/`ObserveProvider` 传入。
- 5 个白名单动作：`observe_delay`（`ObserveNode` 或 `ObserveProvider`）、`observe_refresh`（`ObserveProvider`）、`observe_select`（`ObserveGroup`+`ObserveNode`）、`observe_auto`（`ObserveGroup`）、`observe_measure`（无参，固定 unavailable）。
- 前端严格遵循：缺读数显示未知、不补 0；只渲染安全标签（来源:序号 / 来源 ID / 组 ID），不渲染原始节点名、URL、密钥；未知事件码不显示；动作参数只取安全标签；无外联、不放宽 CSP。

## 改动文件

| 文件 | 改动 |
|---|---|
| `scripts/merlin/center.html` | overview 区新增 `#observeCard`（运行观测）面板：`#observeState`、`#observeFacts`、`#observeEvents`、`#observeActions`。仅在内核运行时显示。 |
| `scripts/merlin/center.js` | 新增 `paintObserve(v)` 安全渲染观测数据与事件；5 个观测动作按钮按契约白名单参数调用；`render()` 识别观测结果码回总览；消息表补 `delay_ok`/`refreshed`/`selected`/`auto_ok`/`unavailable`/`rejected`。为守住 65536 B 预算，源码经 `terser 5.51.4 -c -m` 压缩（不改属性名，后端 JSON 键保留）。 |
| `scripts/merlin/center.test.cjs` | +4 项单测：安全标签渲染且不泄露原始名/URL、缺读数显示未知、动作只传白名单参数、停机时观测卡片隐藏。 |

**可读源码备份**：`/Volumes/data/Routing Project/.workbuddy-memory/center.js.readable`（SHA-256 `cfca1cb0aa29ced525a37f204b81015619afb1d0bd04bbaa60224f7e9c66c525`）。项目仓库内只保留压缩后的 `center.js`（体积硬约束），可读版存项目外供独审对照。

## 体积预算（硬约束 65536 B）

| 阶段 | 页面字节 | 配对包字节 |
|---|---|---|
| 基线 0.4.0（main） | 65497 | 2604709 |
| 加观测视图（未压缩） | 70385（超限） | 2606419 |
| 压缩后（本分支） | **58252** | **2603702** |

余量 7284 B。页面从仅余 39 B 变为余 7284 B，体积死结解除。

## 验证证据（E1–E4）

- **E1 编译/语法**：`node --check` PASS；`python3 -B scripts/merlin/center.py` 出包成功。
- **E2 手工**：未做（无真实设备/订阅，按 issue 约束不访问）。
- **E3 测试/gate**：`scripts/dev/verify` **EXIT=0**，Node **88/88**（原 84 + 新增 4），Go 全包 ok，ARM 四包指纹齐全。日志 `/tmp/routepanel-terser/verify-final.log`，SHA-256 `480f087074e8e95e622ea8f5d5d68150fe594c756dc0be4b5c05c116f87616a0`（临时路径，会话后失效）。
  - 配对包指纹 `e520478f408eebf3e5b2074863eba10c400340d5edf3ef4dc1580d7dad034090` / 2603702 B
  - Merlin `de1d78f7899b81cc4ae47106d80a1302a5bb01b4152298830e7875205debc68b` / 849902 B
  - Standalone `2b640c357fd98bdc551a0007d5b557b05b8b890a2b948a4aff8a6861d1e3b07f`
  - Cold `703e587e5a6fff044ca42812c40339c728d801100228e9d0f7edab9110980541` / 4194304 B
- **E4 复核/trace**：跨家族独审**待做**；本轮为作者自测，不充当 E4。

## 待办与边界

- 待 #173 合并后联调真实后端（本轮用 mock 数据验证前端）。
- 待跨家族独审（P0/P1=0 才可合入）。
- 带宽测速 `observe_measure` 当前固定 unavailable（契约规定，非缺陷）；真实测速属后续卡。
- 未碰真实路由器、订阅、SSH；未报兼容/发布通过。

---

**后续更新（2026-12-20 UTC，分支 `feat/observe-measure-isolated`）**：`observe_measure` 已补为受限只读窗口测速（回环 controller `/traffic` 两行累计计数 + 最新健康延迟；不产生外部流量），页面按 `Measure` 渲染速率/单位/来源/时间/失败与取消语义，契约与证据见 `docs/engineering/CENTER.md` 与 `docs/engineering/OBSERVE-MEASURE-ISOLATED.md`。上文 #174 当时的“固定 unavailable”描述保留为历史记录。
