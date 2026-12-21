# 剩余 C 项（真机 UNKNOWN）的处置（2026-12-21）

基准 main `7d95683`。C3/C4 已证、C7 部分已证、C9 部分已证（见对应 BUILD11 文档）。以下为剩余项的当前处置，避免留成含糊的「待办」。

## C1 开机自启 — 不做（架构限制）

`SetBoot(true)` 只写 `exit 1` helper + `jffs/scripts/routepanel.boot` 标记块；文档（CENTER.md 169）明确：软件中心的管理程序只在处理配对命令时解到内存盘，没有开机时可复核并重新套用规则的常驻入口。
当前 `boot:false`，开机不拉起内核。要支持需新增常驻服务与开机复核设计（新项目）。**当前不声称支持开机自启**。

## C2 断电/崩溃恢复 — 未演练（保留）

代码有 `readback_required` 恢复流程（`pending` 64B + recovery ID）与 `recover` action；单测覆盖。未在真机做断电/崩溃注入演练。
是否需要、何时做由下一次真机窗口决定；本文件不把单测当作真机证据。

## C5 DoH/DoT/DoQ、WebRTC — 未验证

- 已验证明文 UDP DNS：LAN 8.8.8.8/114.114.114.114 查询被 DNAT 到 192.168.50.1:23453（见 REAL-DEVICE DNS 段，DNAT 2/118）。
- 未实现/未验证 DoH/DoT/DoQ 与 WebRTC（WebRTC 只能由终端浏览器检查；路由器端无探针）。**UI 上标「待终端复测」**。

## C6 IPv6 启用配置 — 未验证（当前固定 ipv6:false）

当前 nvram `ipv6_service=disabled`；br0 无 IPv6 地址。显式启用 IPv6 会改固件网络配置，未在本次窗口做；不把 disabled 的结论外推到启用后。

## C8 nvram 长期取值策略 — 决定：不自动恢复，只显式按钮改

`router_conflict_fix` 只在用户点「关闭冲突功能并重试」后执行，写并 commit：
`wrs_protect_enable=0 qos_enable=0 bwdpi_enable=0 fc_disable=1`（`ctf_disable` 原为 0 时也设 1）。
**停止服务不会自动恢复这些值**（否则下次启动必定 `network_conflict`，形成循环）。测试里 `r7restore` 只用于测试后还原：它把 nvram 写回原值（wrs=0 qos=0 bwdpi=[] fc=0 ctf=[]）——这不是产品行为。
用户若需恢复：手动 nvram set（例 wrs_protect_enable=1, qos_enable=1, bwdpi_enable=1, fc_disable=0, ctf_disable=0）+ nvram commit；恢复后下次启动会再次要求关闭冲突功能。

## 仍开放（非 C）

A6 其余卡、A7 订阅详情（用量/到期/更新历史）、A8 订阅更新、A9 从链接加规则、B1–B10 功能缺口。
