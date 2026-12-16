# RoutePanel 独立运行版

适用于可信的单用户 Linux 环境，需有可读的 procfs、回环网络和允许执行的私有工作目录。保存目录可与工作目录分开。ARMv7 包在干净目录即可使用，不查找其他代理插件。只接收本机显式发往 127.0.0.1 的 HTTP 或 SOCKS 代理请求。控制器使用独立的随机授权，管理命令只能由同一系统用户通过私有 Unix 套接字发送。

**家庭设备尚未切换。** 此包不能在软件中心直接安装。不会改 DNS、路由、防火墙、Wi-Fi、开机项或现有插件。管理页面和查看凭证仍沿用单独的访问验证流程。请勿把本机代理或控制器端口映射到公网。回环代理没有按本机用户隔离，勿部署到有不可信本地进程的主机。

## 准备

在仓库根目录运行，先将 `out` 设为可信的输出目录。按需选择一种打包方式，目标文件必须尚不存在。需要重启时自动取回原件的主机见[无 USB 断电恢复](#无-usb-断电恢复)。

**仅管理程序、说明和示例**。适合保存空间紧张、冷启动时能另行提供可信内核的环境。

```sh
umask 077
python3 -B scripts/merlin/standalone.py "$out/routepanel-linux-armv7.tar.gz"
```

**包含内核的完整包**。打包器先后检查已准备好的原版压缩文件和解压后映像的 SHA-256。

```sh
umask 077
python3 -B scripts/merlin/standalone.py "$out/routepanel-linux-armv7.tar.gz" "$out/mihomo-linux-armv7-v1.19.35.gz"
```

- [Mihomo v1.19.35 官方发布页](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.35) · [对应源码和许可](https://github.com/MetaCubeX/mihomo/tree/v1.19.35)。2026-12-15 UTC 核对的文件为 `mihomo-linux-armv7-v1.19.35.gz`，SHA-256 为 `d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68`。
- 使用 `-core` 时，未压缩内核为 56,164,478 字节。工作目录在运行时还要容纳同尺寸的私有执行映像，预览或交接时最多再需一份。另计进程内存、临时文件与安装空间。此成本超过原有 5 MiB 访问验证包预算。在设备上使用前必须单独核实介质、空间和内存。不可直接写入路由器闪存。
- 自用包不附订阅、真实端点或凭据。确认压缩包来自预期构建并核对外部摘要，再解压到一个新建的私有目录。在解压后的 `routepanel-linux-armv7` 目录运行 `sha256sum -c SHA256SUMS`。包内清单只检查文件一致性。

### 保存目录空间不足时

默认把状态与内核运行文件放在一起。若有独立的可执行工作区，可在下方的 `serve` 命令中追加 `-work "$WORK"`。这是显式选择，`serve` 不会挂载磁盘、下载文件或选择系统临时目录。

- `-state` 用于保存当前和上一个版本、待核对标记和本机管理套接字。其他命令仍只需指定这个目录。
- `-work` 指向已经创建的私有目录，必须是无软链接的规范绝对路径，归当前用户所有，权限 0700。托管期间独占该目录。私有内核映像与临时配置使用其下的 `even` 和 `odd` 子目录。保存目录不能是这两个子目录或其中的任何下级目录。请将保存目录放在清理临时文件的范围之外。目录不可用时不会改在保存目录写入运行文件。临时配置也含凭据。
- 使用 `-core` 且工作区在内存中时，需计入两份内核映像，并另外计算内核原件、管理程序和进程内存。两份映像本身约 107 MiB。压缩管理包不含内核，单独保留这个包无法自动恢复转发。
- 清空临时区前先正常停机。再次启动需重新准备已核对的程序和内核，指定原保存目录和新工作目录。未确认的保存仍须按[停机核对](#停机核对)处理。不得清理保存目录或在目录不明时启动空配置。

### 只有临时空间能存放内核时

可以只保留管理程序压缩包和私有状态。每次冷启动由所有者在另一个可执行的临时区准备管理程序与上面的原版 gzip。先核对两份压缩文件的外部摘要并解开管理包。唯一的内核输入保留压缩形式，不能省略。启动时用 `-core-gzip` 替代 `-core`，两者仅选一项。以下示例在管理包的解压目录执行，`STATE`、`WORK` 和 `GZIP_PATH` 都应是已准备好的绝对路径，后续命令都要用同一个 `-state "$STATE"`。

```sh
./bin/routepanel serve -state "$STATE" -work "$WORK" -core-gzip "$GZIP_PATH" \
  -sha256 a1b30e5c4c5fb9107e091ce0b236a99ef41b7d7fb8ae9b9cf0dee7cc81624f73
```

- `-sha256` 始终指解压后可执行文件的可信摘要。压缩文件只需可读，须为当前用户或 root 所有的普通文件，组和其他人不可写。路径中不可有软链接。压缩输入上限 32 MiB，解压上限 64 MiB。
- 首次校验时直接解压到一份私有执行映像。同一托管进程内各代只共享这份映像，各自使用独立的配置和工作目录。保留压缩输入不变。后续校验和交接都会重新核对压缩文件及私有映像的字节。缺失或不符时拒绝交接。结束托管并退出子进程后释放映像。
- ARMv7 上述压缩原件和单份映像合计 77,228,884 字节，另计管理程序、配置、临时文件及进程开销。内存盘与进程共用物理内存。不能由内存盘限额推定设备能运行，也不能把映射的文件页按两份相加。本节的 `serve` 方式需要人工准备原件。

### 无 USB 断电恢复

适用于**已确认配置**的单用户 Linux ARMv7 主机。重启时必须能独立联网，且系统时间、根证书和 DNS 可用。若访问下载源本身要经过这个代理，无法靠此入口恢复。常规 `serve` 始终使用本地原件。

在开发机上把下面命令作为第三种打包选择，使用空的私有输出目录。打包过程不联网。

```sh
umask 077
python3 -B scripts/merlin/standalone.py "$out/routepanel-linux-armv7.tar.gz" --cold-start
```

1. **准备一次**。从可信位置核对生成的两份文件的外部 SHA-256。私有持久目录 `$KIT`（0700）放配套的 `cold-start.sh`（0700）和 `routepanel-linux-armv7.tar.gz`（0600）。`$KIT/state`（0700）是唯一保存目录。在隔离机上先依照上节，用临时区里的程序和可信原件运行 `serve`，指定 `STATE="$KIT/state"`，按下文预览、确认、核对并停机。没有已保存的配置时，冷启动不会帮你首次确认。目录、脚本和文件由同一受信用户管理，路径不用软链接。
2. **模拟上电**。重新开机，确认 `/tmp` 单独挂载为可执行的 tmpfs，`/tmp/routepanel-cold` 及其内部没有其他挂载。仅在已允许直连下载的隔离机上调用 `"$KIT/cold-start.sh"`，它以前台方式托管。入口从 `/proc/self/status` 和 `/proc/self/mounts` 读取身份与挂载信息，需要 `awk`、`ls -nd`、`mkdir`、`tar -xzf -`、`chmod`、`ln`、`rm` 及 `sha256sum` 或 `openssl`。无需 `stat` 和 `mktemp`。入口核对包与程序，在私有临时目录解出并校验管理程序，再运行 `cold-start`，只恢复最后一次确认成功的配置。所有机器上都不自动注册事件。
3. **验证恢复**。在第二个终端执行 `/tmp/routepanel-cold/routepanel status -state "$KIT/state"`，比对版本、最近一次确认编号和运行状态，另核对真实接收端。重复事件不能另起转发进程。停机用同一路径的 `stop`。同次开机若缓存仍完好，复核后可离线重用。
4. **接入固件前**。支持用户脚本的固件可在已获准的 [services-start 事件](https://github.com/Asuswrt-Merlin/asuswrt-merlin.ng/wiki/User-scripts)中单次异步调用上述入口，不得覆盖原脚本。须先单独验证固件支持、保存区、临时区、引导网络、脚本退出和回退。此处没有添加开机项，未接管终端。撤回时停用新增的调用、停止本实例，保留原保存目录，按上节使用已核对的本地原件恢复。

**联网与失败**。首次需要直接从 GitHub 取回上方固定版本。站点可以看到公网出口，程序不发送配置和凭据。只允许一次跳转到该项目的发布资产目录。每份压缩正文 21,064,406 字节，单次启动最多 3 份，另计重定向、TLS 及协议开销。每次尝试最多 3 分钟，遇暂时不可达、超时或正文中断时从 2 秒起退避至 60 秒，最多 12 次尝试，下载阶段总上限 12 分钟。不要外套无限重试。

- 校验失败、状态未确认、待核对、资源不足或等不到网络时不报告启动成功。不取其他版本，不自动切到上一版。校验失败时请保留原件和状态，检查时间、信任链、网络、空间及两个摘要。
- 存在 `pending` 时按[停机核对](#停机核对)处理，只有本地 `serve` 可以显式恢复。没有待核对标记且供给已恢复时，可重新调用配套入口。若临时文件发布期间进程被强制终止，重复链接等异常会阻止本次开机内重试，须核实原因并在空临时区重启，勿跳过校验。若需更换成品，先停机，另用空临时目录人工核对新包，保留旧包、入口及已保存配置。

### 怎样核对占用

- **保存区**　按文件系统分配量核对新旧两套管理压缩包和启动脚本、私有输入、当前状态、待替换状态和标记。打包检查以 4 KiB 为一块，在 14.75 MiB 合成可用量中为旧包与旧入口合计预留 2.75 MiB，升级后至少留出 8 MiB。另用 5 MiB 和保留旧包的 9 MiB 隔离盘演练空间不足。实机须另计目录、文件系统开销及同时写入，达不到 8 MiB 余量时暂停升级，保留回退副本。
- **临时区**　隔离演练给出 96 MiB 容量，计入管理程序、压缩内核、执行映像和配置。容量上限不能当作实测峰值。用同一时刻的系统可用内存核对整体余量，分开记录管理和转发进程的 RSS。
- **空闲回收**　控制操作结束、最后一路采样退出或恢复已保存版本后，连续空闲 5 秒才尝试向系统归还内存。留出回收时间，从停止后第 10 秒跟踪到第 150 秒，按管理进程 RSS 的最高读数核对 12 MiB 目标。另记采样和切换时的峰值。回收时机不保证 RSS 上限。
- 若 Linux 主机启用了透明大页且空闲占用偏高，可在隔离环境仅给这次 `serve` 命令加前缀 `GOMAXPROCS=2 GODEBUG=disablethp=1` 做对照。该组合在 Go 1.26.2 的 ARM64 环境试过，程序不改系统设置。更换版本时重测，[Go 内存指南](https://go.dev/doc/gc-guide)说明此开关可能移除。

## 第一次运行

在同一受信用户下使用两个终端。以下命令只针对隔离 Linux 环境。先在解压目录创建新状态目录，保持第一个终端前台运行。首次启动不转发，已有状态时只载入最后确认并保存的版本。内核与目录路径不得含软链接。

```sh
umask 077
mkdir -m 700 state
./bin/routepanel serve -state "$PWD/state" -core "$PWD/bin/mihomo" \
  -sha256 a1b30e5c4c5fb9107e091ce0b236a99ef41b7d7fb8ae9b9cf0dee7cc81624f73
```

第二个终端进入同一解压目录。示例的上游为本机测试接收端，只有 `example.org` 及子域进入该池，其余请求拒绝。示例本身不提供互联网接入。先准备属于自己的私有输入。不要将其放入仓库、日志或共享目录。

```sh
umask 077
set -C
cat profile.example.json > input.json
./bin/routepanel status -state state
./bin/routepanel preview -state state -profile input.json
```

核对 `preview` 的来源、池、规则条数、两个端口及 `allowsDirect`。该字段为真表示至少有一条规则或兜底允许直连。核对手中的原始配置后，将本次 `preview.confirm` 的值代入下方命令。编号只标识预览，权限来自本机用户和目录归属。确认会切换转发进程并中断旧连接。

```sh
./bin/routepanel apply -state state -profile input.json -confirm '<本次预览编号>'
./bin/routepanel status -state state
./bin/routepanel observe -state state -samples 3 > sample.jsonl
./bin/routepanel observe -state state -samples 3 -html > dashboard.html
```

确认成功返回 `applied`、新版本和 `running: true`。本机应用可使用 `127.0.0.1` 上的 `mixedPort`。用浏览器本地打开生成的 HTML。首帧只显示即时读数，后续可比连接才有相邻窗口收发。采集不发起测速，不会显示访问目标。中断观察命令时，服务端停止本次采样，其他观察和转发不受影响。采集提前停止或读数不完整时返回非零，保留的片段不可当作完整记录。

## 更新、撤回与退出

- 编辑私有输入后重新预览。新的预览替换旧编号。确认限时两分钟，只接受同一实例、同一配置字节、同一代和同一操作。已送达的确认不得重放。没有确认不会切换。
- 回退时先运行 `./bin/routepanel rollback -state state`，核对上一版本摘要后运行 `./bin/routepanel rollback -state state -confirm '<回退预览编号>'`。回退成功也会产生新版本。
- `conflict` 或 `check_failed` 表示未交接。`restored` 表示切换失败但原配置已重新启动，仍以失败码返回。`stop_failed`、`restore_failed`、`exited`、`state_changed`、`readback_required` 或连接丢失都需要人工检查。先读 `status`，核对版本和在运行的实例。`lastChange` 对应最近一次成功保存的预览编号，重启后仍可比对。不得盲目重试或删状态目录。
- `./bin/routepanel stop -state state` 同步回收本实例并退出。重新执行前台命令会重新校验并启动已保存配置。`serve` 不会注册开机项或自动拉起。
- `state/current` 存有当前和上一份原始输入，编码不是加密。目录权限 0700，输入文件仅限当前用户的单链接普通文件，权限 0600 或 0400。强制终止可能留下私有工作文件。保持隔离，不把状态或临时目录打包。

### 停机核对

确认命令断线后，先查在线状态，将 `lastChange` 与本次预览编号比对。若托管已退出，在第二个终端运行以下只读命令。它独占状态目录，不启动内核。

```sh
./bin/routepanel status -state state -sha256 a1b30e5c4c5fb9107e091ce0b236a99ef41b7d7fb8ae9b9cf0dee7cc81624f73
```

- `saved` 表示已读到磁盘状态。`running` 为假，版本 0 表示尚无已保存配置。
- 保存时无法确认改名结果，托管将以非零码停止。若目录中有未清除的 `pending`，普通启动会拒绝。停机核对返回 `readback_required` 和非零码时，核对 `revision`、`lastChange` 以及本地留存的预览，判明保存的是变更前还是变更后的版本。只有愿意运行该版本时，才在原 `serve` 命令后追加 `-resume '<本次 recoveryId>'`，启动后用在线 `status` 再核对一次。若工作目录、管理套接字或内核恢复失败，程序会保留待核对标记。若清除标记后的目录同步失败，程序会尝试按原字节重建标记并停机。修正故障后重新查询停机状态，确认编号和保存版本未变，再用该编号恢复。若介质无法写回或读数与预期不符，先停用自动入口，保留原件并人工检查存储及版本。
- 没有可核对的结果或内容不符时保持停机，保留原目录。不得删除标记、重发确认或把版本回读视作断电耐久证明。

## 私有输入字段

本节只描述 **version 1**。它仍是默认回环配置，不接受后面版本 2 的字段。[版本 2](#版本-2回环与路由器) 才描述显式路由器模式；它不放宽本节的校验。

UTF-8 JSON 单对象，含空白的整个文件最多 262144 字节。键区分大小写，重复键（包括转义后相同的键）、未知字段、`null`、非法编码、替换字符 U+FFFD 和第二个顶层值均拒绝。整数使用无符号 JSON 十进制整数字面量。各项均必填，表中标明可选的除外。

| 位置 | 字段 | 类型与范围 |
|---|---|---|
| 根 | `version` | 整数 `1` |
| 根 | `mixedPort`、`controllerPort` | 两个不同的整数，均为 1 到 65535 |
| 根 | `sources` | 1 到 64 个来源对象 |
| 根 | `pools` | 1 到 64 个池对象 |
| 根 | `rules` | 可省略，或给 0 到 4096 个有序规则对象 |
| 根 | `fallback` | 已定义的池 ID，或精确的 `DIRECT`、`REJECT` |
| 来源 | `id`、`nodes` | 唯一来源 ID。每源 1 到 256 个节点，保留数组顺序 |
| 池 | `id`、`sources` | 唯一池 ID。按选择顺序列出 1 到 64 个不同且存在的来源 ID |
| 规则 | `type`、`value`、`target` | 三个字符串。类型限定 `DOMAIN`、`DOMAIN-SUFFIX`、`IP-CIDR`。目标同 `fallback` |
| 函数参数 | `token` | 托管方用密码学随机源生成 32 字节并编码为 64 位小写十六进制。编译器校验编码，熵来自调用方 |

来源和池各有独立命名空间，ID 均满足 `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`，按原大小写引用。池保留字为 `DIRECT`、`REJECT`、`REJECT-DROP`、`PASS`、`COMPATIBLE`、`GLOBAL`、`DNS`、`MATCH` 的任意大小写形式。

域名最多 253 字节，使用 1 到 63 字节的 ASCII 字母、数字或连字符标签，每个标签首尾为字母或数字。拒绝全为数字及点的名称、通配符、空标签、端口、末尾点和 URL。国际化域名需先转成 ASCII 标签。`IP-CIDR` 接收网络地址形式的 IPv4 或 IPv6 前缀，要求主机位全为零。输出使用规范化前缀并带 `no-resolve`。IPv6 规则的存在不会启用 IPv6。没有规则时仅生成最后一条显式 `MATCH`。

## 节点

| 公共字段 | 类型与范围 |
|---|---|
| `name` | 非空、同来源唯一，UTF-8 最多 128 字节。允许中文和内部空格，拒绝不可打印字符、首尾空白、英文逗号、单引号、双引号和正反斜杠 |
| `type` | 下表中一种，小写精确匹配 |
| `server` | 裸 IPv4 地址或上述 ASCII 域名。`socks5` 和 `http` 仅接受数字形式的 IPv4 回环地址 |
| `port` | 1 到 65535 的整数。回环地址和 `localhost` 上游的端口须与两个本地监听端口都不同 |

| `type` | 额外必填字段 | 可选字段及内核映射 |
|---|---|---|
| `socks5`、`http` | 无 | `username` 与 `password` 成对出现，各 1 到 255 字节。HTTP 用户名禁冒号。本地明文测试节点 |
| `ss` | `password`、`cipher` | Shadowsocks [AEAD](https://shadowsocks.org/doc/aead.html)，仅 `aes-128-gcm`、`aes-256-gcm`、`chacha20-ietf-poly1305`，不接收插件或 TLS 字段 |
| `trojan` | `password` | [Trojan](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outbound/trojan.go) TCP + TLS，允许 `tls`、`sni`、`alpn`，`network` 可省略或取 `"tcp"` |
| `hysteria2` | `password` | QUIC TLS；允许 `sni`、`alpn`、`skip-cert-verify`。空 `ports` 按缺失处理，非空端口范围不支持；布尔 `fast-open` 仅兼容输入，不写入内核配置 |
| `tuic` | `uuid`、`password` | TUIC v5 UUID 和密码认证，QUIC TLS；允许 `sni`、`alpn`、`skip-cert-verify`、`disable-sni`、`reduce-rtt`、`fast-open`、受限 `congestion-controller` 与 `udp-relay-mode` |
| `vless` | `uuid` | TCP + TLS；允许 `tls`、`sni`、`alpn` 和 `network`。`network` 省略、`tcp` 或受限 `ws`；WS 要求 TLS 与 `ws-opts.path`。另支持下述 REALITY 与 Vision 组合 |
| `vmess` | `uuid` | TCP + TLS 或受限 WS；WS 只允许安全路径及可选单个 `Host` 头，也可显式 `tls: false`。另支持 `cipher` 和 `alterId`。`cipher` 默认 `"auto"`，可取 `"aes-128-gcm"` 或 `"chacha20-poly1305"`。`alterId` 省略或为整数 0 |
| `anytls` | `password` | AnyTLS；允许 `sni`、`alpn`、`udp`、`skip-cert-verify`、受限 `client-fingerprint` 与 0–86400 秒的整数闲置参数 |
- `uuid` 是 8-4-4-4-12 的十六进制字符串，拒绝全零。协议密码为 1 到 1024 个 UTF-8 字节。所有凭据拒绝控制字符，保留合法的空格、引号和逗号。
- TLS 默认验证证书。`skip-cert-verify` 只接受布尔值；显式 `true` 会写入内核配置并在确认前显示固定风险提示，`false` 不产生风险标记。VMess WS 可用 `tls: false`，并在确认前显示相同风险提示；VLESS WS 仍要求 TLS。`sni` 可选，省略时沿用内核对服务地址的验证。Trojan、Hysteria2、TUIC、AnyTLS 输出 `sni`，VLESS/VMess 输出 `servername`。
- `alpn` 可选。Hysteria2/TUIC 仅接受 `["h3"]`。其他支持的协议可列 `"h2"` 和 `"http/1.1"` 中的一到两个不同值，按序输出。省略时使用内核协议默认值。
- VLESS 的 REALITY 组合要求同时指定 `sni`、`flow`（固定为 `"xtls-rprx-vision"`）和 `reality`。后者仅含 `publicKey` 与 `shortId`。公钥为 32 字节非全零值的无填充 Base64URL 编码。短 ID 为 0 至 16 个十六进制字符，长度为偶数，空值也须显式写成 `""`。此组合固定用 TCP 和内核的 `chrome` 客户端指纹，不接受自定义 `alpn`、私钥或其他扩展。残缺配置在预览时被拒绝。节点显示名不参与判断。
- WebSocket 的 `ws-opts` 仅接收 1 到 256 字节的受限路径（可省略前导 `/`，仍拒绝空串、控制字符/CRLF、空格、`#` 等）和可选的单个 `Host` 域名头；头名称不区分大小写，未知头和其他 WS 选项会被拒绝。AnyTLS 闲置参数为 0 到 86400 的整数秒。Hysteria2 的非空 `ports`、gRPC、TUIC v4、自定义 CA 文件、订阅 URL、外部脚本和任意内核字段均会被拒绝。

同名节点按来源区分，池为静态顺序选择，默认从所列来源的首个节点开始。调整顺序需重新预览和确认。version 1 不下载订阅、不探测优选、不更新远程规则。version 2 的显式车辆和优选见[版本 2](#版本-2回环与路由器)。

多个池反复使用同一来源时，内核会在[组详情](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/outboundgroup/selector.go#L51-L66)中重复列出节点名。编译器估算这些名称的 JSON 长度，并给每个组与内置全局组各预留 1 KiB。预计超过 256 KiB 时，每个入池来源共用一个节点组和一个只指向它的中间组。中间组使[来源清单](https://github.com/MetaCubeX/mihomo/blob/v1.19.35/adapter/provider/provider.go#L281-L295)也无需按池重复节点列表。

此时 `observe` 会多报这些内部组。池的直属成员数为所选来源数，沿两层组引用可核对当前节点和来源。节点名称、来源顺序、池 ID 和规则目标不变，内部组不能作为规则目标。实际出口仍看活动连接。估算不保证所有配置都能读全，组或来源响应超过 256 KiB 或 512 KiB 时仍报告 `too_large`，相关项可能缺失。

## 版本 2：回环与路由器

version 2 使用与 version 1 相同的 JSON 限制、体积上限和节点字段。根上必须有 `mode`：`loopback` 或 `router`。省略 `mode`、拼错，或在 `loopback` 中写入 `listen` / `dns`，都会拒绝。控制器始终是 `127.0.0.1:<controllerPort>`，没有字段能改成其他地址。全局 `ipv6` 固定为 `false`。`external-controller` 不随 `allow-lan` 或 `bind-address` 改变。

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
| `enhancedMode` | `redir-host`（默认）或 `fake-ip`。`fake-ip` 额外写死内核所需的 `fake-ip-range: 198.18.0.1/16`，不能自选网段 |
| `respectRules` | 布尔，默认 `false`。为 `true` 时必须提供 `proxyServerNameserver` |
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

## 无外网复验

从仓库根运行。使用已具备 ARMv7 执行能力的 Linux Docker 主机，镜像须提前准备。将 `bundle` 指向已解压且包含核心的包目录。测试仅在回环内启动接收端。容器内为证书准备独立空内存盘，不写宿主信任库。

```sh
docker run --rm --init --pull=never --network none --read-only --cap-drop ALL \
  --security-opt no-new-privileges --tmpfs /tmp:exec,nosuid,size=220m \
  --tmpfs /etc/ssl/certs:nosuid,noexec,size=1m \
  -v "$bundle:/bundle:ro" -v "$PWD/scripts/merlin/verify_standalone.py:/lab.py:ro" \
  python:3.13-slim timeout 350s python3 -u -B /lab.py /bundle
```

复验压缩输入时，另挂载 `-v "$GZIP_PATH:/upstream.gz:ro"`，在命令末尾的 `/bundle` 后追加 `/upstream.gz`。完整包中的普通内核用于回环接收端，托管进程只读压缩输入。

核对同名来源 A、B 与直连的接收次数、出口窗口与实际字节、联合池顺序、未命中时的拒绝、丢失回执后的版本核对、重复确认、候选内核变化、端口占用、重启和回退。Hysteria2 和 VLESS REALITY Vision 使用容器内生成的测试材料与回环接收端。另核对错误输入不替换当前实例，接收端停止后不转为直连。上述核对不测量运营商网络、真实订阅、光猫、终端或设备掉电恢复。
