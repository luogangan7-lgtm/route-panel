# build10 六页导航真机实测（2026-12-21 06:44–06:57 PST）

代码基准 main `1506dc6`（PR #226 六页导航）；设备 ASUS RT-AX82U V2 / 3004.388.10_2 / 软件中心 1.9.67。
安装包 build10：`2668515` B，sha256 `baf87b122861081d2863dffd595316235caa834701ba41e11688ff74c79545a3`。

## 部署过程

1. 先直接 `ks_tar_install` 被拒（已有完整安装）；按既有流程 `ks_app_remove` 卸载 → `user_reserve` 降到 1024 → `/_upload` 上传 → `ks_tar_install` 成功（06:47:54，输出「RoutePanel 0.4.0 已安装」）。
2. 安装后页面六项导航出现：`home|pool|subs|rules|bandwidth|navPrivacy|route(hidden)`——网络总览 / 订阅池 / 订阅管理 / 分流规则 / 带宽实测 / 隐私检查。
3. 卸载清掉了 `/jffs/routepanel-center/engine`。首次「启动服务」卡在「处理中 · 首次准备内核可能需要几分钟…」超过 5 分钟（代码里 `coldRelease.ensure` 有 12 分钟超时、会在 GitHub 下载上重试）。处理：用 diag `kill` 掉 hung 的 manager panel（685），重新加载页面回到干净「内核已停止」；上传 mihomo gz（21064406 B，sha `d25c9304…`）→ 放到 `/tmp/routepanel-center/engine/mihomo-v1.19.35.gz`（0400）→ 重试启动。
4. 正常启动前置链（build10 同一套）：启动服务 → `engine_memory` →「自动调整内存并重试」→ `network_conflict` →「关闭冲突功能并重试」→ 运行中。events：06:54:46 fail → 06:55:00 fail → 06:55:22 network → 06:55:38 start → 06:56:36 stop。

## 新页面真机烟测（运行中）

- 订阅池：`pool · select · sub`，`来源 sub · 订阅`，编辑该池/编辑节点池入口可点；当前池与来源来自版本 6 真数据。
- 分流规则：`规则0 条 · 规则集 无 · 策略组 无 · 兜底 pool`，编辑分流规则入口。
- 带宽实测：内核 Mihomo v1.19.35；内核进程 12058；模式 rule；实际出口 sub:0；下行 0 B/s；上行 0 B/s；活跃连接 0；点「带宽测速」→ 待核对 → 重新核对状态 → 回到总览「运行观测」已读取。
- 隐私检查：DNS 路由模式已启用；DNS 泄漏/WebRTC 显示待终端复测（不伪造结论）；IPv6 未知（页面未采集）；明文订阅已允许；DNS 开启（版本 6 同一事实来源）。
- 返回网络总览后高亮 `home`，其它页 `aria-current` 已清除。

## 流量回归

build10 运行状态下再跑 TAP 四链：`DNS53_OK`（116 B, an=4, hash 287d39c6cde6）、`UDP123_OK`（48 B, mode 4）、`BYPASS_DONE`；nat 有 `REDIRECT tcp 1/40` 与 `DNAT udp53 1/59`，mangle `TPROXY 2/152`、bypass `RETURN 10/3484`，与 build9 一致。

## 收尾

- 停止服务 → `r7restore`：`overcommit=2`、`user_reserve=15459`、nvram `wrs_protect_enable=0 qos_enable=0 bwdpi_enable=[] fc_disable=0 ctf_disable=[]`；无 mihomo、无 iptables 链/ipset/rule。
- 页面回到「已配对 / 内核已停止 / 未接管 / 版本 6」。

## 新暴露的缺口

- 卸载重装会清 engine 缓存；重装后先点启动会进入 `首次准备内核`，在联网慢时最长卡 12 分钟（本次直接 kill manager 后手工放 gz 恢复）。需补：升级保留/自动复用已校验 engine，或页面显示「准备内核（下载中）」并可取消/重试。


## 后续修复（本轮代码）

`cmd/routepanel/network_linux.go` 的 `removeCenter` 不再调用 `standalone.ForgetCache`：卸载保留经校验的 mihomo 镜像在 /tmp/routepanel-center/engine（重启清空），下次安装后的启动 `verifyCache` 重新校验 size/SHA 即可直接复用，不再进入 12 分钟下载等待。新增 `TestRouterNetworkRemoveKeepsEngineCache`。
