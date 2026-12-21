# RoutePanel 项目推进总览（2026-12-21）

## 一句话

软件中心版 RoutePanel 0.4.0 已从「单订阅回环代理壳」推进到：路由模式多订阅来源/节点池、四链 TAP 真机流量接管、整机重启后可用、启动前置一键修复、多订阅链接管理，并补齐了 Figma 设计与缺口分析。

## 主线代码状态

- main：`0ee699e`（PR #224，整套 E2E 记录）。
- 真机：ASUS RT-AX82U V2 / 3004.388.10_2 / 软件中心 1.9.67 / build9 (`67927cd`) 已安装。内核已停止；`overcommit=2`、`user_reserve=15459`、nvram 原值、配置 Revision 6（来源 sub）。
- 本地 `scripts/dev/verify` EXIT=0；各 PR CI 全绿（见 issue #85）。

## 已完成的里程碑

| 方向 | 结果 | 证据 |
| --- | --- | --- |
| 路由模式真机接管 | LAN TCP REDIRECT、DNS53 DNAT、UDP 非53 TPROXY、bypass 负对照；停止清理/重新接管 | REAL-DEVICE-AX82U-TAKEOVER.md §1–§6 |
| 真机暴露修复 | iptables `-w` 兼容（#186）、观测路径（#187）、通配监听、memo 回收时钟等 | 同上 |
| 整机重启持久化 | ARMv7 Go FIPS entropy 32MiB BSS 缩 1MiB + 32-bit arena 预占去掉（#202/#203），重启后状态读取正常 | ARMv7-GO-FIPS-OVERCOMMIT.md |
| 重启后启动 | 默认 overcommit=2 仍 engine_failed；`overcommit=1` + nvram `bwdpi_enable=0, fc_disable=1` 下成功；四链 TAP 复测通过 | REAL-DEVICE 第四层续/四链复测 |
| 错误提示 | 新 `network_conflict` 结果码与文案（#207）；`engine_memory`（#217） | CENTER.md |
| 启动前置一键 | 「自动调整内存并重试」`router_memory_fix`（#219）；「关闭冲突功能并重试」`router_conflict_fix`（#221）；build8/9 真机验证 | REAL-DEVICE build8/build9 |
| 多订阅链接管理 | 订阅管理页「路由器模式 · 订阅链接」追加/删除；`router_source_add/remove` 走预览确认（#215/#216） | CENTER.md；build6 真机 |
| 观测与测量 | 运行观测、测速窗口、延迟、出口等（#173/#174/#183/#196–#199 等） | REAL-DEVICE 多轮 |
| 其它真机验收 | 10 分钟 idle 资源、DNS 外部解析器泄漏、IPv6 状态、吞吐一次对比、2 客户端并发（#210–#213） | REAL-DEVICE 对应段 |
| 整套 E2E | 06:12–06:15 用用户订阅链接：启动前置一键 → 录入 e2e 来源（版本 5）→ 四链 TAP 通过 → 删除（版本 6）→ 停止还原 | REAL-DEVICE 整套 E2E 段（#224） |
| Figma 设计 | dsh-to-figma 0.5.0 接入 Figma 文件（27 Frame）；补 4 个缺失设计（PV/SM/PRM/PRC）；缺口分析 [UI-GAP-ANALYSIS.md](../design/UI-GAP-ANALYSIS.md) | Figma + docs |

## 当前 UI 缺口（详见 UI-GAP-ANALYSIS.md）

- Figma 六页导航（网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查）只实现了一部分；实际只有三个 tab。
- 订阅池、分流规则、带宽实测三个设计页完全未实现；隐私检查缺设计与实现（本轮已补设计）。
- 当前 `路由模式` 仍是长表单，内部字段名裸露；缺 Figma 中的说明、分步和预览流程。

## 仍为 UNKNOWN / 未做

- 开机自启（当前 boot:false，boot hook 只安全登记）；断电/崩溃恢复演练。
- 长于 10 分钟稳定性、多时段/多节点吞吐、>2 终端/真实 OS 终端并发；DoH/DoT/WebRTC。
- 启用 IPv6 的配置下的验证；卸载残留/升级空间长期策略。
- Figma 缺失页面（PV/SM/PRM/PRC）已设计但尚未落回 HTML/JS 实现。

## 关键文档

- [REAL-DEVICE-AX82U-TAKEOVER.md](../engineering/REAL-DEVICE-AX82U-TAKEOVER.md)
- [ARMv7-GO-FIPS-OVERCOMMIT.md](../engineering/ARMv7-GO-FIPS-OVERCOMMIT.md)
- [CENTER.md](../engineering/CENTER.md)
- [DEVICE-A05-READINESS.md](../engineering/DEVICE-A05-READINESS.md)
- [UI-GAP-ANALYSIS.md](../design/UI-GAP-ANALYSIS.md)


## 收口更新（2026-12-21 晚）
- 最新 main b022793；build12 真机烟测通过。
- 全项目缺口收口：docs/engineering/GAP-CLOSURE-2026-12-21.md；剩余开放项在 GAP-REGISTER。
