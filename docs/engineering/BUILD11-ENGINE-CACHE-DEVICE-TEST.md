# build11 engine 缓存保留真机验证（2026-12-21 07:33–07:36 PST）

代码基准 main `653fd35`（PR #231）；build11 `2668273` B，sha256 `d83dcc733859c785d16b24efb47fe7f6cda9351d53a65f02e29d781002cf1df0`。设备同 build10。

## 步骤与结果

1. build10 卸载（旧代码仍会 ForgetCache，engine 清空）→ 上传 build11 → `ks_tar_install` 成功。
2. 全新 build11 的 engine 目录为空；用 `/tmp/upload/mihomo-v1.19.35.gz`（21064406 B，sha `d25c9304…`）经 r7place 放回 `/tmp/routepanel-center/engine` 作为基准。
3. 用 build11（新代码）`ks_app_remove` 卸载 → diag 回读 `/tmp/routepanel-center/engine/mihomo-v1.19.35.gz` **仍在**（`-r--------` 21064406 B）→ 缓存保留生效。
4. 再次 `ks_tar_install` 安装 build11 → 页面点「启动服务」→ 待核对 → 重新核对状态 → **engine_memory**（正常前置，符合 overcommit=2）。**没有出现「首次准备内核」长时间等待**（未下载，直接复用缓存）。events 07:34:26 fail。
5. `r7restore`：`overcommit=2`、`user_reserve=15459`、nvram 原值（wrs=0 qos=0 bwdpi=[] fc=0 ctf=[]）；最终页面 已配对 / 内核已停止 / 未接管 / 版本 6。

## 说明

修复：`removeCenter` 不再调用 `standalone.ForgetCache`（/tmp 重启清空）；下次安装后的第一次启动在 `verifyCache` 重新校验 size/SHA 后直接复用。新增 Go 单测 `TestRouterNetworkRemoveKeepsEngineCache`（CI verify 通过）。
