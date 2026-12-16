"""Run the real ARMv7 bundle in an isolated Linux container with loopback only."""
import base64
import copy
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
import uuid


class Echo(socketserver.StreamRequestHandler):
    def handle(self):
        self.request.settimeout(30)
        if self.server.marker != b"D":
            line = self.rfile.readline(4096)
            assert line == b"CONNECT demo.example.org:443 HTTP/1.1\r\n", "unexpected proxy target"
            while self.rfile.readline(4096) not in (b"\r\n", b""):
                pass
            self.wfile.write(b"HTTP/1.1 200 OK\r\n\r\n")
        self.server.hits += 1
        self.wfile.write(self.server.marker)
        while chunk := self.rfile.read1(8192):
            self.wfile.write(chunk * 2)


class Peer(socketserver.ThreadingTCPServer):
    daemon_threads = True

    def __init__(self, marker):
        self.marker = marker
        self.hits = 0
        super().__init__(("127.0.0.1", 0), Echo)
        threading.Thread(target=self.serve_forever, daemon=True).start()


def tunnel(expected, target="demo.example.org:443"):
    s = socket.create_connection(("127.0.0.1", 17890), timeout=12)
    try:
        s.sendall(f"CONNECT {target} HTTP/1.1\r\nHost: {target}\r\n\r\n".encode())
        with s.makefile("rb", buffering=0) as stream:
            assert b" 200 " in stream.readline(512)
            while stream.readline(512) not in (b"\r\n", b""):
                pass
        assert s.recv(1) == expected, "wrong receiver"
        return s
    except BaseException:
        s.close()
        raise


def transfer(sock):
    block = b"x" * 16384
    sock.sendall(block)
    chunks = []
    remaining = len(block) * 2
    while remaining:
        data = sock.recv(remaining)
        assert data, "receiver closed early"
        chunks.append(data)
        remaining -= len(data)
    assert b"".join(chunks) == block * 2
    print("verified loopback echo, chunk lengths", [len(chunk) for chunk in chunks], flush=True)


def vision_peer(key, cert, procs):
    # Test-only TLS origin. The listener, origin and client all use loopback.
    origin = subprocess.Popen(["openssl", "s_server", "-quiet", "-www", "-tls1_3", "-alpn", "h2",
                               "-accept", "127.0.0.1:19444", "-cert", cert, "-key", key],
                              stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    procs.append(origin)
    private = subprocess.check_output(["openssl", "genpkey", "-algorithm", "X25519", "-outform", "DER"], timeout=5)
    public = subprocess.check_output(["openssl", "pkey", "-inform", "DER", "-pubout", "-outform", "DER"],
                                     input=private, timeout=5)
    assert len(private) == 48 and len(public) == 44

    def raw(value):
        return base64.urlsafe_b64encode(value[-32:]).decode().rstrip("=")

    uid, sid = str(uuid.uuid4()), secrets.token_hex(8)
    node = {"name": "sample", "type": "vless", "server": "127.0.0.1", "port": 19445,
            "sni": "rp-test.invalid", "flow": "xtls-rprx-vision", "uuid": uid,
            "reality": {"publicKey": raw(public), "shortId": sid}}
    listener = {"name": "vision", "type": "vless", "listen": "127.0.0.1", "port": node["port"],
                "users": [{"username": "test", "uuid": uid, "flow": node["flow"]}],
                "reality-config": {"dest": "127.0.0.1:19444", "private-key": raw(private),
                                   "short-id": [sid], "server-names": [node["sni"]]}}
    return listener, node, origin


def local_peers(core, work, procs):
    # The test trust root exists only in an empty, disposable container mount.
    certs = Path("/etc/ssl/certs")
    assert any(row.split()[1:3] == [str(certs), "tmpfs"] for row in Path("/proc/mounts").read_text().splitlines())
    assert not list(certs.iterdir())
    key, cert = work / "key.pem", work / "cert.pem"
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-subj", "/CN=rp-test.invalid", "-addext", "subjectAltName=DNS:rp-test.invalid",
                    "-keyout", key, "-out", cert], capture_output=True, check=True, timeout=10)
    with (certs / "ca-certificates.crt").open("xb") as trust:
        trust.write(cert.read_bytes())
    secret = secrets.token_hex(24)
    listener = {"name": "receiver", "type": "hysteria2", "listen": "127.0.0.1", "port": 19443,
                "users": {"test": secret}, "certificate": str(cert), "private-key": str(key), "alpn": ["h3"]}
    vision, node, origin = vision_peer(key, cert, procs)
    cfg = {"log-level": "silent", "listeners": [listener, vision], "rules": ["IP-CIDR,127.0.0.1/32,DIRECT,no-resolve", "MATCH,REJECT"]}
    conf = work / "receiver.json"
    conf.write_text(json.dumps(cfg))
    receiver = subprocess.Popen([core, "-d", work, "-f", conf], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    procs.append(receiver)
    limit = time.monotonic() + 10
    while "0100007F:4BF3" not in Path("/proc/net/udp").read_text():
        assert time.monotonic() < limit and receiver.poll() is None, "Hysteria2 listener unavailable"
        time.sleep(.02)
    while not all(f"0100007F:{port:04X} " in Path("/proc/net/tcp").read_text() for port in (19444, 19445)):
        assert time.monotonic() < limit and receiver.poll() is None and origin.poll() is None, "local TLS listeners unavailable"
        time.sleep(.02)
    return {"name": "sample", "type": "hysteria2", "server": "127.0.0.1", "port": 19443,
            "sni": "rp-test.invalid", "password": secret, "alpn": ["h3"]}, node, receiver


def run(root, work, archive=None):
    binary, core = root / "bin/routepanel", root / "bin/mihomo"
    pin = hashlib.sha256(core.read_bytes()).hexdigest()
    assert pin == "a1b30e5c4c5fb9107e091ce0b236a99ef41b7d7fb8ae9b9cf0dee7cc81624f73"
    print("artifacts", hashlib.sha256(binary.read_bytes()).hexdigest(), pin, flush=True)
    private_core = work / ("mihomo.gz" if archive else "mihomo")
    shutil.copyfile(archive or core, private_core)
    private_core.chmod(0o400 if archive else 0o500)
    if archive:
        packed = hashlib.sha256(private_core.read_bytes()).hexdigest()
        assert packed == "d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68"
        print("compressed source", packed, flush=True)
    state, profile = work / "state", work / "input.json"
    state.mkdir(mode=0o700)
    server = [binary, "serve", "-state", state, "-core-gzip" if archive else "-core", private_core, "-sha256", pin]
    cmd = lambda action: [binary, action, "-state", state]
    a, b, direct = Peer(b"A"), Peer(b"B"), Peer(b"D")
    first = json.loads((root / "profile.example.json").read_bytes())
    first["sources"][0]["nodes"][0]["port"] = a.server_address[1]
    other = copy.deepcopy(first["sources"][0])
    other["id"] = "away"
    other["nodes"][0]["port"] = b.server_address[1]
    first["sources"].append(other)
    first["rules"].append({"type": "IP-CIDR", "value": "127.0.0.1/32", "target": "DIRECT"})
    second = copy.deepcopy(first)
    second["pools"][0]["sources"] = ["away"]
    assert all(v["nodes"][0]["name"] == "one" for v in first["sources"])

    def put(obj):
        profile.write_text(json.dumps(obj))

    def call(action, expect, confirm=None, rev=None):
        argv = cmd(action)
        if action in ("apply", "preview"):
            argv.extend(["-profile", profile])
        if confirm is not None:
            argv.extend(["-confirm", confirm])
        p = subprocess.run(argv, capture_output=True, timeout=100)
        assert p.stdout, (action, p.returncode, p.stderr[:240])
        result = json.loads(p.stdout)
        status = result["status"]
        assert status == expect, (action, status, expect)
        assert (p.returncode == 0) == (status in ("ok", "applied", "preview", "stopped"))
        assert rev is None or result["revision"] == rev
        assert all(s not in p.stdout for s in [b"example.org", b"src:", b"node:", b'"token"', b'password'])
        print(action, status, result["revision"], "running", result["running"], flush=True)
        return result

    def start():
        p = subprocess.Popen(server)
        procs.append(p)
        end = time.monotonic() + 60
        while not (state / "control.sock").exists():
            assert p.poll() is None and time.monotonic() < end, "manager readiness"
            time.sleep(.02)
        return p

    def preview():
        info = call("preview", "preview")["preview"]
        assert info["sources"] == 2 and info["pools"] == 1 and info["rules"] == 2 and info["allowsDirect"]
        return info["confirm"]

    def check_child(info):
        assert info["running"] and info["mixedPort"] == 17890
        pid = info["pid"]
        assert Path(f"/proc/{pid}").is_dir()
        for name in ("cmdline", "environ"):
            data = Path(f"/proc/{pid}/{name}").read_bytes()
            assert b"secret" not in data and b"example.org" not in data
        with socket.create_connection(("127.0.0.1", 19090), timeout=3) as c:
            c.sendall(b"GET /version HTTP/1.0\r\nHost: localhost\r\n\r\n")
            assert b" 401 " in c.recv(128)

    def rejected():
        with socket.create_connection(("127.0.0.1", 17890), timeout=12) as s:
            dst = f"127.0.0.1:{direct.server_address[1]}"
            s.sendall(f"CONNECT {dst} HTTP/1.1\r\nHost: {dst}\r\n\r\n".encode())
            with s.makefile("rb") as stream:
                assert b" 200 " in stream.readline(512)
                while stream.readline(512) not in (b"\r\n", b""):
                    pass
                assert stream.read(1) == b"", "rejected connection reached destination"

    def stop(p):
        pid = call("status", "ok")["pid"]
        assert not call("stop", "stopped")["running"]
        assert p.wait(timeout=15) == 0 and not Path(f"/proc/{pid}").exists()
        assert not (state / "control.sock").exists()
        assert not list((state / "even").iterdir()) and not list((state / "odd").iterdir())
        for port in (17890, 19090):
            with socket.socket() as s:
                assert s.connect_ex(("127.0.0.1", port)) != 0, "leaked listener"

    procs = []
    try:
        manager = start()
        assert not call("status", "ok", rev=0)["running"]
        assert subprocess.run(server, capture_output=True, timeout=8).returncode == 1
        put(dict(first, secret="fixture-only"))
        call("preview", "invalid_profile", rev=0)
        put(first)
        old = preview()
        put(second)
        call("apply", "conflict", old, 0)
        put(first)
        call("apply", "conflict", old, 0)
        approved = preview()
        initial = call("apply", "applied", approved, 1)
        assert call("status", "ok", rev=1).get("lastChange") == approved, "missing commit receipt"
        check_child(initial)
        call("apply", "conflict", approved, 1)
        assert (state / "current").stat().st_mode & 0o777 == 0o600
        with tunnel(b"D", f"127.0.0.1:{direct.server_address[1]}") as s:
            transfer(s)
        with tunnel(b"A") as s:
            assert (a.hits, b.hits, direct.hits) == (1, 0, 1)
            reader = subprocess.Popen(cmd("observe") + ["-samples", "2"], stdout=subprocess.PIPE)
            procs.append(reader)
            first_line = reader.stdout.readline()
            assert first_line, "no first frame"
            transfer(s)
            tail, _ = reader.communicate(timeout=40)
            frames = [json.loads(first_line), json.loads(tail)]
            assert reader.returncode == 0, [f["controllerVersion"]["state"] for f in frames]
            assert frames[0]["bootId"] == frames[1]["bootId"] and "exitWindow" not in frames[0]
            for f in frames:
                active = f["activeExits"]["value"]
                assert active["total"] == 1 and active["unresolved"] == active["direct"] == 0
                assert active["nodes"][0]["providerId"] and len(active["nodes"]) == 1
                assert not any(x in json.dumps(f) for x in ("example.org", "127.0.0.1", "src:", "node:", "secret"))
            window = frames[1]["exitWindow"]
            node, = window["nodes"]
            assert node["nodeId"] == frames[0]["activeExits"]["value"]["nodes"][0]["nodeId"]
            assert node["matched"] == node["moving"] == 1 and window["elapsedMs"] > 0
            assert (int(node["uploadBytes"]), int(node["downloadBytes"])) == (16384, 32768), node
            print("two frames, matched 1, moving 1, bytes 16384/32768, duration ms", window["elapsedMs"], flush=True)
            page = subprocess.check_output(cmd("observe") + ["-samples", "2", "-html"], timeout=45)
            assert b"<html" in page and b"example.org" not in page and b"src:home" not in page
        put(second)
        changed = preview()
        backup = work / "original"
        private_core.rename(backup)
        try:
            private_core.write_bytes(b"modified")
            private_core.chmod(0o500)
            unchanged = call("apply", "check_failed", changed, 1)
            assert unchanged["pid"] == initial["pid"] and unchanged["running"], "old process disrupted before handover"
        finally:
            backup.replace(private_core)
        with socket.socket() as occupied:
            occupied.bind(("127.0.0.1", 0))
            occupied.listen()
            put(dict(second, mixedPort=occupied.getsockname()[1]))
            check_child(call("apply", "restored", preview(), 1))
            assert occupied.getsockname()[1]
        with tunnel(b"A") as s:
            transfer(s)
        put(second)
        confirmed = preview()
        check_child(call("apply", "applied", confirmed, 2))
        with tunnel(b"B") as s:
            transfer(s)
        stop(manager)
        manager = start()
        restarted = call("status", "ok", rev=2)
        assert restarted["lastChange"] == confirmed
        check_child(restarted)
        with tunnel(b"B") as s:
            transfer(s)
        revert = call("rollback", "preview")["preview"]["confirm"]
        check_child(call("rollback", "applied", revert, 3))
        with tunnel(b"A") as s:
            transfer(s)
        stop(manager)
        assert (a.hits, b.hits, direct.hits) == (3, 2, 1)
        print("independent forwarding A/B/direct hits 3/2/1, saved restart B, rollback A")
        hy2, vision, receiver = local_peers(core, work, procs)
        manager = start()
        encrypted = copy.deepcopy(first)
        encrypted["sources"][0]["nodes"] = [hy2]
        encrypted["rules"] = [{"type": "IP-CIDR", "value": "127.0.0.1/32", "target": "default"}]
        put(encrypted)
        preview_info = call("preview", "preview")["preview"]
        assert not preview_info["allowsDirect"]
        check_child(call("apply", "applied", preview_info["confirm"], 4))
        with tunnel(b"D", f"127.0.0.1:{direct.server_address[1]}") as s:
            transfer(s)
            frame = subprocess.check_output(cmd("observe"), timeout=20)
            assert hy2["password"].encode() not in frame and b"rp-test.invalid" not in frame
            stats = json.loads(frame)["activeExits"]["value"]
            assert stats["total"] == 1 and len(stats["nodes"]) == 1 and not stats["unresolved"] and not stats["direct"]
            assert stats["nodes"][0]["providerId"]
        assert (a.hits, b.hits, direct.hits) == (3, 2, 2)
        # A wrong certificate name must not reach the receiver or fall back to direct.
        hy2["sni"] = "different.invalid"
        put(encrypted)
        wrong = call("preview", "preview")["preview"]["confirm"]
        check_child(call("apply", "applied", wrong, 5))
        rejected()
        assert direct.hits == 2
        print("negative SNI mismatch, no receiver hit and no direct fallback")
        stop(manager)
        print("PASS Hysteria2 local receiver over QUIC, verified certificate, one attributed proxy connection")
        # Drop the acknowledgement, then reconcile by the original confirmation.
        manager = start()
        joint = copy.deepcopy(first)
        joint["pools"][0]["sources"] = ["away", "home"]
        joint["rules"][1]["value"] = "192.0.2.0/24"
        assert joint["fallback"] == "REJECT"
        put(joint)
        approved = preview()
        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as lost:
            lost.settimeout(5)
            lost.connect(str(state / "control.sock"))
            request = {"Action": "apply", "Profile": base64.b64encode(profile.read_bytes()).decode(), "Confirm": approved}
            lost.sendall(json.dumps(request).encode() + b"\n")
            lost.shutdown(socket.SHUT_WR)
        deadline = time.monotonic() + 30
        while (saved := call("status", "ok"))["revision"] == 5:
            assert time.monotonic() < deadline, "no readback after disconnect"
        assert saved["revision"] == 6 and saved["lastChange"] == approved
        check_child(saved)
        assert call("apply", "conflict", approved, 6)["pid"] == saved["pid"]
        print("PASS disconnected apply, read back same change at revision 6, duplicate rejected")
        with tunnel(b"B") as s:
            transfer(s)
        assert (a.hits, b.hits, direct.hits) == (3, 3, 2)
        joint["pools"][0]["sources"].reverse()
        put(joint)
        check_child(call("apply", "applied", preview(), 7))
        with tunnel(b"A") as s:
            transfer(s)
        rejected()
        assert (a.hits, b.hits, direct.hits) == (4, 3, 2)
        stop(manager)
        print("PASS joint pool B then A, unmatched loopback rejected, A/B/direct hits 4/3/2")
        manager = start()
        encrypted["sources"][0]["nodes"] = [vision]
        put(encrypted)
        proof = call("preview", "preview")["preview"]
        assert not proof["allowsDirect"]
        confirmed = call("apply", "applied", proof["confirm"], 8)
        check_child(confirmed)
        assert call("status", "ok", rev=8)["lastChange"] == proof["confirm"]
        with tunnel(b"D", f"127.0.0.1:{direct.server_address[1]}") as s:
            transfer(s)
            frame = subprocess.check_output(cmd("observe"), timeout=20)
            for value in (vision["uuid"], vision["sni"], *vision["reality"].values()):
                assert value.encode() not in frame
            stats = json.loads(frame)["activeExits"]["value"]
            assert stats["total"] == 1 and not stats["unresolved"] and not stats["direct"]
            assert len(stats["nodes"]) == 1 and stats["nodes"][0]["providerId"]
        assert (a.hits, b.hits, direct.hits) == (4, 3, 3)
        vision["reality"]["shortId"] = "bad"
        put(encrypted)
        assert call("preview", "invalid_profile", rev=8)["pid"] == confirmed["pid"]
        # An unavailable peer must not let the same destination through directly.
        receiver.terminate()
        receiver.wait(timeout=10)
        rejected()
        assert (a.hits, b.hits, direct.hits) == (4, 3, 3)
        assert call("status", "ok", rev=8)["pid"] == confirmed["pid"]
        print("PASS VLESS Reality Vision, attributed 1, invalid change retained PID, receiver offline no direct fallback")
        password = secrets.token_hex(24)
        listeners = [
            {"name": "ss", "type": "shadowsocks", "listen": "127.0.0.1", "port": 19446,
             "password": password, "cipher": "aes-256-gcm"},
            {"name": "trojan", "type": "trojan", "listen": "127.0.0.1", "port": 19447,
             "users": [{"username": "test", "password": password}],
             "certificate": str(work / "cert.pem"), "private-key": str(work / "key.pem")},
        ]
        conf = work / "receiver.json"
        cfg = json.loads(conf.read_bytes())
        cfg["listeners"] = listeners
        conf.write_text(json.dumps(cfg))
        receiver = subprocess.Popen([core, "-d", work, "-f", conf], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        procs.append(receiver)
        limit = time.monotonic() + 10
        while not all(f"0100007F:{port:04X} " in Path("/proc/net/tcp").read_text() for port in (19446, 19447)):
            assert time.monotonic() < limit and receiver.poll() is None, "additional listeners unavailable"
            time.sleep(.02)
        for rev, (kind, extra) in enumerate([("ss", {"cipher": "aes-256-gcm"}), ("trojan", {"sni": "rp-test.invalid"})], 9):
            encrypted["sources"][0]["nodes"] = [dict(name="sample", type=kind, server="127.0.0.1",
                                                     port=listeners[rev-9]["port"], password=password, **extra)]
            put(encrypted)
            proof = call("preview", "preview")["preview"]
            assert not proof["allowsDirect"]
            check_child(call("apply", "applied", proof["confirm"], rev))
            with tunnel(b"D", f"127.0.0.1:{direct.server_address[1]}") as s:
                transfer(s)
                frame = subprocess.check_output(cmd("observe"), timeout=20)
                assert password.encode() not in frame and b"rp-test.invalid" not in frame
                stats = json.loads(frame)["activeExits"]["value"]
                assert stats["total"] == 1 and not stats["unresolved"] and not stats["direct"]
                assert len(stats["nodes"]) == 1 and stats["nodes"][0]["providerId"]
            print("PASS", kind, "verified echo, one attributed proxy connection")
        assert (a.hits, b.hits, direct.hits) == (4, 3, 5)
        receiver.terminate()
        receiver.wait(timeout=10)
        rejected()
        assert direct.hits == 5
        stop(manager)
    finally:
        for p in reversed(procs):
            if p.poll() is None:
                p.terminate()
                p.wait(timeout=10)
        for peer in a, b, direct:
            peer.shutdown()
            peer.server_close()


if __name__ == "__main__":
    # Linux also enumerates dormant tunnel devices in a network-less namespace.
    up = {i for _, i in socket.if_nameindex() if int((Path("/sys/class/net") / i / "flags").read_text(), 0) & 1}
    if not __debug__ or len(sys.argv) not in (2, 3) or up != {"lo"} or len(Path("/proc/net/route").read_text().splitlines()) != 1:
        raise SystemExit("Run without -O in an isolated Linux container with only loopback")
    assert not Path("/koolshare").exists()
    os.umask(0o077)
    with tempfile.TemporaryDirectory() as tmp:
        run(Path(sys.argv[1]).resolve(), Path(tmp), Path(sys.argv[2]) if len(sys.argv) == 3 else None)
