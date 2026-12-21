# 全项目缺口收口报告（2026-12-21）

目标：「梳理整个项目的缺口，然后完成整个项目，可以进行真机实测」。

当前 main：`b022793`（build12 烟测转通过）；设备：build12 / Revision 6 / 内核已停止 / 已配对；CI 全绿。

## 退出条件核对（GAP-REGISTER 顶部）

| 条件 | 结果 | 证据 |
| --- | --- | --- |
| 1. 每个缺口有明确状态 | ✅ | docs/engineering/GAP-REGISTER-2026-12-21.md（A/B/C/D 四类）+ REMAINING-C-DISPOSITION.md（C1/C2/C5/C6/C8 处置） |
| 2. Figma 六页 IA 落地，center.test 覆盖 | ✅ | 六导航：网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查；center.test 47/47 |
| 3. scripts/dev/verify 全绿，CI 合入 | ✅ | verify EXIT=0；verify / armv7 panel / takeover / GitGuardian 全绿 |
| 4. 新包 → 真机 → E2E | ✅ | build12 烟测（engine_memory→prep→network_conflict→conflictfix→运行中→带宽实测→停止）；build9 E2E；build11 15min 长稳 + 3 客户端 |

## 本轮已完成的缺口（摘要）

- **A1** 六页导航 + #morePage 容器（#226）；**A2** 订阅池；**A3** 分流规则；**A4** 带宽实测（#226）
- **A5** 隐私检查（只读事实，未测项标待终端复测）（#226）
- **A6** 总览：运行中显示观测到的实际出口 + ↓/↑ 实时流量（#229）
- **A7** 来源行节点数与所属节点池（#230/#239）
- **A10** engine_memory 文案对齐设计（#236）
- **A11** 内部字段名去技术化完成：来源/池/策略组/规则集、DNS 字段、导语（#228/#237）
- **engine 缓存**：卸载保留 /tmp 镜像，重装后不再卡「首次准备内核」（#231）
- **C3** 15 分钟长稳 + **C4** 3 客户端并发（#233）；**C7** 卸载残留/空间（#234）；**C9** 第二时段吞吐（#235）
- **C1/C2/C5/C6/C8** 已分别给出处置/决定（#238）：C1 架构性不做；C2/C5/C6 未验证；C8 定策略

## 仍未实现（明确 backlog，不阻塞本轮收口）

- A6 其余卡（最近切换/用量/隐私摘要）；A7 到期/用量/更新历史/更新预览；A8 订阅更新；A9 从链接加规则。
- B1–B10 核心功能增强（provider 状态/定时刷新/规则优先序/真实带宽测量等）。
- C2 断电/崩溃演练、C5 DoH/WebRTC、C6 IPv6 启用配置。

这些项已全部在 GAP-REGISTER 中登记，留待后续迭代。

## 验证快照

- center.test.cjs: 47/47；scripts/dev/verify: EXIT=0；main CI: 全绿。
- 页面 65535/65536 B。
- build12: 2668288 B，sha256 `2a74cb29d4cd3d6c105065c3e3226654e08f998abcecfbe3adf8401f9ef50aaf`。
- build12 真机：默认 DNS / 上游 DNS / 尊重规则；`来源 sub · 订阅 池 pool`；engine_memory 新文案；运行中带宽页 Mihomo v1.19.35 / PID 7453 / rule / sub:0。
