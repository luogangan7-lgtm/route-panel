# build11 15 分钟长稳 + 3 客户端并发 真机实测（2026-12-21 07:41–07:58 PST）

代码基准 main `3152526`（build11，`653fd35` 修了 engine 缓存）；设备 ASUS RT-AX82U V2 / 3004.388.10_2，版本 6 配置（sub · http · pool · 0 规则）。
启动 events `1797867705534` = 07:41:45；停止 `1797868701457` = 07:58:21（约 16.6 分钟，含启动后预热）。

## 长稳采样（运行中）

| 时刻 | MemFree kB | MemAvailable kB | Committed_AS kB | load avg |
| --- | --- | --- | --- | --- |
| 07:42:34 (t0) | 131372 | 132256 | 356460 | 1.00,0.89,0.83 |
| 07:47:40 (+5m) | 131632 | 132520 | 356116 | 0.60,0.74,0.79 |
| 07:52:45 (+10m) | 131600 | 132488 | 356612 | 0.72,0.72,0.77 |
| 07:57:51 (+15m) | 131548 | 132436 | 356624 | 0.58,0.74,0.78 |

15 分钟时页面仍是「路由器模式运行中 / 内核运行中 ↓4.3 KiB/s ↑0 B/s / 已记录套用」，events 中 `start` 后没有新的 fail；`routepanel_nat` REDIRECT 3/120 与 `routepanel_mangle` TPROXY 2/152 仍在（计数持续）。

## 3 客户端并发（C4）

新增第三个 TAP 探针（src17：ifName rptap2、clientMAC ...03、clientIP .252；仿照 tap2 改常量，GOOS=linux GOARCH=arm 构建）。三个探针同时对 icanhazip.com 做 LAN TCP（同一 TAP 框架 + ARP），各自独立 MAC/IP/TAP。

- 启动后第一次 3 并发：3/3 `LAN_HTTP_OK exit_masked=35.212.143.x hash=d64ec95317e2aad0`，frames 9 / 8 / 13；nat `REDIRECT tcp 3/120`。
- 15 分钟后再跑：3/3 通过，hash 相同，frames 6 / 7 / 6（client2 先打了一行 `NO_IPV4` 后仍是 `_OK` 成功）；nat 累计 `REDIRECT tcp 7/280`。

## 收尾

停止服务 → r7restore：`overcommit=2`、`user_reserve=15459`、nvram 原值（wrs=0 qos=0 bwdpi=[] fc=0 ctf=[]）；页面 已配对 / 内核已停止 / 未接管 / 版本 6。

## UNKNOWN 变化

- C3 长于 10 分钟稳定性：**已证**（15 分钟采样 + 末次 TAP）。
- C4 >2 终端并发：**已证**（3 个不同 MAC/IP 的 TAP 客户端并发通过）。
