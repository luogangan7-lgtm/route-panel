#!/bin/sh
# 真实流量接管隔离验证（不碰真实路由器/现网）
#
# 目的：回答「routernet 的规则能否真的接管路由器流量」，而不是用 mock 自证。
# 做法：在特权 Linux 容器里执行由 routernet 源码 actions() 实测生成的
#       iptables/ipset/ip 规则（TestTakeoverActionsParity 做 golden 断言），
#       建 veth + netns 模拟 LAN 客户端，
#       用真实内核 netfilter 验证四条链：
#         1) TCP 外部目标 -> REDIRECT -> 假转发端（接管生效、双向通信）
#         2) bypass 网段目标 -> RETURN -> 不被劫持（绕过生效）
#         3) UDP 53 -> DNAT -> 假 DNS 端（DNS 接管生效）
#         4) UDP 非 53 -> TPROXY -> 透明转发端按原始目标回包（透明代理双向链路生效）
#
# 前置：本机有 Docker 且能运行 --privileged 容器（Linux 内核需支持 TPROXY/REDIRECT/DNAT）。
# 约束：所有规则与目标 IP 都在隔离容器内；不读取或修改家庭路由器、订阅、SSH。
# 注：本验证证明「隔离环境真实内核接管机制」，不等同 A05 华硕实机交付门槛。
# CI：由 .github/workflows/verify.yml 的 takeover job 在 GitHub-hosted ubuntu-latest 上执行；
#     ubuntu-latest 是完整 VM（passwordless sudo），支持 --privileged 容器与 netns。
set -eu

IMAGE="${RP_TAKEOVER_IMAGE:-debian:bookworm-slim}"
CN="${RP_TAKEOVER_CONTAINER:-rp-takeover-lab}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
WORK="$(mktemp -d)"
trap 'docker rm -f "$CN" >/dev/null 2>&1 || true; rm -rf "$WORK"' EXIT

echo "=== 真实接管隔离验证 ==="
echo "工作目录: $WORK"

# 从真实适配器 actions() 生成待下发规则，而非手工抄写 net.go。
# golden 断言在 takeover_actions_test.go（先红后绿），规则文件作为数据校验后执行。
if ! command -v go >/dev/null 2>&1; then
  echo "NEED_GO: 生成规则需要 Go 工具链（CI job 由 setup-go 提供）" >&2
  exit 1
fi
(cd "$ROOT" && GOWORK=off GOTOOLCHAIN=local RP_RULE_DUMP="$WORK/actions.txt" \
  go test -count=1 -run '^TestTakeoverActionsParity$' ./internal/control/adapters/routernet) > "$WORK/parity.log" 2>&1 || {
  cat "$WORK/parity.log" >&2
  echo "RULE_PARITY=FAIL（适配器规则与隔离验证 golden 不一致）" >&2
  exit 1
}
[ -s "$WORK/actions.txt" ] || { echo "RULE_DUMP=EMPTY" >&2; exit 1; }
echo "规则来源: routernet.actions() 实测生成 $(wc -l < "$WORK/actions.txt" | tr -d ' ') 条（golden 断言 PASS）"

# 编译生产适配器内核验证测试（Apply/Status/Cleanup 走真实 Exec，仅模块探针合成）。
echo "编译生产适配器内核验证测试（tag=routepanel_kernel, GOOS=linux）"
(cd "$ROOT" && GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux \
  go test -c -tags=routepanel_kernel -o "$WORK/routernet_kernel.test" \
  ./internal/control/adapters/routernet) > "$WORK/kernel-build.log" 2>&1 || {
  cat "$WORK/kernel-build.log" >&2
  echo "KERNEL_ADAPTER_BUILD=FAIL" >&2
  exit 1
}

# 准备容器（特权 + host 网络仅为获得 netfilter 能力）。
# 注意：--network host 下规则落在 runner 的 host netns，不是容器独立 netns；
# trap cleanup 会移除 owned 规则/veth/netns，job 结束 runner 销毁，不残留到真实设备。
docker rm -f "$CN" >/dev/null 2>&1 || true
docker run -d --name "$CN" --privileged --network host "$IMAGE" sleep infinity >/dev/null
docker exec "$CN" sh -c 'apt-get update -qq >/dev/null 2>&1 && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq iptables ipset iproute2 python3 >/dev/null 2>&1'

# 生成容器内实验脚本（规则由 routernet.actions() 生成的 actions.txt 下发）
cat > "$WORK/lab.sh" <<'LAB'
#!/bin/bash
set -u
IFACE=veth-r; LANIP=198.18.0.1; CLIENTIP=198.18.0.2
REDIR=23457; TPROXY=23458; DNS=23453
BYPASS_SET=routepanel_bypass; CHN=routepanel_nat; CHM=routepanel_mangle
EXT_IP=8.8.8.8; BYPASS_IP=10.200.0.1
cleanup() {
  iptables -t nat -D PREROUTING -i $IFACE -m comment --comment routepanel -j $CHN 2>/dev/null
  iptables -t mangle -D PREROUTING -i $IFACE -m comment --comment routepanel -j $CHM 2>/dev/null
  iptables -t nat -F $CHN 2>/dev/null; iptables -t nat -X $CHN 2>/dev/null
  iptables -t mangle -F $CHM 2>/dev/null; iptables -t mangle -X $CHM 2>/dev/null
  ip rule del fwmark 0x1/0x1 lookup 159 pref 15900 2>/dev/null
  ip route del local 0.0.0.0/0 dev lo table 159 2>/dev/null
  ip route del blackhole $EXT_IP/32 2>/dev/null; ip route del blackhole $BYPASS_IP/32 2>/dev/null
  ipset destroy $BYPASS_SET 2>/dev/null
  ip netns del rpclient 2>/dev/null; ip link del veth-r 2>/dev/null
  pkill -f takeover_forwarder 2>/dev/null; pkill -f takeover_dns 2>/dev/null; pkill -f takeover_tproxy 2>/dev/null
}
trap cleanup EXIT
cleanup

echo "-- 拓扑: client($CLIENTIP)@netns -> veth -> router($LANIP)"
ip link add veth-r type veth peer name veth-c
ip netns add rpclient
ip link set veth-c netns rpclient
ip addr add $LANIP/16 dev veth-r; ip link set veth-r up
ip netns exec rpclient ip addr add $CLIENTIP/16 dev veth-c
ip netns exec rpclient ip link set veth-c up
ip netns exec rpclient ip route add default via $LANIP

# 规则缺失时也不得把测试目标外发到真实网络（host netns 上加黑洞路由兜底）
ip route add blackhole $EXT_IP/32 2>/dev/null || true
ip route add blackhole $BYPASS_IP/32 2>/dev/null || true
echo "-- 下发 routepanel 规则（由 routernet.actions() 生成，golden 断言已过）"
RULES=/tmp/routepanel_actions.txt
[ -s "$RULES" ] || { echo "RULES_MISSING"; exit 1; }
N=0
while IFS= read -r line; do
  case "$line" in ''|'#'*) continue;; esac
  # 规则文件按数据处理：字符白名单 + 逐 argv 执行，不做 eval
  echo "$line" | grep -qE '^[a-zA-Z0-9_./:=,+-]+( [a-zA-Z0-9_./:=,+-]+)*$' || {
    echo "UNSAFE_RULE: $line"; exit 1; }
  set -- $line
  "$@" || { echo "RULE_FAILED: $line"; exit 1; }
  N=$((N+1))
done < "$RULES"
echo "RULES_APPLIED=$N"
[ "$N" -eq 29 ] || { echo "RULE_COUNT_UNEXPECTED=$N"; exit 1; }

cat > /tmp/takeover_forwarder.py <<'PY'
import socket, threading, time
LOG="/tmp/takeover_forwarder.log"; open(LOG,"w").close()
def log(s):
    with open(LOG,"a") as f: f.write(s+"\n")
def tcp(port,tag):
    s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    s.bind(("0.0.0.0",port)); s.listen(10); log(tag+"_READY")
    while True:
        c,_=s.accept(); c.settimeout(3)
        try:
            d=c.recv(1024); log(tag+"_GOT:"+repr(d[:40])); c.sendall(b"RP-TAKEOVER-OK\n")
        except Exception as e: log(tag+"_ERR:"+str(e))
        finally: c.close()
threading.Thread(target=tcp,args=(23457,"REDIR"),daemon=True).start()
log("ALL_READY"); time.sleep(45)
PY
cat > /tmp/takeover_dns.py <<'PY'
import socket, time
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.bind(("0.0.0.0",23453)); s.settimeout(20)
try:
    d,a=s.recvfrom(1024); open("/tmp/takeover_dns.log","w").write("DNS_GOT:"+repr(d[:20])+" FROM:"+str(a)); s.sendto(b"RP-DNS-OK",a)
except Exception as e: open("/tmp/takeover_dns.log","w").write("DNS_ERR:"+str(e))
PY
# UDP 非 53 透明转发端：IP_TRANSPARENT=19（Linux，15 是 IP_FREEBIND，勿混），
# 用 IP_RECVORIGDSTADDR 取原始目标，再以原始目标地址回包，证明 TPROXY 双向链路。
cat > /tmp/takeover_tproxy.py <<'PY'
import socket, struct, time
IP_TRANSPARENT = 19
IP_RECVORIGDSTADDR = 20
LOG = "/tmp/takeover_tproxy.log"; open(LOG, "w").close()
def log(s):
    with open(LOG, "a") as f: f.write(s + "\n")
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.setsockopt(socket.SOL_IP, IP_TRANSPARENT, 1)
s.setsockopt(socket.SOL_IP, IP_RECVORIGDSTADDR, 1)
s.bind(("0.0.0.0", 23458))
log("READY")
end = time.time() + 12
while time.time() < end:
    s.settimeout(0.5)
    try:
        d, anc, fl, a = s.recvmsg(1024, 1024)
    except socket.timeout:
        continue
    except Exception as e:
        log("ERR:" + repr(e)); break
    orig = None
    for lv, ct, cd in anc:
        if lv == socket.SOL_IP and ct == IP_RECVORIGDSTADDR and len(cd) >= 8:
            orig = (socket.inet_ntoa(cd[4:8]), struct.unpack("!H", cd[2:4])[0])
    log("GOT:" + repr(d[:20]) + " FROM:" + str(a) + " ORIG:" + str(orig))
    if orig:
        r = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        r.setsockopt(socket.SOL_IP, IP_TRANSPARENT, 1)
        r.bind(orig)
        r.sendto(b"RP-TPROXY-UDP-OK", a)
        log("REPLIED_FROM:" + str(orig))
    break
PY
cat > /tmp/takeover_tproxy_client.py <<'PY'
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(4)
try:
    s.sendto(b"HELLO-TPROXY", (sys.argv[1], int(sys.argv[2])))
    d, a = s.recvfrom(100)
    print("UDP_RECV:", d.decode().strip(), "FROM:", str(a))
except Exception as e:
    print("UDP_ERR:", type(e).__name__)
finally:
    s.close()
PY
cat > /tmp/takeover_tcp_client.py <<'PY'
import socket,sys
s=socket.socket(); s.settimeout(4)
try:
    s.connect((sys.argv[1],8080)); s.sendall(b"HELLO-TAKEOVER"); print("TCP_RECV:",s.recv(100).decode().strip())
except Exception as e: print("TCP_ERR:",type(e).__name__)
finally: s.close()
PY
cat > /tmp/takeover_dns_client.py <<'PY'
import socket
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.settimeout(4)
try:
    s.sendto(b"DNS-QUERY",("8.8.8.8",53)); print("DNS_RECV:",s.recv(100).decode())
except Exception as e: print("DNS_ERR:",type(e).__name__)
finally: s.close()
PY

python3 /tmp/takeover_forwarder.py & FPID=$!
python3 /tmp/takeover_dns.py & DPID=$!
python3 /tmp/takeover_tproxy.py & TPID=$!
# 等待转发端就绪，避免 sleep 竞态造成假失败
READY=0
for i in $(seq 1 40); do
  grep -q ALL_READY /tmp/takeover_forwarder.log 2>/dev/null && { READY=1; break; }
  sleep 0.1
done
[ "$READY" = 1 ] || { echo "FORWARDER_NOT_READY"; exit 1; }
echo "FORWARDER_READY=1"

FAIL=0
echo "-- 测试1 TCP 接管: $EXT_IP:8080 应被 REDIRECT 到转发端"
R1=$(ip netns exec rpclient python3 /tmp/takeover_tcp_client.py "$EXT_IP")
echo "   $R1"
echo "$R1" | grep -q "RP-TAKEOVER-OK" || FAIL=1

echo "-- 测试2 bypass 绕过: $BYPASS_IP:8080 不应到达转发端"
BEFORE=$(grep -c REDIR_GOT /tmp/takeover_forwarder.log || true)
ip netns exec rpclient python3 /tmp/takeover_tcp_client.py "$BYPASS_IP" || true
sleep 1
AFTER=$(grep -c REDIR_GOT /tmp/takeover_forwarder.log || true)
echo "   REDIR_GOT before=$BEFORE after=$AFTER"
[ "$AFTER" = "$BEFORE" ] || FAIL=1

echo "-- 测试3 DNS 接管: 8.8.8.8:53 应 DNAT 到 23453"
R3=$(ip netns exec rpclient python3 /tmp/takeover_dns_client.py)
echo "   $R3"
echo "$R3" | grep -q "RP-DNS-OK" || FAIL=1

echo "-- 测试4 UDP 非53 透明代理: $EXT_IP:9999 应 TPROXY 到 23458 并按原始目标回包"
R4=$(ip netns exec rpclient python3 /tmp/takeover_tproxy_client.py "$EXT_IP" 9999)
echo "   $R4"
echo "$R4" | grep -q "RP-TPROXY-UDP-OK" || FAIL=1
echo "$R4" | grep -q "FROM: ('8.8.8.8', 9999)" || { echo "   TPROXY 回包源地址不是原始目标"; FAIL=1; }
echo "   forwarder: $(grep -E 'ORIG:|REPLIED_FROM:' /tmp/takeover_tproxy.log | tr '\n' ' ')"
grep -q "ORIG:('8.8.8.8', 9999)" /tmp/takeover_tproxy.log || FAIL=1

echo "-- 计数器（真实内核命中）"
iptables -t nat -L $CHN -n -v | sed -n '1,6p'
echo "-- mangle 计数器（TPROXY 规则真实下发证据）"
iptables -t mangle -L $CHM -n -v | sed -n '1,6p'
# 独立核对 TPROXY 规则确实在内核里，而不是仅靠 iptables -A 的退出码
iptables -t mangle -C $CHM -p udp -m comment --comment routepanel -j TPROXY --on-port $TPROXY --tproxy-mark 0x1/0x1 || {
  echo "TPROXY_RULE=MISSING（内核未安装 TPROXY 规则，判定失败）"
  FAIL=1
}
# 断言真实内核计数器命中，而不是只打印计数器
TPROXY_LINE=$(iptables -t mangle -L $CHM -n -v | grep TPROXY || true)
set -- $TPROXY_LINE; TPROXY_PKTS=${1:-0}
echo "TPROXY_COUNTER_PKTS=$TPROXY_PKTS"
[ "$TPROXY_PKTS" -gt 0 ] || { echo "TPROXY_COUNTER=ZERO（规则未真实命中）"; FAIL=1; }
REDIRECT_LINE=$(iptables -t nat -L $CHN -n -v | grep REDIRECT || true)
set -- $REDIRECT_LINE; REDIRECT_PKTS=${1:-0}
echo "REDIRECT_COUNTER_PKTS=$REDIRECT_PKTS"
[ "$REDIRECT_PKTS" -gt 0 ] || { echo "REDIRECT_COUNTER=ZERO（规则未真实命中）"; FAIL=1; }

kill $FPID $DPID $TPID 2>/dev/null || true
if [ "$FAIL" = 0 ]; then echo "TAKEOVER_RESULT=PASS"; else echo "TAKEOVER_RESULT=FAIL"; fi
exit $FAIL
LAB
# 生产适配器内核实验：由 routernet.New/Apply/Status/Cleanup 真实操作内核，
# 验证规则未下发不入管、掌权后四类流量被接管、Cleanup 后归还且无残留。
cat > "$WORK/adapter_lab.sh" <<'LAB2'
#!/bin/bash
set -u
IFACE=veth-r2; LANIP=10.99.0.1; CLIENTIP=10.99.0.2
REDIR=23467; TPROXY=23468; DNS=23463
STATE=/tmp/rp-kernel-state
LOG=/tmp/kernel_adapter.log
cleanup() {
  iptables -w -t nat -D PREROUTING -i $IFACE -m comment --comment routepanel -j routepanel_nat 2>/dev/null
  iptables -w -t mangle -D PREROUTING -i $IFACE -m comment --comment routepanel -j routepanel_mangle 2>/dev/null
  iptables -w -t nat -F routepanel_nat 2>/dev/null; iptables -w -t nat -X routepanel_nat 2>/dev/null
  iptables -w -t mangle -F routepanel_mangle 2>/dev/null; iptables -w -t mangle -X routepanel_mangle 2>/dev/null
  ip rule del fwmark 0x1/0x1 lookup 159 priority 15900 2>/dev/null
  ip route del local 0.0.0.0/0 dev lo table 159 2>/dev/null
  ip route del blackhole 8.8.8.8/32 2>/dev/null; ip route del blackhole 10.200.0.1/32 2>/dev/null
  ipset destroy routepanel_bypass 2>/dev/null
  ip netns del rpclient2 2>/dev/null; ip link del veth-r2 2>/dev/null
  pkill -f adapter_forwarder 2>/dev/null; pkill -f adapter_dns 2>/dev/null; pkill -f adapter_tproxy 2>/dev/null
  true
}
trap cleanup EXIT
cleanup
rm -rf $STATE; install -d -m 700 $STATE

echo "-- 生产适配器拓扑: client($CLIENTIP)@rpclient2 -> veth -> $IFACE($LANIP)"
ip link add veth-r2 type veth peer name veth-c2
ip addr add $LANIP/16 dev veth-r2; ip link set veth-r2 up
ip netns add rpclient2
ip link set veth-c2 netns rpclient2
ip netns exec rpclient2 ip addr add $CLIENTIP/16 dev veth-c2
ip netns exec rpclient2 ip link set veth-c2 up
ip netns exec rpclient2 ip route add default via $LANIP
# 未接管/清理后也不得把测试目标发到真实网络
ip route add blackhole 8.8.8.8/32 2>/dev/null || true
ip route add blackhole 10.200.0.1/32 2>/dev/null || true

cat > /tmp/adapter_forwarder.py <<'PY'
import socket, threading, time
LOG="/tmp/adapter_forwarder.log"; open(LOG,"w").close()
def log(s):
    with open(LOG,"a") as f: f.write(s+"\n")
def tcp(port,tag):
    s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    s.bind(("0.0.0.0",port)); s.listen(10); log(tag+"_READY")
    while True:
        c,_=s.accept(); c.settimeout(3)
        try:
            d=c.recv(1024); log(tag+"_GOT:"+repr(d[:40])); c.sendall(b"RP-KERNEL-OK\n")
        except Exception as e: log(tag+"_ERR:"+str(e))
        finally: c.close()
threading.Thread(target=tcp,args=(23467,"KERNEL_REDIR"),daemon=True).start()
log("ALL_READY"); time.sleep(60)
PY
cat > /tmp/adapter_dns.py <<'PY'
import socket
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.bind(("0.0.0.0",23463)); s.settimeout(30)
try:
    d,a=s.recvfrom(1024); open("/tmp/adapter_dns.log","w").write("DNS_GOT:"+repr(d[:30])); s.sendto(b"RP-KERNEL-DNS-OK",a)
except Exception as e: open("/tmp/adapter_dns.log","w").write("DNS_ERR:"+str(e))
PY
cat > /tmp/adapter_tproxy.py <<'PY'
import socket, struct, time
IP_TRANSPARENT = 19
IP_RECVORIGDSTADDR = 20
LOG = "/tmp/adapter_tproxy.log"; open(LOG, "w").close()
def log(s):
    with open(LOG, "a") as f: f.write(s + "\n")
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.setsockopt(socket.SOL_IP, IP_TRANSPARENT, 1)
s.setsockopt(socket.SOL_IP, IP_RECVORIGDSTADDR, 1)
s.bind(("0.0.0.0", 23468))
log("READY")
end = time.time() + 40
while time.time() < end:
    s.settimeout(0.5)
    try:
        d, anc, fl, a = s.recvmsg(1024, 1024)
    except socket.timeout:
        continue
    except Exception as e:
        log("ERR:" + repr(e)); break
    orig = None
    for lv, ct, cd in anc:
        if lv == socket.SOL_IP and ct == IP_RECVORIGDSTADDR and len(cd) >= 8:
            orig = (socket.inet_ntoa(cd[4:8]), struct.unpack("!H", cd[2:4])[0])
    log("GOT:" + repr(d[:20]) + " FROM:" + str(a) + " ORIG:" + str(orig))
    if orig:
        r = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        r.setsockopt(socket.SOL_IP, IP_TRANSPARENT, 1)
        r.bind(orig)
        r.sendto(b"RP-KERNEL-UDP-OK", a)
        log("REPLIED_FROM:" + str(orig))
    break
PY
cat > /tmp/adapter_tcp_client.py <<'PY'
import socket, sys
s = socket.socket(); s.settimeout(3)
try:
    s.connect((sys.argv[1], int(sys.argv[2]))); s.sendall(b"HELLO-KERNEL-TAKEOVER")
    print("TCP_RECV:", s.recv(100).decode().strip())
except Exception as e:
    print("TCP_ERR:", type(e).__name__)
finally:
    s.close()
PY
cat > /tmp/adapter_dns_client.py <<'PY'
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(3)
try:
    s.sendto(b"KERNEL-DNS-QUERY", ("8.8.8.8", 53))
    print("DNS_RECV:", s.recv(100).decode())
except Exception as e:
    print("DNS_ERR:", type(e).__name__)
finally:
    s.close()
PY
cat > /tmp/adapter_udp_client.py <<'PY'
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(3)
try:
    s.sendto(b"HELLO-KERNEL-UDP", (sys.argv[1], int(sys.argv[2])))
    d, a = s.recvfrom(200)
    print("UDP_RECV:", d.decode().strip(), "FROM:", str(a))
except Exception as e:
    print("UDP_ERR:", type(e).__name__)
finally:
    s.close()
PY

python3 /tmp/adapter_forwarder.py & FPID=$!
python3 /tmp/adapter_dns.py & DPID=$!
python3 /tmp/adapter_tproxy.py & TPID=$!
READY=0
for i in $(seq 1 40); do
  grep -q ALL_READY /tmp/adapter_forwarder.log 2>/dev/null && { READY=1; break; }
  sleep 0.1
done
[ "$READY" = 1 ] || { echo "KERNEL_FORWARDER_NOT_READY"; exit 1; }

FAIL=0
echo "-- 生产适配器 Apply 之前负对照：规则未下发不应被接管"
BEFORE=$(grep -c KERNEL_REDIR_GOT /tmp/adapter_forwarder.log || true)
PRE=$(ip netns exec rpclient2 python3 /tmp/adapter_tcp_client.py 8.8.8.8 8080)
echo "   $PRE"
echo "$PRE" | grep -q "RP-KERNEL-OK" && { echo "PRE_APPLY_TAKEN_OVER（未下发规则却命中）"; FAIL=1; }
AFTER=$(grep -c KERNEL_REDIR_GOT /tmp/adapter_forwarder.log || true)
[ "$AFTER" = "$BEFORE" ] || { echo "PRE_APPLY_FORWARDER_HIT"; FAIL=1; }
[ "$FAIL" = 0 ] && echo "PRE_APPLY_NOT_TAKEOVER=PASS"

echo "-- 生产适配器 Apply（routernet.New/Apply/Status，真实内核）"
if RP_KERNEL_DIR=$STATE RP_KERNEL_PHASE=apply /tmp/routernet_kernel.test -test.v -test.run '^TestKernelAdapterLifecycle$' > "$LOG" 2>&1; then
  grep -q '^KERNEL_ADAPTER_APPLY=PASS$' "$LOG" || { cat "$LOG"; FAIL=1; }
else
  cat "$LOG"; FAIL=1
fi

echo "-- 生产规则安装核对"
iptables -w -t nat -S routepanel_nat | grep -q -- '-j REDIRECT' || { echo "NAT_CHAIN_MISSING"; FAIL=1; }
iptables -w -t mangle -S routepanel_mangle | grep -q -- '-j TPROXY' || { echo "MANGLE_CHAIN_MISSING"; FAIL=1; }
ipset test routepanel_bypass 10.0.0.0/8 >/dev/null 2>&1 || { echo "BYPASS_SET_MISSING"; FAIL=1; }
ip rule show | grep -q 'fwmark 0x1/0x1 lookup 159' || { echo "RULE_MISSING"; FAIL=1; }
ip route show table 159 | grep -q 'dev lo' || { echo "ROUTE_MISSING"; FAIL=1; }

echo "-- 生产规则下 TCP 接管"
R1=$(ip netns exec rpclient2 python3 /tmp/adapter_tcp_client.py 8.8.8.8 8080)
echo "   $R1"
echo "$R1" | grep -q "RP-KERNEL-OK" || { echo "KERNEL_TCP_TAKEOVER=FAIL"; FAIL=1; }

echo "-- 生产规则下 bypass 绕过: 10.200.0.1"
BEFORE=$(grep -c KERNEL_REDIR_GOT /tmp/adapter_forwarder.log || true)
ip netns exec rpclient2 python3 /tmp/adapter_tcp_client.py 10.200.0.1 8080 >/dev/null || true
sleep 0.5
AFTER=$(grep -c KERNEL_REDIR_GOT /tmp/adapter_forwarder.log || true)
[ "$AFTER" = "$BEFORE" ] || { echo "KERNEL_BYPASS=FAIL"; FAIL=1; }

echo "-- 生产规则下 DNS 接管"
R3=$(ip netns exec rpclient2 python3 /tmp/adapter_dns_client.py)
echo "   $R3"
echo "$R3" | grep -q "RP-KERNEL-DNS-OK" || { echo "KERNEL_DNS_TAKEOVER=FAIL"; FAIL=1; }

echo "-- 生产规则下 UDP 非53 透明代理（按原始目标回包）"
R4=$(ip netns exec rpclient2 python3 /tmp/adapter_udp_client.py 8.8.8.8 9999)
echo "   $R4"
echo "$R4" | grep -q "RP-KERNEL-UDP-OK" || { echo "KERNEL_TPROXY_UDP=FAIL"; FAIL=1; }
echo "$R4" | grep -q "FROM: ('8.8.8.8', 9999)" || { echo "KERNEL_TPROXY_SRC=FAIL"; FAIL=1; }
grep -q "ORIG:('8.8.8.8', 9999)" /tmp/adapter_tproxy.log || { echo "KERNEL_TPROXY_ORIG=FAIL"; FAIL=1; }
grep -q "REPLIED_FROM:('8.8.8.8', 9999)" /tmp/adapter_tproxy.log || { echo "KERNEL_TPROXY_REPLY=FAIL"; FAIL=1; }

echo "-- 生产规则真实内核计数器"
TPROXY_LINE=$(iptables -w -t mangle -L routepanel_mangle -n -v | grep TPROXY || true)
set -- $TPROXY_LINE; TP=${1:-0}
echo "KERNEL_TPROXY_COUNTER_PKTS=$TP"
[ "$TP" -gt 0 ] || { echo "KERNEL_TPROXY_COUNTER=ZERO"; FAIL=1; }
REDIRECT_LINE=$(iptables -w -t nat -L routepanel_nat -n -v | grep REDIRECT || true)
set -- $REDIRECT_LINE; RD=${1:-0}
echo "KERNEL_REDIRECT_COUNTER_PKTS=$RD"
[ "$RD" -gt 0 ] || { echo "KERNEL_REDIRECT_COUNTER=ZERO"; FAIL=1; }

echo "-- 生产适配器 Status（已接管状态核对）"
if RP_KERNEL_DIR=$STATE RP_KERNEL_PHASE=applied /tmp/routernet_kernel.test -test.v -test.run '^TestKernelAdapterLifecycle$' > "$LOG" 2>&1; then
  grep -q '^KERNEL_ADAPTER_STATUS=PASS$' "$LOG" || { cat "$LOG"; FAIL=1; }
else
  cat "$LOG"; FAIL=1
fi

echo "-- 生产适配器 Cleanup（归还流量并清理）"
if RP_KERNEL_DIR=$STATE RP_KERNEL_PHASE=cleanup /tmp/routernet_kernel.test -test.v -test.run '^TestKernelAdapterLifecycle$' > "$LOG" 2>&1; then
  grep -q '^KERNEL_ADAPTER_CLEANUP=PASS$' "$LOG" || { cat "$LOG"; FAIL=1; }
else
  cat "$LOG"; FAIL=1
fi

echo "-- Cleanup 后无残留核对"
iptables -w -t nat -S | grep -q 'routepanel' && { echo "CLEANUP_NAT_RESIDUE"; FAIL=1; }
iptables -w -t mangle -S | grep -q 'routepanel' && { echo "CLEANUP_MANGLE_RESIDUE"; FAIL=1; }
ipset list -n | grep -q '^routepanel_bypass$' && { echo "CLEANUP_SET_RESIDUE"; FAIL=1; }
ip rule show | grep -q 'fwmark 0x1/0x1 lookup 159' && { echo "CLEANUP_RULE_RESIDUE"; FAIL=1; }
[ -z "$(ip route show table 159 2>/dev/null)" ] || { echo "CLEANUP_ROUTE_RESIDUE"; FAIL=1; }

echo "-- Cleanup 后负对照：流量不再被接管"
BEFORE=$(grep -c KERNEL_REDIR_GOT /tmp/adapter_forwarder.log || true)
POST=$(ip netns exec rpclient2 python3 /tmp/adapter_tcp_client.py 8.8.8.8 8080)
echo "   $POST"
echo "$POST" | grep -q "RP-KERNEL-OK" && { echo "POST_CLEANUP_STILL_TAKEN_OVER"; FAIL=1; }
AFTER=$(grep -c KERNEL_REDIR_GOT /tmp/adapter_forwarder.log || true)
[ "$AFTER" = "$BEFORE" ] || { echo "POST_CLEANUP_FORWARDER_HIT"; FAIL=1; }

kill $FPID $DPID $TPID 2>/dev/null || true
if [ "$FAIL" = 0 ]; then echo "KERNEL_TAKEOVER_RESULT=PASS"; else echo "KERNEL_TAKEOVER_RESULT=FAIL"; fi
exit $FAIL
LAB2

docker cp "$WORK/lab.sh" "$CN:/tmp/lab.sh"
docker cp "$WORK/actions.txt" "$CN:/tmp/routepanel_actions.txt"
docker cp "$WORK/adapter_lab.sh" "$CN:/tmp/adapter_lab.sh"
docker cp "$WORK/routernet_kernel.test" "$CN:/tmp/routernet_kernel.test"
docker exec "$CN" chmod 0755 /tmp/routernet_kernel.test

# 捕获容器退出码（set -eu 下不能直接让 docker exec 失败提前退出，否则拿不到结果摘要）
set +e
docker exec "$CN" bash /tmp/lab.sh > "$WORK/lab.log" 2>&1
RC=$?
docker exec "$CN" bash /tmp/adapter_lab.sh > "$WORK/adapter.log" 2>&1
RC2=$?
set -e
cat "$WORK/lab.log"
echo "=== 四条链隔离验证结束（退出码 ${RC}）==="
cat "$WORK/adapter.log"
echo "=== 生产适配器接管/归还验证结束（退出码 ${RC2}）==="

RESULT=$(sed -n 's/^TAKEOVER_RESULT=//p' "$WORK/lab.log" | tail -n 1)
[ -n "$RESULT" ] || RESULT=UNKNOWN
KRESULT=$(sed -n 's/^KERNEL_TAKEOVER_RESULT=//p' "$WORK/adapter.log" | tail -n 1)
[ -n "$KRESULT" ] || KRESULT=UNKNOWN
echo "TAKEOVER_RESULT=$RESULT"
echo "PRODUCTION_TAKEOVER_RESULT=$KRESULT"
VERDICT=FAIL
if [ "$RC" = 0 ] && [ "$RC2" = 0 ] && [ "$RESULT" = PASS ] && [ "$KRESULT" = PASS ]; then
  VERDICT=PASS
fi
echo "TAKEOVER_VERDICT=$VERDICT"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "## 真实流量接管隔离验证"
    echo ""
    echo "- 判定：**$VERDICT**（四链 exit=$RC / 生产适配器 exit=$RC2）"
    echo "- 四链判定：$RESULT（TCP REDIRECT / bypass RETURN / UDP53 DNAT / UDP 非53 TPROXY 原始目标回包）"
    echo "- 生产适配器判定：$KRESULT（routernet.New/Apply/Status/Cleanup 真实内核：未接管负对照 → 接管 → 归还与无残留）"
    echo "- 规则来源：routernet.actions() 实测生成 29 条（TestTakeoverActionsParity golden 断言通过）"
    echo "- 边界：隔离内核实证，非华硕 A05 实机交付门槛"
  } >> "$GITHUB_STEP_SUMMARY"
fi
if [ "$VERDICT" = PASS ]; then exit 0; else exit 1; fi
