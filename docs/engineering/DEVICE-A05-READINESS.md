# 实机 A05 / #85 授权前就绪清单（接管闭环已证，剩余项 WAITING_APPROVAL）

日期：2026-12-21Z　代码基准：main `7518f56`（PR #199 合入后）

> 以下是 7518f56 时快照。2026-12-21 后续又完成了整机重启、DNS 泄漏、资源/吞吐与并发验证，见下文「2026-12-21 后续更新」；代码基准已到 main `810aafa`。
状态：**接管闭环已多轮实测**。路由模式 LAN TCP/UDP 接管、bypass、停止清理与重启接管，以及运行观测读数（内核/模式/出口/来源/延迟/上下行/活跃连接）均已真机验证（脱敏记录见 `REAL-DEVICE-AX82U-TAKEOVER.md`，含 `1de5f93`/`8b3e978`/`d27d7ca`/`a22c84d`/`7518f56` 五轮复测）。测试后均已停止服务并还原 NVRAM。重启持久化、IPv6、DNS/WebRTC 泄漏、多终端并发与 CPU/RSS/JFFS 峰值仍为 **WAITING_APPROVAL**。

## 2026-12-21 后续更新：整机重启闭环与其余 UNKNOWN（代码基准 main `2587983`）

后续实测（数值与命令回执见 REAL-DEVICE-AX82U-TAKEOVER.md、ARMv7-GO-FIPS-OVERCOMMIT.md 的对应段落）：

- **整机重启持久化**：ARMv7 Go FIPS entropy BSS 32MiB + 32-bit arena 预占的 overcommit 修复（#202/#203）后，重启后已配对/配置保留、页面 status RPC 可用。
- **重启后「启动服务」**：默认 `vm.overcommit_memory=2` 下仍 `engine_failed`；`vm.overcommit_memory=1` + nvram 前置（`bwdpi_enable=0, fc_disable=1`，+ `ulimit -v 250000` panel）下成功。四链 TAP 复测通过（TCP `hash=d64ec95317e2aad0`、DNS53_OK、UDP123_OK、BYPASS_DONE）。
- **network_conflict 文案**（#207）及 build5 真机复验：overcommit=1 + nvram 原值时显示新冲突文案；设置前置后启动成功。
- **10 分钟 idle 资源采样**：VmRSS 42.6MB / VmHWM 46.2MB / 约 0.74% 单核 / Threads 7–8 / Committed_AS 297–302MB。
- **明文 UDP DNS 泄漏**：向 8.8.8.8:53 / 114.114.114.114:53 的查询被 DNAT 到 192.168.50.1:23453（DNS53_OK，`DNAT udp53` 2/118）；IPv6 `nvram ipv6_service=disabled`、br0 无 IPv6 地址 → 当前配置无 IPv6 泄漏面。
- **主动吞吐单次对比**：mixed 代理 ~25KiB/s vs 直连 ~362KiB/s（单目标单次）。
- **2 个 TAP 客户端并发** DNS/TCP：均成功（DNAT udp53 2/118、REDIRECT tcp 2/80）。
- **多订阅链接管理**（#215/#216，build6 真机）：订阅管理页「路由器模式 · 订阅链接」可列出来源、追加 HTTP 订阅（SourceID/URL/间隔/节点池/允许明文）或删除；`router_source_add/remove` 走同一预览确认（真机 sub2 → Revision 3 → 删除 → Revision 4）。
- **重启后前置一键**（#217/#219/#221，build8/build9 真机）：engine_memory → 「自动调整内存并重试」(`router_memory_fix`, overcommit=1) → network_conflict → 「关闭冲突功能并重试」(`router_conflict_fix`, nvram bwdpi_enable=0/fc_disable=1) → 运行中。

仍未验证 / 仍为 UNKNOWN：

- 开机自启（当前 `boot:false`，boot hook 仅安全登记，不拉起内核）；断电/崩溃恢复演练。
- 长于 10 分钟稳定性、多时段/多节点吞吐、>2 终端或真实 OS 终端并发。
- DoH/DoT/DoQ、WebRTC；在启用 IPv6 的配置下验证。
- 重启后的启动前置已做成页面一键按钮（见上两行）；nvram 冲突修复会真实持久化改 nvram（关闭 AiProtection/QoS/流量分析/流量缓存），仅按钮触发。
- 卸载残留、升级含旧包后的空间余量、nvram 前置的长期取值策略。

## 2026-12-20 真机实测已证（ASUS RT-AX82U V2，固件 3004.388.10_2）

| 项目 | 实测结果 | 证据 |
| --- | --- | --- |
| LAN TCP 接管 | 经 `routepanel_nat` REDIRECT（1 包/40B）到 23457 并由所选节点出网，出口与经 28741 代理探测一致（脱敏 hash `d64ec95317e2aad0`），异于直连出口（`728d6a78b1d3cffe`） | `REAL-DEVICE-AX82U-TAKEOVER.md` §1 |
| LAN UDP 53 DNAT | 查询得到有效应答（`an=4 rcode=0`），`DNAT udp dpt:53` 计数 1 包/59B | 同上 §2 |
| LAN UDP 非 53 TPROXY | NTP 123 收到原始目标回包（48B mode 4），`TPROXY` 计数 2 包/152B | 同上 §3 |
| bypass 负对照 | `10.200.0.1` TCP/UDP 只命中 bypass RETURN，REDIRECT/TPROXY 计数不增 | 同上 §4 |
| 停止清理与恢复直连 | 四条链、ipset、ip rule、table 159 全清；LAN 探测回落直连出口 | 同上 §5 |
| 再次启动接管 | 规则重建，LAN 探测回到节点出口；内核 PID 32609 | 同上 §6 |
| 真机缺陷修复 | 通配监听就绪、旧固件 iptables 无 `-w`（PR #186）；运行观测配置路径（PR #187，合入 `8b3e978` 后部署真机验证：观测由「控制器暂不可读」恢复只读快照，读到内核/模式/实际出口/策略组/延迟） | 同上缺陷表与 §7；main CI run `50617649334`、`50618777968` 全绿 |
| 收尾状态 | 已停止服务并还原 NVRAM（`fc_disable=0`、`bwdpi_enable=` 空、`ctf_disable=` 空）；nat/mangle 链、ipset 全清；保留已安装的 RoutePanel 0.4.0 与原配对 | 同上「现场还原」 |

## 尚未验证（仍需单独授权，不把部分实测外推）

- 重启后持久化与固件开机事件实际调用；断电/异常中断恢复演练。
- CPU/RSS/JFFS 高峰转发量测、吞吐/播放表现、主动带宽测速（`observe_measure` 仅隔离回环窗口）。
- IPv6 流量、DNS/WebRTC 防泄漏、多终端并发与真实浏览器/视频对照。
- 卸载后残留、升级含旧包后的空间余量与 `fc_disable`/`bwdpi_enable` 长期取值策略。

## 已完成的隔离侧前置（有 CI/本地回执）

| 前置 | 证据 | 结果 |
| --- | --- | --- |
| 规则是否真能接管流量 | `.github/workflows/verify.yml` `takeover` job；`docs/engineering/TRAFFIC-TAKEOVER-VERIFICATION.md` | 四链 PASS（TCP REDIRECT / bypass RETURN / UDP53 DNAT / UDP 非53 TPROXY 原始目标回包），规则由 `routernet.actions()` 生成且 golden 断言通过；总判定 `TAKEOVER_VERDICT=PASS` |
| 生产适配器真实内核对账与归还 | `kernel_takeover_test.go`、`kernel_format_test.go`、`verify-takeover.sh` | 生产 `New/Apply/Status/Cleanup` 经真实 `Exec`：Apply 前不接管 → Apply 后四类流量接管 → Cleanup 后归还且无残留；修复真实内核 `ipset`/`iptables -S`/`ip link` 与旧分类不一致（此前会导致 `Status=foreign`、`Cleanup` 拒绝清理） |
| 生产规则生成与隔离规则一致性 | `internal/control/adapters/routernet/takeover_actions_test.go` | `TestTakeoverActionsParity` 29 条 golden 断言，`verify` job 每跑必验 |
| ARMv7 面板离线端到端 | `scripts/dev/verify-armv7-panel.sh`、`armv7 panel (offline QEMU)` job | 15 项 TestPanel + 34 项 TestPanel/TestRouter，无网络 arm/v7 容器全 PASS |
| 观测前后端契约 | `docs/engineering/OBSERVE-INTEGRATION-174-173.md`；card173/card174 证据目录 | 三处错配已修（先红后绿），#173/#174 验收关闭 |
| 观测量化测速隔离闭环 | `docs/engineering/OBSERVE-MEASURE-ISOLATED.md` | `observe_measure` 只读回环 `/traffic` 窗口 + 最新健康延迟，失败/取消零值不伪造；不发起主动下载（真实路径带宽实测仍属 L3 授权） |
| 交付包与页面预算 | `scripts/dev/verify`、`scripts/merlin/verify.py` | verify EXIT=0；配对包 `625924e3…`/2643086 B；页面 58274/65536 B |
| 历史隔离验收 | issue #85 正文已勾选段落（#86/#91/#93/#95~#108 等） | ARMv7 客体冷启动、恢复/回退、RSS/临时盘读数等隔离样本已留存 |

主线 CI 汇总回执：run `50610149761`（main `8c47dda`，PR #184）三 job 全 SUCCESS——`TAKEOVER_VERDICT=PASS`（四链 `TAKEOVER_RESULT=PASS` + 生产适配器 `PRODUCTION_TAKEOVER_RESULT=PASS` + `KERNEL_TAKEOVER_RESULT=PASS`）、ARMv7 `15`/`34` tests PASS、verify Node `92/92` fail 0、paired edition 2649037 B；PR 回执 run `50609904022` / `50609887660`。前一轮 run `50608072476`（`f318735`）同口径全绿；规则生成回执见 PR #182 run `50602417066`。

## 授权前必须逐项核实（#85 未勾选项，均需设备侧权限）

1. 实际存储开销、临时区可执行性、私有套接字与文件权限；升级含旧包后仍须有 8 MiB 余量。
2. 重启后受信内核/程序供给方式；独立管理通路；临时盘与进程映射文件是否重叠；不能把系统页剩余当作全部可分配内存。
3. 有效时间、证书、DNS、独立直连下载、启动事件实际调用、异常中断与可回退的真实存储。
4. 变更前另获授权，留存可回退配置和独立管理通路；**一次只有一个转发者**。
5. 按 #28 验证：启动、关页后转发、退出恢复、卸载、重启、故障；显式回环代理不会自然接管家庭终端。
6. 若获准做性能对照：同一设备/接入点/上游协议下核对实际出口、内核收发、路由器负载；独立记录终端速度与播放表现，不从出口地址推断协议或瓶颈。

## 建议的授权执行顺序与回滚点

- 前置：备份现有配置与独立管理通路可达 → 记录回滚命令 → 确认单转发者 → 留出上面第 1/2 项余量。
- 试运行：单一转发者启用 → 逐项观察 #28 场景 → 任一项失败立即按回滚点恢复原配置并停用。
- 收尾：单独记录机型、固件版本、持久化证据与资源读数；不把隔离样本当作实机读数。

## 明令不做的部分（L3 红线）

真实设备写入、启用固件事件、切换现网、公开发布/上线、真实订阅与真实测速均不在本轮范围。
隔离实证不得外推为「已兼容华硕实机」；本文件不构成授权。
