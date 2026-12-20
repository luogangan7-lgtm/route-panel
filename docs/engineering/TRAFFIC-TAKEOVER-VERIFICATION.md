# 流量接管能力验证：CI 判定与隔离真实内核实证

日期：2026-12-19（初版）/ 2026-12-20（CI 接入、四链闭环、规则由适配器生成）
代码基准：main `772872b`（PR #182 合入后）
关联：`internal/control/adapters/routernet/net.go`、`internal/control/adapters/routernet/takeover_actions_test.go`、`scripts/dev/verify`、`scripts/dev/verify-takeover.sh`、`scripts/dev/verify-armv7-panel.sh`、`.github/workflows/verify.yml`

## 一句话结论

**CI 现在会实际判定「能否接管路由器流量」：`takeover` job 在 GitHub-hosted `ubuntu-latest` 上执行由 `routernet.actions()` 实测生成的 29 条规则（先经 `TestTakeoverActionsParity` golden 断言），用真实内核 netfilter 收发包，四条链（TCP REDIRECT / bypass RETURN / UDP53 DNAT / UDP 非53 TPROXY 原始目标回包）全部端到端通过，`TAKEOVER_RESULT=PASS`。这不再是 mock 自证，也不再是手工抄规则的半成品。边界仍是隔离内核实证，不是华硕实机；A05 实机门槛属 L3 授权红线，未执行、不报兼容。**

## 为什么原 CI 证明不了接管

- `scripts/dev/verify` 只做 gofmt、go mod verify、go vet、go test、Node 单测、出包指纹；没有真实规则下发或流量收发。
- `routernet/net_test.go` 用 fake Runner 注入命令输出；`New()` 拒绝 nil Runner，注释写明 "so tests cannot fall through to the host network tools"。
- `routernet/review_test.go` 验证的是清理时拒绝伪造/混合规则等安全性，不证明规则下发后流量被劫持并转发。
- 本机 macOS 无 iptables/ipset/netns，verify 里 routernet 的 Linux 专属测试直接跳过。

此前「全绿」只说明设计可审阅、单测通过，不构成接管能力证据；把 CI 全绿等同于能接管流量就是半成品式误导。

## 方法与规则来源（不再手工抄写）

`scripts/dev/verify-takeover.sh` 先在仓库内执行
`RP_RULE_DUMP=... go test -run '^TestTakeoverActionsParity$' ./internal/control/adapters/routernet`：
该测试构造实验拓扑的 `plan`，调用**真实的 `actions(plan)`** 生成 29 条 argv，
与 golden 逐行比对（不一致则 FAIL），并把 argv 写成规则文件。
脚本把规则文件拷贝进特权容器，按数据校验字符白名单后逐 argv 执行（不 eval、不注入）。

实验拓扑：`client(198.18.0.2)@netns → veth-r → router(198.18.0.1)`；接口 `-i veth-r`（并非生产 `br0`）。
规则来自 `bypassCIDRs`/`natRules`/`mangleRules`/`jumpArgv`，包含：
- `ipset routepanel_bypass`：14 个 `bypassNets` + 实验 LAN `198.18.0.0/16`（源码显式排除 `198.18.0.0/15`）
- `nat routepanel_nat`：UDP/TCP 53 DNAT → `198.18.0.1:23453`；bypass RETURN；TCP REDIRECT → `23457`
- `mangle routepanel_mangle`：bypass RETURN、UDP53 RETURN、UDP 非53 `TPROXY --on-port 23458 --tproxy-mark 0x1/0x1`
- `ip route add local 0.0.0.0/0 dev lo table 159`、`ip rule add fwmark 0x1/0x1 lookup 159 priority 15900`
- nat/mangle 的 PREROUTING jump（`-i veth-r -m comment --comment routepanel`）

安全兜底：`--network host` 下规则落在 runner 的 host netns，故对测试目标 `8.8.8.8/32`、`10.200.0.1/32` 加 blackhole 路由——即使规则缺失也不会外发到真实网络；trap cleanup 移除 owned 规则/veth/netns/黑洞路由，runner 结束即销毁。

## 四条链实测结果（`TAKEOVER_RESULT=PASS`）

| 测试 | 操作 | 预期 | 实测 | 内核计数器 |
|---|---|---|---|---|
| 1 TCP 接管 | netns 客户端访问 `8.8.8.8:8080` | REDIRECT 到转发端，双向通信 | 客户端收到 `RP-TAKEOVER-OK` | REDIRECT 1 包/60B |
| 2 bypass 绕过 | 访问 `10.200.0.1:8080`（10/8） | 不被劫持 | 客户端超时，转发端无新增 `REDIR_GOT` | nat RETURN 4 包/240B |
| 3 DNS 接管 | 访问 `8.8.8.8:53` | DNAT 到 23453 | 假 DNS 端收到 `DNS-QUERY`，客户端收到 `RP-DNS-OK` | DNAT(UDP53) 1 包/37B |
| 4 UDP 非53 透明代理 | 访问 `8.8.8.8:9999` | TPROXY 到 23458，按原始目标回包 | 客户端收到 `RP-TPROXY-UDP-OK FROM: ('8.8.8.8', 9999)`；转发端 `ORIG`/`REPLIED_FROM` 均为 `('8.8.8.8', 9999)` | TPROXY 1 包/40B |

判定加固：转发端 `ALL_READY` 就绪等待（不再仅 sleep）、`iptables -C` 独立核对 TPROXY 规则存在、
`TPROXY`/`REDIRECT` 计数器必须 >0、客户端应答源地址必须是原始目标；任一不满足 `FAIL=1` 且脚本非零退出，
`takeover` job 随之失败并写 `GITHUB_STEP_SUMMARY`。

UDP 非 53 端到端的旧失败根因：Python 里 `IP_TRANSPARENT` 写成 15（实为 `IP_FREEBIND`），
Linux 正确值为 19；配合 `IP_RECVORIGDSTADDR=20` 取回原始目标回包。该诊断保留以防回归。

## CI 接入与真实回执

`.github/workflows/verify.yml` 现有三个 job（push + pull_request 均触发）：

| job | 判定内容 |
| --- | --- |
| `verify` | `scripts/dev/verify` 全门禁（含 `TestTakeoverActionsParity` golden 断言） |
| `takeover (real kernel, isolated)` | 四链真实内核收发包，`TAKEOVER_RESULT=PASS/FAIL` |
| `armv7 panel (offline QEMU)` | `GOARCH=arm GOARM=7` 交叉编译，无网络 arm/v7 容器执行 14 项 TestPanel + 33 项 TestPanel/TestRouter |

关键回执：
- PR #183 合入 main `f318735`（观测测速只读窗口）后 main run `50608072476` 三 job 全 SUCCESS：`TAKEOVER_RESULT=PASS`（四条链）、`ARMV7_CENTER_RESULT=PASS (15 tests)`、`ARMV7_BOTH_RESULT=PASS (34 tests)`、verify Node 92/92；PR run `50607832403` 同口径全绿。
- PR #182 合入 main `772872b` 后 main run `50602682777`：`verify` / `takeover (四条链)` / `armv7 panel` 三 job 全 SUCCESS。PR #182 run `50602417066` 日志含 `规则来源: routernet.actions() 实测生成 29 条（golden 断言 PASS）`、`RULES_APPLIED=29`、`FORWARDER_READY=1`、`TPROXY_COUNTER_PKTS=1`、`REDIRECT_COUNTER_PKTS=1`、`TAKEOVER_RESULT=PASS`。
- PR #181 合入 main `70eb446` 后 main run `50600547858` 三 job 全绿，含 `ARMV7_CENTER_RESULT=PASS (14 tests)`、`ARMV7_BOTH_RESULT=PASS (33 tests)`。
- PR #181 CI run `50600287121`：三 job 全绿（此前 run `50599878052` 因 `qemu-user-static` 无安装候选失败，改用 Docker binfmt 后通过；失败即 FAIL job，无静默跳过）。
- 四链版本：PR #180 合入 main `fee16d4`，main run `50598648821` takeover + verify SUCCESS。
- 三链版本：PR #177/#178 合入 main `4b28ede`，main run `50595614945` SUCCESS。

复现：任一 push/PR 触发三个 job；或本地 `scripts/dev/verify-takeover.sh`（需 Docker + `--privileged` + Go 1.26.11）、`scripts/dev/verify-armv7-panel.sh`（`qemu-arm-static` 或 Docker arm/v7）。
`ubuntu-latest` 是完整 VM（passwordless sudo），支持 `--privileged` 容器与 `ip netns`，无需自托管 runner（旧结论已纠正）。

## 边界（不越线）

- 这是**隔离环境真实内核接管机制已证**，不是华硕实机通过。CI 未调用生产 `Adapter.Apply`/`networkLifecycle` 接线，也未注册固件开机事件；生产接线正确性由单测与 golden 断言约束，实机行为仍 UNKNOWN。
- A05 实机门槛全部未做：CPU/RSS/JFFS 高峰转发量测、DDNSTO 恢复、内外网、DNS/WebRTC 防泄漏、TCP/UDP、IPv6、恢复演练——L3 授权红线，需单独授权。见 `docs/engineering/DEVICE-A05-READINESS.md`。
- 未读取或修改任何真实路由器、订阅、密钥、SSH；所有目标 IP/端口仅用于隔离实验，且有 blackhole 兜底。
- 仓库免费 plan 无 branch protection（API 403）：`takeover` check 是「可见且判定」而非「合并前强制」，需主方在付费 plan 上设为必需检查。
- 未做真实浏览器 E2E、跨家族模型独审（本轮为同模型独立只读复核 + golden 断言等非 Claude 已验车道）。
- 本验证不授予实机权限，也不把「代码合入」等同于「已兼容」。
- 运行观测的 `observe_measure`（2026-12-20）仅为回环 controller `/traffic` 计数窗口的只读下载速率 + 最新健康延迟，不发起主动下载、不产生外部流量；真实路径主动带宽实测仍需 L3 授权，见 `docs/engineering/OBSERVE-MEASURE-ISOLATED.md`。
