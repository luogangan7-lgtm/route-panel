# 软件中心命令在进入 Exchange 前被拒绝时的固定回传（#140）— 实现与验证记录

**2026-12-20 UTC** · 分支 `fix/center-lock-rejection` · 基线 `ea5a510`（main）· 归属 #140（关联 #139/#138/#85）

> 修复 #140：管理程序已启动、但共享锁被维护操作占用（或输入读取失败/超长）时，原实现直接退出 1，脚本 `set -e` 中止管道，软件中心收不到拒绝回传，页面只能保持待核对。现在这些情形已能确定命令尚未执行，由管理程序按原请求号单次回传固定拒绝 `rp2.locked`；进入 `Exchange` 后不重复挑战、不重复命令。

## 语义（权威：`docs/adr/0004-paired-center.md`）

- 固定回复地址仍为 `http://127.0.0.1:3030/_resp/<id>`，POST 一次、限时 2 秒、禁用环境代理与重定向；`id` 必须匹配 `^[0-9]{8}$`，否则不发送任何回传。
- 进入 `Exchange` 前确定未执行的三类情况统一回传 `rp2.locked`：
  1. 共享锁 `koolshareLock(false)` 失败（另一项维护操作持有独占锁，或 `/koolshare`、fd 9、`/www/user` 校验不通过）；
  2. 标准输入读取失败；
  3. 输入超过 16384 字节（原实现由 `Exchange` 拒绝后同样回传 `rp2.locked`，现在更早拒绝，不触达挑战文件）。
- 与已配对浏览器不匹配、报文无法认证等 `Exchange` 拒绝共用同一固定拒绝码，不区分锁忙、输入错误或未授权，不向未授权方回显锁状态、输入内容或挑战信息。
- 回传成功时管理程序返回 0（方法脚本正常结束，不触发 `set -e` 中止）；回传失败返回非零，不重试、不改由脚本 `base.sh` 补发（仅 `prepare_center` 失败时脚本才走 `http_response "rp2.locked"`）。
- 进入 `Exchange` 后保持原行为：挑战先消费后分派，业务只执行一次；`Exchange` 报错或结果为空时回传一次 `rp2.locked`，不再次挑战或执行。

## 改动文件

| 文件 | 改动 |
|---|---|
| `cmd/routepanel/center_linux.go` | 抽出 `rpcPanel(f, verb, id, input, lock, reply)`：校验请求号→读输入（上限 16384）→预检失败即单次回传 `rp2.locked`→否则只调用一次 `Exchange` 并回传一次；`command` 的 `rpc` 分支调用它 |
| `cmd/routepanel/panel_linux_test.go` | 新增 `TestPanelRPCRejectsBeforeExchange`：共享锁忙/读取失败/超长输入各只回传一次 `rp2.locked`、不创建挑战；回传失败返回 false 且不重试；未配对 `call` 拒绝与锁忙回复同为 `rp2.locked`；非法请求号不回传；合法 `challenge` 只创建一次挑战并按 `rp2.<token>` 回传 |
| `docs/adr/0004-paired-center.md` | 记录管理程序预检阶段的固定拒绝语义与单次回传边界 |
| `docs/engineering/CENTER-LOCK-REJECTION.md` | 本记录 |

`scripts/merlin/routepanel_center.sh` 不需要改动：管理程序处理拒绝并返回 0 时脚本自然结束；回传失败时管理程序退出非零，脚本中止且不会通过 `base.sh` 二次补发（该方法脚本仅当 `prepare_center` 失败时才使用 `http_response`）。

## 验证证据（E1–E4）

- **E1 编译/lint**：`gofmt -l cmd/routepanel` 空；`go vet ./cmd/routepanel`、`GOOS=linux GOARCH=amd64 go vet -tags=routepanel_center ./cmd/routepanel` PASS。
- **E2 手工**：未接触真实路由器/原 ARMv7 原包锁持有进程（L3 授权范围外，见 WAITING_APPROVAL）；逻辑与回传经注入锁/输入/回复的 Go 测试验证。
- **E3 测试/gate**：
  - 离线 Linux 容器（`--network none`，`GOOS=linux GOARCH=amd64` 交叉编译）：`go test -c -tags=routepanel_center ./cmd/routepanel` 后运行 `TestPanel*` 全部通过（含新增 `TestPanelRPCRejectsBeforeExchange` 及 3 个子用例）；
  - `scripts/dev/verify` EXIT=0（记录于提交后 CI 回执）；
  - CI `armv7 panel (offline QEMU)` 在同一 `TestPanel` 集合内以真实 GOARCH=arm/GOARM=7 测试二进制执行本用例；`verify` job 跑 `go test ./...`。
- **E4 复核/trace**：作者自测 + CI 三 job；跨家族独立复核（E4）仍待另行完成，作者自测不充当 E4。

## CI 回执

- PR #185（head `59020d6b`）三 job 全 SUCCESS：run `50611441028`（`verify`、`takeover (real kernel, isolated)`、`armv7 panel (offline QEMU)`），以及同 head 的 push run `50611424022` 三 job 全 SUCCESS。
- 合并后 main `3ecddfa2da844a020ec0a08b703410fdde221a24`（2026-12-20T10:10:42Z 合并）push run `50611714448` 三 job 全 SUCCESS：
  - `verify`（job `156169333306`）：Node **92/92** pass、fail 0；Go 全包通过；配对包 `019ecef70d251037b0eedd2b5648fe92bd24b6053aa320716c743a558cfbd2f0` / **2649612 B**；Merlin ARM 包 `a8a1b6b9be775c00c278b0fb37ad12e9f2565769189fbf14e2e217605245423e` / 849895 B；页面与所有固定指纹通过。
  - `takeover (real kernel, isolated)`（job `156169333258`）：`TAKEOVER_RESULT=PASS`、`PRODUCTION_TAKEOVER_RESULT=PASS`、`KERNEL_TAKEOVER_RESULT=PASS`、`PRE_APPLY_NOT_TAKEOVER=PASS`，最终 `TAKEOVER_VERDICT=PASS`。
  - `armv7 panel (offline QEMU)`（job `156169333038`）：`ARMV7_BOTH_RESULT=PASS (35 tests)`，退出码 0。
- 回执来源：GitHub Actions API / `gh run view`（2026-12-20 本机复核）。

## 局限与 WAITING_APPROVAL（未越 L3 红线）

1. **原 ARMv7 软件中心原包 + 真实排它锁持有点的端到端复验**（#140 原文的 `dc965741` 隔离夹具）：本机未能启动该隔离夹具；本轮以注入锁/输入/回复的 ARMv7 测试二进制在离线 QEMU 中验证代码路径。真机（#85/A05）属 L3 授权红线，未执行、不报实机通过。
2. **页面文案**：`rp2.locked` 是既有唯一固定拒绝码，合法持有者在锁忙时也会看到与配对不匹配相同的安全提示（不区分原因）；若需更精确但同样不泄漏的提示，需另行修改前端消息表与契约。
3. **跨家族 E4 复核**、真实浏览器 E2E、实机门槛等仍按 `DEVICE-A05-READINESS.md` 与项目办口径保持 WAITING_APPROVAL。
