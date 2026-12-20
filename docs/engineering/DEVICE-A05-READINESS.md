# 实机 A05 / #85 授权前就绪清单（WAITING_APPROVAL）

日期：2026-12-20Z　代码基准：main `8c47dda`
状态：**WAITING_APPROVAL**。本文件只做前置核对与授权清单，不变更任何真实设备、不切换现网、不启用服务、不发布。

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
