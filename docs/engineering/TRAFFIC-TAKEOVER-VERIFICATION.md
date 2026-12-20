# 流量接管能力验证：CI 现状与隔离真实内核实证

日期：2026-12-19（初版）/ 2026-12-20（CI 接入）
代码基准：`feat/observe-page-174` @ `1946afa36d55e71476ae0ac3442a7018adc8c8be`（tree `a50443f192e5b3f3683397d43cd6efb863d85e3f`）
关联：`internal/control/adapters/routernet/net.go`、`scripts/dev/verify`、`scripts/dev/verify-takeover.sh`、`.github/workflows/verify.yml`

## 一句话结论

**CI 现在会实际判定「能否接管路由器流量」：`takeover` job 在 GitHub-hosted `ubuntu-latest` 上以真实内核 netfilter 下发 routernet 源码规则并收发包，四条链（TCP REDIRECT / bypass RETURN / UDP53 DNAT / UDP 非53 TPROXY 原始目标回包）全部端到端通过，`TAKEOVER_RESULT=PASS`。这不再是 mock 自证，UDP 非 53 TPROXY 不再是「只证规则下发」的半成品。但验证边界是隔离容器真实内核，不是华硕实机；A05 实机交付门槛（CPU/RSS/JFFS、内外网、WebRTC、IPv6、恢复演练）未执行、不报已兼容。**

## 为什么原 CI 证明不了接管

- `scripts/dev/verify` 只做：gofmt、go mod verify、go vet、go test、Node 单测、出包指纹。没有任何真实网络规则下发或流量收发。
- `routernet/net_test.go` 用 `fake` Runner 注入命令输出；`New()` 明确拒绝 nil Runner，注释写明 "so tests cannot fall through to the host network tools"。
- `routernet/review_test.go` 的独审用例验证的是「清理时拒绝伪造/混合规则」等安全性，没有一条证明「规则下发后流量真的被劫持并转发」。
- 本机 macOS 无 iptables/ipset/netns，verify 里 routernet 相关 Linux 测试直接跳过。

因此此前所有「全绿」只说明设计可审阅、单元测试通过，**不构成接管能力的证据**。把 CI 全绿等同于「能接管路由器流量」就是半成品式的误导。

## 本轮补做的隔离真实内核实证

新增 `scripts/dev/verify-takeover.sh`：在特权 Linux 容器（Docker，debian:bookworm-slim）里，用 routernet 源码 `actions()/natRules()/mangleRules()` 逐字对应的规则，建 veth + netns 模拟 LAN 客户端，用真实内核 netfilter 验证。纯隔离，不碰真实路由器/订阅/SSH。

规则（与源码一致）：
- TCP：`nat PREROUTING -i br0 → routepanel_nat → REDIRECT --to-ports 23457`（bypass 集命中 RETURN）
- UDP 非 53：`mangle PREROUTING → TPROXY --on-port 23458 --tproxy-mark 0x1/0x1` + `ip rule fwmark 0x1 lookup 159`
- DNS：UDP/TCP 53 → `DNAT → LANIP:23453`，mangle 先 RETURN 避开 TPROXY
- 绕过：ipset `routepanel_bypass` 含 10/8、192.168/16、203.0.113/24 等

结果（`scripts/dev/verify-takeover.sh` EXIT=0，`TAKEOVER_RESULT=PASS`）：

| 测试 | 操作 | 预期 | 实测 | 内核计数器 |
|---|---|---|---|---|
| 1 TCP 接管 | netns 客户端访问 `8.8.8.8:8080` | 被 REDIRECT 到转发端，双向通信 | 客户端收到 `RP-TAKEOVER-OK`，转发端收到 `HELLO-TAKEOVER` | REDIRECT 1 包/60B |
| 2 bypass 绕过 | 访问 `10.200.0.1:8080`（10/8） | 不被劫持 | 客户端超时（直连未劫持），转发端无新增 REDIR_GOT | RETURN 1 包/60B，REDIRECT 未新增 |
| 3 DNS 接管 | 访问 `8.8.8.8:53` | DNAT 到 23453 | 假 DNS 端收到 `DNS-QUERY`（来自 198.18.0.2），客户端收到 `RP-DNS-OK` | DNAT(UDP53) 1 包/37B |
| 4 UDP 非53 透明代理 | netns 客户端访问 `8.8.8.8:9999` | TPROXY 到 23458，转发端按原始目标回包 | 客户端收到 `RP-TPROXY-UDP-OK FROM:('8.8.8.8',9999)`；转发端 `ORIG:('8.8.8.8',9999)`、`REPLIED_FROM:('8.8.8.8',9999)` | TPROXY 1 包/40B |

UDP 非 53 现在是端到端实证，不再只是规则下发：透明转发端用 `IP_TRANSPARENT=19`（Linux 正确值；15 是 `IP_FREEBIND`，曾因写错导致收不到包）+ `IP_RECVORIGDSTADDR=20` 取原始目标，再以原始目标地址回包，客户端确收到来自 `8.8.8.8:9999` 的应答。另用 `iptables -t mangle -C ... -j TPROXY --on-port 23458 --tproxy-mark 0x1/0x1` 独立核对规则存在（缺失则 FAIL），并打印 mangle 计数器（`TPROXY ... mark 0x1/0x1`）。bypass 集与 `net.go bypassCIDRs(lan)` 一致（源码显式排除 `198.18.0.0/15`，追加实验 LAN `198.18.0.0/16`），不再测源码不会下发的策略。

## 证据与可复现

- 脚本：`scripts/dev/verify-takeover.sh`（需 Docker + `--privileged` 容器能力；Linux 内核需支持 TPROXY/REDIRECT/DNAT）。
- 规则来源可追溯：脚本内规则逐字对应 `routernet/net.go` 的 `bypassNets`/`actions`/`natRules`/`mangleRules`。
- 门禁：新增 `scripts/dev/verify-takeover.sh` 已在 `architecture/boundaries_test.go` 白名单登记；完整 `scripts/dev/verify` EXIT=0、88/88，交付包指纹不变（`e520478f…`/2603702 B）。

## CI 接入（2026-12-20）—— 判定来自真实 CI，不是本地

此前记录写「GitHub 默认 runner 不满足」，**该结论已纠正**：`ubuntu-latest` 是完整 VM（passwordless sudo），不是单 CPU 容器 job，job 步骤直接跑在 VM 上，支持 `--privileged` 容器与 `ip netns`。已验证可用，无需自托管 runner。

- 改动：`.github/workflows/verify.yml` 新增 `takeover` job（push + PR 均触发），`scripts/dev/verify-takeover.sh` 捕获容器退出码并写 `$GITHUB_STEP_SUMMARY`，输出 `TAKEOVER_RESULT=PASS/FAIL`。
- 真实回执：push run `50594150938`（PR #177），job `takeover (real kernel, isolated)` ID `156114327146`，22s 完成，**conclusion=SUCCESS**；两条 job（`verify` ID `156114326920`、`takeover`）均绿。
  - 日志原文：`TCP_RECV: RP-TAKEOVER-OK` / `REDIR_GOT before=1 after=1` / `DNS_RECV: RP-DNS-OK` / `TAKEOVER_RESULT=PASS`。
  - 内核计数器（真实命中）：DNAT udp/53 1 包/37B、bypass RETURN 1 包/60B、REDIRECT 1 包/60B。
  - 判定 SHA：`1946afa36d55e71476ae0ac3442a7018adc8c8be`，tree `a50443f192e5b3f3683397d43cd6efb863d85e3f`；日志可查 `gh run view 50594150938 --log`。
- 复现：任一次 push/PR 到该分支；或本地 `scripts/dev/verify-takeover.sh`（需 Docker + `--privileged`）。
- 限制：仓库为免费 plan，branch protection 不可用（API 403），该 check 目前是「可见且判定」而非「合并前强制」；需要主方在付费 plan 上设为必需检查。

## 四条链闭环（2026-12-20Z）—— UDP 非 53 半成品已消除

此前 UDP 非 53 只证「规则下发」未证「转发链路」，本轮补上端到端：先前失败根因是 Python 里 `IP_TRANSPARENT` 常量写成 15（实为 `IP_FREEBIND`），Linux 正确值是 19；改为 19 后透明 socket 正常收到 TPROXY 包并通过 `IP_RECVORIGDSTADDR` 取回原始目标 `8.8.8.8:9999` 回包。本地与 CI 均验证通过：
- 本地 `scripts/dev/verify-takeover.sh` EXIT=0：`UDP_RECV: RP-TPROXY-UDP-OK FROM: ('8.8.8.8', 9999)`、转发端 `ORIG:('8.8.8.8', 9999)` / `REPLIED_FROM:('8.8.8.8', 9999)`、mangle TPROXY 计数器 1 包/40B。
- buggy 常量诊断记录（15→19）保留在本文件，便于复现与避免回归。
- CI 四链回执：PR #180 单提交全新 PR（旧 #179 因 GitGuardian 按 PR 缓存历史哨兵误报关闭）。run `50598409680`：`takeover` job `156127613294` SUCCESS（24s）、`verify` job `156127613036` SUCCESS（2m13s）、GitGuardian pass。日志含 `UDP_RECV: RP-TPROXY-UDP-OK FROM: ('8.8.8.8', 9999)`、`ORIG:('8.8.8.8', 9999)`、`REPLIED_FROM:('8.8.8.8', 9999)`、mangle TPROXY 1 包/40B、`TAKEOVER_RESULT=PASS`。squash 合入 main `fee16d4`；main run `50598648821` 的 `takeover`（四条链）+ `verify` 均 SUCCESS。

- 前次合入 main 回执（三链版本）：PR #178（后端 #173）与 PR #177（前端 #174 + CI job + 契约修复 + 保真修正）均 squash 合并；main `4b28ede0f5c268ddca184d971ed7ede28ac6cd89`，tree `3d3d9621d559c62ac455b82cd0741593c51607ef`。main 推送 run `50595614945`：`takeover` job `156118866400` SUCCESS、`verify` job `156118866661` SUCCESS。合并前本地合并树复核 verify EXIT=0、配对包 `625924e3…`/2643086 B。

## 边界（不越线）

- 这是**隔离环境真实内核接管机制已证**，不是华硕 RT-AX82U 实机通过。
- A05 实机交付门槛全部未做：CPU/RSS/JFFS 高峰转发量测、DDNSTO 恢复、内外网、DNS/WebRTC 防泄漏、TCP/UDP、IPv6、恢复演练——属 L3 授权红线，需单独授权，未授权不动设备。
- 未读取或修改任何真实路由器、订阅、密钥、SSH；测试目标 IP 与目标端口都在隔离容器内。
- 本验证不授予实机权限，也不把「代码合入」等同于「已兼容」。
