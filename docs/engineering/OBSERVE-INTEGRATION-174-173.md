# #174 前端 × #173 后端 联调验证记录

日期：2026-12-19
代码基准：
- 前端：`feat/observe-page-174` @ `c9cd1f5a5db771a88c63dabbfdddc9978f710ae5`（PR #177 head）
- 后端：`feat/observe-backend-173` @ `99bdd76365661a0edadd92cc410ac686c96898e6`（单提交，CI run 49959238139 success，未合并、无 PR）
- 合并树：`f4705d1fc7bf3424da11019c9d848984f6b99686`（临时 worktree，`git merge --no-edit` 无冲突）

## 目的

PR #177 的前端观测面板此前用 mock 数据验证（后端 #173 尚未合并）。本记录在**临时 worktree 里把 #173 真实后端与 #174 前端合并**，验证两者在真实契约下共存、门禁全绿、页面预算合规——消除「mock 与真实后端不一致」的最大不确定性。全程本地，未碰真实路由器/订阅/SSH。

## 契约字段比对（前端消费 vs 后端 CenterStatus）

后端 `internal/telemetry/domain/center.go` 定义 `CenterStatus`，前端 `paintObserve()` 消费字段逐一对齐：

| 前端消费 | 后端字段 | 类型 | 一致性 |
|---|---|---|---|
| `o.Version` | `Version` | string omitempty | ✓（后端下发 `v1.19.35`，前端白名单 `v1.19.35` 并显示 `Mihomo v1.19.35`；2026-12-20 修正） |
| `o.PID` | `PID` | int | ✓ |
| `o.Mode.Value` | `Mode *CenterField` | object | ✓（模式真值在 `Value`，`State` 仅 observed/unknown/unavailable；2026-12-20 修正） |
| `o.Traffic.UploadBPS/DownloadBPS` | `uint64 json:",string"` | 字符串数字 | ✓（前端 `obsRate` 校验 `/^\d+$/` 后 `Number()`） |
| `o.Connections.Total` | `*int` | 可空 | ✓（前端 `obsCount` 对 null 显示未知） |
| `o.Groups.Items[].ID/Kind/Now/NowState` | `CenterGroup` | object | ✓ |
| `o.Providers.Items[].ID/Vehicle/Status/Health[].ID/DelayMS` | `CenterProvider` | object | ✓（`DelayMS *int` 可空，前端校验整数范围） |
| `o.Exit.Group/Now/Kind` | `CenterExit` | object | ✓ |
| `v.Events[].Code` | `CenterEvent.Code` | string | ✓（前端固定码映射，未知码过滤） |

动作参数 `ObserveGroup/ObserveNode/ObserveProvider` 与后端 `panelCommand` 字段一致；错误码走固定文案表。

## 验证结果（合并树 f4705d1）

- **合并**：`git merge --no-edit origin/feat/observe-backend-173` → 无冲突，11 文件 +2179/-27 行。
- **完整 verify**：`scripts/dev/verify` **EXIT=0**。
  - Node 单测 **88/88**（原 84 + #174 新增 4）。
  - Go 全包 ok，含新增 `internal/telemetry/adapters/mihomo`（1.812s）、`internal/telemetry/domain`、新观察后端 `cmd/routepanel/observe_linux_test.go`。
  - 页面 CSP 保持（ok 48）、dashboard 观察细节（ok 9/10）等断言通过。
  - 配对版包指纹 `d1624bad1f6df28e7c5a72b8c51ac801e3ad402d04836c634f23cdeb139c43b1` / 2643082 B。
- **出包实测**：`python3 -B scripts/merlin/center.py` 生成包 SHA-256 `d1624bad…` / 2643082 B，与 verify 一致。
- **页面预算**：最终 `webs/Module_routepanel.asp` = **58252 / 65536 B（余 7284 B）**，观测面板 DOM（`observeCard`/`observeState`/`observeFacts`/`observeActions`）完整存在。
- **证据日志**：`/tmp/routepanel-terser/verify-merged.log` SHA-256 `59e790870dfa76654fa84fc745597ec8182dc2c1bf89371f6e3e342f26698d6d`（临时目录，会话后失效）。

## 结论与边界

- 前后端契约**真实对齐**，合并树门禁全绿，#174 的 mock 验证结论在真实后端下成立。
- 合并后包指纹与 PR #177 单独前端的包指纹不同（前端单独 `e520478f…`/2603702 B，合并后 `d1624bad…`/2643082 B），这是叠加后端代码的预期变化，不是回归。
- **E4 独立复审（2026-12-20）已执行**：复审发现前端 `paintObserve` 三处契约错配——`Mode.State` 被当作模式值（真值在 `Mode.Value`，`State` 是 observed/unknown/unavailable）、`Version` 白名单写 `"Mihomo v1.19.35"` 而后端下发 `"v1.19.35"`、`"busy"` 被当作 State（实为 Reason）。此前测试夹具照抄了错误契约，所以 88/88 全绿却掩盖了真值恒显示「未知」。已修：夹具改为后端真实值、先红后绿新增「模式 rule」断言、`center.js` 改为取 `Mode.Value`/白名单 `v1.19.35` 显示时加 `Mihomo `/busy 兼容 State+Reason；`node --test` 28/28、`scripts/dev/verify` EXIT=0，配对包指纹 `c1f7914078f7e345a09f0f1870203866dd8440aca318af41f8a53f0cad4d3e79`/2603710 B，页面 58274/65536 B。
- **未做**：E2 手工实机（issue 约束，不碰真实设备）；联调与复审仅在隔离构建层，未接真实 Mihomo 进程/网关。本次复审属同模型独立复核，跨家族独审仍待主派。
- 本验证早期为临时 worktree 只读取证；2026-12-20 的契约修复已直接落在 `feat/observe-page-174` 分支。
