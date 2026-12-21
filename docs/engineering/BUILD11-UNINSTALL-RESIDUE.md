# build11 卸载残留与升级空间核对（2026-12-21 08:05 PST）

基准 main `4eb2257`；设备 build11（653fd35 后）已安装。ks_app_remove 返回 200 `{"result":"58536984"}`；`/api/soft` 不再含 routepanel。

## 卸载后的 /jffs 与 /tmp

- `df /jffs`: total 45528 kB, used 16748 kB, **free 26420 kB (39%)**。
- 保留的配置目录：`/jffs/routepanel-center`（events, net, owner, router, sources, state）。这是版本/配对/路由配置，故意保留供重装。
- `/tmp/routepanel-center` 只剩 `engine/mihomo-v1.19.35.gz`（21064406 B, 0400）——build11 的新行为（重装免下载），重启清空；broker 目录与 manager 已删。
- `/jffs/scripts/routepanel.boot` 不存在（开机 hook 已撤销）；`/koolshare/bin` 与 `/jffs/scripts` 无 routepanel 残留；manager 进程不在。

## 重装

- 直接 `ks_tar_install` build11 成功（无需 syslow）；重装后页面回到「已配对 / 内核已停止 / 未接管 / 版本 6」，六导航正常。
- 不需要再次调整 user_reserve（restore 保持 15459），overcommit=2。

## 结论

C7 部分已证：卸载后仅留已说明的配置目录与引擎缓存（后者可被 /tmp 自动清），无散落脚本/二进制。升级含旧包的空间余量与长期保存策略仍待后续。
