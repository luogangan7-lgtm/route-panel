# 华硕软件中心版

适用于 RT-AX82U V2、3004.388.10_2 和软件中心 1.9.67 的自用试装，当前软件中心版为 RoutePanel 0.4.0。通过路由器管理员登录后的管理页直接使用，不需要配对浏览器。入口、订阅和服务都在路由器上。未确认完整接管计划时，页面只使用路由器本机的显式代理请求，手机和电脑的默认上网路径保持原状；确认路由模式并完整接管后，路由器才通过自有 `routernet` 规则处理 LAN 流量。

## 从安装到使用

1. 先核对设备、独立管理通路、可用存储和备份。停止其他转发者，按设备授权范围使用软件中心的离线安装，选择 `routepanel.tar.gz`。安装不注册开机项，不启动代理。
2. 从软件中心或路由器管理页打开 **RoutePanel**。使用受信任的 HTTPS 管理地址；若从路由器的 HTTP 管理地址打开，页面会转到同一路由器已开启的 HTTPS 管理端口，登录路由器管理后即可使用，不需要配对浏览器。重装保留订阅和版本记录。
3. 在日常 **订阅管理** 页面添加 HTTP(S) 订阅或一条节点分享链接。订阅网址只接受 HTTP(S)，分享链接走独立的 `router_share_add` 路径。点 **预览节点** 后，路由器才会读取内容。
4. 预览只检查所选节点，列表用编号和协议代替原名。首次准备内核可能需要几分钟。可切换候选，或放弃预览。**确认并启动** 后再看网络总览。运行状态表示本机代理已启动，上游是否可用还要核对真实收发。
5. 在线订阅用 **检查更新**。本机回环重导入是独立动作，只接受单个受支持的节点链接；不接受订阅网址、文件、多节点列表或整段配置。确认前不切换。已保存多个版本时，可在运行期间 **预览上一版** 并 **确认回退**。回退会生成新版本。**停止服务** 后保留订阅。启动服务复用保存的版本，不重新拉取链接。
6. **路由模式** 用来编辑多来源、节点池、策略组、规则、DNS 和监听。摘要只显示标识、类型、数量和监听，不回显网址、节点名或凭据。明文地址要同时勾选允许明文并点 **同意本次读取**。**本机回环订阅** 仍可从状态页进入。确认号过期、冲突或重复确认时，保留表单和已确认摘要。只有完整接管计划（允许 LAN、redir/tproxy 都开启、DNS 监听在路由器 LAN 地址）才会经 `routernet` 安装自有规则；`tun`、半套端口、回环 DNS 或端口冲突返回 `network_failed` 并清理，不会改成直连。路由服务启动成功后登记开机恢复。重启后若该代仍是已套用状态，会自动恢复服务，不需要再点启动、内存调整或冲突关闭。用户停止服务后，重启保持停止。

## 可以导入什么

| 内容 | 在插件里怎么用 | 限制 |
| --- | --- | --- |
| HTTPS 或 HTTP 订阅 | 在日常 **订阅管理** 页面粘贴一个订阅网址 | HTTP(S) only；公网域名或 IPv4、简单路径和受限查询，最长 8192 字节。使用协议默认端口或 1024–65535 自定义端口。需完整响应，支持单成员 gzip，不跟随跳转；HTTP 每次读取都需确认 |
| 节点分享 | 在日常页面粘贴一条分享链接；本机回环重导入也只接受单条节点链接 | 分享路径支持 `ss://`、`trojan://`、`hy2://`、`hysteria2://`、`tuic://`、`anytls://`、`vmess://` 和 `vless://` 的部分组合，含受限 WebSocket（`vless`/`vmess` 的 `type=ws` 须带合法 `path`；`vless` WS 须 TLS）；不得当作 HTTP 订阅地址 |

**优先用 HTTPS 订阅。** 浏览器和路由器间仍要求受信任的 HTTPS 管理页。明文 HTTP 订阅在路由器到服务商这一段可能暴露地址和节点密码，也可能被篡改。每次预览和检查更新都需点 **同意本次读取**。点 **返回** 不会访问订阅服务。HTTPS 失败不会自动改用 HTTP。

订阅读取失败时，页面会区分地址、网络、证书、服务响应、正文、过期和没有兼容节点，并给出下一步。提示不会回显订阅地址、原始错误或服务返回内容；当前来源、已保存版本和现有出口保持不变。

订阅响应最多 256 KiB、256 个节点，网址经 HTTPS 传给路由器。页面不提供文件上传或多节点列表/配置导入。在线订阅网址保存在路由器私有目录，分享链接和节点凭据不回显。

0.4.0 增加软件中心路由模式：多来源（HTTP/inline、明文双重同意）、手动/自动优选池、策略组、受限规则集与规则、DNS 与监听、boot 开关，以及固定错误/确认号/回退语义；页面摘要做白名单净化与规则前置校验。后端私有保存版本 2 文档，构建启用 `routepanel_router` 编译并注入真实 `routernet` 生命周期（回环/拒绝只清理，完整接管才安装；错误不会静默改成直连）。2026-12-24 起取消浏览器配对：任何已登录路由器管理页的浏览器都可直接使用插件，固件管理接口对未登录请求返回 -403。旧配对材料不再读取，保留作回滚。

0.3.4 可识别 Hysteria2、TUIC v5、AnyTLS、Shadowsocks AEAD、Trojan TCP/TLS、VLESS/VMess TCP/TLS 与受限 WebSocket 形态；WebSocket 路径可省略前导 `/`（仍限 1–256 字节受限 ASCII，拒绝空串、控制字符/CRLF、空格和 `#`）。Hysteria2 空 `ports` 按缺失处理，`fast-open` 只兼容输入、不传入内核；TUIC 与 AnyTLS 仅开放列明的字段。VMess WS 可显式使用 `tls: false`；`skip-cert-verify: true` 也会保留给内核。遇到未启用 TLS 或跳过证书验证的候选，预览确认前会显示固定风险提示，不包含节点原名、地址或凭据；安全节点不显示提示。单个节点仅因可选字段空值、局部结构不适用、未知字段或暂不支持协议而不适用时，会被计入跳过的条数，不会使整份配置失败；空值不会进入保存的节点或运行配置。候选预检与控制侧最终编译一致：`sni` 域名、`alpn`、`cipher`、`alterId`、REALITY 公钥/shortId 与 UUID 格式提前排除，不适用节点不会进入选择列表，候选列表只显示“节点编号 · 协议”。公网多 A 记录在每次重新选择时解析并重新预览，确认沿用该次预览绑定的地址配置，预览与确认之间不重解析，旧确认被拒绝且不影响当前版本。同文件的受支持节点仍可预览和选用。若全部节点都被跳过，在线订阅提示没有兼容节点，本地导入不生成来源。若配置包含别名、合并键、显式标签、重复键、重复节点名、超深或超量结构，仍会整份拒绝。若所选节点未通过校验，请换一个节点。具体字段见[订阅契约](../../internal/subscriptions/CONTRACT.md#rp-01s1e-路由器上的订阅候选)与[节点限制](STANDALONE.md#节点)。

## 遇到中断

升级到当前版本后不需要保留浏览器数据或原配对。重新打开路由器管理页（或从软件中心进入插件），出现 **网络总览** 即可继续。若仍是 **待核对**，先确认路由器管理页仍已登录，再点 **重新核对状态**。

- 结果不明时只点 **重新核对状态**。不要连续点确认。管理登录过期时先重新登录，在原浏览器和原管理地址打开插件。
- 操作提交后若回传较慢，页面会用原请求号查询一次结果，不要重复提交。若仍然显示 **待核对**，确认管理页仍已登录后点击 **重新核对状态**。
- 文件分段发送时请保持页面打开。若提示传输未完成，先核对当前状态，再重新粘贴。未完成的文件不会应用。
- 升级前确认服务已停止，保留旧包和设置备份。经授权从软件中心卸载旧版，再离线安装新版。重新从管理页打开插件核对状态。
- 旧版本无法识别本地导入记录或新增的协议。需要撤回安装时，应在确认应用新配置之前恢复旧包。已使用新版保存配置时，优先在新版中预览并回退到上一个出口。
- 路由器重启后，仍为已套用的路由服务会自动恢复；用户停止后，重启保持停止。恢复不依赖打开页面。开机脚本所在会话结束时的挂断不会中止恢复。重启后管理程序会先建好本机工作目录，再恢复服务。启动服务时若本机内核缓存缺失，会先从已保存的内核缓存恢复。保存状态暂时读不到时会重试，不会当成无需恢复。恢复时需能直接下载并校验 [固定内核](../adr/0003-cold-start.md)，或使用已保留的内核缓存。如果保存时中断，先检查读回版本和节点，再决定是否 **确认恢复**。读回失败时保留现状，勿清空目录。
- 浏览器配对、邀请和挑战机制已移除。管理登录过期或未登录时，固件 `/_api/` 返回 -403，页面停在 **待核对**；重新登录路由器管理后核对状态即可。HTTP 地址会先转到已开启的 HTTPS 管理端口。
- 卸载前在插件中停止服务。在软件中心卸载会移除插件文件、注册和经核对的临时缓存。`/jffs/routepanel-center` 中已有的订阅和版本记录保留；旧配对文件不再读取。不要复制到公共目录，勿在支持请求中附上这些文件。旧独立包不受影响。
- 安装中断且软件中心尚未登记时，先核对原包，再用相同版本清理。看到“已清理同一版本的中断安装”表示本次只做了清理。若提示文件发生变化，保留原件并停止操作。
- 确认交接前先把来源写入私有 `sources` 文件，并保留上一条回退来源。发布成功、冲突、已恢复或恢复旧版本后，按管理程序读回的当前版本把列表收敛为当前与回退两条；结果不明时先读回核对，核对失败或待核对状态不按文件顺序猜测、不裁剪也不重发。未确认的预览不写该文件，列表本来就没有多余项时也不写盘。管理进程异常终止后，软件中心构建在下次启动内核时于阶段锁内回收可确认归属的遗留 `core-` 工作目录（本用户 0700 且带 0600 归属标记，内核生成的缓存一并清理），无法证明归属的目录保留不动；独立包仍可能保留该次内核配置。详见 [#130](https://github.com/luogangan7-lgtm/route-panel/issues/130) 和 [#131](https://github.com/luogangan7-lgtm/route-panel/issues/131)。

## 维护者构建

在仓库根使用 Go 1.26 和 Python 3，执行 `python3 -B scripts/merlin/center.py /私有新目录/routepanel.tar.gz`。输出目录应已存在，目标文件须不存在。包内有 ARMv7 管理程序、内联页面、固定脚本、图标及许可声明，不含订阅或内核。升级前须核实设备备份与回退空间。构建通过只表示交付物可供试验。鉴权、恢复和验收边界见 [ADR 0004](../adr/0004-paired-center.md)。

## 路由器模式配置编译器

版本 2 编译器由软件中心版构建启用（Go 标签 `routepanel_router`），独立 ARM 包默认仍只编译版本 1，以保留冷启动 5 MiB 与 8 MiB 升级余量门槛；版本 2 测试同样用 `-tags=routepanel_router` 运行（见 `scripts/dev/verify`）。

version 2 使用与 version 1 相同的 JSON 限制、体积上限和节点字段。`router` 模式下，`ss`、`trojan`、`vless`、`vmess` 和 `anytls` 节点默认输出 `udp: true`，让 UDP 经该节点转发；调用方仍可显式写布尔 `udp` 覆盖。回环 `socks5` 仍须显式写 `"udp": true` 才开启 UDP，不会默认打开。Mihomo 对这些类型默认关闭 UDP。`loopback` 与 version 1 仍只允许回环 `socks5` 显式写 `"udp": true`。根上必须有 `mode`：`loopback` 或 `router`。省略 `mode`、拼错，或在 `loopback` 中写入 `listen` / `dns` / `privacyGuard`，都会拒绝。控制器始终是 `127.0.0.1:<controllerPort>`，没有字段能改成其他地址。全局 `ipv6` 固定为 `false`。`external-controller` 不随 `allow-lan` 或 `bind-address` 改变。

`privacyGuard` 只在 `router` 下接受，必须是布尔。省略或 `false` 时不改规则。`true` 时编译器在用户规则之前插入局域网防绕过拒绝：TPROXY 上的 STUN `3478`/`3479`/`5349`/`19302-19309`、DoT `853` 与 UDP QUIC `443`，以及 REDIR 上的 DoT `853`。HTTP 来源在 `privacyGuard: true` 时额外写出 `override.udp: true`。日常改订阅、改池、改规则和一键加固都必须保留已保存的 `privacyGuard`，不能在重建文档时丢掉。

`loopback` 保持 version 1 的监听默认：`allow-lan` 为假，`bind-address` 为 `127.0.0.1`，`redir-port` 和 `tproxy-port` 为 0，`tun.enable` 为假，DNS 关闭。来源健康检查也关闭。`router` 才允许 `listen` 和 `dns`；两者都可省略，省略时监听和 DNS 仍与回环相同。健康检查只在 `router` 下由编译器写死，不是配置字段。

生成的配置含订阅 URL、请求头和节点凭据，与 version 1 一样只留在私有文件和进程内。错误只报告字段位置，不回显 URL、令牌、请求头或节点名。编译器不发起连接。

### 来源

`sources` 仍为 1 到 64 个。每项必须带 `type`。

| `type` | 字段 | 输出 |
|---|---|---|
| `inline` | `id`、`nodes`。节点规则与 version 1 相同 | `proxy-providers` 键为 `src:<id>`，`type: inline`。节点名仍为 `node:<id>:<name>` |
| `http` | `id`、`url`、`interval`。可选 `userAgent`、`headers` | `type: http`。`path` 固定为 `providers/<id>.yaml`，调用方不能指定路径 |

`url` 最长 2048 字节，只接受可见 ASCII。`https` 始终可以。`http` 只有根上 `allowInsecureHTTP` 为布尔 `true` 时才接受；省略或 `false` 都拒绝。这样避免内核在没有本次明确选择时去拉明文订阅。明文可能被旁路读取或改写，编译器自己不拉取。两种写法都拒绝用户信息、片段、未指定地址、组播、链路本地地址和反斜杠。查询串可以保留在私有配置里，但不会进入错误文本。

`interval` 是 300 到 86400 的整数秒。`userAgent` 为 1 到 128 字节，允许空格，拒绝控制字符。`headers` 最多 4 项，每项只有 `name` 和 `value`。名称匹配 `^[A-Za-z][A-Za-z0-9-]{0,31}$`，值是 1 到 256 字节的可见 ASCII，可含空格。`User-Agent` 只能走 `userAgent`。拒绝 `Host`、`Cookie`、`Content-Length`、`Transfer-Encoding`、`Connection`、`Proxy-Authorization` 以及其他逐跳或转发头。输出为 Mihomo 的 `header` 映射。

`router` 给每个来源写入固定健康检查：`enable: true`，`url: https://www.gstatic.com/generate_204`，`interval: 300`，`timeout: 5000`（毫秒），`lazy: false`，`expected-status: "204"`。不能改成其他探测地址。`loopback` 只写 `enable: false`。HTTP 来源的节点名由订阅正文决定，编译器不改写；池只能通过 `use` 引用 `src:<id>`，不能把未出现的节点名抄进来。

### 池与策略组

`pools` 为 1 到 64 个，`type` 只能是 `select` 或 `url-test`。`sources` 按顺序列出 1 到 64 个已声明且不重复的来源 ID。没有 `include-all`，也不会把未点名的来源补进去。`select` 不能带探测字段。`url-test` 可选：

| 字段 | 默认 | 范围 |
|---|---|---|
| `interval` | 300 秒 | 300–86400 |
| `tolerance` | 0 毫秒 | 0–5000 |
| `timeout` | 5000 毫秒 | 1000–10000 |
| `url` | `https://www.gstatic.com/generate_204` | 只能是这个地址 |
| `expectedStatus` | 204 | 只能是 204 |

默认 AUTO `url-test` 池写入 `tolerance: 50` 毫秒。编译器在字段省略时仍按 0 毫秒处理。

输出的 `url-test` 还有 `lazy: false` 和字符串 `expected-status: "204"`。Mihomo v1.19.35 在省略 `lazy` 时按 true 处理，并把 `expected-status` 解析成区间字符串，所以这里写明 `false` 和 `"204"`。大组折叠仍只改写 `select`，`url-test` 继续用提供者的 `use`，避免把探测对象从节点换成隐藏组。HTTP 来源没有本地节点名，不按名字估算体积；一旦 `select` 折叠被触发，被引用的 HTTP 来源也会得到一层隐藏组，这样 `use` 不会留下悬空的 `ref:`。

`groups` 可省略。最多 64 个，`type` 只能是 `select`。`proxies` 按顺序引用已声明的池、其他策略组或精确的 `DIRECT`，1 到 64 个，不能重复，不能引用自己、来源 ID、`REJECT` 或未声明名称。组之间必须是有向无环；后声明的组可以被先声明的组引用。池和策略组共用代理组名字，不能重名，也不能使用 version 1 的池保留字。这就是“手动选择组指向自动优选池和手动池”的形状：优选和手动选择留在 `pools`，策略组只做引用。

### 规则

`ruleProviders` 可省略，最多 64 个。类型固定写成 Mihomo 的 `http`，调用方不填 `type`。`behavior` 为 `domain`、`ipcidr` 或 `classical`；`format` 为 `mrs` 或 `text`。`mrs` 不能搭配 `classical`。`url` 与来源使用同一套地址规则，`interval` 同样是 300–86400 秒。`path` 固定为 `rules/<id>.mrs` 或 `rules/<id>.txt`。可选 `proxy` 只能是 `DIRECT` 或已声明的池/策略组，省略表示由内核直接获取。标识符使用来源 ID 的字符规则，避开池保留字，并且不能与池或策略组重名。

`rules` 的目标和 `fallback` 只能是 `DIRECT`、`REJECT`、已声明的池或策略组。除 version 1 的 `DOMAIN`、`DOMAIN-SUFFIX`、`IP-CIDR` 外，还可以写：

| `type` | `value` | 输出 |
|---|---|---|
| `IP-CIDR` | 主机位为 0 的 IPv4 前缀 | 规范化前缀，并加 `no-resolve` |
| `IP-CIDR6` | 主机位为 0 的 IPv6 前缀，拒绝 IPv4 映射地址 | 同上 |
| `GEOIP` | 两位大写字母 | `GEOIP,<代码>,<目标>`，不加 `no-resolve` |
| `RULE-SET` | 已声明规则集 ID | `domain` 不加 `no-resolve`；`ipcidr` 和 `classical` 加 `no-resolve` |

`fallback` 仍是唯一的 `MATCH`。规则列表里的 `MATCH` 会拒绝。version 1 的 `IP-CIDR` 继续同时接受 IPv4 和 IPv6；上面的分工只属于 version 2。

### DNS

只在 `mode: router` 时接受 `dns`。`enable: false` 时只能有这一个字段，输出与 version 1 相同。`enable: true` 时：

| 字段 | 要求 |
|---|---|
| `listen` | 可省略，默认 `127.0.0.1:23453`。主机必须是回环、RFC 1918、IPv6 ULA 或链路本地地址，例如 `192.168.50.1:23453` 或 `[fc00::1]:23453`。拒绝 `0.0.0.0`、`::`、空主机、公网地址、组播和未指定地址，避免把 DNS 绑到 WAN。端口 1–65535，且不得与 mixed、controller、redir、tproxy 或节点端口相同 |
| `ipv6` | 布尔，默认 `false`。这只影响 DNS 记录，不打开全局 `ipv6` |
| `enhancedMode` | `redir-host`（默认）或 `fake-ip`。`fake-ip` 额外写死内核所需的 `fake-ip-range: 198.18.0.1/16`，不能自选网段，并写入固定 `fake-ip-filter` 黑名单（含 `*.lan`、`localhost.ptlogin2.qq.com` 等），避免这些名字被 fake-ip 接管 |
| `respectRules` | 布尔，默认 `true`。省略时编译器打开 `respect-rules`，并把 `proxy-server-nameserver` 写成与 `defaultNameserver` 相同的引导解析，使名称服务器连接跟随分流规则。显式 `true` 时仍必须提供 `proxyServerNameserver`。显式 `false` 时名称服务器仍直连 |
| `defaultNameserver` | 1 到 4 个，必填。只接受 IPv4 字面量或指向 IP 的 `udp://` / `tcp://`，端口必须显式写出；用于解析 DoT 域名，不能再是 DoT |
| `nameserver` | 1 到 4 个，必填 |
| `proxyServerNameserver`、`directNameserver` | 可省略；写出时各为 1 到 4 个 |
| `nameserverPolicy` | 可省略。有序数组，1 到 24 项，每项只有 `match` 和 `servers`。按数组顺序写入内核对象。`match` 为 `+.<域名>`，或 `rule-set:<已声明的 domain/classical 规则集>`。`servers` 规则同上，1 到 4 个 |

DNS 地址只接受三类：裸 IPv4（写成 `udp://<ip>:53`）、`udp://` 或 `tcp://` 加 IP 和显式端口、`tls://` 加 IP 或域名和显式端口。拒绝 DoH、DoQ、`system`、`dhcp`、`rcode`、片段、查询串、用户信息和任何控制字符。同一列表里的规范化地址不能重复。编译器同时写 `fallback-filter.geoip: false`，并且不提供 `fallback` 名称服务器，避免为此加载 GeoIP 库。未列出的 DNS 旋钮保持 Mihomo v1.19.35 的原默认，不能从配置里传入。

### 路由器监听

`listen` 只在 `router` 下有效。省略时等价于回环监听。写出时 `allowLan` 和 `bindAddress` 必填：

- `allowLan: false` 时，`bindAddress` 只能是 `127.0.0.1`。
- `allowLan: true` 时，`bindAddress` 只能是 `*` 或 `0.0.0.0`。这会监听全部 IPv4 接口，包括 WAN；编译器不生成防火墙。不要把控制器地址写进这里。

`redirPort` 和 `tproxyPort` 可省略或为 0，表示关闭。非 0 时为 1–65535，并与 mixed、controller 彼此不同。`tun` 是可选布尔，默认 `false`，输出只有 `{"enable": true|false}`。Mihomo v1.19.35 在 `enable: true` 且省略其他字段时，仍会套用自己的默认，其中包括 `auto-route: true` 和 DNS 劫持。本编译器不清除这些默认，因此 `tun: true` 的配置还不能拿到设备上运行；那一步要另作授权，并先写明路由和劫持字段。

## 流量接管适配器（接线规则与边界）

软件中心管理进程只通过 `networkLifecycle` 调用 `internal/control/adapters/routernet`。页面不直接改防火墙。回环模式和未请求透明接管时不安装规则。满足下面接线规则时，确认后的路由器计划会安装本适配器自己的 iptables、ipset 和策略路由。适配器 helper 自己不改防火墙；已套用的路由服务由管理程序在重启后重新套用。dnsmasq 配置仍然不改。下面先是适配器边界，随后是软件中心的接受和拒绝规则。

适配器只使用调用方传入的 0700 状态目录。`Apply` 对 `routepanel.lock` 做非阻塞独占 flock；锁被占用，或已经有本适配器留下的 marker 时，再次 `Apply` 返回 busy，不追加规则。marker 只记录接口、LAN 地址、前缀和三个端口，不含凭据。它在第一条规则之前写入，所以单凭 marker 不能算已经接管。`Status` 要看到 marker 和整套链、跳转、集合、ip rule、路由都与 marker 里的规格一致，才返回 applied；缺任何一项是 incomplete。任一步失败会按相反顺序撤销本次已经完成的步骤并去掉 marker；撤销本身失败时保留 marker，以便 `Cleanup` 重试。`Cleanup` 可重复调用。没有 marker 时，只有显式 `AllowWithoutMarker` 才会删除与规格逐项一致的自有规则。链规则、集合成员和路由必须整行匹配，多一个匹配、少一个字段或目标不同都不算自有。只要有一条对不上，整次拒绝，不 flush、不删除。

DNS 不改 dnsmasq 配置。原因是版本 2 已经把 DNS 限制在回环、RFC 1918、ULA 或链路本地地址上，接管只需要把局域网发往 53 的查询送到这个已经绑定的监听器。nat 自有链 `routepanel_nat` 对 LAN 接口进入的 UDP/TCP 53 做 DNAT，目标是 `<lan_ip>:<dnsPort>`。其余 LAN TCP 先跳过旁路集合，再 REDIRECT 到 `redirPort`。内核在 PREROUTING 上先走 mangle、后走 nat，所以 mangle 自有链 `routepanel_mangle` 必须先对旁路目的地址和 UDP 53 RETURN，再把其余 LAN UDP TPROXY 到 `tproxyPort` 并标记 `0x1/0x1`。nat 跳转先于 mangle 跳转安装，避免出现只劫持了 UDP、还没有把 53 交回 DNS 的窗口。

直连白名单是 ipset `routepanel_bypass`（`hash:net`，条目注释 `routepanel`）：`0.0.0.0/8`、`10.0.0.0/8`、`100.64.0.0/10`、`127.0.0.0/8`、`169.254.0.0/16`、`172.16.0.0/12`、`192.0.0.0/24`、`192.0.2.0/24`、`192.168.0.0/16`、`198.51.100.0/24`、`203.0.113.0/24`、`224.0.0.0/4`、`240.0.0.0/4`、`255.255.255.255/32`，以及当前 LAN 前缀。不放入 `198.18.0.0/15`，因为版本 2 的 fake-ip 固定为 `198.18.0.1/16`，绕过该段会让这些地址无法进入代理。

策略路由固定为表 `159`、优先级 `15900`：`ip route add local 0.0.0.0/0 dev lo table 159`，以及 `ip rule add fwmark 0x1/0x1 lookup 159 priority 15900`。`Apply` 前若表 159 已有路由、优先级 15900 已有规则、自有名字已被占用，或任何优先级和表上已经有 `fwmark 0x1/0x1`，拒绝且不删除，避免截获别人的同标记流量。`Cleanup` 只删除与上述完全一致的那一条 ip rule；其他优先级、其他表或全掩码 `fwmark 0x1` 都留下。路由也只认 `local default` 或 `local 0.0.0.0/0`、`dev lo`、`table 159`、`scope host` 这一组字段，多一个 `proto`、`src` 或 `via` 就整次拒绝。`Cleanup` 的删除顺序是 mangle 跳转、nat 跳转、ip rule、ip route、mangle 链、nat 链、ipset，最后删除 marker。`Apply` 先读 `lsmod`。确认 `xt_TPROXY` 原本没加载时，这次失败会 `modprobe -r`；原本已经加载则不卸载。`lsmod` 读不懂时返回 unknown，不继续安装。

已知冲突位可由调用方注入，否则用 `nvram get` 读取：`wrs_protect_enable`、`qos_enable`、`bwdpi_enable` 必须为 `0`；`fc_disable` 与 `ctf_disable` 至少一项为 `1`（对应加速已关），任一项为 `0` 则拒绝。缺项、不是 `0`/`1`，或两条加速项都不存在时返回 unknown，不当作可以接管。LAN 接口、地址和掩码同样可由调用方注入；地址必须是 IPv4 私网，掩码为连续的 `/8`–`/30`。redir、tproxy、DNS 三个端口都要在 1–65535 且互不相同。命令失败只返回上述分类和步骤名，不回传命令输出。

开机脚本只有 `InstallBootHook` / `UninstallBootHook` 会改 `<根>/jffs/scripts/services-start`。`Apply` 不调用它们。写入前把原文件字节和权限存到同目录的 `services-start.routepanel-bytes`。替换使用新建的临时文件再改名，不用 `O_TRUNC`。脚本、临时文件或备份若是硬链接、符号链接或非普通文件，直接拒绝，不改原字节。改名前对原文件加锁并再读一遍；字节已经变了就停下，保留现场。卸载仅在当前内容仍等于原字节加上标记块时按备份恢复。标记块是 `RP-ROUTEPANEL-BEGIN` 到 `RP-ROUTEPANEL-END`，里面只在 `/jffs/scripts/routepanel.boot` 存在且可执行时调用它。未显式允许时拒绝根 `/` 和真实 `/jffs`。测试只使用临时根。

防火墙重载由 `InstallFirewallHook` / `UninstallFirewallHook` 改 `<根>/jffs/scripts/firewall-start`，备份文件是 `firewall-start.routepanel-bytes`。原来没有这份脚本时，安装会新建，卸载在内容仍匹配时删掉。标记块是 `RP-ROUTEPANEL-FW-BEGIN` 到 `RP-ROUTEPANEL-FW-END`，里面只在 `/jffs/scripts/routepanel.fw` 是普通文件且不是符号链接时用 `/bin/sh` 调用它。helper 只调用已安装的 `/koolshare/scripts/routepanel_firewall.sh`。

### 软件中心接线

状态目录是中心私有目录下的 `net`，在路由器上即 `/jffs/routepanel-center/net`，权限 0700。`routernet.New` 仍拒绝一切 `/jffs` 路径；只有 `NewLive` 接受这一个状态目录。`listenPanel` 注入真实适配器：命令用 `routernet.Exec`，LAN 和冲突位在未注入时用 `nvram get`。测试传入临时目录、假命令和假 NVRAM，不执行本机 iptables、ipset、ip、nvram，也不写真实 `/jffs`。

`networkPlan` 和 `Router` 摘要增加 DNS 监听主机与端口。它们只从已保存版本 2 文档的 `dns.listen` 解析；启用 DNS 但省略该字段时，与编译器一样视为 `127.0.0.1:23453`。摘要不包含名称服务器、URL、节点名或凭据。监听字符串若不是回环、私网或链路本地地址，摘要直接拒绝。

`Apply` 的决定是：

| 计划 | 结果 |
| --- | --- |
| `tun: true` | `network_failed`，清理已有自有规则，不安装 |
| `allowLan` 为 false，或 redir 与 tproxy 都是 0 | 只清理，不安装；清理成功则这一步成功 |
| 允许 LAN，且 redir 或 tproxy 至少一个非 0，但没有同时满足下一行 | `network_failed`，不安装，并清理旧规则 |
| 允许 LAN，绑定是 `*` 或 `0.0.0.0`，redir 与 tproxy 都非 0，DNS 启用，且 `dns.listen` 主机等于路由器 LAN IPv4 | 安装。三个端口以及固定混合端口 28741、控制器 28742 必须在 1–65535 且互不相同 |

LAN 接口、地址和掩码来自 NVRAM，测试可以注入。地址必须是 IPv4 私网。DNS 绑在回环、绑在另一段私网、只开 redir 或 tproxy 其中一个、端口冲突，都算部分接管，返回 `network_failed`。NVRAM 或 iptables 等工具不可用返回 `network_unavailable`；nvram 冲突设置未满足（AiProtection/QoS/流量分析未关闭或值未知、加速未关）返回 `network_conflict`，页面提示先关闭这些冲突功能后重试。这些错误都是固定词，不附带命令输出。安装失败会再清理本次和旧规则。

`Cleanup` 只走适配器自己的 marker 清理，不用无 marker 的宽删除。失败时留下 marker，返回固定错误，调用方可以重试。

路由服务套用成功后调用 `SetBoot(true)`，停止服务后调用 `SetBoot(false)`。文档里的 `boot` 仍会保存，但开机恢复看的是该代是否仍为已套用，而不是这个开关。`SetBoot(true)` 先写开机 helper，再 `InstallBootHook`，然后写防火墙 helper，再 `InstallFirewallHook`。`SetBoot(false)` 先撤销防火墙标记并删除防火墙 helper，再撤销开机标记并删除开机 helper。开机 helper 只调用已安装的 `/koolshare/scripts/routepanel_boot.sh`，自己不改 iptables 或 nvram。该脚本核对管理程序摘要后执行 `boot-restore`：已套用的一代会先恢复内存和冲突前置，再放回或下载已固定摘要的内核，并重新套用已保存配置。用户已经停止的服务保持停止。恢复失败时不改成直连。旧的 `exit 1` helper 会被替换。helper 若已是别的内容，关闭时不删除该文件并返回 `network_failed`，避免误删；此时标记块已经撤销，重试仍会因这份外来文件失败，需要人工拿走后再关。

固件重载防火墙时会清掉自有链。`firewall-start` 在面板仍在运行时执行 `firewall-restore`。面板只在当前一代已套用且内核仍在运行时调用 `Restore`：规则完整则不动，缺规则则清掉自有残留再装回去。这次 `Restore` 带 35 秒上限；超时返回 `network_unavailable` 或 `network_failed`，不会改成直连。面板不在时这个钩子直接成功，开机恢复仍走 `services-start`。已停止的服务保持停止。页面上的 `Wired` 只在自有规则完整时为真。`Applied` 只表示套用记录还在；规则不在时页面写规则未在，不写家庭终端已按出口上网。

`remove-center` 先沿用原来的停止确认。确认已经停止之后才 `Cleanup` 和 `SetBoot(false)`。任一步失败就返回失败，不清理临时文件，也不把卸载报成成功。家目录不存在时没有 marker，不能猜删防火墙规则；这时仍撤销开机标记，撤销失败同样不报成功。版本 1 的 `sources` 不在这条路径上删除。

## 路由器模式后端

管理进程在版本 1 回环订阅之外，接受一份路由器模式文档。页面在 **路由模式** 中编辑该文档。网址和节点原文不回显；明文地址要同时勾选允许明文并同意本次读取。确认、放弃、回退、启动和停止用下表的动作，经已登录的管理页走固定管理方法。系统路由、防火墙和开机项只通过注入的 `networkLifecycle` 生效。软件中心构建注入真实 `routernet` 适配器。工具、状态目录或 NVRAM 不可用时返回 `network_unavailable`，并停止刚拉起的内核，不会改成直连。不满足接管规则时返回 `network_failed`，同样停止本次内核并清理自有规则。页面显示固定提示，不能把未接管显示成已经接管。

文档是 JSON 对象，字段与上面的版本 2 编译器相同，但调用方不写 `version`、`mode`、`mixedPort` 或 `controllerPort`。后端固定写成版本 2、`mode: router`、混合端口 28741、控制器 `127.0.0.1:28742`。可选 `boot` 默认 false，只有显式 `true` 才会在网络接口上请求开机项。`sources`、`pools`、`groups`、`ruleProviders`、`rules`、`fallback`、`listen`、`dns` 和 `allowInsecureHTTP` 原样进入编译器。来源 ID 就是稳定标签。

明文 `http://` 订阅或规则地址必须同时满足文档里的 `allowInsecureHTTP: true` 和本次命令的 `AllowHTTP: true`。少一个都返回 `http_denied`，不保存、不访问该地址。视图、错误和日志只带固定分类，不回显 URL、请求头、节点名、密码或原始系统输出。私有文件 `router` 与版本 1 的 `sources` 分开，权限 0600，带校验和。`Rename` 之前的失败保留旧文件并返回 `save_failed`；`Rename` 成功即提交，之后的目录同步失败不再把这份新文件报成失败。回读与新内容不一致时写回旧字节再报错。旧的一代仍留在文件里，可以回退。版本 1 来源记录仍可读取。路由器一代在 `sources` 里只追加一条本地标记（协议名 `router`），用来维持原有的版本链。得到已核对的管理程序读回结果后，`sources` 收敛为当前代与其回退来源；候选、当前、回退三条只在交接前暂存。

动作沿用现有操作号、版本号和单任务队列。预览确认号、两分钟过期、重复确认和冲突语义与回环订阅相同。确认时命令的版本号还必须等于预览创建时的版本号和当前状态，否则返回 `expired` 或 `conflict`。进程重启后内存里的确认草稿消失，旧确认号不能再生效。`status` 在当前一代是路由器配置，或有未过期的路由器预览时，增加 `Router`。预览期间同时填原来的 `Preview.Confirm` 和 `Preview.Expires`，方便沿用确认按钮。`Router` 只含来源 ID 与类型、节点个数、池 ID/类型/成员/url-test 的 interval、tolerance、timeout、策略组 ID、规则条数、规则集 ID、fallback、是否允许明文、listen 摘要、DNS 是否启用、DNS 监听主机和端口、boot、applied 和已保存的 `Change`。DNS 启用时另给净化摘要：`DNSEnhancedMode` 为 `fake-ip` 或 `redir-host`，`DNSEncrypted` 仅在每个 `nameserver` 都以 `tls://` 开头时为真，`DNSRespectRules` 在 `respectRules` 为真或省略时为真，`PrivacyGuard` 镜像已保存的 `privacyGuard`。摘要不包含名称服务器地址、URL 或域名。

| 动作 | 作用 |
| --- | --- |
| `router_preview` | 分段上传文档，编译版本 2，再向内核要确认号。分段规则与 `import` 相同，上限 256 KiB |
| `router_apply` / `apply` | 用预览确认号保存并切换。内核已运行后先 `Cleanup` 再 `Apply` |
| `router_cancel` / `cancel` | 放弃未过期的路由器预览 |
| `router_rollback` / `rollback` | 预览上一份已确认配置。回到路由器文档时重新 `Apply`；回到版本 1 时只 `Cleanup` |
| `router_start` / `start` | 拉起已保存的一代。若该代是路由器文档，启动后再套网络规则 |
| `router_stop` / `stop` | 停止内核。该代曾经 `Apply` 成功时再 `Cleanup` |
| `router_source_add` | 从当前已确认路由器文档追加一个 HTTP 来源：`SourceID`、`SourceURL`、`SourceInterval`（300–86400），可选 `SourcePools`（追加到这些池的成员）与 `AllowHTTP`。随后走同一个 `preview` 确认号流程，页面不需要重建整份文档（网址不回显） |
| `router_source_rename` | 原地更新 `SourceID` 对应来源的净化显示名称（`SourceName`），保留来源 ID、池引用和链接，并进入预览确认流程 |
| `router_source_update_url` | 原地替换 `SourceID` 对应的 HTTP 来源链接（`SourceURL`，明文 `http://` 须显式 `AllowHTTP: true`）。按与 `router_source_add` 相同的严格地址与订阅读取校验拉取新链接；失败时返回具体无密钥错误码并保留原链接与运行状态；成功时仅替换 `url`（保留 ID、名称、更新间隔、池成员、策略组与自动优选状态），并进入预览确认流程，网址与凭据不回显 |
| `router_source_remove` | 从当前文档移除 `SourceID` 指定的来源，并从引用它的池成员里删掉（会把池清空时返回 `router_pool`）；同样进入预览确认流程 |
| `router_pool_set` | 按预期 `Revision` 改一个池的成员：`SourceID` 是池 ID，`SourcePools` 是已选来源。空池、未知来源、重复来源或带上订阅地址时返回 `router_pool`。网址仍只留在已保存文档里，页面不用重建整份配置 |
| `router_rule_add` | 从当前已确认文档追加一个规则集和一条 `RULE-SET`：`SourceID`、`SourceURL`、`SourceInterval`（300–86400），`SourcePools` 恰好三项，依次是 behavior、format 和规则目标，可选 `AllowHTTP`。已有同名规则集返回 `router_provider`。随后走同一个预览确认流程，网址不回显 |
| `router_auto_enable` | 为 `SourceID` 指定的一条已保存订阅补一个只含该来源的 `url-test` 池，并加上策略组 `entry`（成员依次为该优选池和原来的兜底），再把兜底改成 `entry`。已经指向该优选池时不再改。带上订阅地址或间隔时拒绝。同一订阅里的最快节点由内核 `url-test` 选择，不跨订阅 |
| `router_use_source` | `SourceID` 是新订阅，`SourcePools` 恰好一项，是当前订阅。把成员恰好等于当前订阅的每个池都改到新订阅；没有这样的池、来源未知或新旧相同则返回 `router_pool`。仍引用其他来源的池不动 |
| `router_privacy_harden` | 不接受来源、链接、确认号或其它额外字段。读回已保存文档，保留来源、池、策略组、规则、监听、boot 和明文开关；保留已有 `dns.listen`；若 DNS 已启用但省略 `listen`，或监听省略/`allowLan` 为假，则保持 `127.0.0.1:23453`；仅当 `allowLan` 为真且没有已有 `dns.listen` 时才改用局域网地址（读不到 `lan_ipaddr` 时用 `192.168.50.1:23453`），并保留已配置的 `directNameserver` 与 `nameserverPolicy`。然后打开 DNS，设 `ipv6: false`、`enhancedMode: fake-ip`、`respectRules: true`、引导解析 `udp://1.1.1.1:53` 与 `udp://8.8.8.8:53`、上游 `tls://1.1.1.1:853` 与 `tls://8.8.8.8:853`，并设 `privacyGuard: true`。随后走同一个编译校验与预览/确认号流程，确认前不保存 |
| `router_memory_fix` | 仅在 `engine_memory` 后使用：把 `/proc/sys/vm/overcommit_memory` 写成 `1`（已为 1 时不写）并直接重试 `router_start`；写入失败返回 `precondition_failed` |
| `router_conflict_fix` | 仅在 `network_conflict` 后使用：把 nvram `wrs_protect_enable=0`、`qos_enable=0`、`bwdpi_enable=0`、`fc_disable=1`（ctf_disable 为 0 时改 1）并 `nvram commit`，然后直接重试 `router_start`；nvram 失败返回 `precondition_failed` |
| `status` | 原视图；符合条件时带 `Router`。内核在运行且能读到本机控制器时另带 `Observe`，有记录时带 `Events`。页面据此显示模式、来源、池、规则、DNS、监听、版本、boot 和 applied，并保留本机回环与回退入口 |

`router_source_add` / `router_source_rename` / `router_source_update_url` / `router_source_remove` / `router_pool_set` / `router_rule_add` / `router_auto_enable` / `router_use_source` / `router_privacy_harden` 先读回当前已确认的 `RouterRecord.Profile`（含不回显的 URL），仅在内存里合并这一处变更，再走 `prepareRouter` 的同一套编译校验与预览/确认号/回退语义。合并时保留已保存的 `privacyGuard`。`AllowHTTP` 时会把 `allowInsecureHTTP` 设为 true 后一并校验；没有勾选时明文地址返回 `http_denied`。高级表单预览若省略 `privacyGuard`，后端沿用已保存的值。

切换节点（`observe_select` / `observe_auto`）在 `PUT /proxies/:group` 成功后自动执行 `DELETE /connections`，避免旧 WebRTC、QUIC、DoH 会话留在上一节点。

确认顺序是：编译通过，内核预览，用户确认，私有保存，内核切换成功，然后 `Cleanup` + `Apply`。网络、开机、拉起或 `Cleanup` 失败时直接停止本次内核并再 `Cleanup`，不经过 `stop` 的版本号和运行中检查，也不把流量改成直连。若这次切换已经离开上一份已确认的路由器配置或版本 1 来源，会先尝试恢复那一份并重新套上它的网络；恢复成功也不把本次操作报成 `applied` 或 `started`。没有网络适配器时不恢复，只停内核。固定分类还有 `router_rejected`、`router_source`、`router_node`、`router_pool`、`router_group`、`router_provider`、`router_rule`、`router_fallback`、`router_dns`、`router_listen`、`http_denied`、`network_unavailable` 和 `network_failed`。

当 `router_start` / `router_preview` / `router_rollback` 的 `holdCore` 失败且 `/proc/sys/vm/overcommit_memory` 是 `2`（严格内存承诺）时，结果码是 `engine_memory` 而不是 `engine_failed`；页面据此提示可用内存前置（将 vm.overcommit_memory 设为 1 后重试）。其它引擎失败仍是 `engine_failed`。过期、冲突、未改变、保存失败和内核失败仍用原来的 `expired`、`conflict`、`unchanged`、`save_failed` 和 `engine_failed`。

`networkLifecycle` 有 `Apply`、`Cleanup`、`SetBoot`、`Restore` 和 `Wired`。`Apply` 收到的计划有版本号、确认号、固定混合/控制器端口、`allowLan`、绑定地址、redir、tproxy、tun、DNS 开关，以及 DNS 监听主机和端口。空接口的写入方法返回 `network_unavailable`，`Wired` 返回假。路由接管套用成功后调用 `SetBoot(true)`，停止后调用 `SetBoot(false)`。`Restore` 只在防火墙重载后、当前一代仍已套用且内核仍在运行时调用。

## 运行观测

软件中心状态在原字段之外增加只读观测，供运行页使用。控制器只连接 `127.0.0.1:28742`。密钥只从当前一代私有 `config.yaml` 读取，条件是文件为 0600 普通文件、属主是本进程用户、且配置里的 `external-controller` 正好是这个回环地址。密钥不进入视图、错误或日志。读不到、超时、超限或控制器拒绝时，`Observe.State` 为 `unavailable` 或分项为 `unknown`，不把缺失补成 0，也不改 `Code`、`Revision`、`Running` 和已有的确认草稿。

`status` 在内核运行时附带 `Observe`，有事件时附带 `Events`。两次状态读取间隔短于 2 秒时复用上一帧，避免慢控制器堵住状态；状态视图单次采集预算 1.5 秒，覆盖内核 `/traffic` 每秒一帧的首帧等待，独立的活动连接读取与这一帧并行进行，不共用其剩余时间；写操作与测速仍用原短预算。已经有一次采集在进行时，后到的状态直接返回上一帧或 `busy`。响应里没有控制器正文、请求头、订阅地址、原始节点名称、令牌、凭据或密钥。

| 字段 | 含义 |
| --- | --- |
| `Version` | 只在确认是 Mihomo v1.19.35 时出现 |
| `PID` | 管理器报告的内核进程号；控制器读不到时仍可出现 |
| `Mode` | `rule`、`global` 或 `direct` |
| `Traffic` | 上下行字节每秒。0 是读到的值，缺读数则该项不是 `observed` |
| `Connections.Total` | 活跃连接条数，不含目标地址。列表为 JSON `null` 或空数组时是 0；缺字段不是 0 |
| `Providers` | 来源 ID（`src:<id>` 取 `<id>`，否则 `p0` 起的序号）、类型、`ready` / `empty` / `missing`、节点数、更新时间 |
| `Health` | 节点 ID `<来源>:<序号>`、可选的净化显示标签和小写协议、最近一次延迟毫秒和检查时间。无法安全净化时标签留空；原始名称、网址、令牌和凭据不得返回。没有记录就省略延迟，不当成 0 |
| `Groups` | 已声明的组 ID、类型、成员数、当前选择的安全标签。隐藏的 `pool:` / `ref:` 组不出现 |
| `Exit` | 优先取当前选择已经落到节点的组；否则是组、`DIRECT` 或 `REJECT` |

节点原名、延迟探测地址和提供方里的网址只留在采集进程里；状态可返回净化显示标签和协议，原始名称、网址、令牌和凭据不得返回。名字含空格、控制字符、`/`、`?`、`#` 或 `..` 的目标可以出现为序号，但不能被下面的动作选中。

动作不进入原来的单任务队列，不改 `Operation`，也不清除未过期的预览。有未过期预览时，除只读的 `observe_measure` 外都返回 `conflict`。参数只接受上表里的安全标签；多出来的网址、命令或未知字段整次拒绝。

| 动作 | 参数 | 结果 |
| --- | --- | --- |
| `observe_delay` | `ObserveNode` 或 `ObserveProvider` 二选一 | 节点探测返回 `delay_ok` 和 `DelayMS`。探测地址固定为 `https://www.gstatic.com/generate_204`，超时 1500 毫秒，只发给本机控制器，响应里不回显。来源探测是对该来源做健康检查 |
| `observe_refresh` | `ObserveProvider` | 只接受 HTTP 来源，成功为 `refreshed` |
| `observe_select` | `ObserveGroup` 与 `ObserveNode` | 只对 `Selector`，目标必须是该组当前成员里的安全标签、`DIRECT` 或 `REJECT`。成功为 `selected` |
| `observe_auto` | `ObserveGroup` | 该选择组恰好有一个自动优选成员时，把当前选择设回那个成员。成功为 `auto_ok` |
| `observe_measure` | 无 | 只读有界窗口：在回环 controller 的 `/traffic` 流上最多读取两行累计计数（预算 2 秒，单行 1024 B），用两行之间下载总字节差除以实测毫秒差得出下载字节每秒，并附带当前最新一条已观测健康延迟。成功为 `measured` 并带 `Measure`；失败为 `timeout`/`invalid`/`too_large`/`denied`/`http_status`，取消归为 `unavailable` 且在 `Measure.Reason` 保留 `canceled`。不打开外联连接、不改变转发、不补造读数 |

`Measure` 只出现在观测动作的响应视图（`panelView.Measure`），不写进 `status` 的 `Observe`。字段固定为：`State`、`Reason`、`DownloadBPS`（字节/秒，字符串整数）、`Bytes`（窗口下载字节差）、`Millis`（窗口实测毫秒）、`DelayMS`（最新已观测健康延迟，可省略）、`Source`（固定 `controller`）和 `AtMS`。`Millis` 不在 1–60000、字节超上限、来源标签非法或缺少读数时，`State` 为 `unknown`/`unavailable`，数值字段保持零值，页面显示未知与原因。这是对 controller 自身计数的只读窗口测量：不产生外部流量，也不等同真实路径的主动下载测速；主动带宽实测仍需设备侧授权（见 `TRAFFIC-TAKEOVER-VERIFICATION.md`）。

`Events` 最多 32 条，保存在私有目录的 `events`（0600）。每条只有时间和固定码：`start`、`stop`、`preview`、`apply`、`rollback`、`cancel`、`network`、`fail`、`delay`、`refresh`、`select`、`auto`、`measure`，以及 `share_invalid`、`router_source`、各 `feed_*` 分类和 `source_failed`。启动、停止、预览、确认后的切换、回退、网络失败和观测动作记入这里；订阅读取失败保留具体固定码。页面只通过固定标签表显示这些码。文件里一旦出现 `://`、`@` 或未登记的码，整份丢弃。原始错误、节点名和密钥不写进环。


`router_memory_fix` 只做 `vm.overcommit_memory=1` 这一项前置信（页面对 `engine_memory` 显示「自动调整内存并重试」按钮）；它不改 nvram 冲突项，`network_conflict` 仍需用户按提示处理。


`router_conflict_fix` 会真实关闭 AiProtection/QoS/流量分析/流量缓存等冲突功能（nvram 持久化）——只由页面的「关闭冲突功能并重试」按钮调用，不自动执行。
