# 标准安装路径残留自愈：孤儿 manager 回收（根因与修复方案）

日期：2026-12-21　代码基准：main `f0f17bd`（本轮真机验证追加 self-kill 修复，见文末真机回执）

## 一句话结论

软件中心半卸载态（`uninstall_routepanel.sh` 存在但 `install≠1`）下，`install.sh` 调 `remove_owned` → `remove-center`，因**孤儿 manager 进程持有 `/tmp/routepanel-center` 目录的 flock 独占锁**，导致 `shutdown` 优雅停止协议失效，`removeCenter` 的 `stopped()` 永远返回 false，卸载静默 `exit 1`。根因已由代码事实锁定，修复方向明确，真机验证是闭环的最后一环。

## 根因（代码事实锁定）

### 失败链

1. `scripts/merlin/install.sh:44-54`：检测到 `uninstall_routepanel.sh` 存在且 `install≠1`（半卸载态）→ 调 `remove_owned`。
2. `scripts/merlin/verify.sh:38-51` `remove_owned`：第 2 步 `@CLEAN@`（软件中心配对版注入为 `"$manager" remove-center`）。
3. `cmd/routepanel/center_linux.go:301` `commandRemove`：`stopped()` 闭包 = `sendPanel(f, "shutdown") == "stopped"`。
4. `center_linux.go:145` `sendPanel`：先 `DialLocal` 连 broker（`/tmp/routepanel-center/broker` 套接字）；连不上则 `exec.Command(self, "panel")` 启动新 manager，再循环 `DialLocal`。
5. `center_linux.go:316` `listenPanel` → `standalone.ListenLocal(broker)` → `state_linux.go:29` `acquire(dir)` 对 `/tmp/routepanel-center` **目录 fd 加 `flock LOCK_EX|LOCK_NB`**。
6. 孤儿 manager 进程仍持有该目录 flock → 新 manager 的 `acquire` 失败 → `ListenLocal` 失败 → `panel` 退出 → `DialLocal` 永远连不上 → 4 秒超时 → `sendPanel` 返回 nil → `stopped()` false。
7. `network_linux.go:547` `removeCenter`：`stopped()` false → 第 553 行 return false，**不执行 cleanup**（这是 `TestRouterNetworkRemove` 守护的安全红线）→ `remove-center` 失败 → install.sh 静默 `exit 1`。

### 为什么 dbus 缺键不是失败点

`verify.sh:28` `unregister` 对缺失键是幂等的：`current=$(registered_value)` 为空时第 32 行 `[ -z "$current" ] && return 0` 正常返回。所以上一轮「缺 version/install 键」本身不会卡住卸载，真正的卡点是 `remove-center`。

## 修复方案

在 `removeCenter`（或 `commandRemove`）增加一条「优雅停止失败时的安全兜底」：

1. 探测内核（mihomo）进程是否存活（读 `/proc` 或复用 `coreproc` 的进程判断）。
2. 若内核进程已不在（无流量在转发），找到持有 `/tmp/routepanel-center` 目录 flock 的孤儿 manager 进程，`kill` 之（flock 随进程退出自动释放）。
3. flock 释放后重新走 `releaseNet` + `ClearTemporary` cleanup。

### 安全边界（必须遵循，与 `coreproc/reclaim_linux.go` 同一哲学）

- **无法证明归属 → 不回收**：只有确认进程 cmdline 指向 `/tmp/routepanel-center/manager` 且属当前用户（`/proc/<pid>/status` 的 Uid 可读且等于 euid），才允许 kill；uid 不可读一律按「未证明」拒绝。
- **内核仍在转发 → 绝不 kill**：探测到内核进程存活时，保持失败，不回收。
- 复用 `coreproc` 的 0700/0600/同用户/O_NOFOLLOW 多重校验模式。

### 关键安全修正：内核识别必须用 exe 链接，不能用 argv0

内核由 `coreproc.(*workspace).command` 经 `exec.CommandContext(ctx, "/proc/self/fd/3", ...)` 启动，并把解压出的内核二进制命名落盘为 `image`（`coreproc/process_linux.go:286`）。因此内核进程的真实特征：

- argv0 = `/proc/self/fd/3`（不是 `mihomo`）；
- comm = `3`（fd 名）；
- **exe 链接**解析到工作区里的 `image` 文件（稳定身份信号）。

本地容器实验（golang:1.26，真实 `exec` 经 `/proc/self/fd/3`）实测：`argv0="/proc/self/fd/3"`、`comm="3"`、`exe` 指向真实二进制。故早期用 `argv0 == "mihomo"` 判定内核存活的实现在本机恒返回 false，会让「内核仍在转发 → 绝不 kill」红线失效——内核仍在转发时可能误杀孤儿 manager 并连带中断家庭流量。已改为匹配 `exe` 链接 basename ∈ {`image`,`mihomo`}，并新增 `TestCoreStillRunningViaFdExecArgv0` 红测（合成真实 fd-exec argv0 + exe=image，修复前 FAIL、修复后 PASS），确保回归可见。

### 可测试性

- 单元测试用假 `/proc` 目录 + 合成 cmdline/status/exe 链接，验证「内核已停 → 回收孤儿 manager」「内核仍在（含 fd-exec argv0 形态）→ 拒绝回收」「uid 不可读 → 拒绝」等分支。
- `scripts/dev/verify` 已把新增测试纳入 Linux 侧 center+router 门禁（否则 CI 只跑 `^TestPanel|TestRouter`，新增测试不会被执行）。
- 真机验证：用诊断包复现「孤儿 manager 持有 flock」态，验证 kill 安全、cleanup 完成、无规则残留。

## 本地验证状态（E1/E3 已过）

- 代码基准：main `f0f17bd` + 本修复（未提交分支）。
- 针对性测试 8/8 PASS（含安全修正红测）；全量 `go test ./...`、`go vet ./...`、gofmt、center/center+router 标签测试、`scripts/dev/verify` 的 Go 段全绿；Node 101/101。
- `scripts/dev/verify` 已纳入新增 reclaim 测试，CI 可见。
- 架构门禁：本次同时修复 `CHANGELOG.md` 未登记导致的 main CI 红灯（run 50742722429）——白名单加入 `CHANGELOG.md`，并让门禁像 `.git` 一样跳过 `.workbuddy/` 工具目录。

## 真机验证回执（2026-12-21，RT-AX82U V2）

设备：固件 3004.388.10_2 / 软件中心 1.9.67。构造法：诊断包 `nohup $manager panel` 启动常驻 manager 持 flock → 删除 `broker/control.sock` 使 shutdown 连不上 → 调 `$manager remove-center`。

### 第一轮：发现 P0 缺陷（含内核识别修复包 `d8fe2010`）

- 现象：`REMOVE_EXIT=143`（=128+SIGTERM15）、shell 打印 `Terminated`、耗时 4s；孤儿被回收，但 `remove-center` **自身先被 SIGTERM**，cleanup 未走完。
- 根因：`reclaimOrphanManager` 按 `argv0 == <runDir>/manager` 匹配并 kill。真机调用者 `$manager remove-center` 的 argv0 **同样是 manager 路径**（`walkProcesses` 只取 cmdline 第一段），兜底把正在执行的自己一并 SIGTERM。软件中心真实卸载路径（`uninstall_routepanel.sh` → `$manager remove-center`）同样会自杀。
- 为何单测漏掉：合成 `/proc` 中调用者是测试二进制（argv0 非 manager），未还原「调用者 argv0=manager」的真实形态——与内核识别 argv0 缺陷同类。
- 红测 `TestReclaimOrphanManagerSkipsSelf`：修复前 FAIL（signal self pid），修复后 PASS。

### 修复：排除自身 PID

`reclaimOrphanManager` 跳过 `pid == os.Getpid()`；提取 `killProcess` 变量便于测试拦截。reclaim 9/9、全量 `go test ./...`/`go vet`/gofmt/center+router gate 全绿。

### 第二轮：修复后真机通过（新包 `4ec8b2ba`）

- `REMOVE_EXIT=0`（不再 143）、elapsed≈4s、无 `Terminated`；孤儿 manager 被回收（`NO_PROC_AFTER`）、`routepanel_*` 链/ipset/rule 159 全清、NVRAM 原值（`fc_disable=0`/`bwdpi_enable=` 空）。
- 结论：半卸载态孤儿回收真机闭环成立；正常路径（install=1 下 `remove-center` 成功即返回，不进兜底）不受影响，插件页显示「已配对/内核已停止/未接管」正常。

### 未外推边界

- 「内核仍在转发时拒绝回收」红线由代码层红测 `TestRemoveCenterWithReclaimBlockedWhileForwarding` + exe 链接识别（`TestCoreStillRunningViaFdExecArgv0`）覆盖；真机内核当前停止、未接管家庭流量，未在真机构造内核转发中场景，不外推为实机已验证。
- 真机流量接管本身（TCP/DNS/UDP/bypass）属既有五轮已验证能力，本次改动不涉及。

## 与既有诊断脚本的关系

`/private/tmp/rp-device-tools/diag_cleanup.sh` 已用 `kill` 按 `/tmp/routepanel-center/manager` 路径回收孤儿 manager，证明「路径归属 + kill」是可行的安全回收手段；本修复是把这一人工手段固化为 `remove-center` 的自动安全兜底。
