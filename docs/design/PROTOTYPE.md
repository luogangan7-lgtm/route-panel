# RoutePanel · 交互与视觉依据

[桌面演示](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=5-2&starting-point-node-id=5%3A2&scaling=scale-down&content-scaling=fixed) · [手机演示](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=22-149&starting-point-node-id=22%3A149&scaling=scale-down&content-scaling=fixed) · [核对记录](VALIDATION.md) · [打开可编辑的 Figma 文件](https://www.figma.com/design/nELfoiFKIoc7X8sO98kBVR) · [架构基线](../architecture/BASELINE.md) · [设计令牌](tokens.json)

## 原型怎么用

桌面按任务展开，手机演示选池和规则链接两条常用路径。场景使用固定的示例输入、节点、流量与时间，按钮负责跳转。无需输入真实链接。明确点「结束演示」或「重置演示」会恢复示例初始状态。未实现任意输入、跨场景保存或多窗口同步。

| 从哪里开始 | 试一次 | 确认什么 |
|---|---|---|
| [总览](previews/overview.png) → [订阅池](previews/pool.png) | 只留旅行，确认，查看该池总览，再重新勾选家庭 | 只剩旅行时可用 2 / 3，合并后为 5 / 7。同名日本节点分别保留 |
| [订阅管理](previews/sources.png) → 添加订阅 | 预览新增，确认导入，查看 3 条来源，再将备用加入默认池 | 新增的 2 个节点默认在池外。确认后 9 个候选中有 7 个可用 |
| 订阅管理 → 家庭订阅 | 检查更新，模拟提交后断线，重连核对 | 没有第二次提交。新清单已移除美国 01，加入新加坡 03 |
| 分流规则 → 调整去向 | 选家庭或旅行订阅池，预览并应用 | AI 域名与 IP 同时跟随选定池，默认池不变 |
| [从链接添加](previews/rule-source.png) → 每天检查一次 | 先看校验失败，再返回下载。应用后模拟次日检查，查看[差异](previews/rule-update.png) | 同一来源从 126 条变成 128 条，保持第 6 位，末项为第 24 位。新版本确认前仍用旧版 |
| 带宽实测 | 比较路径未核实、预检、停止、扩展[结果](previews/measurement.png) | 单位、样本时长、预热和流量预算都有出处。没有有效窗口不报告带宽 |
| 隐私检查 | 核对策略、实际命中和终端结果 | 不能直接把“已配置”看作浏览器复测成功 |

[![手机总览](previews/mobile.png)](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=22-149&starting-point-node-id=22%3A149&scaling=scale-down&content-scaling=fixed) [![手机多选订阅](previews/mobile-pool.png)](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=22-149&starting-point-node-id=22%3A149&scaling=scale-down&content-scaling=fixed)

## 设计简报

1. 首页先显示当前实际出口，其次是切换入口，再是下载、上传与事件。设备是否在线、代理是否运行、检测是否可达分开表达。
2. 采用墨蓝、深绿、薄荷、钴蓝和琥珀五个色系，背景和正文使用中性层级。深色区域只强调出口或测试结果。
3. 中文使用 Noto Sans SC，数字和英文字标使用 Inter，技术标识用 IBM Plex Mono。正文 14，辅助 12–13，标题 22–28，读数 34–58。
4. 桌面左侧导航，内容对齐 8 像素节奏。留白优先于卡片堆叠。移动端先给自动选择和实际出口。点选来源后先预览影响，再决定是否应用。
5. 统一辨识点是出口信息旁的双路径折线，与流量曲线使用一致的方向和配色。颜色之外必须有文字、图形或选中标记。
6. 动态读数、订阅和节点都用明确标注的合成示例，固定设备规格及规则数依据去敏基线。无测量时不填 0，不把未知原因写成故障。
7. 取参考的结构和反馈机制。不得复制品牌、标志、截图中的个人数据或产品措辞。界面不嵌入第三方素材。

## 参考与归档

2026-12-14 UTC 经 Mobbin 检索。Eagle 当前库内的「RoutePanel · 管理面板参考」文件夹，编号 `MXMPKBKTY7WQN`。已核对高清原件尺寸、字节数、链接、标签与注释。表中链接为原平台入口，图片只保留在用户的 Eagle 库。

| 编号 | 来源 | 观察点 | 落在本项目的取舍 | Eagle 条目 |
|---|---|---|---|---|
| 1 | [Render](https://mobbin.com/screens/878f8eac-8707-4366-8d77-0ee5469e3f5d?utm_source=other&utm_medium=ai-assistant&utm_source_platform=mcp) · Web | 流量与切换记录 | 将同一时间轴的流量和事件对齐，不能从变化臆测切换原因。 | MXMPKBMK0MB9Q |
| 2 | [Cloudflare](https://mobbin.com/screens/94c5a5d6-c7d0-4b0a-b622-a8912c31cc5c?utm_source=other&utm_medium=ai-assistant&utm_source_platform=mcp) · Web | 流量维度 | 时间窗保持在图表旁，把下载、上传、累计流量与一次带宽实测分开。 | MXMPKBML77UIK |
| 3 | [NordVPN](https://mobbin.com/screens/3c46f778-caed-4137-a56b-cb958cbb9101?utm_source=other&utm_medium=ai-assistant&utm_source_platform=mcp) · iOS | 自动与手选 | iOS · 搜索下方的最快服务器优先于地点列表，保留自动模式的入口。 | MXMPKBMMPRUZ6 |
| 4 | [Vercel](https://mobbin.com/screens/65b40081-4884-4e04-ac3b-d2823566549a?utm_source=other&utm_medium=ai-assistant&utm_source_platform=mcp) · Web | 规则控制 | 规则开关、目标和保存结果同屏。保留明确预览，不用即时写回。 | MXMPKBMM9GGQF |
| 5 | [Unify](https://mobbin.com/screens/34bc05a5-e664-4772-9308-462fde6a7c01?utm_source=other&utm_medium=ai-assistant&utm_source_platform=mcp) · Web | 订阅用量 | 跨领域结构参考。区分总额度和剩余值，来源不返回时显示未知。 | MXMPKBMOTYFAS |
| 6 | [Workable](https://mobbin.com/screens/51aa5792-b1fd-458b-9aeb-105d2c38264e?utm_source=other&utm_medium=ai-assistant&utm_source_platform=mcp) · Web | 测量进度 | 跨领域结构参考。借鉴进度反馈和显式退出，补足路径、数据预算和测量单位。 | MXMPKBMPF4IZ5 |
| 7 | [Amazon Web Services (AWS)](https://mobbin.com/screens/d2ec2208-2e18-4961-bf69-60385a3e6f4f?utm_source=other&utm_medium=ai-assistant&utm_source_platform=mcp) · Web | 密集表单 | 不照搬控制台多列输入。移动端将修改收束到详情，借鉴预览变更。 | MXMPKBMQIKLJR |

网络监控的参考直接用于时间轴、层次和反馈。跨领域参考仅采用用量条与任务状态的结构。测试页的测量方法以项目契约为准。
