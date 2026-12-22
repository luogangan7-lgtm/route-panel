# 最终发布包真机 E2E 与 UI 对标验收（2026-12-22）

> 设备：ASUS RT-AX82U V2 / 固件 `3004.388.10_2` / 软件中心 1.9.67 / ddnsto 管理地址。
> 代码基线：main `2762174` 之后的本轮改动树；最终安装包 SHA-256 `661f5dbee2c8f1dd7d7798702db80fcf4c224ef459ef889188bc7a92570bf912`（2,672,988 B，md5 `60962003d98c91717e90089f0465cc1b`）。
> 文档口径：所有结论均来自设备侧回执或权威 gate 输出；节点订阅地址、出口 IP、登录凭据不写入仓库。

## 一句话结论

最终包在真机上完成了「离线安装 → 启动 → 六页 UI 对标 Figma → 点击不跳 → 带宽实测 → 路由模式四链接管 → 停止 → 现场还原」的完整闭环；`/Module_routepanel_parity.js` 在设备上可达且摘要与仓内一致；此前「UI 设计与 Figma 对标已达真机可用」缺的直接证据已补齐。

## 1 · 前置与权威 gate

- 权威 gate：`golang:1.26.11` 容器挂载 linux-arm64 Node v22.23.4 后执行 `scripts/dev/verify`，`EXIT=0`；Node **134/134**（`center.test.cjs` 65/65、dashboard 69/69）；`Paired edition, ARM release, fixed methods and page hashes OK 661f5dbe… 2672988`。日志 `/private/tmp/rp-gate-parityfix.log`（临时证据，不入库）。
- 构建：`python3 -B scripts/merlin/center.py <out>/routepanel.tar.gz` 产出与 gate 同摘要的 `661f5dbee…`。
- 页面预算：设备侧 `/koolshare/webs/Module_routepanel.asp` 实测 **65,491 / 65,536 B**；内联 CSP `script-src 'sha256-7jxAyTH6O7y9fJyfuW/NDmmtMaMonguuLNVLYc+pnOE=' 'self'`，无 `unsafe-inline`。
- 设备侧 parity 脚本：`/koolshare/webs/Module_routepanel_parity.js` 12,781 B，SHA-256 `1a2244eb6e99b20d26034bb98220ce80dffbbce9dd8f045a558ff97bab6806cc`，与仓内 `scripts/merlin/center-parity.js` **完全一致**；页面 `window.RPParity` 加载成功，六个渲染函数齐全。→ [UI-PARITY-IMPLEMENTATION.md](../design/UI-PARITY-IMPLEMENTATION.md) §4.3 的待复核项已关闭。

## 2 · 安装与启动

- 先在本机代理/路由模式运行中状态下点「停止服务」→ `内核已停止 / 已配对 / 未接管`，note「代理已停止。已确认配置仍保留，没有改成直连。」
- `ks_app_remove.sh` 卸载 → ego-browser 页面上下文上传 `routepanel.tar.gz` 到 `/_upload` → `ks_tar_install.sh`，日志：`RoutePanel 0.4.0 已安装。… 完成！离线安装插件成功`；dbus `version=0.4.0`、`install=1`。
- 重载插件页 → 已配对；点「启动服务」→ `内核运行中 ↓0 B/s ↑0 B/s`、`路由器模式运行中`、`exitName=sub:0`、`lan=已记录套用`。
- 代理功能：`curl -sS --proxy http://127.0.0.1:28741 https://speed.cloudflare.com/__down?bytes=100000` 取回 **100,000 B**；监听 `23453 / 23457 / 23458 / 28741 / 28742`；内核 `Mihomo v1.19.35`、模式 `rule`、实际出口 `sub:0`。

## 3 · UI 对标 Figma 与点击跳动（最终包，路由模式有 Router 数据）

六页复核（`rp-ui-check.js` / `rp-final-e2e.js`）：

| 页 | 标题 | 卡片 / 控件 | 内部字段外露 |
| --- | --- | --- | --- |
| 网络总览 | 网络总览 | 路由器模式 / 当前出口 / 运行观测 / 最近 60 秒 / 家庭订阅用量 / 最近切换 / 分流与隐私 | 无 |
| 订阅池 | 订阅池 | 候选范围 + 可用范围（节点表，`sub:0..sub:4`、延迟读数）+ 检测池内延迟 / 编辑节点池 | 无 |
| 订阅管理 | 订阅管理 | 全部来源（表）+ 订阅之间如何协作？ + 规则独立更新 + ＋添加订阅 | 无 |
| 分流规则 | 分流规则 | 分流规则集（表）+ 查看顺序 + 从链接添加 / 检查规则更新 / 编辑分流规则 | 无 |
| 带宽实测 | 带宽实测 | 测量路径与预算 / 本次最多消耗 / 会占用订阅流量 / 当前读数 | 无 |
| 隐私检查 | 隐私检查 | 需要终端复测 / 分别核对三类证据 / 怎样复测？ | 无 |

- 无 Router 的空态（Figma `EMPTY 69:733`）：`还没有路由器配置` + 三步引导（`1 添加来源 / 2 建立节点池 / 3 核对当前出口`）+ 两颗 CTA（编辑路由配置 / 管理订阅）+ 适用范围说明；真机截图 `docs/design/previews/device-final-empty-pool.png` 与 `device-final-overview.png`。
- 点击跳动：`rp-click-check.js` 在 `scrollY=200` 时点「重新核对状态」，1.2 s / 6.2 s 后仍为 **200**；点当前页导航仍为 **200**；section 切换才滚顶。`rp-final-e2e.js` 的 `click` 同样 `afterStatus=200 / afterCurrentNav=200`。结论 `APP_NO_JUMP`。
- 说明：`rp-final-e2e.js` 的 `jargon:true` 是对 `document.body.textContent` 的宽松正则误报，命中的是**折叠的** `routerCard > details > #routerPools` 配置摘要文本 `pool · select · sub`（展开「配置摘要」才可见，属有意的配置摘要），不是六页正文外露内部字段；`rp-ui-check.js` 只取可见 `moreBody` 时为 `false`。`subs` 页切换后 `scrollY=21.5` 是短内容下浏览器对滚动位置的钳制上限，不是产品跳动。
- 带宽实测修复：先写红测（`Figma parity: … shows a zero reading returned as a decimal string` 复现 `本次读数未知`），再修 `center-parity.js` 的数值守卫兼容十进制字符串。真机回执 `Code:"measured"`、`Measure:{State:"observed", DownloadBPS:"0", Millis:999, DelayMS:1583}`，页面显示 **`本次读数0 B/s / 测速窗口999 ms / 测速时延迟1583 ms`**，note「带宽测速完成。」。此前 `unknown` → `timeout` → `measured` 的三层修复（`viewFrom` 复用已验证状态、`panelRequestBudget=15s`、`observeAct` measure 6 s、mihomo `readCtx=1s`/`windowCtx=4s`）在最终包上一并回归通过。

## 4 · 路由模式四链接管复测（最终包 `661f5dbee…`）

通过 ego-browser 上传一次性诊断包，在设备上用既有 ARMv7 TAP 用户态探针（虚构 LAN 客户端，结束删除 `rptap0`，无残留）执行：

```
== COUNTERS BEFORE ==  nat/mangle 链全部 0
== CHAIN1 TCP ==   LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0 frames=7
== CHAIN2 DNS53 == DNS53_OK resp_len=116 id_match=true rcode=0 qd=1 an=4
== CHAIN3 UDP123 == UDP123_OK resp_len=48 dst_port=53123 mode=4 sent=1
== CHAIN4 BYPASS == BYPASS_DONE target=10.200.0.x udp_resp=0 tcp_resp=0
== COUNTERS AFTER == DNAT udp53 1/59 · REDIRECT tcp 1/40 · TPROXY 1/76 · bypass RETURN 1/40 (nat) / 3/140 (mangle)
== RULE SETS == routepanel_bypass · 15900: from all fwmark 0x1/0x1 lookup 159
== TAP RESIDUE == NO_TAP
```

- TCP 出口为节点出口 `d64ec95317e2aad0`，而非运营商直连 `728d6a78b1d3cffe`；计数器从 0 增长，证明规则由最终包下发并生效。
- 「本机回环」模式（Router: null）下同一套探针第一次运行得到 `LAN_HTTP_OK exit_masked=222.244.232.x hash=12b8c366c1fb2673`、无 `routepanel_nat/mangle` 链、NO_SET、NO_RULE159，构成接管前负对照。
- 切换路径：插件页「编辑路由配置」→ 填来源/节点池/DNS/监听（预览摘要：`来源：sub · http · 订阅 / 节点池：pool · select · sub / DNS：启用 / 监听：允许局域网 · * · redir 23457 · tproxy 23458`）→ `routeAllow` 明文同意 → `router_preview`（note「已核对候选配置。确认前不会切换出口。」）→ `router_apply`（note「已保存。尚未接线时不会改成直连。」）→ `路由器模式运行中`。
- 事件链（设备 `events` 尾部）：`start → measure → stop → start → measure → preview → apply → measure → stop → start → measure`，与上述操作一一对应。

## 5 · 停止与现场还原

1. 页面「停止服务」→ `内核已停止 / 已配对 / 未接管`，note「代理已停止。已确认配置仍保留，没有改成直连。」
2. 停止后回读：`iptables -t nat -S | grep -c routepanel=0`、`mangle=0`、`NO_SET`、`NO_RULE159`。
3. 还原：`nvram set fc_disable=0`、`nvram set bwdpi_enable=`、`nvram commit`、`echo 2 > /proc/sys/vm/overcommit_memory`、`echo 15459 > /proc/sys/vm/user_reserve_kbytes`。回读 `overcommit=2`、`user_reserve=15459`、`fc_disable=0`、`bwdpi_enable=` 空、`ctf_disable=[]`、`wrs_protect_enable=0`、`qos_enable=0`。
4. 还原后插件页再次「重新核对状态」仍为 `内核已停止 / 已配对 / 未接管`，`window.RPParity` 加载正常；设备保留最终包与原配对、内核缓存。
5. 严格 overcommit 还原后 `Committed_AS 254,428 kB` 逼近 `CommitLimit 254,704 kB`，继续跑诊断安装会出现 `can't fork` / `/_api/` 超时；这是固件默认内存承诺状态，不是 RoutePanel 缺陷，故收口到此为止，不再下发诊断包。

## 6 · 诚实边界（不外推）

- TAP 四链仍是路由器上用户态构造帧，不是真实 OS 终端浏览器；未验证 >2 终端并发、开机自启（boot:false）、断电恢复、IPv6、DoH/DoT/WebRTC 泄漏、长稳与多时段吞吐。
- 用量/到期/最近同步/逐条规则顺序/测速档位后端无字段，页面如实显示「未采集 / 由控制器决定」；Figma `PV` 与 `P` 的隐私结论冲突仍未定权威版本，本地采用可证实的 `P`。
- 明文 HTTP 订阅与 `allowLan` 监听全部 IPv4 是本次路由配置预览里明确警示过的用户选择，文档不记录订阅地址与节点凭据。
- 诊断包与 ego-browser 脚本位于 `/private/tmp/`，不入库；入库证据为本文件、截图 `docs/design/previews/device-final-*.png` 与 gate 输出。
