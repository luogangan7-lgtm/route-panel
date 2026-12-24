# RoutePanel 插件运行链路（2026-12-21）

基准 main `4d43b26`；设备当前 build12，`routepanel.tar.gz` sha256 `2a74cb29d4cd3d6c105065c3e3226654e08f998abcecfbe3adf8401f9ef50aaf`（2668288 B）。
**这个 sha 与当前 main 重建的结果完全一致 → 真机装的 build12 就是最新功能版本**（其后只有文档提交）。

## 一条请求的完整链路

```
浏览器  /Module_routepanel.asp (内联 HTML/CSS/JS, CSP hash)
   │  1) 配对：ECDH P-256 公钥交换 → 保存私钥到 IndexedDB (routepanel-center-v1)
   │  2) 每次动作：challenge → AES-GCM 密文 (rp2.…)
   ▼
POST /_api/  {id:<数字>, method:"routepanel_center.sh", params:["call"|"challenge"|"pair"|"invite", <密文或 0>], fields:{}}
   ▼   (同一个软件中心请求号 id；3 秒未回 → 再 GET /_result/<id> 一次)
/koolshare/... routepanel_center.sh
   ├ 校验参数：8 位数字 id、pair/challenge/call/invite、密文 ≤16384
   ├ center-loader: prepare_center 解出 /tmp/routepanel-center/manager（0500，sha256 固定）
   └ printf 密文 | manager rpc <pair|challenge|call|invite> <id>
   ▼
/tmp/routepanel-center/manager  →  panel（unix socket  broker/control.sock）
   ├ service：只有一个在跑的操作（op 32-hex、digest、upload buffer）
   ├ 解密/认证后打 JSON: {Action, Revision, …}  —— 动作表见下
   └ 返回 view JSON → 加密回 rp2.… → 浏览器解出后渲染
```

`sendPanel` 在 socket 不存在时 spawn `manager panel`（4 秒内要连上）；panel 内部的 `service.request` 按 op 判断并发：同一 op 才继续，不同 op 返回 busy。

## 状态与文件

| 路径 | 内容 |
| --- | --- |
| `/jffs/routepanel-center/owner` | 配对所有者（保留） |
| `/jffs/routepanel-center/router` | 版本 2 路由器文档（来源/池/组/规则集/规则/兜底/DNS/监听），URL 不回显 |
| `/jffs/routepanel-center/sources` | 旧版订阅来源/历史 |
| `/jffs/routepanel-center/state/` | 已确认版本、pending 恢复标记（readback_required） |
| `/jffs/routepanel-center/events` | 事件表（start/stop/preview/apply/fail/network…） |
| `/tmp/routepanel-center/manager` | 从固定包解出的管理器（0500） |
| `/tmp/routepanel-center/broker/control.sock` | panel 的 unix socket |
| `/tmp/routepanel-center/engine/mihomo-v1.19.35.gz` | 21,064,406 B，sha d25c9304…；build11 起卸载不再删（/tmp 重启清空） |

## router 模式动作表（页面按钮 → 服务端）

| 页面动作 | Action | 结果 |
| --- | --- | --- |
| 编辑路由 / 预览路由 | `router_preview` | 编译 router 文档 → preview `confirm` 号 → `preview` |
| 确认切换 / 确认并启动 | `router_apply` | 写版本 N+1，套用网络 |
| 启动服务 | `router_start` | holdCore → 套用检查 → 运行 |
| 停止服务 | `router_stop` | 清理 iptables/ipset/ip rule，停止内核 |
| 追加/删除订阅链接 | `router_source_add` / `router_source_remove` | 合并当前 router 文档 → 自动走 router_preview |
| 内存一键 | `router_memory_fix` | 写 `/proc/sys/vm/overcommit_memory=1` 并重试 router_start |
| 冲突一键 | `router_conflict_fix` | nvram set wrs_protect_enable=0 qos_enable=0 bwdpi_enable=0 fc_disable=1 (+ctf_disable) + commit，后重试 |
| 回退 | `router_rollback` | 用上一个确认版本 |
| 观测 | `observe_delay` / `observe_refresh` / `observe_select` / `observe_auto` / `observe_measure` | 只读控制器 :28742 |

另：旧版本机回环模式仍保留 `status/start/stop/preview/apply/rollback`。

## 启动时的运行系统（router 模式）

- 内核：mihomo v1.19.35，mixed 监听 28741，controller 127.0.0.1:28742；DNS 23453；
- 透明代理规则：`routepanel_nat`（REDIRECT tcp → 23457；DNAT udp53 → 23453）、`routepanel_mangle`（TPROXY udp→23458）、ipset `routepanel_bypass`、ip rule/table 159；
- 启动前置链：`engine_memory`（overcommit=2）→ 自动内存修复 → `network_conflict`（nvram）→ 自动冲突修复 → `started` → 运行中；
- 观测：status 里 `Observe`（版本、PID、模式、出口、流量、活跃连接、延迟…）→ 页面读数；`Events` → 事件流。

## 页面与超时（用户这次“不能用”的根因）

- 页面把 `/_api/` 等回执的超时写死了：内层 3 秒（超时后只查一次 `/_result/<id>`），外层 18 秒。
- 冷启动 `router_start` 一次可能 >3 秒（核准备/校验/套用），于是 3 秒就 abort → `/_result` 仍无结果 → 页面落到 **「待核对」**。稍后点「重新核对状态」就正常（本次实测确实拿到 engine_memory 新文案）。
- 本轮修复：把内层 3→30 秒、外层 18→60 秒（2 处），并同步 center.test 的 timer mock；**先等回应，不再过早判待核对**。


## 09:55–10:20 复核：待核对有两个来源 + 截断的 engine 缓存

1. **ASUS 登录会话过期**也会落到「待核对」（页面提示「请确认路由器仍已登录」）。重新走一次管理页登录后再点「重新核对状态」→ 页面恢复。重新登录后，点「启动服务」**9 秒**就出现 engine_memory → 说明 60s/120s 超时已足够，之前的超时误判一部分来自登录过期。
2. reboot 会清 /tmp → engine 需重传。重传 `/_upload` 一度 503，之后 200；放置那次因中断留下 **18,919,424 B 的截断文件**（正确 21,064,406 B）→ 启动报 `engine_failed`（不是 engine_memory）。重跑 r7place diag，engine 变成 `-r-------- 21064406` 后，点「启动服务」直接成功进入「路由器模式运行中」。
3. 设备当前：build14、已配对、版本 6、**运行中**（内核运行中/已记录套用）。
