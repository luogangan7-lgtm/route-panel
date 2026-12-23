# UI 对标实现收口（Figma → 本地，2026-12-21）

> 基线：`f26e4e3`。本轮把 [FIGMA-PARITY-REVIEW.md](FIGMA-PARITY-REVIEW.md) 第 6 节的 P0 落差落到本地实现，并保留此前已验证的「同 section 不跳动」行为。
> 权威口径：需求=用户原话（UI 对标 Figma、有缺口在 Figma 补齐、点击不跳），设计源=DSH 插件实操过的 Figma 文件 `nELfoiFKIoc7X8sO98kBVR`，工程=仓内代码 + `scripts/dev/verify`（Go 1.26.11）。

## 1 · 六页实现映射（P0 → 代码）

| 页 | Figma 信息层级 | 本地实现（本轮） | 诚实边界 |
| --- | --- | --- | --- |
| 网络总览 O | 当前出口 / 60 秒流量 / 最近切换 / 订阅用量 / 分流与隐私 | hero 显示观测出口（26px 薄荷字）+ 实时上下行；`#trafficChart` 用本页收到的速率画最近 60 秒，样本不足写「样本不足」；另有 `#usageFacts`、`#switchList`，以及 `查看分流规则 →` / `隐私检查 →`；`#routerCard`、`#observeCard` 收进可展开摘要，避免页面被字段表撑高 | 用量和到期无后端字段时显示「未采集」；最近同步有来源更新时间才写相对时间；事件只映射白名单 code |
| 使用节点 SU 77:389 | 只列当前订阅节点 / 当前出口 / 选用 / 自动优选 | 导航「使用节点」；只渲染当前订阅的观测节点；未测延迟写「未测」；没有同订阅 `url-test` 时 `开启这条订阅的自动优选` 调 `router_auto_enable`；已有优选池时 `选用` 若出口策略组不在手动池则先切回手动池再 `observe_select`，`自动优选` 调 `observe_auto` | 用量无字段时不在本页编造；其他订阅节点不进入列表。旧帧 N 6:5 不再是日常稿 |
| 订阅链接 SL 77:255 | 多链接保存 / 当前使用 / 使用这条 / 删除确认 | 列表显示已保存链接；`使用这条` 先确认再 `router_use_source`，把只使用当前订阅的池一起改到新订阅；删除先确认。切换确认帧 SX 77:525，删除确认帧 SDL 77:631 | 链接不回显；用量无字段写「用量未采集」。仍引用其他来源的池会在确认卡上点名，这次不改 |
| 分流规则 R | 规则组表 / 源标识 / 格式 / 匹配后 / 逐组操作 | `分流规则集` 表（顺序 / 规则组 / 源标识 / 格式 / 匹配后 / 操作），`从链接添加` 在本页填写名称、链接和去向后调 `router_rule_add` 预览，`检查规则更新`（`observe_refresh`）、`编辑分流规则`；底部本地规则顺序说明 | 从链接添加目前固定 `domain` + `text`。格式在状态里没有字段，表上仍按 Figma 文案示例显示「域名 · MRS」；不假造逐条顺序 |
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
- 页面样式不能内联：设备 CSP 会丢掉 `setAttribute("style")`。内联样式表又会把 ASP 顶过 65536 B，所以样式表单独安装。真机上 `Module_*.css` 即使文件在盘上也返回空的 `text/css`，`/res/softcenter.css` 和插件图标 `/res/icon-routepanel.png` 能正常读出。样式表因此安装为 `res/routepanel.css`，页面引用 `/res/routepanel.css`，CSP 保持 `style-src 'self'`。总览流量条要接受十进制字符串速率；「节点延迟」显示当前出口的观测延迟，和 Figma 总览一致。活跃连接没有刻度，不画空进度条。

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

## 6 · 实现↔Figma 帧↔证据映射与剩余设计未决项（2026-12-22 复核）

本表把 §1 的六页实现、Figma 帧、`window.RPParity` 渲染函数、仓内测试与截图证据串成一条可复核链；设计源为 `docs/design/FIGMA-PARITY-EVIDENCE.json`（fileKey `nELfoiFKIoc7X8sO98kBVR`，写入后 92 顶层节点），代码源为本仓 `scripts/merlin/center-parity.js` 与 `scripts/merlin/center.test.cjs`。

| 六页导航 | Figma 主帧 | 本地渲染函数 | 仓内 `Figma parity:` 用例 | 真机证据 |
| --- | --- | --- | --- | --- |
| `home` 网络总览 | `O · 网络总览` 5:2 | `RPParity.overview(c)`（`#trafficFacts`/`#usageFacts`/`#switchList`/`#exitName`） | 网络总览 adds usage, switch history and cross-page links | `661f5dbee…` 已复核；`6144d3dc…` 待通道恢复 |
| `pool` 使用节点 | `SU · 使用节点` 77:389 | `RPParity.pool(c)`（只列当前订阅节点 / `node-pick-<i>` / `poolAuto`） | 使用节点 lists only current-subscription nodes and keeps unmeasured delay honest | 本地测试覆盖开启自动优选与手选切回手动池；真机结果以本轮核对为准 |
| `subs` 订阅管理 | `SL · 订阅链接` 77:255 | `RPParity.subs(c)`（当前使用 / 使用这条 / 删除确认 / `subs-refresh-<i>`） | 订阅管理 shows real sync reading and a per-source update action；switching the current subscription asks before router_use_source | 切换确认 `SX` 77:525，删除确认 `SDL` 77:631 |
| `rules` 分流规则 | `R · 分流规则` 7:509 | `RPParity.rules(c)`（分流规则集表 / `rulesAdd` / `ruleImport`） | 分流规则 presents a rule-set table with update and edit actions | 从链接添加走本页预览，不进入空白编辑器 |
| `bandwidth` 带宽实测 | `B · 带宽实测` 8:62 | `RPParity.bandwidth(c)`（测量路径与预算 / 本次最多消耗 / `bandMeasure`） | 带宽实测 shows the measured reading…；shows a zero reading…；explains path, budget and traffic cost | 同上；`本次读数0 B/s` 已在旧包真机回归 |
| `navPrivacy` 隐私检查 | `P · 隐私检查` 20:640 | `RPParity.privacy(c)`（三类证据分层 / 怎样复测） | 隐私检查 shows three evidence layers and terminal retest | 同上 |

补帧与本地状态的对应：`EF · 启动失败 · 内核准备失败` 69:532 ↔ `center.js` `k.engine_failed`；`WAIT · 首次准备内核` 69:585 ↔ `working` 分支；`EMPTY · 尚无路由器配置` 69:733 ↔ `RPParity.empty(c)`（`emptyRoute`/`emptySubs` 两颗 CTA、三步引导、适用范围说明），该帧已在旧包真机截图 `previews/device-final-empty-pool.png` 复核一致。Figma 与本地逐页截图索引见 FIGMA-PARITY-EVIDENCE.json 的 `mainPages` / `addedFrames` / `extraLocalStates` 及 [FIGMA-PARITY-REVIEW.md](FIGMA-PARITY-REVIEW.md) §5。

**Figma 侧仍未决（报告 §6 第 3–6 项，属设计 owner 决策，本轮不擅改画布）**：
1. `PV · 隐私检查` 59:251（DNS 泄漏「已通过 6/6」）与 `P · 隐私检查` 20:640（待终端复测）结论冲突；本地按可证实原则采用 `P`，需 Figma owner 明确弃用或标注 `PV`。
2. 旧 `PRM/PRC/PV/SM` 帧的纯文字侧栏 / 品牌方标与主六帧带图标侧栏不一致（新 `EF` 沿用旧风格，`WAIT/EMPTY` 用主帧风格），建议统一。
3. Figma 有「演示数据」、本地无；Figma 无「重新核对状态」而本地六页右下常驻；两者与本地侧栏 footer 文案需统一口径。
4. `EF` 的解释文案、`EMPTY` 的 CTA/步骤为补帧时的设计建议；`EMPTY` 已落到代码，`EF` 解释文案尚未在代码落实。

**本轮 Figma 通路核查（2026-12-22 07:5x PST）**：DSH 本地服务 `127.0.0.1:58067` 与凭据 `~/.dsh/.credentials.yaml` 的 `client-remote-connection/browser-session` secret 仍可用（沿用历史 `dsh_auth.js` 签发 cookie 后 API 返回 404 而非 401），Figma 插件写入需经 DSH web 任务投递；但上述 4 项是「定权威版本/统一设计口径」的决策项，不是缺帧，且 [FIGMA-PARITY-REVIEW.md](FIGMA-PARITY-REVIEW.md) §2.6 明确「建议 Figma owner 明确弃用或标注 PV；本轮不擅自删除该帧」，故本轮**不新增/不改 Figma 画布**，只登记为待授权设计项。用户目标「有缺口需在 Figma 补齐」在缺帧层面已由 69:532/69:585/69:733 完成（见报告 §3、§8）。

## 7 · 当前 HEAD 的真实浏览器渲染直证（2026-12-22 08:3x PST）

此前 UI 证据分两类：仓内 Node 单测（源码级）与旧包 `661f5dbee…` 的真机截图（设备级）。本轮补上**中间层**：用当前 HEAD 的 `center.html`/`center.css`/`center.js`/`center-parity.js` 现场重建本地预览（mock `/_api/` 配对后端，无设备接触），在真实 ego-browser 浏览器里渲染并采集。预览内 `Module_routepanel_parity.js` 的 SHA256 为 `2e1d5273732b378025447f7d7a9bc00722fa26aac0b1bcf72120fe0a6ded7716`，与交付包 `6144d3dc…` 内该文件及判定器 `parity_sha` token **逐字节一致**，所以本轮验证的就是待部署的同一份 parity 代码。

- **六页**：`window.RPParity` 6 个函数加载；`home/pool/subs/rules/bandwidth/navPrivacy` 均渲染出各自标题、卡片、按钮与 `aria-current`，六页标题互异，`hasInternalJargon` 全为 false，CSP meta 存在。`subs` 页 HTTP 来源出现「检查更新」按钮（MC2 补齐项），`home` 有「最近 60 秒 / 家庭订阅用量」卡。
- **点击不跳**：同 section 状态刷新 `before/mid/after` 均为 `scrollY=200`；**真·当前导航点击**（先切到 `home`，滚到 200，再点 `home`）保持 200 且 `window.scrollTo` 被 spy 记录为**零次调用**——这是「整个控制页面点击总是会跳」的直接反证。跨 section 切换按设计才 `scrollTo(0,0)`（如 `pool` 的 `after=0`），不属缺陷。
- **EMPTY 空态**：把 fixture 改为 `Revision=1` 且无 `Router` 后，`pool/subs/rules/navPrivacy` 四页均出现「还没有路由器配置」、三步引导（`1 添加来源 / 2 建立节点池 / 3 核对当前出口`）、两颗 CTA（编辑路由配置 / 管理订阅）与适用范围说明，与 Figma `EMPTY 69:733` 一致。
- **视觉证据**：六页真实浏览器截图 `head-ui-<id>.png`（本地工具目录，非仓内产物）；抽查 `head-ui-home.png` / `head-ui-subs.png` 与 Figma 主帧版式（带图标侧栏、深蓝主卡、卡栅格）一致。
- **可重复回归**：`rp-local-ui.test.sh`（重建预览 → 跑 `rp-local-ui-verify.js` / `rp-local-ui-edge.js` → `rp-local-ui-assert.py` 15 项断言 + 去掉一页的负控），`LOCAL_UI_TEST_FAILS=0`；本地回归由八套增至**九套**。

**新登记 P2 措辞不一致（本轮不代码）**：`empty()` 的适用范围说明与 Figma `EMPTY 69:733` 都写「同一空态也适用于 分流规则、带宽实测、隐私检查 页」，但 `RPParity.bandwidth(c)` 从不调用 `empty()`；无 `Router` 且无 `Observe` 时它显示测量路径/预算/当前读数四张卡，并在「当前读数」里给出「内核未运行或暂无观测读数」（已真实浏览器复核），与 `local-empty-no-router.png` 口径一致。即**带宽实测有专属空态呈现，共用空态说明中的「带宽实测」不准确**。这是设计文案/口径问题，不是功能缺陷；且改 `center-parity.js` 会改变 parity SHA、作废交付包 `6144d3dc…` 的 gate/就绪度/判定 token 全部证据，故按「只改范围内、越界记画布不修」登记为 Figma owner + 文案决策项，与 §6 第 3–6 项并列，待授权后统一处理。
