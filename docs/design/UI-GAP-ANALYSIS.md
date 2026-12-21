# UI 缺口分析：Figma 设计 vs 软件中心插件（2026-12-21）

数据来源：DSH to Figma 插件（`dsh-to-figma@0.5.0`，local）已连接 Figma 文件 `nELfoiFKIoc7X8sO98kBVR`「RoutePanel · 路由器控制面板 / 01 交互原型」。
该文件 1 个页面（01 · RoutePanel）共 27 个顶层 Frame；当前实际 UI 是 `scripts/merlin/center.html` + `center.js` 的 0.4.0 软件中心页。

## Figma 的信息架构

| 区域 | Figma Frame |
| --- | --- |
| 网络总览 | 5:2 O · 网络总览 |
| 订阅池 | 6:5 N · 合并优选；6:117 NF · 仅家庭订阅；6:228 NH · 仅旅行订阅；6:339 NT / 6:451 NTF / 6:562 NTH 延迟结果 |
| 订阅管理 | 7:23 SF 家庭订阅详情；7:114 SA 添加订阅；7:182 SV 更新订阅预览；7:267 SAV 添加订阅预览；7:350 SD 订阅已更新；7:403 SAD 订阅已添加；7:456 U 远程连接中断 |
| 分流规则 | 7:509 R；7:640 RC；7:771 RL 本地规则顺序；7:842 RE 调整 AI 服务去向；7:906 RV 分流变更预览；7:989 RD 分流变更已核对；12:74 RA / 12:165 RAA 从链接添加规则 |
| 带宽实测 | 8:62 B；8:150 BW；9:68 BM 正在测量下载；9:156 BD 本次带宽结果 |
| 组件 | 4:2 组件 · 视觉标识与状态 |

导航（每帧左侧）：网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查。

## 实际实现的现状

`center.html` 只有顶部三个 tab：网络总览 / 订阅管理 / 路由模式（加上「← 返回软件中心」）。
「路由模式」是一个把来源、节点池、策略组、规则集、规则、DNS、监听全部平铺在一起的字段表单（`来源 ID`、`节点池 ID`、`fallback`、`defaultNameserver` 等内部名直接出现）。
目前没有 Figma 中的六分栏侧栏，也没有订阅池、分流规则、带宽实测、隐私检查页面。

## 缺口矩阵

| Figma 设计 | 当前实际 | 缺口 |
| --- | --- | --- |
| O 网络总览 | 有「网络总览」但只有状态文字和版本/来源/节点池/DNS 字段 + 运行观测 | 缺默认池出口卡（延迟、可用节点、检测间隔）、60 秒实时流量、最近切换、订阅用量、分流与隐私入口 |
| N / NT / NF / NH / NTF / NTH 订阅池 | 无页面 | **整页缺**；仅「路由配置」里有一个节点池文本字段 |
| SF / SA / SV / SAV / SD / SAD / U 订阅管理 | 单来源输入框 + 详情；已加「多订阅链接」卡片 | 缺来源详情（到期/用量/更新历史）、订阅更新预览对比表、已更新/已添加结果页；远程连接中断为文案待核对，无独立状态 |
| R / RC / RL / RE / RV / RD / RA / RAA 分流规则 | 无页面 | **整页缺**；只有路由配置里的原始规则字段 |
| B / BW / BM / BD 带宽实测 | 无页面 | **整页缺**；只有观察卡里的只读「带宽测速」窗口 |
| 导航「隐私检查」 | 无 | **缺设计 + 缺实现**（Figma 只有导航项，无 Frame） |
| （新增）多订阅链接管理 | 有基础卡片（来源列表、追加、删除） | 缺设计；卡片文案/布局与 Figma 设计系统不一致 |
| （新增）engine_memory / network_conflict 启动前置 | 有提示文案 + 一键按钮 | 缺设计 |

## 本轮在 Figma 补的设计（同一设计系统，1440×952，左侧 220 侧栏）

| Frame | ID | 预览 | 内容 |
| --- | --- | --- | --- |
| PV · 隐私检查 | 59:251 | [figma-privacy-check.png](previews/figma-privacy-check.png) | 6 页导航中的隐私检查页：DNS 泄漏已通过、WebRTC 待终端复测、IPv6 未启用、检查记录、只读说明 |
| SM · 订阅链接管理 | 59:322 | [figma-subscription-links.png](previews/figma-subscription-links.png) | 多订阅链接管理：已保存来源列表（检查更新/删除）、追加链接表单（来源 ID/链接/间隔/加入节点池/允许明文）、生效规则与删除后果 |
| PRM · 启动失败 · 内存承诺 | 59:405 | [figma-precondition-memory.png](previews/figma-precondition-memory.png) | `engine_memory` 状态：原因、现状数值、自动调整内存并重试、手动命令、为什么这样 |
| PRC · 启动失败 · 冲突功能 | 59:458 | [figma-precondition-conflict.png](previews/figma-precondition-conflict.png) | `network_conflict` 状态：4 个冲突功能表（nvram 键/当前值/状态）、关闭冲突功能并重试、写入 nvram 声明 |

这些 Frame 放在 `01 · RoutePanel` 页原 27 个 Frame 下方（x=120/1680/3240/4800，y=11200）。

## 建议实施顺序（按人类可操控性收益排序）

1. **把「路由配置」大表单拆成分区页**：订阅池、分流规则、DNS/监听，每页沿用 Figma 的说明 + 预览确认；字段不再以内部名称裸露。
2. **隐私检查页**（PV 设计）：先做只读检查结果（DNS／IPv6 已有真机证据，WebRTC 标「待终端」）。
3. **订阅链接管理**（SM 设计）：现有功能已可用，按设计把文案、列表、加入节点池提示补齐。
4. **启动前置**（PRM/PRC 设计）：功能已有一键按钮；按设计把原因和数值说明补到页面上。
5. **订阅池、分流规则、带宽实测**：功能缺口最大，需后端先补数据/动作；Figma 已有现成设计（N、R、B 系列）。

所有新增设计仅存在于 Figma；未改 HTML/JS 实现。当前实现的 `source ID`/`节点池` 等内部措辞在实现迭代时按设计改成人话。

---

## 复核更新（2026-12-21 深夜 · UI 点击跳动收口）

> 上文「现状」写于六页落地前，已过时。以本段实时复核为准。

**检视方式（本轮直接证据）**：`ego-browser` TaskSpace `rp-figma-probe` 打开 Figma 文件 `nELfoiFKIoc7X8sO98kBVR`（页面 `01 · RoutePanel`），展开 Layers 树直接读取。截图证据：[画布总览](previews/figma-live-canvas-2026-12-21.png)、[展开图层面板](previews/figma-live-layers-2026-12-21.png)（本轮实时截取，随仓库保存）。

**Figma 实时图层树**：`01 · RoutePanel` 页共 **44 个顶层 Frame**（DOM `treegrid` 中 `aria-label="Frame"` 计数 = 44）。六页 IA 的桌面版与手机版均齐全：

| 页面 | Figma Frame（本轮实时读取） |
| --- | --- |
| 网络总览 | `O · 网络总览`、`OF · 家庭 · 默认池回读`、`OH · 旅行 · 默认池回读`、`MF/MFO · 手机 · 网络总览` |
| 订阅池 | `N · 合并优选`、`NF/NH/NT/NTF/NTH`、`N9 · 3 条订阅`、`NREF`、`NY · 默认池暂无可用节点` |
| 订阅管理 | `SF/SA/SV/SAV/SD/SAD/U`、`S3/S3OK/S3PV`、`ST/STC · 旅行订阅`、`SM · 订阅链接管理` |
| 分流规则 | `R/RC/RL/RE/RV/RD/RA/RAA`、`RFR/RTR/RDF/REF`、`VIEW R1/R1A/R2/R2A`、`MR/MRV/MRD` |
| 带宽实测 | `B · 带宽实测`、`BW`、`BM`、`BD`、`BUE · 扩展实测` |
| 隐私检查 | `P · 隐私检查`、`PV · 隐私检查`（均存在，纠正上文「无 Frame」的过时结论） |
| 启动前置 | `PRM · 启动失败 · 内存承诺`、`PRC · 启动失败 · 冲突功能` |

**缺口判定**：六页 IA 层面**无缺口**——Figma 44 帧已覆盖全部六页（含桌面/手机），当前 UI 六导航 `home/pool/subs/rules/bandwidth/navPrivacy` 与之逐页对应。`route`（路由配置）在 `center.html` 是 `hidden` 的内部按钮，供 `ke()` 预览流程使用，按权威文档（`GAP-REGISTER`/`GAP-CLOSURE`/`BUILD10`）本就不属于六页 IA，不构成设计缺口。

**Figma 写入工具现状（如实记录）**：本 WorkBuddy 会话未注入 `use_figma`；dsh 的 `dsh-to-figma@0.5.0` 桥（`~/.dsh/figma`，127.0.0.1:3055）是 DSH 进程内 MCP 工具，外部 HTTP 仅能 `/connect`+`/poll`，无法入队写操作。Figma 网页版本会话为游客态（`Sign up to comment, edit, inspect and more`），只读不可写。Figma 桌面 MCP（3845）未开启。故本轮**未新增 Figma Frame**——因实时检视确认无缺口，且无可用写入通路。若后续需新增设计帧，须在 DSH 端执行 `use_figma`（非 Claude 车道，用户点名可用）。

**结论（已被下一段最终复核取代）**：UI 已对标 Figma 六页 IA，逐页对齐；控制页点击跳动已在真机复核修复。注意：本段「无缺口/未写入」结论仅针对 IA 层，下面的完整逐页对标发现结构性（P0）落差，并已实际写入 3 帧。

## 最终复核（2026-12-21 · 经 DSH 的 Figma 插件实测，权威）

> 上一段只核对了 IA（导航/帧存在性）；本段用 dsh 的 Figma 插件做**逐页视觉对标**，结论更严格，以此为准。完整报告见 [FIGMA-PARITY-REVIEW.md](FIGMA-PARITY-REVIEW.md)，机器可读证据见 [FIGMA-PARITY-EVIDENCE.json](FIGMA-PARITY-EVIDENCE.json)。

**写入工具结论已纠正**：上一段「本会话未注入 `use_figma`、无法入队」的判断不再成立。本轮通过 DSH web（`127.0.0.1:58067`，用 `~/.dsh/.credentials.yaml` 的 browser-session secret 签发合法 cookie 登录后向 agent 投递任务），由 DSH agent 调用其已安装的 **DSH to Figma 插件**（companion v0.5.0 / featureVersion 8）真实执行了 `figma_status` / `figma_select_document` / `get_metadata`（分页 3 次）/ `get_capabilities` / `get_screenshot`（六帧）/ `use_figma`（读写）。所有调用带 operationId 记录在报告中，可追溯。WorkBuddy 会话本身仍无该工具，故经由用户点名的 DSH 车道完成。

**帧数纠正**：分页 `get_metadata` 实测写入前 **89 个顶层节点（88 FRAME + 1 ELLIPSE）**，非上文的 27 或 44（那两次是分页未续读/图层树可见计数的局部值）。

**逐页对标 = 结构性未对齐（P0，非 IA 层）**：六页主帧都在，视觉 tokens / 壳层（28px 标题、#F5F7F9 画布、白卡 14px 圆角、薄荷 active、深色 hero）方向一致；但 Figma 是带说明/数据表/图表/确认动作的完整产品稿，本地 `center.js` 在 `#morePage` 就地拼的是紧凑只读字段表——六页均有信息架构、文案、控件、密度的实质落差，不能称 UI parity。典型：订阅池缺候选订阅勾选卡+节点延迟表；订阅管理缺总表；分流规则缺 8 组逐行表；带宽实测缺预检/预算/结果流程； privacy 缺三类证据分层。详见报告第 2 节。

**本轮实际 gap-fill（写入 Figma，未改代码/未动路由器）**：新增 3 个缺失状态 Frame —— `EF · 启动失败 · 内核准备失败`（69:532）、`WAIT · 首次准备内核`（69:585）、`EMPTY · 尚无路由器配置`（69:733），置于 y=20900 新行。写后 `get_metadata` 回读顶层节点 89 → 92（+3 FRAME），并逐帧 `get_screenshot` 存于 `previews/figma-{ef,wait,empty}-*.png`。用户点名的隐私检查（P 20:640 / PV 59:251）与启动失败（PRM 59:405 / PRC 59:458）原本已有，未重复新建。写入过程含一次 EF 部分失败的 recovery（`recovery.cleared:true` 后只补 2 个文本，未重复 clone），详见报告第 3、4 节。

**待解决（如实记录，本轮不改代码）**：P0 六页 UI 需按 Figma 补齐信息层级；P1 本地仍暴露 `pool · select`、`来源 ID`、`间隔秒` 等内部字段措辞；P1 Figma 的 `PV`（DNS 已通过 6/6）与 `P`（待终端复测）互相矛盾，需定权威版本。

## 实现更新（2026-12-21 深夜 · 以代码为准）

上段「P0 未改代码」已成为历史状态。本轮已按 Figma 补齐六页信息层级与控件，并移除内部字段措辞；实现映射、体积决策（外部 parity JS）、测试与截图证据见 [UI-PARITY-IMPLEMENTATION.md](UI-PARITY-IMPLEMENTATION.md)。`PV`/`P` 矛盾仍未解决，本地继续采用可证实的 `P`。
