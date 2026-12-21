# 真机实测：RT-AX82U V2 路由模式流量接管（脱敏）

日期：2026-12-20　代码基准：main `1de5f93`（树 `7e32cba2`，含 PR #186 两处修复）；观测修复验证基准：main `8b3e978`（PR #187 合入后）
设备：ASUS RT-AX82U V2，固件 `3004.388.10_2`，软件中心 `1.9.67`，内核 `4.19.183`（ARMv7）
安装包：由 `1de5f93` 树构建的 `routepanel.tar.gz`（SHA-256 `f46b7b1693ff72c84a8e1f84b27d37a0c15941a2dac64ade9a8695b7cfbfd4d8`，2650570 B）；观测修复复测用 `8b3e978` 构建包（`8a7e9f179a60067110c15466358b4289976a5d2e157f1ee3c90b637ad947769e`，2651483 B）
说明：本文只记录实测结果与脱敏读数；不包含设备地址、账号口令、订阅链接、节点名或完整出口地址。测试用诊断包仅存于本机临时目录，未入库。

## 一句话结论

在真实华硕固件上， RoutePanel 路由模式**实际接管了 LAN 终端流量并还原了旁路与停止清理**：LAN 客户端 TCP 经 `routepanel_nat` REDIRECT 到本机 23457 并由所选节点出网；UDP 53 经 DNAT 到 192.168.50.1:23453 得到有效 DNS 应答；UDP 非 53 经 `routepanel_mangle` TPROXY 到 23458 并按原始目标回包收到真实应答；bypass 目标未被劫持；停止服务后规则全部清除、LAN 恢复直连；再次启动服务后重新接管。期间发现并修复 3 个真实环境缺陷（通配监听就绪、旧固件 iptables 无 `-w`、运行观测配置路径）。

## 测试拓扑与方法

- 固件内 `veth`/`macvlan`/`ipvlan`/`netns` 不可用（`modprobe veth` 不存在、`ip netns add` ENOENT）；存在 `/dev/net/tun` 与 `tun` 模块。
- 因此用独立 ARMv7 探针程序在路由器上创建 TAP 设备（`rptap0`，`IFF_TAP|IFF_NO_PI`），`ip link set rptap0 master br0 up` 接入 LAN 桥，在用户态构造 ARP/TCP/UDP 帧，以虚构 LAN 客户端（IP `192.168.50.250`、固定测试 MAC、源端口固定）向路由器 LAN 侧发包并回收应答；测试结束删除 TAP，无残留。
- 对照组：路由器本机直连公网探测得到运营商出口（脱敏 `222.244.232.x`，sha256 前 16 位 `728d6a78b1d3cffe`）；经本机 28741 代理端口探测得到节点出口（脱敏 `35.212.143.x`，`d64ec95317e2aad0`）；两者不同，可据此判定 LAN 流量是否经过代理。
- 路由模式配置（版本 2，订阅与节点信息省略）：`allow-lan: true`、`bind-address: "*"`、DNS 启用、`redir 23457`、`tproxy 23458`、mixed `28741`、controller `127.0.0.1:28742`、DNS 监听 `192.168.50.1:23453`、不自动开机。
- NVRAM 前置：原值 `fc_disable=0`、`bwdpi_enable=`（空）、`ctf_disable=`（空）、`wrs_protect_enable=0`、`qos_enable=0`。为通过适配器冲突检查，测试期间改为 `fc_disable=1`、`bwdpi_enable=0` 并 `nvram commit`。还原命令见文末。

## 真实流量证据（全部来自设备安装日志与 iptables 计数器）

### 1. TCP：nat REDIRECT 接管并走节点出口

- LAN TAP 客户端对 `icanhazip.com:80` 完成 TCP 三次握手与 HTTP GET，收到出口 IP 脱敏 `35.212.143.x`，哈希 `d64ec95317e2aad0`，与经 28741 代理探测的节点出口一致，不同于运营商直连出口。
- 同次运行 `routepanel_nat` 规则计数：`REDIRECT tcp ... redir ports 23457` 从 `0 0` 增至 `1 40`（SYN 包命中）；停止后同客户端直连出口变回 `222.244.232.x`（`728d6a78b1d3cffe`，见第 5 节）。

### 2. DNS：nat DNAT UDP/53 接管

- LAN TAP 客户端向 `192.168.50.1:53` 发送 `www.baidu.com` A 查询。
- 应答 `DNS53_OK resp_len=116 id_match=true rcode=0 qd=1 an=4 hash=6cfa7b46c84b src=192.168.50.x`（源地址保持 192.168.50.1:53）。
- `routepanel_nat`：`DNAT udp ... udp dpt:53 /* routepanel */ to:192.168.50.1:23453` 计数 `0 0` → `1 59`；`routepanel_mangle` 的 bypass RETURN 因目的为 LAN 地址命中 +1。

### 3. UDP 非 53：mangle TPROXY 接管并透明回包

- LAN TAP 客户端向 `162.159.200.123:123` 发送 48 字节 NTP 客户端请求（冷路径发送两次）。
- 收到真实 NTP 应答：`UDP123_OK resp_len=48 src=162.159.200.x dst_port=53123 mode=4 hash=8da6b4ca9aa6 sent=2 frames=4`，源 IP/端口保持原始目标 `162.159.200.123:123`。
- `routepanel_mangle`：`TPROXY udp ... TPROXY redirect 0.0.0.0:23458 mark 0x1/0x1` 计数 `0 0` → `2 152`（两次请求均进 TPROXY 链，单包 76 B）。

### 4. bypass 负对照：TCP/UDP 均未被劫持

- LAN TAP 客户端向 `10.200.0.1` 同时发送 UDP（端口 9999）与 TCP SYN（端口 8080）。
- 结果：`BYPASS_DONE target=10.200.0.x udp_sent=true tcp_sent=true udp_resp=0 tcp_resp=0 frames=2`（无应答、未重定向）。
- 计数器：`routepanel_nat` 的 bypass `RETURN tcp` `0 0` → `1 40`，同链 `REDIRECT` 保持 `1 40` 不增；`routepanel_mangle` 的 bypass `RETURN all` `64/16787` → `66/16868`（+2 包），同链 `TPROXY` 保持 `2 152` 不增。TCP 与 UDP 都走了 bypass 分支，没有进入 REDIRECT/TPROXY。

### 5. 停止服务：清理与恢复直连（负对照）

- 页面点击「停止服务」→ 页面显示「代理已停止。已确认配置仍保留，没有改成直连。」「内核已停止 / 未接管」，按钮变「启动服务」。
- 安装诊断包核对设备：`iptables -t nat -L routepanel_nat` 与 `-t mangle -L routepanel_mangle` 均返回 `No chain/target/match by that name`；`ipset list -n` 无 `routepanel*`；`ip rule show` 无 fwmark 159 规则；`ip route show table 159` 为空；进程列表中无核心进程（仅 manager panel）。
- 同客户端 LAN TAP HTTP 探测：`LAN_HTTP_OK exit_masked=222.244.232.x hash=728d6a78b1d3cffe frames=11` —— 回到运营商直连出口，证明停止后 LAN 不再被接管。

### 6. 再次启动：规则重建与重新接管

- 再次点击「启动服务」→ 页面显示「路由器模式运行中 / 内核运行中 / 已记录套用」，内核进程 PID `32609`。
- `routepanel_nat`/`routepanel_mangle` 链、bypass ipset、fwmark 规则恢复；LAN TAP 探测再次得到节点出口 `35.212.143.x` 哈希 `d64ec95317e2aad0`（`LAN_HTTP_OK ... frames=7`）。
- `rptap0` 探针设备运行后自动销毁（`Device "rptap0" does not exist.`）。

## 真机暴露并修复的生产缺陷

| 现象 | 根因 | 修复与回执 |
| --- | --- | --- |
| 首次确认切换路由模式后约 24 秒回退，提示「新配置未生效，已恢复上一个版本」 | `coreproc.ready` 只认 `127.0.0.1:28741`，但 `allow-lan + bind *` 下 mixed 监听 `[::]:28741`，10 秒就绪超时 | PR #186（`64b8e9e`）：`ownsMixed` 接受 127.0.0.1 / 0.0.0.0 / [::] 三种监听且要求 inode 属于子进程；先红测试 `TestWildcardMixedReadiness` 后绿 |
| 就绪修复后切换报 `network_unavailable` | 旧固件 iptables v1.4.15 不支持 `-w`（`unknown option "-w"`），适配器所有带 `-w` 命令失败 | PR #186（`86a3e0e`）：首次探测 `iptables -w -t nat -S`，不支持则去掉 `-w` 执行；`TestWithoutWaitFlag` |
| 运行观测始终「控制器暂不可读」 | coreproc 将 `config.yaml` 写在 `engine/<even\|odd>/core-<rand>/`，观测只读 `engine/<stage>/config.yaml` | PR #187：`centerConfigPath` 按 `/proc/<pid>/fd/4` 定位工作区并回退唯一 `core-*` 目录，保留私有文件校验；新增 `TestPanelControllerWorkspaceLayout`；合入 main `8b3e978` 后部署真机验证，观测恢复可读（见第 7 节） |

## 7. 观测修复部署与真机回读（main `8b3e978`）

- 卸载旧包：日志「RoutePanel 已卸载」，释放 2500KB，jffs 剩余 29408KB。
- 离线安装 `8b3e978` 包（2.5M）：`RoutePanel 0.4.0 已安装`、占用 2492KB、jffs 剩余 26916KB；配对保留（页面显示「已配对」，配置版本 2 保留）。
- 重新放置内核缓存（摘要 `d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68`，21064406 B）后启动服务：页面显示「路由器模式运行中 / 内核运行中 / 已记录套用」，内核进程 3366。
- 运行观测由「控制器暂不可读」变为「只读快照 · 缺读数显示未知。」，实际读到：内核 `Mihomo v1.19.35`、模式 `rule`、实际出口 `sub:0`、策略组 `GLOBAL→DIRECT、pool→sub:0`、来源 `p0`/`sub` 就绪、最近延迟（节点名以 `sub:N` 脱敏，如 `sub:0 908 ms`）；下行/上行/活跃连接仍显示「未知」（页面明确不补造读数）。
- 同版本再次核实 LAN 接管仍生效：`routepanel_nat`/`routepanel_mangle` 链存在，LAN TAP HTTP 探测出口 `35.212.143.x`/`d64ec95317e2aad0`（`frames=7`），`engine/even/core-1636424777` 存在。
- 最后一次复测（d27d7ca）后再次停止服务，设备回到未接管状态；NVRAM 与软件版本以文末「现场还原」为准。

## d27d7ca 复测（PR #196 后，当前 main 最新代码）

2026-12-20/21 在本机重新将 main `d27d7ca`（PR #196 合入真实内核端到端判定与 SOCKS5 UDP 显式启用后）构建为 ARMv7 软件中心包并在同一台 RT-AX82U V2 上复测，验证最新代码仍可接管。

- **包与版本**：d27d7ca 树构建 `routepanel.tar.gz`（SHA-256 `99d4f02923a6024e2f3a8796a942a0d4764f5ec8d608572a7aac5cbe3ab1ca70`，2654326 B）；设备回读 `manager` SHA-256 `23208209d0d1f714a2dee87ed41ac626a8997d268b48ed7d71d845ccdaa0ab4b`，与部署包内 `routepanel-center/manager`（6815906 B）逐字节一致，确认运行的是新构建而非旧包。页面显示 RoutePanel 0.4.0、内核 `Mihomo v1.19.35`。
- **安装与前置**：卸载旧包→离线安装新包；为通过适配器冲突检查，测试期间设置 `fc_disable=1`、`bwdpi_enable=0` 并 `nvram commit`（还原见文末）；内核缓存 `engine/mihomo-v1.19.35.gz` 摘要 `d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68` 保留并复用。

**闭环 1 · 接管（启动服务后）**：
- 规则：`routepanel_nat` DNAT udp/53 `to:192.168.50.1:23453`、REDIRECT tcp `redir ports 23457`；`routepanel_mangle` TPROXY udp `23458 mark 0x1`、bypass RETURN；bypass ipset、fwmark 159 策略路由均在。
- LAN TAP 探针：TCP `LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0`（节点出口，非直连）；DNS `DNS53_OK resp_len=116 id_match=true rcode=0 qd=1 an=4`；UDP NTP `UDP123_OK resp_len=48 src=162.159.200.x mode=4`；bypass `BYPASS_DONE target=10.200.0.x udp_resp=0 tcp_resp=0`。
- 计数器：探针前后 REDIRECT `64→67`、DNAT udp/53 `27→28`、TPROXY `150→151`、bypass RETURN 命中，四类流量均由生产规则转发。

**闭环 2 · 停止归还**：页面「停止服务」→「代理已停止。已确认配置仍保留，没有改成直连。」「内核已停止 / 未接管」；诊断回读 `routepanel_nat`/`routepanel_mangle` 均 `No chain/target/match by that name`、`NO_ROUTEPANEL_SET`、`NO_RULE_159`、仅剩 manager panel 进程；LAN TCP 回落 `222.244.232.x hash=728d6a78b1d3cffe`（运营商直连出口）。

**闭环 3 · 再次接管**：重新「启动服务」，内核新进程 PID `19985`；规则链/ipset/fwmark 159 重建；LAN TCP 再次得到节点出口 `35.212.143.x hash=d64ec95317e2aad0`，DNS53/UDP123/bypass 三项再次通过，计数器重新增长。

- **运行观测**（d27d7ca）：内核 `Mihomo v1.19.35`、模式 `rule`、实际出口 `sub:0`、策略组 `GLOBAL→DIRECT、pool→sub:0`、来源 `p0`/`sub` 就绪、最近延迟有读数；下行/上行/活跃连接仍显示「未知」（页面不补造读数，属 #161 未接项）。
- **边界**：本次仅复测已有配置（版本 2 / 版本 2 路由模式，订阅来源），未改订阅与节点；探针为路由器上 TAP 用户态构造帧，非真实终端浏览器；重启持久化/开机自启、IPv6、吞吐长稳、DNS/WebRTC 泄漏等仍属 UNKNOWN。

## a22c84d 复测（观测并行读取与失败帧修复后）

2026-12-21 将 main `a22c84d`（PR #198）构建为 ARMv7 软件中心包并在同一台 RT-AX82U V2 复测，重点核对运行观测不再把下行、上行、活跃连接恒显示为未知，同时确认路由模式四链仍未回退。

- **包与运行实例**：包 SHA-256 `423f13fdd35643f4b13f533436dc17cf2c639fe7cd3a416383babc94e5708159`（2656387 B）；设备上传日志 MD5 `5e6a36c695912ad06d0821526e71122c` 与本地包一致；设备回读 `manager` SHA-256 `d12304bfbfeed633bfbbb3be08c8fea753b2c6cdbec3f13833e2621fae054238`，与包内 manager 逐字节一致。
- **前置**：卸载旧包后离线安装新包；内核缓存 `mihomo-v1.19.35.gz` 摘要 `d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68` 重新放入 `/tmp/routepanel-center/engine/`；测试期 NVRAM `fc_disable=1`、`bwdpi_enable=0`，结束时已还原。
- **运行观测（本轮核心验收）**：软件中心显示「只读快照 · 缺读数显示未知。」；内核 `Mihomo v1.19.35`、PID `7466`、模式 `rule`、实际出口 `sub:0`、来源 `p0`/`sub` 就绪、最近延迟有读数。下行 `0 B/s`、上行 `0 B/s`、活跃连接 `1` 均为 `observed` 值，不再是「未知」；0 是探针结束后内核当时的真实零速率，不是补造。活动连接读数在状态读与流量首帧并行后能够命中，证明 #161 的恒未知根因修复在真机生效。
- **四链接管**：LAN TAP TCP 得到节点出口 `35.212.143.x`/`d64ec95317e2aad0`（非直连 `222.244.232.x`/`728d6a78b1d3cffe`）；DNS53_OK；UDP123_OK；bypass 目标无应答未被劫持。`routepanel_nat` 的 REDIRECT `0→1`、DNAT udp/53 `0→1`，`routepanel_mangle` 的 TPROXY `0→1`，bypass RETURN 命中；ipset 与 fwmark 159 规则存在。
- **停止归还**：页面显示「代理已停止。已确认配置仍保留，没有改成直连。」「内核已停止 / 未接管」；设备回读两条 `routepanel_*` 链均 `No chain/target/match by that name`、`NO_ROUTEPANEL_SET`、`NO_RULE_159`、无核心进程。
- **现场还原**：NVRAM 回读 `fc_disable=[0]`、`bwdpi_enable=[]`、`ctf_disable=[]`、`wrs_protect_enable=[0]`、`qos_enable=[0]`；设备保留 a22c84d 构建（服务停止、不自动开机）与内核缓存；未恢复配对前备份目录。
- **边界**：本轮未做持续吞吐下的非零速率长时间采样、真实终端浏览器、重启持久化、IPv6、DNS/WebRTC 泄漏与多终端并发；DDNSTO 远程通道在测试中短暂返回子域名错误，重试后恢复，不影响上述设备侧回执。

## 7518f56 复测（memo 回收改用可注入时钟后）

2026-12-21 将 main `7518f56`（PR #199）构建为 ARMv7 软件中心包并在同一台 RT-AX82U V2 复测，重点核对软件中心 memo 回收时钟一致性优化后运行观测仍正常，并完整走一遍安装→接管→停止归还→现场还原闭环。

- **包与运行实例**：包 SHA-256 `312b6cca69f6ddfb6ed5412c2440ceb64767847b9fd8a3cf66090a67b2294e98`（2656483 B）；设备上传日志 MD5 `c24206664115e2809203a239f05ea623` 与本地一致；设备回读 `manager` SHA-256 `f03125650dd128457d3cf6d34a3661f5978174346499955647aed0bf3f0bdc99`，与包内 manager 逐字节一致（本轮 memo 时钟优化使 manager 重新编译）。
- **前置**：上一轮 a22c84d 结束时的「现场还原」把 dbus 注册清成了半卸载态（残留 `uninstall_routepanel.sh`/`webs/Module_routepanel.asp`/`bin/routepanel-center.tar.gz` 与运行中的 manager，但缺 `version`/`install` 键），导致新包 install.sh 静默 exit 1。先用诊断脚本彻底清理（停 manager、删残留、清 dbus），再离线安装新包；随后重新放入内核缓存 `mihomo-v1.19.35.gz`（摘要 `d25c9304...`，21064406 B，mode 0400），重启 manager 后首次内核准备成功。
- **运行观测（本轮核心验收）**：软件中心显示「只读快照 · 缺读数显示未知。」；内核 `Mihomo v1.19.35`、PID `4468`、模式 `rule`、实际出口 `sub:0`、策略组 `GLOBAL→DIRECT、pool→sub:0`、来源 `p0`/`sub` 就绪、最近延迟 `sub:0 1405ms、sub:2 1649ms、sub:3 673ms、sub:4 949ms`。下行 `0 B/s`、上行 `0 B/s`、活跃连接 `0` 均为 `observed` 值，不再是「未知」；memo 回收时钟一致性优化未影响观测读数。
- **停止归还**：页面显示「代理已停止。已确认配置仍保留，没有改成直连。」「内核已停止 / 未接管，没有改成直连」；设备回读两条 `routepanel_*` 链均 `No chain/target/match by that name`、`NO_ROUTEPANEL_SET`、`NO_RULE_159`，服务停止后无核心进程（仅保留插件守护进程 `manager panel`）。
- **现场还原**：NVRAM 回读 `fc_disable=[0]`、`bwdpi_enable=[]`、`ctf_disable=[]`、`wrs_protect_enable=[0]`、`qos_enable=[0]`；设备保留 7518f56 构建（服务停止、不自动开机）与内核缓存；未恢复配对前备份目录。
- **边界**：本轮为「服务启动→运行观测→停止归还」闭环，未做 LAN TAP 四链探针（前两轮已覆盖 TCP/DNS/UDP/bypass，本轮未重复）、持续吞吐非零速率采样、真实终端浏览器、重启持久化、IPv6、DNS/WebRTC 泄漏；DDNSTO 远程通道测试中偶发「无法读取路由器服务列表」，重试后恢复，不影响设备侧回执。

## 整机重启持久化与 ARMv7 FIPS BSS 内存修复（2026-12-21）

- **重启回读**：在 main `a3a3514` 的 0.4.0 安装上整机 reboot；重启后 `softcenter_module_routepanel_install=1`、/koolshare 文件、`/jffs/routepanel-center` 状态与配对均保留；`/tmp` 清空（当前配置「不自动开机」）。随后通过 `/_api/` 的 `routepanel_center.sh` 触发页面路径，`/tmp/routepanel-center/manager` 被重新解出，得到预期 `rp2.locked`（非法 probe 载荷）；无参 manager rc=1、stderr 0 字节。**修复前**同一场景 manager 在 `internal/cpu.doinit` 处 OOM（`out of memory allocating heap arena map`）。
- **修复**：`scripts/merlin/package.py` 用 Go `-overlay` 把 Go 1.26/1.27 的 `crypto/internal/entropy.ScratchBuffer` 从 32 MiB 缩到 1 MiB（`GOFIPS140=off` 不去掉该 BSS）；`scripts/merlin/verify.py` 增加可写 PT_LOAD ≤ 4 MiB 断言。manager 可写段 34,056,888 → 1,551,032 B。真机包 SHA-256 `59ff361b…`，manager `8a63f91c…`（2657963 B）。安装时另发现 Linux 4.19 严格 overcommit 的 `user_reserve_kbytes` 扣除（Go 32-bit arena 预留使 total_vm≈770 MB）；临时 `user_reserve_kbytes=1024` 后安装成功并已恢复 15459。
- **第三层（02:16–02:20 PST）**：真实 ego lite 浏览器复测发现 BSS 修复后「重新核对状态」仍失败（3 秒超时 → 待核对）：Go 32-bit arena 预占（512 MiB + 258 MiB 元数据）使 total_vm≈770 MB → overcommit 扣满 user_reserve 15459 kB → rpc manager(4 MiB) 与冷启动 panel(8.5 MB) 不能共存。overlay 仅对 center manager 把 32-bit `arenaSizes` 置空；build4（sha `d1ebaab8…`，manager `6cbe99…`）安装并整机 reboot 后，默认 sysctl 15459 下页面直接显示「已配对 / 网络总览 / 内核已停止」，panel VSZ 527 MB→16,060 kB。
- **边界**：重启后未自动启动内核/接管流量；已用真实浏览器完成加密 status RPC（页面网络总览），未做重启后的四链流量复测；升级安装时 sysctl 1024 仍是现场临时改动（已恢复 15459）。详见 [ARMv7-GO-FIPS-OVERCOMMIT.md](ARMv7-GO-FIPS-OVERCOMMIT.md)。
- **重启后「启动服务」失败（02:25–02:42 PST）**：两次 start 均结束于 events `Code:"fail"`（02:31:49 / 02:39:38，页面「内核准备失败」，engine_failed）。下载了 21,064,406 B 的 `mihomo-v1.19.35.gz` 到 tmpfs 后 `Committed_AS` 达 249,492 kB（CommitLimit 254,704，allowed≈239,245）→ mihomo 32-bit arena 预占无法分配；sysctl 1024 后 committed 249,844 → 余 3.8MB，status 也再次超时。删 21MB 缓存 + 恢复 15459 后状态读取恢复。详见文档第四层。
- **第四层续（02:49–03:02 PST）——重启后启动服务跑通（需系统放宽）**：`ulimit -v 250000` 对 Go hello 有效但单独不够（coreproc 解压 56MB image 仍计 commit）；`vm.overcommit_memory=1` 后引擎能起，但需 nvram 前置 `bwdpi_enable=0, fc_disable=1`（否则 network_unavailable）。满足后点「启动服务」→「路由器模式运行中 / 内核运行中 / 已记录套用」，events network 02:55:52 → start 02:57:25，mangle 链 / ipset / ip rule 15900 在。点停止 → 归还清空，Committed_AS 187,200。随后恢复 nvram 原值 + overcommit=2；默认下再启仍 engine_failed。
- **重启后四链 TAP 复测（03:07–03:08 PST）**：在 overcommit=1 + nvram 前置下（先启动成功）——TCP `LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0 frames=6`（同轮 direct 对照 222.244.232.x/728d6a78b1d3cffe）；DNS53_OK；UDP123_OK；BYPASS_DONE；计数 REDIRECT 3/160、DNAT udp53 2/140、TPROXY 5/288。停止→清理→恢复原值。
- **build5 真机复验 network_conflict（03:32–03:42 PST）**：安装 main `d675e06` 包（`1fa7b285…`，2,658,083 B，manager sha `5dd63288…`）。overcommit=1 且 nvram 原值（bwdpi_enable 空）→ 启动服务 → 页面显示「路由器有冲突功能未关闭或状态未知（AiProtection / QoS / 流量分析 / 硬件加速）。没有改成直连。请关闭后重试。」（新 `network_conflict` 文案，旧版为 network_unavailable 的「未接线」）；设 `bwdpi_enable=0, fc_disable=1` → 启动成功（内核运行中）→ 停止 → 清理/还原。本轮 router 侧 GitHub 下载很慢（3 分钟仅 0.7MB），改为浏览器上传已锁定的 21,064,406 B gz（sha `d25c9304…`）到 engine 后启动。

## 10 分钟常驻资源采样（2026-12-21 03:49–04:00 PST）

- 条件：build5（main `4a21223`），overcommit=1 + nvram 前置（bwdpi_enable=0, fc_disable=1），缓存启动。
- 每 10 秒采样，58 点 / 600s（uptime 4567→5168）；核心进程为 `/proc/self/fd/3 -d /proc/self/fd/4 -f /proc/self/fd/4/config.yaml`（PID 4344）。
- VmRSS 42,596→42,680 kB（min 41,616，max 46,240）；VmHWM 46,240 kB；Threads 7→8；utime+stime 107→551 = 444 USER_HZ ticks / 600s ≈ 4.44s CPU ≈ 0.74% 单核。
- Committed_AS 297,012–301,880 kB；MemAvailable 185,996–187,356 kB。
- 采样结束时服务仍运行、无新 fail 事件；随后停止→清理→还原（nvram 原值 / overcommit=2 / user_reserve=15459，Committed_AS 186,904）。
- 边界：idle 负载，无持续吞吐；未做主动带宽测速。

## 外部 DNS 泄漏面与 IPv6 状态（2026-12-21 04:05–04:08 PST）

- **IPv6**：`nvram ipv6_service=disabled`；`ip -6 addr show br0` 无地址、无 IPv6 路由、`/proc/net/if_inet6` 无条目。当前配置（固定 `ipv6: false`）无 IPv6 泄漏面；未在启用 IPv6 的配置下验证。
- **DNS**：路由模式运行中，LAN TAP 客户端向外部解析器 `8.8.8.8:53` 与 `114.114.114.114:53` 发 UDP DNS 查询，均得 `DNS53_OK resp_len=116 id_match=true rcode=0 qd=1 an=4`（src 为原目标地址，conntrack 反向 NAT）；`routepanel_nat` 的 `DNAT udp dpt:domain` 计数器 2/118 即本次两次查询。→ 明文 UDP DNS 被 DNAT 到 192.168.50.1:23453，无泄漏到外部解析器。
- 边界：未测 DoH/DoT/DoQ（客户端自带加密解析）与 WebRTC；未在启用 IPv6 的配置下验证。停止后清理并可回退（nvram 原值 / overcommit=2 / user_reserve=15459，Committed_AS 191,216）。

## 主动吞吐对比采样（2026-12-21 04:14–04:17 PST）

- 条件：build5，overcommit=1 + nvram 前置，服务运行中；mixed `:::28741`、controller `127.0.0.1:28742` 在听。
- 路由器本机 curl 经 mixed 代理下载 `https://speed.cloudflare.com/__down?bytes=3000000`：90 s 超时，2,330,304 / 3,000,000 B → **25,891 B/s**（约 25 KiB/s）。
- 同一 URL 不走代理：3,000,000 B / 8.098 s → **370,459 B/s**（约 362 KiB/s）。
- → 这次采样中节点路径约慢 14 倍；单一目标、单次、单节点的对比，不代表总体带宽上限。
- 随后停止 → 清理 → 还原（Committed_AS 191,620）。

## 多客户端并发 TAP 复测（2026-12-21 04:24–04:26 PST）

- 两个独立 TAP 客户端：`rptap0` → 192.168.50.250（MAC …:01）、`rptap1` → 192.168.50.251（MAC …:02），同接 br0。
- **并发 DNS**：两客户端同时向 192.168.50.1:53 发 www.baidu.com 查询 → 均 `DNS53_OK resp_len=116 id_match=true rcode=0 qd=1 an=4`，1 s。
- **并发 TCP**：两客户端同时访问 icanhazip.com → 均 `LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0`，7 s。
- 计数器：`DNAT udp53` 2/118、`REDIRECT tcp` 2/80；无 TAP 残留。
- 随后停止 → 清理 → 还原（Committed_AS 212,540）。
- 边界：2 个 TAP 用户态客户端在同一时刻并发；未验证 >2 终端、真实操作系统终端或长时间并发。

## build6 多订阅链接管理真机验证（2026-12-21 04:55–05:01 PST）

- 安装 main `e637f28` 的 build6（`772223c0…`，2,665,242 B，manager sha `89b1470b…`）。卸载 build5 → 安装；安装后状态保留（Revision 2）。
- overcommit=1 + nvram 前置 → 「启动服务」→ 运行中。打开「订阅管理」：新卡片「路由器模式 · 订阅链接」出现，列表显示 `sub · http · 订阅`，有来源 ID / 订阅链接 / 间隔 / 节点池 / 允许明文 HTTP 输入与「追加订阅链接」；池占位 `pool`。
- 追加：`rsId=sub2`、订阅地址与现有 source 相同（链接不回显，不写入文档）、interval 3600、池 `pool`、勾选明文 → 「追加订阅链接」→ 路由预览：**来源 sub · http · 订阅；sub2 · http · 订阅**，**节点池 pool · select · sub sub2** → 「确认切换」→ applied → **Revision 3**，概览「来源 sub…；sub2…」。
- 删除：在订阅管理点 `sub2` 的「删除」→ 预览（来源只剩 sub、pool 只剩 sub）→ 「确认切换」→ applied → **Revision 4**。
- events：start 1797857926733 → preview 1797857956857 → apply 1797857976129 → preview 1797857999656 → apply 1797858015835 → stop 1797858030696。
- 随后停止 → 无 mihomo/链/ipset/rule → 还原 nvram 原值、overcommit=2、user_reserve=15459（Committed_AS 239,056）；设备配置回到单 source（Revision 4）。
- 边界：sub2 复用了同一条订阅 URL（仅验证多来源管理机制；同源节点重名未作为独立结论）；安装后 engine 缓存被清，需重新用浏览器上传 21,064,406 B gz（sha d25c9304…）。

## build7 engine_memory 真机验证（2026-12-21 05:14–05:16 PST）

- 安装 main `29db44c` 的 build7（`8f5c8543…`，2,665,760 B，manager sha `0dcc1fbe…`）；`user_reserve=15459`、`overcommit_memory=2`、nvram 原值。
- 点「启动服务」→ 状态轮询先显示「待核对」（内存紧张下 3 s 超时）→ 点「重新核对状态」→ 页面显示：**「内核准备失败：路由器启用了严格内存承诺（vm.overcommit_memory=2），可用内存不足。请将 vm.overcommit_memory 设为 1（例如 sysctl -w vm.overcommit_memory=1）后重试。」**（新的 `engine_memory` 结果码/文案在真机生效，不再是笼统 engine_failed）。
- events 新增 `fail` at 1797858951167（05:15:51 PST）；状态为 已配对 / 内核已停止 / 未接管。
- 现场：`overcommit_memory=2`、`user_reserve=15459`、nvram 原值（bwdpi_enable= 空）。

## build8 router_memory_fix 一键前置真机验证（2026-12-21 05:30–05:33 PST）

- 安装 main `589457e` 的 build8（`d5ef35d2…`，2,666,596 B，manager sha `c2d1983c…`）。`overcommit_memory=2`、`user_reserve=15459`、nvram 原值。
- 点「启动服务」→ 先「待核对」→ 重新核对 → 页面显示 `engine_memory` 文案，并出现 **「自动调整内存并重试」** 按钮（prep 显示）。
- 点「自动调整内存并重试」→ `router_memory_fix`：回读 `overcommit=1` → 重试 `router_start` → 内核成功起来 → 因 nvram 原值（bwdpi_enable 空等）→ 页面显示 `network_conflict` 文案（冲突功能…）。
- 设 `bwdpi_enable=0, fc_disable=1`（nvram commit）→ 再点「启动服务」→ 运行中。
- events：fail 05:31:53 → network 05:32:32 → start 05:33:02 → stop 05:33:10。
- 随后停止 → 无 mihomo/链/ipset/rule → 还原 nvram 原值、overcommit=2、user_reserve=15459（Committed_AS 239,488）。
- 边界：一键只修 overcommit 内存前置；nvram 冲突前置仍需用户按提示处理。

## build9 router_conflict_fix 一键关闭冲突功能真机验证（2026-12-21 05:46–05:50 PST）

- 安装 main `67927cd` 的 build9（`f31fc05a…`，2,667,360 B，manager sha `af3142b6…`）；`overcommit=2`、`user_reserve=15459`、nvram 原值。
- 启动服务 → engine_memory → 点「自动调整内存并重试」→ overcommit=1 → 重试 → network_conflict → 页面出现 **「关闭冲突功能并重试」** 按钮。
- 点该按钮 → `router_conflict_fix` → nvram 回读 `wrs_protect_enable=0, qos_enable=0, bwdpi_enable=0, fc_disable=1, ctf_disable=[]` → 重试 `router_start` → **运行中**。
- events：fail 05:48:09 → network 05:48:34 → start 05:49:01 → stop 05:49:20。
- 随后停止 → 无 mihomo/链/ipset/rule → 还原 nvram 原值（bwdpi_enable=、fc_disable=0）、overcommit=2、user_reserve=15459（Committed_AS 238,652）。
- 边界：一键会真实改 nvram 并持久化（关闭 AiProtection/QoS/流量分析/流量缓存等），仅由按钮触发。

## 整套 E2E 单线真机复测（2026-12-21 06:12–06:15 PST，build9 `67927cd`）

用用户提供的订阅链接走完一条用户路径（URL 不写入文档）：起始：已配对 / 内核已停止 / 版本 4（单来源 sub）/ overcommit=2 / user_reserve=15459 / nvram 原值。

1. 点「启动服务」→ `engine_memory` 文案 + 「自动调整内存并重试」→ 点击 → overcommit=1 → `network_conflict` 文案 + 「关闭冲突功能并重试」→ 点击 → nvram `bwdpi_enable=0, fc_disable=1` → **运行中**。
2. 订阅管理 → 路由器模式 · 订阅链接：录入该 URL 为来源 `e2e`（interval 3600、加入 `pool`、允许明文）→ 路由预览「来源 sub · e2e；节点池 pool · select · sub e2e」→ 确认切换 → **版本 5**。
3. TAP 四链复测：TCP `LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0 frames=6`；`DNS53_OK` 116/an4；`UDP123_OK`；`BYPASS_DONE`。计数 DNAT udp53 1/59、REDIRECT tcp 1/40、TPROXY 2/152、bypass RETURN 3/140。
4. 订阅管理 → 删除 e2e → 预览 → 确认切换 → **版本 6**（回到单来源 sub）。
5. 停止 → 无 mihomo/链/ipset/rule → 还原 nvram 原值、overcommit=2、user_reserve=15459（Committed_AS 240,436）。
6. events：fail 06:12:53 → network 06:13:10 → start 06:13:27 → preview 06:13:44 → apply 06:13:57 → preview 06:14:47 → apply 06:14:58 → stop 06:15:05。

边界：`e2e` 来源复用了原有 `sub` 的同一条 URL（未测试第二条不同内容的订阅）；TAP 仍为用户态构造帧。

## CI 回执

- main `1de5f93`（合并 PR #186）run `50617649334` 三 job 全 SUCCESS：`TAKEOVER_RESULT=PASS`、`PRE_APPLY_NOT_TAKEOVER=PASS`、`PRODUCTION_TAKEOVER_RESULT=PASS`、`KERNEL_TAKEOVER_RESULT=PASS`、`TAKEOVER_VERDICT=PASS`、`KERNEL_TPROXY_COUNTER_PKTS=1`、`KERNEL_REDIRECT_COUNTER_PKTS=1`、`ARMV7_CENTER_RESULT=PASS (16 tests)`、`ARMV7_BOTH_RESULT=PASS (35 tests)`。
- PR #186 检查 run（verify / takeover / armv7 panel / GitGuardian）全 SUCCESS。
- main `8b3e978`（合并 PR #187）run `50618777968` 三 job（verify / takeover / armv7 panel）全 SUCCESS；PR #187 检查全 SUCCESS。
- PR #198 检查 7/7 SUCCESS；main `a22c84d` run `50730163272` 三 job（verify / takeover / armv7 panel）全 SUCCESS；本地 Linux 容器 `go test ./...`/`go vet ./...`、center/router 标签测试、race、takeover、ARMv7 18/39 测试、Node 101/101 与独立包 digest `4cc3aba7` 均无回退。
- PR #199 检查（verify / takeover / armv7 panel / GitGuardian）全 SUCCESS；main `7518f56` run `50735497737` 三 job 全 SUCCESS；本地 race、takeover（`TAKEOVER_VERDICT=PASS`）、ARMv7 18/39、Node 101/101、verify.py 独立包 digest `4cc3aba7` 不变、free 8388608 字节均无回退。memo 回收时钟一致性优化仅在 `routepanel_center` 标签内，零触碰独立包字节预算。

## 未做与 UNKNOWN（不把本次实测外推）

- 整机重启后注册/配置/配对保留与页面 RPC 可启动 manager 已做（2026-12-21）；未验证开机自启（当前配置为「不自动开机」）；未做断电/崩溃恢复演练。
- IPv6：`nvram ipv6_service=disabled`，br0 无 IPv6 地址/路由，当前配置（固定 `ipv6: false`）无 IPv6 泄漏面；未在启用 IPv6 的配置下做流量验证。
- 已做 10 分钟 idle 资源采样（2026-12-21：RSS 42.6MB / VmHWM 46.2MB、约 0.74% 单核、线程 7–8）；已做一次 3MB 主动吞吐对比（节点约 25 KiB/s，直连约 362 KiB/s）；未做持续吞吐 / 多时段带宽 / 长于 10 分钟的稳定性；已做明文 UDP DNS 外部解析器泄漏测试（8.8.8.8 / 114.114.114.114 → DNAT 23453，OK）；未做 DoH/DoT、WebRTC 检测；未做独立浏览器直达/视频播放对照。
- 已做 2 个 TAP 客户端同时并发 DNS/TCP 复测（2026-12-21，均成功）；未验证 >2 终端、不同操作系统真实终端或长时间并发；本次 LAN 客户端为 TAP 用户态构造帧。
- 未恢复既有配对备份 `/jffs/routepanel-center.pre-pair-reset`（保留在设备上）；当前配对为本次重装后的浏览器。
- 节点订阅信息、出口地址、设备管理与登录信息不在文档与仓库中出现。

## 现场还原（设备侧，已执行）

1. 页面点击「停止服务」，确认显示「内核已停止 / 未接管」。
2. 已还原 NVRAM 原值并提交，设备回读：`fc_disable=[0]`、`bwdpi_enable=[]`、`ctf_disable=[]`、`wrs_protect_enable=[0]`、`qos_enable=[0]`；nat/mangle 链返回 `No chain/target/match by that name`、无 `routepanel` ipset：
   ```sh
   nvram set fc_disable=0
   nvram set bwdpi_enable=
   nvram commit
   ```
3. 设备当前保留：RoutePanel 0.4.0（`d27d7ca` 构建，manager SHA-256 `23208209d0d1f714a2dee87ed41ac626a8997d268b48ed7d71d845ccdaa0ab4b`）已安装并保持原配对（服务停止、不自动开机）；内核缓存 `engine/mihomo-v1.19.35.gz` 保留；备份目录 `/jffs/routepanel-center.pre-pair-reset` 未改动。
