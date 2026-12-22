# UI 对标实现收口（Figma → 本地，2026-12-21）

> 基线：`f26e4e3`。本轮把 [FIGMA-PARITY-REVIEW.md](FIGMA-PARITY-REVIEW.md) 第 6 节的 P0 落差落到本地实现，并保留此前已验证的「同 section 不跳动」行为。
> 权威口径：需求=用户原话（UI 对标 Figma、有缺口在 Figma 补齐、点击不跳），设计源=DSH 插件实操过的 Figma 文件 `nELfoiFKIoc7X8sO98kBVR`，工程=仓内代码 + `scripts/dev/verify`（Go 1.26.11）。

## 1 · 六页实现映射（P0 → 代码）

| 页 | Figma 信息层级 | 本地实现（本轮） | 诚实边界 |
| --- | --- | --- | --- |
| 网络总览 O | 当前出口 / 60 秒流量 / 最近切换 / 订阅用量 / 分流与隐私 | hero 显示观测出口（26px 薄荷字）+ 实时上下行；新增 `#trafficCard`、`#usageFacts`、`#switchList`，以及 `查看分流规则 →` / `隐私检查 →`；`#routerCard`、`#observeCard` 收进可展开摘要，避免页面被字段表撑高 | 用量/到期/最近同步无后端字段，显示「未采集」；事件只映射白名单 code |
| 订阅池 N | 候选范围 / 可用范围 / 节点表 / 检测 / 实际出口 | `候选范围` 来源卡（订阅节点数、自动优选标签、实际出口、宽带实测入口）；`可用范围` 表（来源 / 节点 / 连通性 / 延迟 / 近期变化 / 选择结果）；`检测池内延迟` 调 `observe_delay` | 只有 Observe.Health 有读数时填延迟，其余保持「未采集/未选择」；不再显示 `pool · select · home` 等内部串 |
| 订阅管理 S | 全部来源总表 / 用量 / 同步 / 所属池 / 协作说明 | 导航先出「全部来源」表（来源名称 / 可用·全部 / 本期用量 / 最近同步 / 所属池 / 详情），`＋ 添加订阅` 才进入既有编辑页；补「订阅之间如何协作？」「规则独立更新」 | 用量与最近同步后端未下发，显示「未采集」；可用数只在有观测节点时给出 |
| 分流规则 R | 规则组表 / 源标识 / 格式 / 匹配后 / 逐组操作 | `分流规则集` 表（顺序 / 规则组 / 源标识 / 格式 / 匹配后 / 操作），`从链接添加`、`检查规则更新`（`observe_refresh`）、`编辑分流规则`；底部本地规则顺序说明 | 格式在状态里没有字段，按 Figma 文案示例显示「域名 · MRS」；不假造逐条顺序 |
| 带宽实测 B | 测量路径与预算 / 预检 / 流量警告 / 结果 | `测量路径与预算`、`本次最多消耗`（预检大字）、`会占用订阅流量`、`当前读数`；保留 `带宽测速` 原动作 | 后端 `observe_measure` 不接受预算/档位参数，页面明确写「由控制器决定」，不伪造 32/256 MiB 档位 |
| 隐私检查 P | 需要终端复测 / 三类证据 / 怎样复测 | 深色结论横幅 + `查看分流规则`；`分别核对三类证据`（策略配置 已读取 / 实际命中 证据不足 / 终端复测 等待复测）；`怎样复测？` + `返回网络总览` | 仍坚持「无探针、待终端复测」；Figma `PV` 的「DNS 泄漏已通过 6/6」与当前能力矛盾，未采用 |

点击行为未回退：section 切换才 `scrollTo(0,0)`，同 section 的状态刷新保持 `scrollY`、不折叠面板；测试 `section changes scroll to top while same-section updates keep the position` 继续通过。

## 2 · 体积决策（必须记录的偏离）

`webs/Module_routepanel.asp` 有 **65536 B 硬预算**（`scripts/merlin/verify.py`）。基线页面 65499 B，仅余 37 B；把六页 UI 直接塞回内联脚本会涨到 76974 B，门禁必挂。

采用方案：把新增渲染逻辑拆到 **`scripts/merlin/center-parity.js`**，作为配对包内 `webs/Module_routepanel_parity.js` 安装；ASP 只保留薄封装与 CSP `script-src 'sha256-…' 'self'`。

- ASP 首轮实测 **65289 / 65536 B（余 247 B）**；补齐 Figma `EMPTY` 空态与 `.paritySteps/.parityNote` 样式后最终 **65491 / 65536 B（余 45 B）**，实机文件同尺寸。`center.js` 仍由 terser 5.51.4 `-c -m` 压缩，外部模块保持可读。
- 安装包新增一个 webs 文件；`installers()` 的 PAYLOAD/REMOVE 由文件清单自动覆盖，`verify.py` 的期望键与 `architecture/boundaries_test.go` 的 HEX-COVERAGE 白名单同步更新。
- 测试夹具改为同一 VM context 先跑外部模块、再跑内联脚本，保持「无网络、无真实路由器」的离线验证。
- 外部脚本只暴露 `window.RPParity` 的六个渲染函数；调用参数由内联闭包显式传入，不传密钥、不碰 IndexedDB、不新增网络出口。

## 3 · 证据

- **E1 / E3**：`scripts/dev/verify`（`golang:1.26.11`、挂载 linux-arm64 Node v22.23.4）`EXIT=0`；首轮 Node 131/131（`center.test.cjs` 62/62，本轮先写 6 条红测 → 实现后转绿），配对包 `6711d80f…` / 2672555 B；**最终** Node 134/134（`center.test.cjs` 65/65），配对包 `661f5dbee…` / 2672988 B。
- **E2 人工视觉**：本地 HTTPS/mock 不是设备验收，只用于看 DOM/CSS；六页 1440×952 截图见 `previews/local-parity-final-{overview,pool,subs,rules,bandwidth,privacy}.png`。规则页截图因捕获超时改用同一 DOM 的打印栅格化。
- **E4 复核**：逐页文本与控件由 6 条 `Figma parity:` 测试断言；旧测试里暴露内部字段的断言已改为「不得出现 `· select ·` / `规则集 · ads`」等负向断言。
- 本轮未改 Figma 画布；Figma 侧 gap-fill 的写入证据仍以 `FIGMA-PARITY-EVIDENCE.json` 为准。

## 4 · 真机部署与验收（2026-12-22，最终包 `661f5dbee…`）

> 完整回执见 [BUILD13-FINAL-DEVICE-E2E.md](../engineering/BUILD13-FINAL-DEVICE-E2E.md)。本节只收口 UI 相关结论。

- **外部 parity 脚本实机可达性已确认并关闭**：设备 `/koolshare/webs/Module_routepanel_parity.js` 12,781 B，SHA-256 `1a2244eb…b6806cc` 与仓内 `scripts/merlin/center-parity.js` 一致；页面 `<script src="/Module_routepanel_parity.js">` 成功加载 `window.RPParity`（六个渲染函数），CSP `script-src 'sha256-…' 'self'` 允许。无需回退为内联方案。
- **六页在有真实 Router 数据的路由模式下逐页复核**：标题、卡片层级、表格与按钮与 §1 映射一致；无 `· select ·` / `来源ID` 等内部字段在正文外露（详见 BUILD13 §3 对宽松正则误报的说明）。
- **Figma `EMPTY` 空态落地**：无 Router 配置时四页显示「还没有路由器配置」、三步引导、两颗 CTA 与适用范围说明；截图 `previews/device-final-empty-pool.png`、`previews/device-final-overview.png`。
- **点击不跳在最终包上回归**：`scrollY=200` 下状态刷新与点当前导航均保持 200；section 切换才滚顶。
- **带宽实测读数修复**：红测复现 `本次读数未知`（后端 `DownloadBPS` 为十进制字符串 `"0"`），修数值守卫后真机显示 `本次读数0 B/s`、note「带宽测速完成。」；`Code:"measured"` 回执不再被截成 `unknown`/`timeout`。
- **最终权威 gate**：`scripts/dev/verify` EXIT=0，Node 134/134（`center.test.cjs` 65/65）；ASP 实机 65,491 / 65,536 B；安装包 `661f5dbee…` / 2,672,988 B。

## 5 · 仍未解决（不在本轮范围）

1. Figma `PV` 与 `P` 的隐私结论冲突未定权威版本；本地继续采用可证实的 `P`。
2. 用量、到期、逐条规则顺序、测速档位在后端契约里没有字段，页面只能显示未采集/由控制器决定；若要真值需另立后端契约与测试。**「最近同步」不再属于此列**：`domain.CenterProvider.UpdatedMS` 已提供真实读数，2026-12-22 起订阅管理页与总览用量卡按该读数显示（见 [MC2-REVERSE-AND-GAP.md](../engineering/MC2-REVERSE-AND-GAP.md)），仅本地 gate 证据，真机复核待 ddnsto 通道恢复。
3. 2026-12-22 的 MC2 对标补齐包 `6144d3dc…`（Node 135/135、gate EXIT=0）只改外部 parity 脚本，ASP 内联页与 CSP hash 未变；设备侧尚未部署，不把 `661f5dbee…` 的真机结论外推到该包。
