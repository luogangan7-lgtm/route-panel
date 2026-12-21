# ARMv7 Go 1.26 FIPS BSS 与严格 overcommit：整机重启后 manager 无法启动

日期：2026-12-21　代码基准：main `a3a3514`　分支：`fix/armv7-go-fips-bss`

## 一句话结论

Go 1.26/1.27 的 `crypto/internal/entropy.ScratchBuffer` 是 32 MiB 的 `.noptrbss` 静态预留。
在 RT-AX82U V2（`vm.overcommit_memory=2`、无 swap）上它进入 commit charge：整机重启之后
manager 在 `internal/cpu.doinit` 的首次堆分配就 OOM，`GOFIPS140=off` 去不掉它。
设备构建改用 Go 官方 `-overlay` 把 `ScratchBuffer` 从 1<<25 缩到 1<<20（仅构建期补丁，不改
工具链）并在 `verify.py` 增加可写 PT_LOAD ≤ 4 MiB 的断言；修复后 device manager 可执行段从
**34,056,888 B 降到 1,551,032 B**。

缩小 BSS 之后又暴露出第二层原因：Go 32-bit runtime 的 arena 预占使 `mm->total_vm` 约 770 MB，
Linux 4.19 的严格 overcommit 会扣掉 `min(total_vm/32, user_reserve_kbytes)=15,459 kB`，
有效余量只剩几 MB。升级安装时（/tmp 解包临时文件占 commit）需临时降低
`/proc/sys/vm/user_reserve_kbytes` 才能装完。**后续真机复测发现**：只缩 BSS 仍不够——
重启后 `manager` 可无参启动，但真实浏览器的一次 status 调用（rpc manager + 冷启动 panel）
仍会 OOM；第三层修复通过 overlay 去掉 Go 32-bit 的 512 MiB arena 预占（`center_env` 专用），
整机重启后默认 sysctl 下页面直接读出「已配对 / 网络总览」。见下文「第三层」。

## 真机现象

- 设备：ASUS RT-AX82U V2，固件 `3004.388.10_2`，软件中心 1.9.67，内核 4.19.183，ARMv7。
- 重启前可用的 0.4.0 构建（manager sha256 `4ec8b2ba…`）整机重启后打不开插件：
  `routepanel_center.sh` 取出 manager 后立即退出，日志为
  `fatal error: out of memory allocating heap arena map`（有时更早，
  `runtime: out of memory` / `runtime.sysMapOS`）。
- 初始内存：`CommitLimit 254704 kB`（ratio 50%，无 swap），`Committed_AS 236–239 MB`，
  `MemAvailable ~239 MB`，`vm.overcommit_memory=2`。
- 把 FIPS BSS 缩到 1 MiB 后的构建（manager sha256 `8a63f91c…`）仍在
  `mheap.sysAlloc → sysMapOS` 处 OOM；此时只差几 MB。

## 第一层：FIPS ScratchBuffer 32 MiB 计入 commit

```
go1.26.11 linux/arm GOARM=7 CGO_ENABLED=0
crypto/internal/entropy/v1.0.0/entropy.go:  type ScratchBuffer [1 << 25]byte
```

- 该符号在 `.noptrbss`；未触碰的页不耗物理内存，但 exec 时的 VMA commit charge 按**整个**
  BSS 计算。严格 overcommit 机器上在 `main()` 之前就 OOM。
- `GOFIPS140=off` 不会移除这个静态变量（上游 issue golang/go#81505 已确认）。
- PS：原构建 manager 可写 PT_LOAD `memsz` = **34,056,888 B**；
  通用 standalone controller 同样 34,055,288 B（由新的 verify 断言抓到）。

## 修复改动

- `scripts/merlin/package.py` 的 `armv7_env()`：从 `go env GOROOT` 读
  `src/crypto/internal/entropy/v1.0.0/entropy.go`，把 `type ScratchBuffer [1 << 25]byte` 改为
  `[1 << 20]byte`，并把索引掩码 `(1<<25 - 1)` 同步改成 `(1<<20 - 1)`（只有一个缓冲区的两处定义）。
  用 `go build -overlay` 注入临时替换文件（Go 自带的支持途径），不改 GOROOT；
  设置 `GOFIPS140=off`（设备从不启用 FIPS 模式）；Go 1.28+ 已是 `scratch.Acquire` 瞬时分配
  （已用 go1.28rc1 验证会走 fallback 分支），不再打补丁。
- `scripts/merlin/verify.py`：新增 ELF `writable_load_bytes()` 与
  `assert_small_writable_load()`，对 software-center manager 与 standalone controller 都断言
  可写 PT_LOAD `memsz ≤ 4 MiB`。red log 的 standalone controller 34055288 B，
  green log 通过。
- 本补丁只改构建产物；不涉及独立包 1024 块预算（绿色 verify：`1024 块` 未增、free 8388608 B）。

## 第二层：严格 overcommit 下的 32-bit runtime `total_vm` 扣除

本地（`/private/tmp/linux419-util.c`，Linux 4.19 `mm/util.c`）核对：

```c
allowed = vm_commit_limit();                    // 254704 kB
if (mm) allowed -= min(mm->total_vm / 32, user_reserve_kbytes);   // 15459 kB
```

Go 32-bit `runtime.mallocinit`（`src/runtime/malloc.go`）会 `sysReserve`：
`arenaMetaSize = (1 << arenaBits) * sizeof(heapArena)`（约 258 MB）+ 512 MB 的 heap arena 预留。
这些 PROT_NONE 的 VMA 没有 `VM_WRITE`，不直接 charged，但计入 `mm->total_vm`，
于是每进程的 `allowed` 被扣满 15,459 kB → 有效上限约 **239,245 kB**。

实测：

- 删除本轮诊断遗留的 `/tmp/rpfreshmgr`（6.6 MB：之前 envcheck 解包的 manager 副本）后，
  `Committed_AS` 由 237,528 → 231,392 kB；`/tmp/routepanel-center/manager` 无参运行 rc=1、
  stderr 为空（Go runtime 正常启动，只是 `main` 的 `command()` 拒绝无参 → exit 1）。
- 带着内存余量直接试装（`/tmp/routepanel` 解包 + `/tmp/upload/routepanel.tar.gz` 共约 5 MB）
  仍在第一次 4 MiB arena mmap 处 `runtime: out of memory`。
- 临时 `echo 1024 > /proc/sys/vm/user_reserve_kbytes` → 离线安装成功（17:51:26–29），
  随后 `echo 15459 > /proc/sys/vm/user_reserve_kbytes` 恢复；manager 仍可运行
  （Committed_AS 232,768 kB）。**sysctl 已恢复默认值**。
- 回到整机重启：01:53 调度 `sync; reboot`；01:56:12 回读 `uptime=193.79s`，
  `user_reserve_kbytes=15459`，`Committed_AS=218108 kB`，dbus `install=1` 与 /koolshare 文件、
  /jffs 状态/配对仍在；`/tmp` 已清空（配置与状态都在 /jffs）。
  通过 `/_api/` POST `routepanel_center.sh` 触发页面路径：
  `/tmp/routepanel-center/manager` 重新解出（sha256 `8a63f91c…`），
  非法 probe 载荷得到预期 `rp2.locked`；随后无参运行 manager rc=1、stderr 0 字节，
  `Committed_AS 228208 → 227920 kB`，无残进程。

## 验证证据

- 红→绿（本地 `scripts/merlin/verify.py`，Go 1.26.11）：
  - 红：加了断言、未打 overlay 时 `standalone controller writable segment 34055288 B exceeds 4 MiB`。
  - 绿：`/private/tmp/rp-verify-green-bss.log`；
    末尾 `Paired edition, ARM release … OK 59ff361b… 2657963`、
    `Standalone ARM controller … OK d800c2e1…`、`Cold upgrade with previous pair OK 8388608 bytes free`。
- 真机包：`/private/tmp/rp-device-build3/routepanel.tar.gz`，
  SHA-256 `59ff361b9eaed5f7f75c779a9a3ccf6deeb18b321f9870b1dc14ba868087b6b0`，2,657,963 B；
  manager sha256 `8a63f91ce7d3b17906a6be9648689885a36e06957e90acfde21ed52c7a502916`。
- 真机安装成功回执：软件中心日志 17:51:26–29，安装成功后删除 /tmp/routepanel。
- 设备回读：dbus `softcenter_module_routepanel_install=1`、`version=0.4.0`；
  /koolshare 三文件存在；/jffs/routepanel-center 状态保留；
  无 routepanel 规则/ipset、无 proc、NVRAM `fc_disable=[0]`、`bwdpi_enable=[]`。
- PR #202 检查 run 50775733999（pull_request）与 50775720667（push）三 job 全 SUCCESS（verify、takeover、armv7 panel）；GitGuardian pass。

## 第三层（2026-12-21 后续）：32-bit arena 预占的 total_vm 扣除 → 真实 UI 仍失败

第一层修复（BSS）后用真实浏览器（ego lite）验证发现：**重启后 manager 能被解出，但页面「重新核对状态」
显示「待核对 / 结果未确认」**。定位过程：

- 抓包（page 内 fetch wrapper）：`Module_routepanel.asp` → `/_api` challenge（32 字符）→ `/_api` call
  → 页面 3 秒 `AbortController` 超时 → `/_result/<id>` 返回 -1；稍后 `/_result/<id>` 才有结果（加密未知结果）。
- 直接 `page.fetch` challenge 只要 469 ms；慢的是第一次 call：rpc manager 的 `sendPanel` 要 dial 不存在的 broker →
  启动 `manager panel`（4 秒超时）。手动用 diag 起 `manager panel`：PID 8597、`control.sock` 存在，
  `Committed_AS 228620→237100 kB`（panel ≈8.5 MB）；随后 `manager` 无参 **RC=2** `fatal error: runtime: out of memory`。
- `echo 1024 > /proc/sys/vm/user_reserve_kbytes` 后，页面一次「重新核对状态」成功：已配对 / 网络总览 /
  内核已停止 / 未接管 / 版本 2 / 来源 sub / 节点池 pool / 规则 0 条 / DNS 启用 /
  监听 redir 23457 tproxy 23458 / 开机 不自动开机。kill 掉 panel 的冷启动也能一次成功。
- 恢复 15459 → manager 无参又 RC=2 OOM。此时 allowed 239245 kB、committed 236 MB → 余 ~3 MB < 4 MB arena。
  所以仍是 `mm->total_vm/32` 把 15459 kB 扣满。

### 修复：center manager 的 Go 32-bit arena 预占 overlay

- Go 1.26 `runtime/malloc.go` 的 32-bit 分支先 `arenaSizes := []uintptr{512<<20, 256<<20, 128<<20}`
  预占 arena（PROT_NONE，不计 commit，但计入 `mm->total_vm`），另有 arena 元数据 ~258 MB 的 `sysReserve`。
  total_vm ≈770 MB → `min(total_vm/32, 15459)=15459` 被扣满。
- 用同一个 `go build -overlay` 把这个 slice 改为空：`sysAlloc` 便落到 64-bit 同样使用的 arenaHints
  按需 `sysReserve` 路径。真机 `ps` 的 panel VSZ 从 ~527 MB 降到 **16,060 kB**。
- 该 overlay **只用于 center manager 的 `center_env`**（`center.py` 用它构建）；standalone/trial 的 `env`
  仍只有第一层 entropy patch。原因：standalone 的 1024 块预算恰为零余量（原绿-log 正好 8388608 B），
  任何块数+1 都会触发 `cold upgrade leaves less than 8 MiB`（#136）。
- 改动：`scripts/merlin/package.py` 新增 `center_env = armv7_env(..., arena=True)`；`center.py` 用它。

### 本轮真机复测（02:16–02:20 PST）

- 先 `ks_app_remove.sh` 卸载旧 build3；上传 build4 并用 `ks_tar_install.sh` 安装成功（安装临时 sysctl 1024）。
- 02:16 调度 reboot；02:20:21 DDNSTO 返回；uptime 207.47 s；`user_reserve_kbytes=15459`（默认）；
  `/tmp/routepanel-center/manager` sha `6cbe99…`（新），`manager panel` PID 4727、VSZ 16,060 kB、`control.sock` 在；
  dbus install=1。
- 用 ego lite 浏览器（task space `routepanel-reboot-verify`）登录 → `/Module_routepanel.asp` →
  **直接显示「已配对 / 网络总览 / 内核已停止 / 未接管」**，无需 sysctl。
- 包 sha256 `d1ebaab8e9b6dd5dc75ae89fbff88605c92a031418e562a65b01882137005b2c`，2,657,665 B；
  manager sha256 `6cbe994dc06de0af1cf783d2d2be329535f5ac4499f5338e34146602964a6a9b`（writable 1,551,032 B）。
- 本地 `scripts/dev/verify` EXIT=0：standalone digest 不变 `d800c2e1…`；cold upgrade 8388608 B free；
  center digest `d1ebaab8…`。
## 第四层（2026-12-21 02:25–02:42 PST）：重启后「启动服务」仍 engine_failed

第三层修复后，重启后页面状态读取正常。随后在页面点了「启动服务」(start)：

- 页面进入处理中（operation 7c25c64d… / 之后一次新的 operation），/_api call 返回 working；轮询 status。
  下载 `engine/mihomo-v1.19.35.gz`（21,064,406 B，02:39 出现；下载约 2–6 分钟），随后 engine 出现 even/odd 目录。
- 之后 events 新增两条 `{"Code":"fail"}`：**02:31:49** 与 **02:39:38**；页面显示
  「内核准备失败。请检查路由器可用内存和下载连接，稍后重试。」（`engine_failed`）。
- 失败时 `Committed_AS 249,492 kB`（CommitLimit 254,704）→ 默认 user_reserve_kbytes=15459 时
  allowed≈239,245 kB 已被超过 → mihomo（Go 32-bit，**同样的 arena 预占**）起不来。
  把 user_reserve_kbytes 设 1024（allowed 253,680）后 committed 249,844 → 仅余 3.8MB，
  连 status RPC 也再次超时（页面「待核对」），未能验证能否起。
- 删掉 21MB 的 tmpfs 缓存、恢复 15459 后 committed 229,768 → 页面状态读取恢复正常
  （已配对 / 内核已停止 / 内核准备失败提示）。
- 结论：**重启后启动内核未通过**。21MB core 缓存在 tmpfs 里按 shmem 计入 commit，加上 mihomo 的
  32-bit arena 预占，默认预算下起不来；coreproc 不捕获 mihomo stderr（无直接 OOM 文本；以上是
  Commit/allow 数值与失败时点一致）。修复方向（缓存不落 tmpfs、放宽/自动化 overcommit 预算等）未定。
## 第四层续（2026-12-21 02:49–03:02 PST）：sysctl + nvram 前置跑通重启后「启动服务」

### RLIMIT_AS 实测（Go 1.26 hello）

把此前 Go 1.26.11 armv7 hello（无 overlay）放到 /tmp/gohello-test：无 limit → RC=2
`runtime: out of memory`；`ulimit -v 250000` → GOHELLO_OK；`ulimit -v 200000` → GOHELLO_OK；
`ulimit -v 300000` → RC=2 OOM。32-bit arena 预留（~258MB 元数据 + 512MB arena）可以用
RLIMIT_AS 让 sysReserve 失败回退；但 300MB 仍允许 258MB 元数据 → 仍扣满 user_reserve。

### panel 在 RLIMIT_AS=250000 下重启 + 缓存 core

- 用 `ulimit -v 250000; ... manager panel` 重启 panel（PID 11715，VSZ 16,060 kB）→ status 正常。
- wget 直下 `mihomo-v1.19.35.gz`（21,064,406 B；sha256 `d25c9304…` 匹配）置于 engine/（0400）。
- 点「启动服务」→ 数秒内 fail（events 02:54:49）。原因：`coreproc.GzipImage.open` 把 21MB gz 解压成
  `image` 56,164,478 B（tmpfs shmem，仍计入 Committed_AS）→ commit 仍爆；RLIMIT_AS 只管单进程
  地址空间，管不到 shmem。

### vm.overcommit_memory=1 → 越过引擎 → 遇 nvram 前置

- `echo 1 > /proc/sys/vm/overcommit_memory` → 点「启动服务」→ 不再是 engine_failed，而是
  「路由器网络尚未接线。没有改成直连。请核对已确认配置。」（network_unavailable）。
- nvram 回读：`wrs_protect_enable=0`、`qos_enable=0`、**`bwdpi_enable=""`**、`fc_disable=0`、
  `ctf_disable=""`。`routernet.evalConflicts` 要求 wrs/qos/bwdpi ∈{0,1}（bwdpi 空 → ErrUnknown →
  mapNet → network_unavailable），且加速项需关（fc_disable=1 或 ctf_disable=1）。
- `nvram set bwdpi_enable=0; nvram set fc_disable=1; nvram commit` 后再点「启动服务」：**成功**。
  页面「路由器模式运行中 / 内核运行中 / 已记录套用」；events：network 02:55:52 → start 02:57:25；
  `iptables -t mangle -S` 有 routepanel_mangle、ipset routepanel_bypass、ip rule 15900；
  Committed_AS 296,524（overcommit=1）。
- 点「停止服务」：页面「代理已停止。已确认配置仍保留，没有改成直连。」；无 mihomo、无链、无 ipset、
  无 rule；Committed_AS 187,200。
- 现场还原：nvram `bwdpi_enable=` / `fc_disable=0`，`vm.overcommit_memory=2`，user_reserve_kbytes=15459。
- 随后在 overcommit=2、Committed_AS 186,716 下再点启动 → 仍 engine_failed（02:58:42）。
  56MB image 再加进来仍顶穿。

### 结论（重启后启动服务的前提）

- 默认 `vm.overcommit_memory=2`：engine_failed，无法启动。
- 放宽 `vm.overcommit_memory=1` 后：内核能起；但需 nvram 前置 `bwdpi_enable=0, fc_disable=1`
  （否则 network_unavailable）。
- RLIMIT_AS 单独不足：coreproc 解压的 56MB image（tmpfs shmem）仍计 commit。
- 以上均为现场手工临时改动，**未自动化**；未做四链 TAP 流量复测；未验证 overcommit=1 下长期运行。
### 重启后四链 TAP 流量复测（2026-12-21 03:07–03:08 PST）

在 overcommit=1 + nvram 前置（bwdpi_enable=0, fc_disable=1）下启动成功后，用 TAP 用户态探针
（`rptap0` 接入 br0，虚构 LAN 客户端 192.168.50.250）复测四链：

- **TCP**：`LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0 frames=6`（节点出口，与重启前一致）；
  同轮 direct 对照 `MODE direct … EXIT_MASKED 222.244.232.x EXIT_HASH 728d6a78b1d3cffe`（直连出口，不同）。
- **DNS**：`DNS53_OK resp_len=116 id_match=true rcode=0 qd=1 an=4 hash=287d39c6cde6 src=192.168.50.x frames=3`。
- **NTP**：`UDP123_OK resp_len=48 src=162.159.200.x dst_port=53123 mode=4 hash=1ba60ec40756 sent=1 frames=3`。
- **bypass**：`BYPASS_DONE target=10.200.0.x udp_sent=true tcp_sent=true udp_resp=0 tcp_resp=0 frames=1`。
- **计数器**：nat REDIRECT 3/160、DNAT udp53 2/140、mangle TPROXY 5/288、bypass RETURN 14/3163。
- 停止后：无 mihomo、无链/ipset/rule；nvram 原值 + overcommit=2 恢复；Committed_AS 209,656。

→ **重启后四链 TAP 复测通过**（前提仍是上述 overcommit / nvram / 缓存前置）。

后续 UI 改动：`routernet` 的 conflict 检查失败（ErrUnknown/ErrConflict 且 Step=conflict）现在映射为 `network_conflict`，页面提示冲突功能（AiProtection / QoS / 流量分析 / 硬件加速）请关闭后重试，而不是笼统的 `network_unavailable`。

启动失败提示：`router_start` / `router_preview` / `router_rollback` 的 holdCore 失败在 `vm.overcommit_memory=2` 时改为返回 `engine_memory`（新文案提示把 vm.overcommit_memory 设为 1 后重试），其它引擎失败仍是 `engine_failed`。

真机复验（build5 / main `d675e06`，03:32–03:42 PST）：overcommit=1 + nvram 原值时点启动服务，页面收到并显示新文案「路由器有冲突功能未关闭或状态未知（AiProtection / QoS / 流量分析 / 硬件加速）。没有改成直连。请关闭后重试。」；设 bwdpi_enable=0、fc_disable=1 后启动成功，停止并还原。
## 边界与未做

- 重启后没有验证「自动启动内核/流量接管」：本次只验证插件注册/配置/配对保留与
  页面 RPC 能重新启动 manager；内核必须由用户启动（与当前「不自动开机」配置一致）。
- 第三层修复后已用真实浏览器（ego lite）完成加密 status RPC，页面显示「已配对 / 网络总览」；
  重启后「启动服务」已尝试两次均 engine_failed（见第四层），未做四链流量复测。
- 升级安装时的 `user_reserve_kbytes` 仍是现场手工临时改动（安装时 1024，装后 15459；重启后默认 15459）；
  代码里尚无自动化，默认 sysctl 下靠 arena overlay 工作。
- IPv6、DNS/WebRTC、多终端并发、吞吐长稳等仍为 UNKNOWN。

`engine_memory` 之后页面还有「自动调整内存并重试」按钮 → `router_memory_fix`：把 /proc/sys/vm/overcommit_memory 写成 1 后直接重试 router_start（写失败返回 precondition_failed）。写入只影响本次启动（重启后回到固件值）。


`network_conflict` 后页面还新增「关闭冲突功能并重试」按钮 → `router_conflict_fix`：设 nvram `wrs_protect_enable=0, qos_enable=0, bwdpi_enable=0, fc_disable=1`（ctf_disable 0→1）并 commit，然后重试 router_start（nvram 失败 → precondition_failed）。
