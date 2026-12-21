# ARMv7 Go 1.26 FIPS BSS 与严格 overcommit：整机重启后 manager 无法启动

日期：2026-12-21　代码基准：main `a3a3514`　分支：`fix/armv7-go-fips-bss`

## 一句话结论

Go 1.26/1.27 的 `crypto/internal/entropy.ScratchBuffer` 是 32 MiB 的 `.noptrbss` 静态预留。
在 RT-AX82U V2（`vm.overcommit_memory=2`、无 swap）上它进入 commit charge：整机重启之后
manager 在 `internal/cpu.doinit` 的首次堆分配就 OOM，`GOFIPS140=off` 去不掉它。
设备构建改用 Go 官方 `-overlay` 把 `ScratchBuffer` 从 1<<25 缩到 1<<20（仅构建期补丁，不改
工具链）并在 `verify.py` 增加可写 PT_LOAD ≤ 4 MiB 的断言；修复后 device manager 可执行段从
**34,056,888 B 降到 1,551,032 B**。

缩小 BSS 之后又暴露出第二层原因：Go 32-bit runtime 的 arena 预留使 `mm->total_vm` 约 770 MB，
Linux 4.19 的严格 overcommit 会扣掉 `min(total_vm/32, user_reserve_kbytes)=15,459 kB`，
有效余量只剩几 MB。升级安装时（/tmp 解包临时文件占 commit）仍需临时降低
`/proc/sys/vm/user_reserve_kbytes` 才能装完；装完恢复默认值，整机重启后 manager 可正常启动。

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

## 边界与未做

- 重启后没有验证「自动启动内核/流量接管」：本次只验证插件注册/配置/配对保留与
  页面 RPC 能重新启动 manager；内核必须由用户启动（与当前「不自动开机」配置一致）。
- 重启后未做真实浏览器完整加密 RPC 交互（用非法载荷走到 `rp2.locked`，证明 manager
  已启动并拒绝；未重新走 complete UI run）。
- 升级安装时的 `user_reserve_kbytes` 是现场手工临时改动（已恢复）；代码里尚无自动化。
- IPv6、DNS/WebRTC、多终端并发、吞吐长稳等仍为 UNKNOWN。