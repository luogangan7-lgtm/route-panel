# 流量接管能力验证：CI 现状与隔离真实内核实证

日期：2026-12-19
代码基准：`feat/observe-page-174` @ `6b97d8a`（含 #174 前端 + 证据文档）
关联：`internal/control/adapters/routernet/net.go`、`scripts/dev/verify`、`scripts/dev/verify-takeover.sh`

## 一句话结论

**当前 CI 不能证明「能接管路由器流量」——它从不下发真实 netfilter 规则，routernet 的全部测试用注入 mock Runner。本轮补上了一条隔离环境的真实内核实证：routernet 源码下发的确切规则能真实劫持 TCP、绕过私网、DNAT DNS，三条链全部双向通信成功。但这仍是隔离容器，不是华硕实机；A05 实机交付门槛（CPU/RSS/JFFS、DNS 防泄漏、内外网、WebRTC、TCP/UDP、IPv6、恢复演练）未获授权，未执行，不报已兼容。**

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

TPROXY 规则本身也在容器内真实下发成功（`iptables -t mangle -A ... -j TPROXY ...` 通过），但 UDP 非 53 的双向转发需转发端 `IP_TRANSPARENT` socket 绑定原始目标，本脚本未覆盖该收发端细节，故 UDP 非 53 标为「规则已证下发、转发链路未端到端测」。

## 证据与可复现

- 脚本：`scripts/dev/verify-takeover.sh`（需 Docker + `--privileged` 容器能力；Linux 内核需支持 TPROXY/REDIRECT/DNAT）。
- 规则来源可追溯：脚本内规则逐字对应 `routernet/net.go` 的 `bypassNets`/`actions`/`natRules`/`mangleRules`。
- 门禁：新增 `scripts/dev/verify-takeover.sh` 已在 `architecture/boundaries_test.go` 白名单登记；完整 `scripts/dev/verify` EXIT=0、88/88，交付包指纹不变（`e520478f…`/2603702 B）。
- 本脚本可集成 CI，但需要能跑 `--privileged` 容器的 runner；GitHub 默认 runner 不满足，需自托管特权 runner 或等效沙箱。

## 边界（不越线）

- 这是**隔离环境真实内核接管机制已证**，不是华硕 RT-AX82U 实机通过。
- A05 实机交付门槛全部未做：CPU/RSS/JFFS 高峰转发量测、DDNSTO 恢复、内外网、DNS/WebRTC 防泄漏、TCP/UDP、IPv6、恢复演练——属 L3 授权红线，需单独授权，未授权不动设备。
- 未读取或修改任何真实路由器、订阅、密钥、SSH；测试目标 IP 与目标端口都在隔离容器内。
- 本验证不授予实机权限，也不把「代码合入」等同于「已兼容」。
