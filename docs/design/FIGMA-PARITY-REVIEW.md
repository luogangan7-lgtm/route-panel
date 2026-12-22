# Figma 对标复核 · RoutePanel 六主导航页

> 复核日期：2026-12-21（America/Los_Angeles）
> Figma 文件：「RoutePanel · 路由器控制面板 / 01 交互原型」
> fileKey：`nELfoiFKIoc7X8sO98kBVR`；页面：`01 · RoutePanel`（`0:1`）
> 本地实现：`scripts/merlin/center.html` / `center.css` / `center.js`，HEAD `1b8b60c`
> 工具：已连接的 DSH to Figma 本地插件，companion v0.5.0 / featureVersion 8；本轮实际调用 `mcp__figma__get_metadata`、`mcp__figma__get_screenshot` 与 `mcp__figma__use_figma`。

## 0 · 结论摘要

- **六页的主帧都在**：`O · 网络总览`、`N · 合并优选`、`S · 订阅管理`、`R · 分流规则`、`B · 带宽实测`、`P · 隐私检查`。
- **一致项只到视觉 tokens / 壳层级**：两端的 28px 页面标题、#F5F7F9 画布、白卡、14px 圆角、200 系 sidebar 与 active 薄荷色，以及深色 hero（#102939 / #65E2BF）方向一致。
- **六页均有结构性 UI 落差，不能称为 UI parity**。Figma 是带说明、数据表、图表和确认动作的完整产品稿；本地是 `center.js` 在 #morePage 里就地拼出的紧凑只读字段表（列表、几行 dl 加一个「编辑…」入口）。信息架构、文案、控件与密度均不同。
- **Figma 读写有据**：先分页 `get_metadata` 得到 89 个顶层节点（88 FRAME + 1 ELLIPSE），再 `get_screenshot` 取六个主帧；随后通过 `use_figma` **新增 3 个缺失状态 Frame**（`EF` 69:532、`WAIT` 69:585、`EMPTY` 69:733），写后 `get_metadata` 回读为 92 个顶层节点（91 FRAME + 1 ELLIPSE）。
- **用户点名的两个例子原本已有**：隐私检查有 `P` 20:640 与 `PV` 59:251；启动失败有 `PRM` 59:405 与 `PRC` 59:458。本轮没有重复新建，只新增了搜索不到对应文本的 `engine_failed`、首次准备内核 `working`、无 Router 配置三种状态。
- **旧文档两个数字已过时**：`UI-GAP-ANALYSIS.md` 中先写「27 个顶层 Frame」后写「44 个顶层 Frame」，本次分页实测写入前是 89 个顶层节点；同时「use_figma 未注入」的结论也不再成立（本轮真实调用并写入成功）。

## 1 · 复核口径与证据边界

### 1.1 Figma 读取

1. `figma_status({compact:true})` 看到文件已连接但 documentBinding 为 unbound；随后 `figma_select_document({connectionId:"2edcc283-4b53-4aba-bd6d-6ae635f985ca"})` 明确选中了目标文件。
2. 先 `get_metadata({profile:"summary"})`。第一次只返回 27 个当前页顶层 children，带 `truncated:true`、`reason:maxNodes` 和 `continuation`；按 continuation 以 `offset:27`、`offset:64` 续读，得到 **89** 个顶层节点：**88 FRAME + 1 ELLIPSE**（`59:259` 的无名 Ellipse）。
3. 再对六个主帧调用 `get_screenshot({nodeIds:[...], maxDimension:1440})`，得到 1440×952 的 PNG 预览并落盘。
4. 用 `use_figma` 做只读回读：顶层清单、文本层全文、字体族/字重、区块坐标与尺寸，以及缺失状态关键字搜索。

### 1.2 本地预览是怎么截的

本地实现是动态页面，必须先配对并和路由器交互。**为了不改代码、不碰路由器**，本轮把 `center.py` 的 token 替换规则原样执行一遍生成 HTML（`center.html` + `center.css` 的 tokens + `center.js`），在本机 `127.0.0.1:47831` 的一个 HTTPS mock 上加载，用与前端同一套 WebCrypto/AES-GCM 请求格式回放一个固定的 `status` fixture。这能真实执行 `center.js` 的六页渲染路径；截图不是真机截图，也不代表设备验收。

**本地运行态 fixture**：`Revision:7`；`Code:idle`；`Running:true / Ready:true / Known:true`；2 个来源 `home`(http,4节点)、`travel`(http,3节点)；节点池 `pool`（select，home+travel）；策略组 `ai`；规则集 `ads`；Rules=2；Fallback=pool；DNS=true；Listen: 允许局域网 0.0.0.0 redir 7892 tproxy 7893 TUN 关；Boot=true；Applied=true。 `Observe` 为 observed：Mihomo v1.19.35 / PID 12058 / mode rule / 出口 home:01 / 下行 2.6 MiB/s / 上行 110.0 KiB/s / 活跃连接 7。

**其它状态 fixture**：`engine_memory`、`network_conflict`、`engine_failed`（均 Running:false、Applied:false）；`working`（首次准备内核）；无 Router 且 Revision=1 的空态（用于验证「还没有路由器配置」）；均为本地 mock，不是线上数据。

**截图渲染方式**：大部分本地页用 CDP screenshot 得到；无头浏览器个别状态下 `Page.captureScreenshot` 会超时，改用同一 DOM/CSS 的 `Page.printToPDF` 再用 CoreGraphics 以 1440×952 栅格化。那只影响取得证据的手段，不改变 DOM/CSS，图片均为 1440×952。单页截图只截第一屏，`scrollHeight` 另记。

### 1.3 通用 tokens 对照（DOM / Figma 文本节点实测）

| 项目 | Figma 主帧 | 本地 DOM | 判定 |
| --- | --- | --- | --- |
| 页面画布 | #F5F7F9 | `body` background `rgb(245, 247, 249)` = #F5F7F9 | 一致 |
| 白卡/线 | #FFFFFF / #DDE4EC | `section` white、border #DDE4EC | 一致 |
| 页面标题 | x=260, y=32, 28px / 700, 高 40 | x=256, y=32, 28px / 700, line-height 37.8 | 字号一致；左移 4px |
| 副标题 | x=260, y=81, 14px / 400 | x=256, y=80, 14px / 400, line-height 22.4 | 基本一致 |
| 左栏 | 220px；含 6 个图标 + 文案 | 216px；只有文本按钮 | **宽度差 4px；缺 6 个图标** |
| 主内容宽 | 1140px（260 → 1400） | 1144px（256 → 1400）；`main` padding 32 40 48 | 差 4px |
| 侧栏激活态 | 薄荷底 #DDF5ED + 深绿 #00594F，188×44 | 同色，183×44（x 16，宽减 5px），font-weight 650 | 颜色一致；尺寸略窄 |
| 字体 | Noto Sans SC Regular/Medium/Bold + Inter + IBM Plex Mono | `system-ui,-apple-system,PingFang SC,Microsoft YaHei,sans-serif`，正文 14 | **字体族不同** |
| 侧栏底部 | `Merlin Clash 2` / `1.3.1 / ARM32` / `Mihomo 1.19.35` | `← 返回软件中心` / `RoutePanel 0.4.0` | **信息不通用** |
| 右上 | 每帧有 `演示数据`；有页面级主操作 | 无；有页尾 `重新核对状态` | **缺页面主操作 & 多一个全局复核入口** |
| 滚动 | 全部精确 1440×952 单屏 | 首页 scrollHeight=1949、订阅管理=1451，其它四页=952 | **首页/订阅管理超屏** |
| 圆角/间距 | 卡片 14、按钮 8–10、24/28/32 步进 | `section` 14、button/input 10、gutter 24、page 32 | 大体同源 |

补充：在 Figma 全文件文本中搜 `重新核对状态`，只在 `MRD · 手机 · 规则已生效` 命中，六个桌面主帧没有这个常驻操作；它是本地六个已配对页右下角都有的可见元素。

## 2 · 逐页对标

### 2.1 网络总览 `O · 网络总览` (5:2) ↔ `#overview` / `home`

**Figma 的 IA**：主导航；h1 + 副标题；当前出口卡（424×351 at 260,125）；60 秒流量卡（696×351 at 704,125）；最近切换（706×405 at 260,497）；家庭订阅用量（414×192 at 986,497）；分流与隐私（414×194 at 986,708）。

**本地现状**：`.hero`（714×278 at 256,126）里是「路由器模式」+「内核运行中 ↓2.6 MiB/s ↑110.0 KiB/s」+「已记录套用。」+ `停止服务 / 管理订阅 / 预览上一版 / 编辑路由配置`；右列 406×287「当前出口」是 dl 四行（订阅=路由器模式·版本7；选用节点=home:01；更新方式=开机恢复；家庭终端=已记录套用）；下方 1144×636「路由器模式」八行摘要（版本/来源/节点池/规则/DNS/监听/开机/网络）+ 本机回环订阅；再下方 1144×736「运行观测」+ 检查来源/延迟探测/自动优选/带宽测速。DOM scrollHeight=1949。

**主要差异**：
- 结构：Figma 是 5 个数据区 + 图表、时间线、用量进度；本地是同宽的 2 列壳层外叠 2–3 个全宽字段表，多出「运行观测 / 路由器模式」。
- 内容：本地没有 60 秒折线图、延迟 42ms / 可用 5/7 / 5 min 的节点摘要、切换时间线、用量 38.6/100 GB、到期日、8组/15条分流概览等；Figma 没有本地的版本、DNS 监听、tproxy、回环订阅、观测时间戳。
- 文案：Figma 副标题「默认池当前出口和最近 60 秒的内核流量。特定规则可使用其他池。」；本地「查看路由器模式。未接线时不会接管家庭终端。」。
- 控件：Figma 是「管理订阅池 →」「带宽实测 →」「全部订阅 →」「查看分流规则 →」等链接；本地是大块按钮 + 运行观测操作；桌面主帧无本地常驻的「重新核对状态」。
- 布局/间距：主行 Figma 左 424 / 右 696；本地左 714 / 右 406（左右比例倒置），左卡高度 351→278；Figma 主行顶 125，本地 126。
- 配色/视觉：深色 hero、薄荷 signal 按钮与白卡方向相近；本地 hero 的标题只有 17px 普通字重，而 Figma「新加坡 02」是 34px 加粗，且本地没有图形和图表层级。

**结论：结构性未对齐（P0）**。可用的是配色和标题，而不是 Figma 的信息层级。

### 2.2 订阅池 `N · 合并优选` (6:5) ↔ `#morePage` nav `pool`

**Figma**：h1 + 2 句说明；顶部「候选范围」1140×169，内含两条订阅的可选卡片（家庭订阅 4 节点·3 可用、旅行订阅 3·2，自动优选标签）、实际出口（新加坡 02）、宽带实测按钮；「可用范围」1140×492：池内节点 7 行，列订阅来源/节点/连通性/延迟/近期变化/选择结果，另有「检测池内延迟」和筛选说明；底部 1140×86 提示。

**本地**：`#moreBody` 在 1144×328 白卡里只有 3 个 .row：「pool · select · home travel」+「编辑该池」；「来源 home · 订阅 · 4 个节点 池 pool」；「来源 travel · 订阅 · 3 个节点 池 pool」；底部「编辑节点池」。整个页面只有这几个文本行和一个按钮可看，`重新核对状态` 在右下。intro 是「选择来源组成池」。

**主要差异**：Figma 的两个可选订阅勾选卡、实际出口、延迟列、连通性/近期变化/选择结果表、探测按钮、不可用情况链接全部缺失；本地反而把内部标识 `pool · select · home travel`、`来源 home · 订阅 · 4 个节点 池 pool` 直接露给用户。Figma 的说明是「为默认池选择一个或多个订阅。分流跟随订阅池，节点增减后会自动更新候选范围。」；本地只写「选择来源组成池」。本地只提供「编辑该池」「编辑节点池」，两者都跳回路由配置大表单，没有 Figma 的勾选/检测动作。

**结论：结构性未对齐（P0）**。不是间距级问题，是选择模型和节点数据表整块缺失。

### 2.3 订阅管理 `S · 订阅管理` (17:116) ↔ `subs` / `#edit`

**Figma**：h1 + 副标题；右上「＋ 添加订阅」「演示数据」；1140×393「全部来源」表：`2 条订阅 · 7 个节点 · 5 个可用`，表头 来源名称/可用·全部/本期用量/最近同步/所属池/详情，两行含家庭订阅 3/4、38.6 / 100 GB、今天 03:00、默认池、查看，旅行订阅 2/3、12.0 / 50 GB、昨天 21:18；下方「订阅之间如何协作？」深色块与「规则独立更新」白块。

**本地**：点击「订阅管理」直接进入两栏编辑视图（714 + 406，中间 24；y=126），scrollHeight=1451。左「订阅信息」有`路由器模式`、`2 个来源 · 路由器模式`、提示`重新导入会回到本机回环，不会改成直连。`、`更换链接、节点或配置`输入框、`选择文件`、YAML/JSON/TXT 256 KiB 提示、`取消`、`预览节点`。右「路由器模式 · 订阅链接」（406×858）有来源删除、`来源 ID`、`订阅链接`、`间隔秒 300–86400`、`加入节点池（池 ID，逗号分隔，可留空）`、`本次允许明文 HTTP`、`追加订阅链接`；再往下 1008 起还有「只导入节点」。

**主要差异**：Figma 的来源清单/用量/到期/最近同步/所属池全表无；双栏编辑表单是本地独有的；本地也没有 Figma 的「添加订阅」页面入口主按钮（`S` 的添加对应多个流程页）。文案从「每条链接单独更新。只有你选中的订阅，才会为对应的池提供节点。」变成「由路由器读取订阅或配置。预览后选择一个节点，再确认是否启用。」；并且「来源 ID / 间隔秒 / 加入节点池（池 ID…）」仍是内部字段措辞，Figma 用「来源名称 / 所属池 / 每日更新」等人话。

**结论：结构性未对齐（P0）**。本地实现了自己的编辑页和订阅链接管理，但没有实现 Figma `S` 总表。

### 2.4 分流规则 `R · 分流规则` (7:509) ↔ `rules` / `#morePage`

**Figma**：h1 + 说明；右上「＋ 从链接添加」「检查规则更新」「演示数据」；主体 1140×666 的分流规则集表：route-kit v2026.12.13.1 / 8组已加载，列顺序、规则组、源标识、格式、匹配后、操作；8 行含规则组名称、源标识（rk-private 等）、`域名 · MRS` / `IP · MRS` / `经典 · 文本`、直连/拒绝/默认池、调整去向/沿用配置；底部 1140×86「15 条本地规则，排在第 9–23 位…查看顺序 →」。

**本地**：1144×258 白卡内两行：「规则」→「2 条 · 规则集 ads · 策略组 ai · 兜底 pool」；「规则集 · ads」；再一个「编辑分流规则」按钮。intro 为「按顺序匹配，首条命中停止。」（Figma 是「…第一条命中后停止。更新节点不会改变这里的顺序。」）。没有规则顺序列表、源标识、匹配后标签、逐条「调整去向」、本地规则 15 条、检查更新或从链接添加等控件。

**结论：结构性未对齐（P0）**。本地只把规则数量/集合名/兜底串成一行，Figma 的 8 组逐行表与逐组 action 均未实现。

### 2.5 带宽实测 `B · 带宽实测` (8:62) ↔ `bandwidth` / `#morePage`

**Figma**：h1 + 说明；左 723×638 测量路径与预算（执行端→默认池出口→目标、演示路径标签、小流量预检 32 MiB / 扩展实测 256 MiB 选项、流量上限文案）；右 395×438 白色摘要（本次最多消耗 32 MiB、测试范围、并发方式、总超时、模拟预检）；右 395×179「会占用订阅流量」警告；脚注 528×20。数字用 58px 大字（32）。

**本地**：1144×500 白卡内 7 行 dl — 内核 Mihomo v1.19.35、内核进程 12058、模式 rule、实际出口 home:01、下行 2.6 MiB/s、上行 110.0 KiB/s、活跃连接 7 — 下方「带宽测速」按钮；没有路径、预算、档位、预检、流量警告、结果页。intro 为「只读流量计数窗口；读数缺失显示未知。」（Figma：「测试数据从家中执行端发出。远程页面只负责控制和显示结果。」）。

**结论：结构性未对齐（P0）**。本地是「观测现有流量读数」的只读卡，Figma 是完整的预检/预算/结果流程。

### 2.6 隐私检查 `P · 隐私检查` (20:640) ↔ `navPrivacy` / `#morePage`

**Figma 主帧 P**：h1 + 副标题「路由器状态和浏览器检测分别呈现。需要在实际接入的设备上复测。」；深色头卡「需要终端复测 / 当前无法判断浏览器是否泄漏 / 查看分流规则」；1140×376「分别核对三类证据」(策略配置 已读取 / 实际命中 证据不足 / 终端复测 等待复测)；「怎样复测?」1140×142 与「返回网络总览 →」。

**本地**：1144×300 白卡里 5 行 dl：`DNS → 路由模式 DNS 已启用`；`DNS 泄漏 → 待终端复测（无探针）`；`IPv6 → 未知（页面未采集）`；`WebRTC → 待终端复测`；`明文订阅 → 不允许`。intro 为「只读检查；没有探针的项显示『待终端复测』。」没有深色结论横幅、三类证据分层、如何复测、查看分流规则/返回链接。

**另一帧 PV · 隐私检查 (59:251，写入前就存在)** 是另一套更长版本：显示 DNS 泄漏「已通过 6/6」「解析服务 192.168.50.1:23453」「最近检查今天 18:30」并可「重新检查」「在新标签打开终端检查」，加「检查记录」表。它与当前本地实现的「没有探针、待终端复测（无探针）」**直接矛盾**——如果把它当规范，会把未采集的检查结果画成已通过。建议 Figma owner 明确弃用或标注 PV；本轮不擅自删除该帧。

**结论：结构性未对齐（P0）**，且 Figma 存在 P/PV 两个互相冲突的隐私帧，必须先定权威版本。

### 2.7 本页核对过的额外状态

- **启动失败**：已有 `PRM · 启动失败 · 内存承诺` (59:405) 与 `PRC · 启动失败 · 冲突功能` (59:458)。实测本地在 `engine_memory` / `network_conflict` 时只是 hero 上一条黄色 toast（#FFF1DD/#9A4F12）加一个 hero 按钮；本地截图为 [local-startup-memory.png](previews/local-startup-memory.png)、[local-startup-conflict.png](previews/local-startup-conflict.png)。Figma 这两帧有额外「当前状态」数值、三行解释、右卡片和手动词，**是 Figma 比本地实现更丰富**，不算 Figma 缺失。
- **隐私检查**：见 2.6，P 与 PV 均在。**用户举的两个例子本轮都已在 Figma 中有对应帧**，所以不重复新增。
- **其余 UI 已有但主文件无文本的状态**：`engine_failed`、`working`（首次准备内核）、无 Router 的四个页面的空态（`还没有路由器配置` / `内核未运行或暂无观测读数`）。这些在 Figma 全文本搜索无命中，本轮补齐见第 3 节。`已暂停读取` / `结果未确认` 只是 toast 状态，不在本轮补帧范围。

## 3 · 本轮 Figma 写入：补齐 3 个缺失状态 Frame

放置都在页面最下方同一条新行 **y=20900**，沿用 1440×952。写后顶层节点从 89 → 92（+3 FRAME）。

| Frame | ID | 位置 | 来源/做法 | 截图 |
| --- | --- | --- | --- | --- |
| EF · 启动失败 · 内核准备失败 | `69:532` | 120, 20900 | clone PRM 59:405，再改文案/按钮 | [figma-ef-engine-failed.png](previews/figma-ef-engine-failed.png) |
| WAIT · 首次准备内核 | `69:585` | 1680, 20900 | clone O 5:2（保留带图标导航），清内容后新建等待卡 | [figma-wait-first-kernel.png](previews/figma-wait-first-kernel.png) |
| EMPTY · 尚无路由器配置 | `69:733` | 3240, 20900 | clone N 6:5，做成订阅池空态与共用适用范围说明 | [figma-empty-no-router.png](previews/figma-empty-no-router.png) |

### 3.1 `EF · 启动失败 · 内核准备失败` — 69:532

本地触发文案来自 `center.js` 的 `k.engine_failed`：「内核准备失败。请检查路由器可用内存和下载连接，稍后重试。」（见 [local-startup-failed.png](previews/local-startup-failed.png) 的 toast）。原 PRM 是 `engine_memory` 专用，**Figma 之前没有通用 `engine_failed` 页面**：全文件文本搜「请检查路由器可用内存」「首次准备内核」均为 0 命中。

新建帧为白卡 820 宽 + 右侧「接下来怎么做？」288 卡 + 底部「路由器模式」摘要，CTA 换为本地真实按钮「启动服务」「重新核对状态」；保留「内核已停止」pill。左侧导航沿用了 PRM 的**简化纯文字 sidebar**（没有主帧的 6 个图标）——这是旧 PRM/PRC/PV/SM 一脉的风格，纯视觉细节不属于本次六页主帧，值得后续统一。

### 3.2 `WAIT · 首次准备内核` — 69:585

`center.js` 的 `working` 分支会 `_("", "正在处理", "首次准备内核可能需要几分钟。请勿重复提交。")`、`P("处理中")`、隐藏 `#read`。Figma 主文件没有用词「首次准备内核」。这张等待帧从 O 5:2 clone（**带图标的正式导航**），保留「网络总览」active，h1 改「正在处理」；里面做了 1140×360 白卡、蓝色「处理中」标签与提示。本地证据：[local-wait-first-kernel.png](previews/local-wait-first-kernel.png)。注意该图为当地 mock 的初始 status 路径，页面底部同时显示「正在核对路由器状态…」的 note；与 `working` 分支的说明文案一致。

### 3.3 `EMPTY · 尚无路由器配置` — 69:733

本地 `a.Router` 缺失时，pool/rules/navPrivacy 的 `moreBody` 是单行「还没有路由器配置」，bandwidth 是「内核未运行或暂无观测读数」（无 Router 时）；本地证据：[local-empty-no-router.png](previews/local-empty-no-router.png)。Figma 全文本搜索该文案为 0 命中，所以补了共用空态一帧。用 6:5 的 `订阅池`（带图标导航）做代表页，h1 下的 intro 换为本地「选择来源组成池」，卡内给出「还没有路由器配置」、三步引导和「编辑路由配置 / 管理订阅」；底部小字注明「同一空态也适用于 分流规则、带宽实测、隐私检查 页」。本地原实现没有这两颗 CTA 和步骤区，它们属于**补齐设计的建议内容**，未改代码。

## 4 · Figma 读写操作记录（可追溯）

### 4.1 主要读操作

| 序 | 调用 | 对象/参数 | 返回证据 |
| --- | --- | --- | --- |
| 1 | `figma_status({compact:true})` → `figma_select_document` | connectionId `2edcc283-4b53-4aba-bd6d-6ae635f985ca` | documents[0].fileKey 匹配 nEL…；selected.fileKey 一致 |
| 2 | `mcp__figma__get_metadata` summary + continuation | page `0:1`；3 次 page 读 | op `645cee07-86bd-4438-a0c9-3c48f437df36`；27 → 64 → 89 顶层，89=88 FRAME+1 ELLIPSE |
| 3 | `mcp__figma__get_capabilities` | 无 nodeId | op `7518b951-f7f5-4877-8b6c-a9896fed64b8`；featureVersion 8，spec/CodeLayer 等 unavailable |
| 4 | `mcp__figma__get_screenshot` | 5:2 | op `9f653127-4638-4044-8a89-505f2385bcb6`，1440×952 |
| 5 | `mcp__figma__get_screenshot` 六帧 | [5:2,6:5,17:116,7:509,8:62,20:640] | op `74372f72-037d-46c0-8026-87b709b985a2`，六张 1440×952 全返回 |
| 6 | `use_figma` 只读回读 | 顶层清单（89 项）、全部文本层、字体、边界 | 返回字体：Noto Sans SC Regular/Medium/Bold + Inter + IBM Plex Mono；h1 28/700，Figma 主内容 x=260 |
| 7 | `use_figma` 文本搜索 | 关键字「内核准备失败」「内存承诺」「冲突功能」「首次准备内核」「还没有路由器配置」「已暂停读取」等 | 定位 PRM/PRC/PV；`重新核对状态` 仅 MRD 命中；三个缺失状态为 0 命中 |
| 8 | 写入后 `use_figma` 回读 | 顶层计数 | op `ec671796-debc-414e-bb9b-816c82d709bc`：92 顶层 / 91 FRAME / 1 ELLIPSE；最后三帧为 69:532/69:585/69:733 |
| 9 | `get_screenshot` 新帧 | 69:532 / 69:585 / 69:733 | op `1f54079f-75da-4685-ae8d-36f32adc16a8` / `76abd489-f580-4f76-984d-d482204928af` / `718d8785-cbe3-41d0-860a-2f37a2bda755` |

### 4.2 写操作（只写 Figma；未改代码、未动路由器）

1. **EF clone 启动**：`use_figma` op `9eeac0aa-6fbd-4c7a-9176-ed0ad6566c54` 先 clone `59:405` 到 69:532，并完成 13 个文本替换；因 2 个字符串实际有双空格未匹配，脚本在返回前抛错，`executionState: partial-or-unknown`。按工具回执执行恢复：`get_metadata({nodeId:"69:532", depth:10, responseMode:"recovery"})` op `c9f0ede0-7f02-432a-bbf5-a02f236a86a1`，`recovery.cleared:true`。随后 `use_figma` op `5b04d044-3834-4269-81ef-cbf0fa824a39` 补完余下 2 个文本。**没有重复 clone，没有孤儿副本**（最终只存在 69:532 一个 EF）。
2. **WAIT 新帧**：`use_figma` clone 5:2，删除旧的六个内容区、保留图标导航并新建白卡、标签与文案；op `d72fc4e4-0707-4314-b619-d4adc0af4676`；新 id `69:585`。
3. **EMPTY 新帧**：`use_figma` clone 6:5，保留主导航/页标题并新添空态卡、步骤与 CTA；op `d6cb6d14-48d3-43f9-9aa2-85afa705587b`；新 id `69:733`。
4. **写后截图**：三张新帧分别用 `get_screenshot`（op 见 4.1 第 9 行），落盘 [figma-ef-engine-failed.png](previews/figma-ef-engine-failed.png)、[figma-wait-first-kernel.png](previews/figma-wait-first-kernel.png)、[figma-empty-no-router.png](previews/figma-empty-no-router.png)。写后 `get_metadata` 回读 92 顶层确认。

### 4.3 异常与恢复（不是画布写入）

- 两次 `use_figma({readOnly:true})` 被只读子集预检拒绝（`findAll` / `while`）：第一次 op `6315a812-6702-46f6-b298-d894f4589601`，第二次为 preflight/not-started（无 operationId）；明确 `safeToRetryWithoutCanvasRead:true`，未开始写入。随后改用普通读脚本分小块遍历，成功。
- EF 第一次写剧本因双空格字符串失配而报 `Missing text`，工具要求先 recovery；本轮严格按 `get_metadata(responseMode:recovery)` → `recovery.cleared:true` → 只补两个文本，未重放整个创建。
- 没有修改 `scripts/merlin/*`；`git status` 只出现本轮 docs/design/previews 的新 PNG 与本报告。

## 5 · 截图索引（均为 1440×952 PNG）

| 页 | Figma 主帧截图 | 本地实现截图 |
| --- | --- | --- |
| 网络总览 | [figma-o-network-overview.png](previews/figma-o-network-overview.png) | [local-home.png](previews/local-home.png) |
| 订阅池 | [figma-n-pool.png](previews/figma-n-pool.png) | [local-pool.png](previews/local-pool.png) |
| 订阅管理 | [figma-s-subscriptions.png](previews/figma-s-subscriptions.png) | [local-subscriptions.png](previews/local-subscriptions.png) |
| 分流规则 | [figma-r-rules.png](previews/figma-r-rules.png) | [local-rules.png](previews/local-rules.png) |
| 带宽实测 | [figma-b-bandwidth.png](previews/figma-b-bandwidth.png) | [local-bandwidth.png](previews/local-bandwidth.png) |
| 隐私检查 | [figma-p-privacy.png](previews/figma-p-privacy.png) | [local-privacy.png](previews/local-privacy.png) |

新 Figma 状态帧与本地对照：

- EF：Figma [figma-ef-engine-failed.png](previews/figma-ef-engine-failed.png) ↔ 本地 [local-startup-failed.png](previews/local-startup-failed.png)
- WAIT：Figma [figma-wait-first-kernel.png](previews/figma-wait-first-kernel.png) ↔ 本地 [local-wait-first-kernel.png](previews/local-wait-first-kernel.png)
- EMPTY：Figma [figma-empty-no-router.png](previews/figma-empty-no-router.png) ↔ 本地 [local-empty-no-router.png](previews/local-empty-no-router.png)
- 启动失败既有帧的本地位：engine_memory → [local-startup-memory.png](previews/local-startup-memory.png)，network_conflict → [local-startup-conflict.png](previews/local-startup-conflict.png)。既有 Figma 旧截图仍在 `figma-precondition-memory.png` / `figma-precondition-conflict.png` / `figma-privacy-check.png` / `figma-subscription-links.png`（本轮未重拍）。

哈希与机器可读索引见 [FIGMA-PARITY-EVIDENCE.json](FIGMA-PARITY-EVIDENCE.json)。截图哈希是内容完整性，不等于视觉验收（工具返回 `visualAcceptance: not-established`）。

## 6 · 仍未解决的对标事项（不改代码）

1. **P0：六页的 IA 与控件都不对齐**，优先做 Figma → 本地。至少需要：总览的用途/流量/用量/切换、订阅池来源多选 + 节点表、订阅管理总表、规则表、测速预算/结果、隐私三层证据。
2. **P1：去掉内部字段措辞**：`pool · select · home travel`、`来源 ID`、`间隔秒`、`加入节点池（池 ID…）`、`home · http · 订阅` 等仍在本地六页可见。
3. **P1：Figma 的 `PV` 与 `P` 互相矛盾**：PV 的「DNS 泄漏已通过 6/6」不是当前本地能力（无探针，only 待终端复测），需要定一个权威版本。
4. **P1：旧 PRM/PRC/PV/SM 的侧栏无图标、品牌 RP 方标** 与主六帧带图标侧栏 / path mark 不一致；新 EF 克隆沿用了这个差异；WAIT/EMPTY 用了带图标的主帧侧栏。建议统一旧帧。
5. **P2：Figma 有 `演示数据`，本地无**；Figma 没有 `重新核对状态`，两者需统一；本地侧栏 footer 文案与 Figma 侧栏 footer 完全不是一组。
6. **P2**：`engine_failed` 的 EF 参考帧里的解释文案是这次补的设计建议，尚未在代码落实；同样 EMPTY 的 CTA/步骤是新增建议。

---

*本轮只改文档与预览 PNG；未改 `center.html|css|js`，未调用路由器接口，未做设备验收。*

---

## 7 · 后续实现（同日，已落到代码）

本报告第 6 节的 P0 落差已由本地实现收口，详见 [UI-PARITY-IMPLEMENTATION.md](UI-PARITY-IMPLEMENTATION.md)：六页分别补上流量/用量/切换、候选订阅+节点表、来源总表、规则表、测速预算/路径、隐私三层证据；P1 内部字段措辞改为负向断言禁止外露。为守住 65536 B 页面预算，新增渲染逻辑拆到 `webs/Module_routepanel_parity.js`，内联页首轮 65289 B、最终 65491 B。Figma 侧 `PV`/`P` 矛盾与后端缺失字段仍按本报告保留为未解决项。

## 8 · 真机视觉与可用性复核（2026-12-22，最终包）

第 6 节 P0/P1 的「落到代码」与「在设备上成立」是两件事，后者已于最终包 `661f5dbee…` 在 RT-AX82U V2 上复核：

- `/Module_routepanel_parity.js` 实机可达、SHA-256 与仓内一致、`window.RPParity` 加载成功；ASP 65,491/65,536 B。
- 有 Router 数据的路由模式下逐页复核六页标题/卡片/表格/按钮，正文无内部字段外露（宽松正则命中的是折叠的「配置摘要」文本，见 [BUILD13-FINAL-DEVICE-E2E.md](../engineering/BUILD13-FINAL-DEVICE-E2E.md) §3）。
- 第 3.3 节 `EMPTY 69:733` 的三步引导与两颗 CTA 已在 `center-parity.js` 的 `empty()` 实现，真机截图 `previews/device-final-empty-pool.png` 与 Figma `figma-empty-no-router.png` 一致；样式 `.paritySteps/.parityNote` 已入库。
- 点击不跳（`scrollY=200` 状态刷新/当前导航保持 200）与 `Figma EMPTY parity` 用例在设备与 `center.test.cjs` 双重回归。

证据与仍存边界见 [BUILD13-FINAL-DEVICE-E2E.md](../engineering/BUILD13-FINAL-DEVICE-E2E.md) 与 [UI-PARITY-IMPLEMENTATION.md](UI-PARITY-IMPLEMENTATION.md) §4；本报告第 6 节的 P0/P1 第 1、2 项至此关闭，第 3–6 项仍为设计侧未决项。
