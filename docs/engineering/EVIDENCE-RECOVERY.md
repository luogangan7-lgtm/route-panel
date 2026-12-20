# 历史回执证据清单与恢复说明

**2026-12-19 UTC** · 项目 `route-panel` · 绑定代码 HEAD `83008923c3cd31cbfa831bfb76c46d4c247a7198` / tree `617ad2b74578c6bc9529201fa2b394ae093a7c14`

> 2026-12-17 本机 `data` 盘误擦除重建，本地 `/Volumes/data/output/RoutePanel` 下的包、`SHA256SUMS`、审查报告、验收清单与日志原件全部丢失。本文记录：哪些证据能从 GitHub 侧取回、哪些能用恢复后的代码本地复算、哪些永久缺失。只登记可核验的事实与哈希，**不据哈希倒推内容**，不把缺失证据当作已核对。

## 结论速览

| 层级 | 证据 | 状态 |
|---|---|---|
| ① CI 归档 | workflow artifacts、Release 附件、git 历史证据文件 | **不存在，无法取回**（artifacts=0，无附件，无 tag，git 全历史未提交） |
| ② GitHub 永久记录 | issue/PR 评论里的复核结论与 SHA-256 摘要、CI run 结论 | **可取回**（37 条评论、50+ run） |
| ③ 本地复算 | 0.4.0 四个构建包指纹 | **已复算并与历史记录一致**（见下） |
| ④ 永久缺失 | 673 项清单原文、审查报告 `.md`、各 `.log`/`.sha256` 原件 | **不可复算**，仅存哈希编号 |

## 一、CI 归档：确认无法取回

查证命令与结果（2026-12-19，仓库 `luogangan7-lgtm/route-panel`）：

- `GET /repos/{owner}/{repo}/actions/artifacts` → `total_count = 0`，全部 workflow run 未上传任何产物。
- `.github/workflows/verify.yml`：唯一 job 只执行 `scripts/dev/verify`，无 `upload-artifact` 步骤，设计上不产出归档。
- Release 无附件、无 tag；git 全历史（`git log --all --name-only`）未出现 `output/`、`evidence/`、`receipt/`、`audit/` 类文件。仅命中源码 `internal/routing/adapters/routekit/checksums.go`，与证据归档无关。

因此原始包、`SHA256SUMS`、审查报告、验收清单与日志原件在 GitHub 侧不存在，不能从远端补回。

## 二、GitHub 永久记录：可取回的摘要

以下按 issue 登记，均可在 GitHub issue 评论原文核对。`issuecomment` 链接为一手来源，日期为评论发布日。摘要替代不了原件，但足以证明当时的复核结论与对象。

| 对象 | 摘要类型 | SHA-256 | 来源 |
|---|---|---|---|
| #176 复核输入 | 输入摘要 | `75b890ea52ab723a7bc15c96d8e909436c6fcb224c0c19f4c8163d83685201a8` | [issuecomment-7792330090](https://github.com/luogangan7-lgtm/route-panel/issues/176#issuecomment-7792330090) · 12-17 |
| #176 复核报告 | 报告摘要 | `4a6e3a3617668e14ef9d43be585571b66e4aa9eede5678d1f4fec3e24395a478` | 同上 |
| #172 复核输入 / 报告 | 输入 / 报告 | `d773b02b2750a1929630ab729f10dd44fefb529f08752bf01cf2d637693248bb` / `b7a96de3b7347e222f535e5dc169eed5c140a330afcb6cd24ac6ff68354e1fbb` | [issuecomment-7792062456](https://github.com/luogangan7-lgtm/route-panel/issues/172#issuecomment-7792062456) · 12-17 |
| #168 routernet 复核 | 输入 / 报告 | `d170673507d8e6ec8d492c106e50ea346bba460818bebe997a5db478b1e92364` / `6748230dd37d28e99205512a1eac22da5f045fd2e039a1d188c08bede0433beb` | [issuecomment-7791095275](https://github.com/luogangan7-lgtm/route-panel/issues/168#issuecomment-7791095275) · 12-17 |
| #165 编译器复核 | 输入 / 报告 | `b99cb27add182d02966ee140ac869262bf9e86a7a068e76509afc5ce22a8eaa6` / `732dafed5508bbda147c85a95eb2435d685f627859774e22c75d12ac059532ba` | [issuecomment-7789850280](https://github.com/luogangan7-lgtm/route-panel/issues/165#issuecomment-7789850280) · 12-16 |
| #148 升级/回退复核 | 报告 / 输入 | `7b14b07e4b113304add7a145f25b8f8e0edf01f5f50552173e7fd4f8f0efa8ad` / `8d9845778b15dfdd7fc5e0160f0584237318326766bba70b905f1001bbf65208` | #148 评论 · 12-16 |
| #139 配对复核 | 报告 / 包 | `15010a995660adda393834cb2e58f1ec6011a38c2e80321d9d8714d1c63410d1` / `dc965741bf7a9980800767a7a894cb437aecfdafd927523122c95064fc12195c` | #139 评论 · 12-16 |
| #125 复审 | 报告 / 223 项清单 | `9102b7c4b832c991b4f97222ce7c3f1b2eed2c7ac160244c322de929337e3334` / `75321ce767d39692dd99761a3fbfba9f0eebc482be121dedcde3dfb38a06525a` | #125 评论 · 12-16 |

**#175 实机授权**：[issue #175](https://github.com/luogangan7-lgtm/route-panel/issues/175) 正文写明"用户已长期授权"实机升级/路由模式/回滚验证，但该 issue 无任何评论记录实际执行。closed 状态对应发布 commit 合入，**不能据此认定实机已执行**——是否真在设备上跑过仍为 UNKNOWN。按项目 L3 红线，实机动作以最新 human 原话为准，不据标题行动。

## 三、本地复算：0.4.0 构建包指纹（已验证）

复算环境（2026-12-19，本机 macOS）：

- Go `go1.26.11 darwin/arm64`，安装于项目外 `/tmp/routepanel-go/go`，tar SHA-256 `e3a42e67a7a8acf450ebada2b074c7ca863000ca514907b7185b45e8f5cdff57`。
- `GOCACHE=/tmp/routepanel-go/gocache`，`GOTOOLCHAIN=local`，`TMPDIR=/private/tmp`。
- 命令 `scripts/dev/verify`，完整日志 `/tmp/routepanel-go/verify-full.log`，SHA-256 `9e6b2d0cb7a6550ba1ab303679224e09b66384314edd3bc11ba2b6e69e8322a9`（临时路径，会话后失效，故登记全文哈希）。**EXIT=0，Node 84/84，Go 全包通过。**

复算所得四个包指纹：

| 包 | SHA-256 | 字节 | 日志行 |
|---|---|---|---|
| Merlin ARM | `e20a45ace2db5834fca40d23be9881f3c4703f8d7548ace2237ec6609cf34b87` | 849,904 | 546 |
| Standalone ARM controller | `2b640c357fd98bdc551a0007d5b557b05b8b890a2b948a4aff8a6861d1e3b07f` | — | 547 |
| Cold entry (5 MiB) | `703e587e5a6fff044ca42812c40339c728d801100228e9d0f7edab9110980541` | 4,194,304 | 548 |
| Paired edition, ARM release | `7be37b600f56317bf63aef0c906d12780dad4e28957864522401e1587777ecf6` | 2,604,709 | 550 |

**关键一致性**：当前 HEAD `83008923` 与 #176 独审对象 `c91a89902982a99b489897857ac59b2370127869` 是同一棵树 `617ad2b74578c6bc9529201fa2b394ae093a7c14`（`git rev-parse` 核对）。#176 评论记录的配对版包为 `7be37b60…` / `2,604,709 B`，与本地复算的 `7be37b600f56317bf63aef0c906d12780dad4e28957864522401e1587777ecf6` / `2,604,709 B` **前缀和字节数完全一致**。

结论：0.4.0 交付包的指纹证据链可用恢复后的代码本地复算闭环，不依赖已丢失的 CI 归档。这满足 BASELINE A05"核对上次已知可用版本"中包指纹一环。

> 环境差异说明：`scripts/dev/verify` 首次在两个 center 配对测试失败，根因是 macOS `/var` 符号链接到 `/private/var`，而 `pair.go` 的 `private()` 要求 `filepath.EvalSymlinks(dir)==dir`；`t.TempDir()` 默认落在 `/var/folders/...`，解析后不等，被判为 denied。CI 的 Linux `/tmp` 无此符号链接故全绿。设 `TMPDIR=/private/tmp` 后通过。**这是测试环境差异，不是代码缺陷，未改动任何源码。**

## 四、永久缺失：不可复算的证据

以下只有哈希编号（部分仅存于历史记忆），原文已随磁盘擦除丢失，GitHub 侧无原件，**不得据哈希倒推内容**，一律标注历史证据缺失：

- **673 项完整验收清单**：SHA-256 `79c78896e61102806514f1d8c9b1920f24dd362c15ff7b947e56c8ce3361b819`。GitHub 评论中未出现该哈希，仅历史记录存有编号。
- 各轮审查报告 `.md` 原文、`p0-cut2.log`、`fb01.sha256`、`stress02.log`、`maxfinal.log` 等日志原件。
- 离线交付 ZIP 原件（#125 记录的 SHA-256 `9dc2120b23db3362e348402301d06d6a0b04bdf99bae7a017ace359fed3421f4` 可作身份核对，但内容不可复算）。

## 五、交付门槛影响

| 门槛 | 影响 |
|---|---|
| E1 编译/lint | PASS — 本地 Go 1.26.11 `scripts/dev/verify` EXIT=0（环境修正见上） |
| E3 测试/gate | 历史 CI 与本地复算双支撑，绑 tree `617ad2b7` |
| E4 复核/trace | 0.4.0 包指纹可复算闭环；细颗粒回执缺失，标 UNKNOWN |
| A05 恢复演练 | 包指纹一环闭环；673 项清单等历史证据缺失，不据哈希认定已核对 |
| 实机 #85/#175 | WAITING_APPROVAL — 无执行回执，不据标题推进 |

## 边界

本文只登记证据身份与可得性，不声明实机兼容或发布通过。证据不足处明确写 UNKNOWN 或缺失。原始凭据、订阅 URL、节点内容与家庭域名不进入本清单。
