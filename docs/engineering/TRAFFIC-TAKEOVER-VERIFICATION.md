# 流量接管能力验证：CI 判定与隔离真实内核实证

日期：2026-12-19（初版）/ 2026-12-20（CI 接入、四链闭环、规则由适配器生成；新增生产适配器内核生命周期判定与真实内核格式修正；授权后真机实测回执）
代码基准：main `8c47dda`（PR #184 合入后的隔离验证）；main `1de5f93`（PR #186 合入后的真机实测）；main `d27d7ca`（PR #196 合入后的第三层真实内核端到端判定）
关联：`internal/control/adapters/routernet/net.go`、`internal/control/adapters/routernet/takeover_actions_test.go`、`internal/control/adapters/routernet/kernel_takeover_test.go`、`internal/control/adapters/routernet/kernel_format_test.go`、`scripts/dev/verify`、`scripts/dev/verify-takeover.sh`、`scripts/dev/verify-armv7-panel.sh`、`.github/workflows/verify.yml`

## 一句话结论

**CI 现在会实际判定「能否接管路由器流量」并给出总判定 `TAKEOVER_VERDICT=PASS/FAIL`：`takeover` job 在 GitHub-hosted `ubuntu-latest` 上跑三层真实内核判定——① 由 `routernet.actions()` 实测生成的 29 条规则（先经 `TestTakeoverActionsParity` golden 断言）四链端到端收发包 `TAKEOVER_RESULT=PASS`；② 生产 `routernet.New/Apply/Status/Cleanup` 经真实 `Exec` 操作内核，验证「未下发不接管 → Apply 后四类流量被接管 → Cleanup 后归还且无残留」`PRODUCTION_TAKEOVER_RESULT=PASS`；③ 生产 `coreconfig.Compile` 导出的路由模式配置交给固定版本真实内核 mihomo v1.19.35，经生产规则验证 LAN TCP/DNS/UDP 真正由 SOCKS5 节点出入、bypass 与接管前负对照、内核计数器命中并归还 `REALCORE_TAKEOVER_RESULT=PASS`。三层任一失败总判定即 FAIL。真实内核输出还暴露并修正了 3 处生产状态分类不一致（之前会让 `Status` 报 foreign、`Cleanup` 拒绝清理自己在真实内核下装的规则）以及 SOCKS5 节点默认不支持 UDP 的编译配置缺陷。边界仍是隔离内核实证，不是华硕实机；A05 实机门槛属 L3 授权红线，未执行、不报兼容。**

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

## 生产适配器内核生命周期判定（`PRODUCTION_TAKEOVER_RESULT` / `TAKEOVER_VERDICT`）

四链用的是 `actions()` 生成的 argv；为证明生产代码自身能装、能认、能清，同一 `takeover` job 追加编译
`internal/control/adapters/routernet/kernel_takeover_test.go`（`-tags=routepanel_kernel`，`GOOS=linux`），
在同一个特权容器内分阶段执行：

- **拓扑**：`client(10.99.0.2)@rpclient2 → veth → veth-r2(10.99.0.1/16)`；`8.8.8.8/32`、`10.200.0.1/32` 加 blackhole，未接管时也不外发。Spec：`Iface=veth-r2, IP=10.99.0.1, Mask=16, Redir=23467, TProxy=23468, DNS=23463`。
- **真实边界**：`kernelRunner` 只把 `modprobe`/`lsmod` 探针合成（容器共享宿主内核模块），所有 `iptables`/`ipset`/`ip` 均走真实 `Exec()`；TPROXY 可用性由同 job 的真实 TPROXY 链独立证明。
- **判定序列**：Apply 前负对照（客户端超时，转发端计数不增，`PRE_APPLY_NOT_TAKEOVER=PASS`）→ 生产 `Apply` 成功且 `Status=applied` → 核对 nat/mangle 链、bypass set、fwmark rule、table 159 路由 → 生产规则下 TCP/DNS/UDP 非53 接管与 bypass 不劫持、原始目标回包、内核计数器 >0 → `Status` 复读仍 applied → 生产 `Cleanup` 成功且 `Status=absent` → 无任何 routepanel 规则/集合/策略路由残留 → 清理后负对照（客户端再次超时、转发端计数不增）。
- **真实内核暴露的生产缺陷（已修，先红后绿）**：
  1. `ipset list`（Revision 7）头部多出 `bucketsize 12`、`initval 0x…`，旧 `headerOK` 直接判 foreign；
  2. `ipset list` 把 `255.255.255.255/32` 打印为 `255.255.255.255`，旧成员比对判 foreign；
  3. `iptables -S` 为 TPROXY 显式打印默认 `--on-ip 0.0.0.0`，旧 `canonicalRule` 认为规则不一致；
  4. `ip link show dev veth-r2` 打印 `veth-r2@ifN:`，旧 `linkOK` 拒绝 peer-backed 链路。
  前 3 项会让生产 `Status` 在真实内核上报 `foreign`、`Cleanup` 拒绝删除自己安装的规则；修正见 `net.go`，回归单测见 `kernel_format_test.go`（`TestClassifySetKernelRevision` / `TestCanonicalRuleDefaultOnIP` / `TestLinkOKPeerSuffix`）。
- **总判定**：`verify-takeover.sh` 仅在四链退出码 0 且 `TAKEOVER_RESULT=PASS`、适配器实验退出码 0 且 `KERNEL_TAKEOVER_RESULT=PASS` 时输出 `TAKEOVER_VERDICT=PASS`，否则非零退出并写 `GITHUB_STEP_SUMMARY`。
- 本地 2026-12-20 实跑：`scripts/dev/verify-takeover.sh` 退出码 0，`TAKEOVER_RESULT=PASS`、`PRODUCTION_TAKEOVER_RESULT=PASS`、`TAKEOVER_VERDICT=PASS`；全部 Go 单测与 `scripts/dev/verify` 通过（paired edition 2649037 B）。

## 真实内核路由模式端到端判定（`REALCORE_TAKEOVER_RESULT`）

前两层证明规则与适配器能操作真实内核，但转发端仍是 Python 假服务。第三层把**生产配置编译器 `coreconfig.Compile`（`-tags=routepanel_router`）导出的真实路由模式配置**交给固定版本的真实内核 mihomo v1.19.35，再由生产 `routernet` 规则接管 LAN 流量，证明编译产物、真实内核与 netfilter 规则能一起把 LAN TCP/DNS/UDP 送到所选 SOCKS5 节点并收回响应：

- **配置来源**：`TestRouterRealCoreFixture` 校验并导出 profile（一个回环 `socks5` 节点 `127.0.0.1:19191`，显式 `udp: true`；`select` 池 `manual`；`DOMAIN,blocked.invalid,REJECT` + `MATCH,manual`；监听 `*:28741/28742`、`redir 23467`、`tproxy 23468`、DNS `10.99.0.1:23463` → `udp://127.0.0.1:5353`）。
- **真实内核固定校验**：`mihomo-linux-amd64-v1.19.35.gz` SHA-256 `1230ba33f77f9da3a79583a4ebaacf12c4fb61884a4e9f178e96ced3f685f72a`（amd64）/ `mihomo-linux-arm64-v1.19.35.gz` SHA-256 `c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94`（arm64），按容器架构从官方 release 下载并校验；仅保存在 job 临时目录与一次性容器内。
- **拓扑**：沿用 `client(10.99.0.2)@rpclient2 → veth → veth-r2(10.99.0.1/16)` 与 `8.8.8.8/32`、`10.200.0.1/32` 黑洞兜底；容器内合成 SOCKS5（CONNECT + UDP ASSOCIATE）与 DNS 解析器只监听回环。
- **判定序列**：mihomo 就绪并核对 `-v` 版本 → 接管前负对照（`REALCORE_PRE_APPLY_NOT_TAKEOVER=PASS`：LAN 客户端 TCP 超时、SOCKS5 上游日志无命中）→ 生产 `routernet` Apply → LAN TCP `8.8.8.8:8080` 经 REDIRECT 到 mihomo 并由 SOCKS5 节点返回 `RP-REALCORE-CONNECT-OK`（上游日志 `CONNECT 8.8.8.8:8080`）→ LAN DNS 查询 `www.example.test` 经 DNAT 到 mihomo DNS（本地解析器收到查询并返回 `203.0.113.7`）→ LAN UDP 非 53 `8.8.8.8:9999` 经 TPROXY 到 mihomo，由 SOCKS5 UDP ASSOCIATE 返回 `RP-REALCORE-UDP-OK` 且源地址保持 `('8.8.8.8', 9999)` → bypass `10.200.0.1` TCP/UDP 均未被接管且上游无记录 → `routepanel_nat` REDIRECT/DNS 与 `routepanel_mangle` TPROXY 计数器均 >0 → 生产 Cleanup 后无残留并 `REALCORE_TAKEOVER_RESULT=PASS`。
- **真实内核暴露的配置缺陷（已修）**：Mihomo 对 `socks5` 节点默认 `udp: false`，第一版编译产物下 LAN UDP 被内核报 `manual UDP is not supported` 并回落 DIRECT。`coreconfig` 现在在 `router` 模式下允许回环 `socks5` 节点显式 `"udp": true`（仅布尔 `true`，输出 `udp: true`）；`loopback`/version 1 和 `http` 节点仍拒绝该字段（`TestRouterLoopbackNodeUDPOptIn`）。修复后 UDP TPROXY 经 SOCKS5 节点成功。
- **本地回执**：`scripts/dev/verify-takeover.sh` 退出码 0，`TAKEOVER_RESULT=PASS`、`PRODUCTION_TAKEOVER_RESULT=PASS`、`REALCORE_TAKEOVER_RESULT=PASS`、`TAKEOVER_VERDICT=PASS`；mihomo 版本 `Mihomo Meta v1.19.35 linux arm64`；真实内核计数器 `redirect=1 dns=1 tproxy=1`。
- **CI 回执**：PR #196 检查 run `50637710625` / `50637689506` 全 SUCCESS；main `d27d7ca` run `50638038025` 三 job（verify / takeover / armv7 panel）SUCCESS。takeover 日志：`真实内核: mihomo v1.19.35 amd64 gzip sha256=1230ba33…f685f72a`、`MIHOMO_VERSION=Mihomo Meta v1.19.35 linux amd64`、`REALCORE_PRE_APPLY_NOT_TAKEOVER=PASS`、`REALCORE_COUNTERS redirect=1 dns=1 tproxy=1`、`REALCORE_TAKEOVER_RESULT=PASS`、`TAKEOVER_VERDICT=PASS`。
- **边界**：容器为隔离特权环境，合成节点与解析器均在回环；不代表真实订阅/出口吞吐或华硕实机验收（实机回执见 `REAL-DEVICE-AX82U-TAKEOVER.md`）。

## CI 接入与真实回执

`.github/workflows/verify.yml` 现有三个 job（push + pull_request 均触发）：

| job | 判定内容 |
| --- | --- |
| `verify` | `scripts/dev/verify` 全门禁（含 `TestTakeoverActionsParity` golden 断言） |
| `takeover (real kernel, isolated)` | 三层真实内核判定：四链 `TAKEOVER_RESULT` + 生产 `New/Apply/Status/Cleanup` `PRODUCTION_TAKEOVER_RESULT` + 编译配置与固定真实内核 mihomo v1.19.35 端到端 `REALCORE_TAKEOVER_RESULT`，总判定 `TAKEOVER_VERDICT=PASS/FAIL` |
| `armv7 panel (offline QEMU)` | `GOARCH=arm GOARM=7` 交叉编译，无网络 arm/v7 容器执行 14 项 TestPanel + 33 项 TestPanel/TestRouter |

关键回执：
- **PR #184 合入 main `8c47dda` 后 main run `50610149761` 三 job 全 SUCCESS**：takeover 输出 `TAKEOVER_VERDICT=PASS`、`PRODUCTION_TAKEOVER_RESULT=PASS`、`KERNEL_TAKEOVER_RESULT=PASS`、`PRE_APPLY_NOT_TAKEOVER=PASS`、四链 `TAKEOVER_RESULT=PASS`，`KERNEL_TPROXY_COUNTER_PKTS=1`、`KERNEL_REDIRECT_COUNTER_PKTS=1`；ARMv7 `ARMV7_CENTER_RESULT=PASS (15 tests)`、`ARMV7_BOTH_RESULT=PASS (34 tests)`；verify Node `92/92` fail 0、paired edition 2649037 B。PR run `50609904022` / `50609887660` 同口径三 job PASS。
- PR #183 合入 main `f318735`（观测测速只读窗口）后 main run `50608072476` 三 job 全 SUCCESS：`TAKEOVER_RESULT=PASS`（四条链）、`ARMV7_CENTER_RESULT=PASS (15 tests)`、`ARMV7_BOTH_RESULT=PASS (34 tests)`、verify Node 92/92；PR run `50607832403` 同口径全绿。
- PR #182 合入 main `772872b` 后 main run `50602682777`：`verify` / `takeover (四条链)` / `armv7 panel` 三 job 全 SUCCESS。PR #182 run `50602417066` 日志含 `规则来源: routernet.actions() 实测生成 29 条（golden 断言 PASS）`、`RULES_APPLIED=29`、`FORWARDER_READY=1`、`TPROXY_COUNTER_PKTS=1`、`REDIRECT_COUNTER_PKTS=1`、`TAKEOVER_RESULT=PASS`。
- PR #181 合入 main `70eb446` 后 main run `50600547858` 三 job 全绿，含 `ARMV7_CENTER_RESULT=PASS (14 tests)`、`ARMV7_BOTH_RESULT=PASS (33 tests)`。
- PR #181 CI run `50600287121`：三 job 全绿（此前 run `50599878052` 因 `qemu-user-static` 无安装候选失败，改用 Docker binfmt 后通过；失败即 FAIL job，无静默跳过）。
- 四链版本：PR #180 合入 main `fee16d4`，main run `50598648821` takeover + verify SUCCESS。
- 三链版本：PR #177/#178 合入 main `4b28ede`，main run `50595614945` SUCCESS。

复现：任一 push/PR 触发三个 job；或本地 `scripts/dev/verify-takeover.sh`（需 Docker + `--privileged` + Go 1.26.11）、`scripts/dev/verify-armv7-panel.sh`（`qemu-arm-static` 或 Docker arm/v7）。
`ubuntu-latest` 是完整 VM（passwordless sudo），支持 `--privileged` 容器与 `ip netns`，无需自托管 runner（旧结论已纠正）。

## 真机实测回执（2026-12-20，授权后执行）

在用户提供真机管理权限并明确授权真机实测后，于 ASUS RT-AX82U V2（固件 `3004.388.10_2`、iptables v1.4.15、内核 4.19.183）完成路由模式实测，详见 `docs/engineering/REAL-DEVICE-AX82U-TAKEOVER.md`：

- LAN 客户端 TCP 经 `routepanel_nat` REDIRECT（计数器 `1 40`）到 23457 并走所选节点出口（脱敏 `35.212.143.x`/`d64ec95317e2aad0`，与经 28741 代理探测一致；直连出口为 `222.244.232.x`/`728d6a78b1d3cffe`）。
- LAN UDP 53 经 DNAT（`1 59`）到 `192.168.50.1:23453`，返回有效 DNS 应答（`an=4 rcode=0`）。
- LAN UDP 非 53（NTP 123）经 TPROXY（`2 152`）到 23458，按原始目标地址回包（48B mode 4 真实应答）。
- bypass 目标 `10.200.0.1` 的 TCP/UDP 均只命中 bypass RETURN，REDIRECT/TPROXY 计数不增。
- 停止服务后四条链、ipset、ip rule、table 159 全清，LAN 客户端回落直连出口；再次启动后规则重建并重新接管（内核 PID 32609）。
- 真机暴露并修复 3 个生产缺陷：通配监听就绪（PR #186 `64b8e9e`）、旧固件 iptables 不支持 `-w`（PR #186 `86a3e0e`）、运行观测读取 `core-*` 工作区配置路径（PR #187，合入 `8b3e978` 后在真机部署验证：观测从「控制器暂不可读」恢复为只读快照，读到内核 `Mihomo v1.19.35`、模式 `rule`、实际出口 `sub:0` 等，下行/上行/活跃连接仍如实显示未知）。
- main `1de5f93` CI run `50617649334`、main `8b3e978` CI run `50618777968` 三 job SUCCESS（`TAKEOVER_VERDICT=PASS`、`PRODUCTION_TAKEOVER_RESULT=PASS`、`KERNEL_TAKEOVER_RESULT=PASS`、ARMv7 `16`/`35` tests PASS）。
- 收尾已停止服务并还原 NVRAM 原值（`fc_disable=0`、`bwdpi_enable=` 空），设备回读规则链/ipset 全清。

## 边界（不越线）

- **CI 自动化判定仍是隔离环境真实内核接管机制**；真机实测记录见 `REAL-DEVICE-AX82U-TAKEOVER.md`，仅覆盖其中列出的项目。真机未验证项（重启持久化与开机事件、IPv6、吞吐/内存/长时间稳定性、DNS/WebRTC 泄漏、真实浏览器与视频播放、多终端并发）仍属 UNKNOWN，不把本次实测外推为全部兼容。
- 真机测试为一次性授权执行，相关凭据、订阅、出口地址不进入仓库与日志；仓库 CI 仍不接触真实路由器。
- 现场为测试改动的 NVRAM（`fc_disable=1`、`bwdpi_enable=0`）与还原命令记录在实测文档；测试后已恢复原值并停止服务。
- 仓库免费 plan 无 branch protection（API 403）：`takeover` check 是「可见且判定」而非「合并前强制」，需主方在付费 plan 上设为必需检查。
- 未做真实浏览器 E2E、跨家族模型独审（本轮为同模型独立只读复核 + golden 断言等非 Claude 已验车道）。
- 本验证不授予实机权限，也不把「代码合入」等同于「已兼容」。
- 运行观测的 `observe_measure`（2026-12-20）仅为回环 controller `/traffic` 计数窗口的只读下载速率 + 最新健康延迟，不发起主动下载、不产生外部流量；真实路径主动带宽实测仍需 L3 授权，见 `docs/engineering/OBSERVE-MEASURE-ISOLATED.md`。
