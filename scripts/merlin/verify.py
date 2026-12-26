"""Run the installer only in a private staging root with synthetic firmware tools."""
import base64
import hashlib
import io
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import sys
import tarfile
import tempfile

from package import CENTER_ARCHIVE_LIMIT, PACKAGE_LIMIT, archive, build, digest, source


ASP_LIMIT = 65536


def assert_page_budget(html):
    assert len(html) <= ASP_LIMIT, f"ASP page {len(html)} B exceeds {ASP_LIMIT} B (target <= 57,127 B)"


def verify_size_gates():
    assert CENTER_ARCHIVE_LIMIT == 2_681_122 + 16 * 1024 == 2_697_506
    assert PACKAGE_LIMIT == 2_724_835 + 16 * 1024 == 2_741_219
    assert ASP_LIMIT == 65536

    def filler(size, seed):
        return hashlib.shake_256(seed).digest(size)

    # Current 8d4f7f2-sized artifacts still pass their per-component gates.
    center_current = archive({"manager": filler(2_681_122, b"center-current")}, "routepanel-center")
    assert len(center_current) <= CENTER_ARCHIVE_LIMIT
    outer_current = archive({"bin/routepanel-center.tar.gz": filler(2_724_835, b"outer-current")}, "routepanel")
    assert len(outer_current) <= PACKAGE_LIMIT

    try:
        archive({"manager": filler(CENTER_ARCHIVE_LIMIT + 4096, b"center-over")}, "routepanel-center")
    except ValueError as e:
        assert "center archive" in str(e) and f"{CENTER_ARCHIVE_LIMIT} byte budget" in str(e), str(e)
    else:
        raise AssertionError("oversized center archive passed the build gate")

    try:
        archive({"bin/routepanel-center.tar.gz": filler(PACKAGE_LIMIT + 4096, b"outer-over")}, "routepanel")
    except ValueError as e:
        assert "outer package" in str(e) and f"{PACKAGE_LIMIT} byte budget" in str(e), str(e)
    else:
        raise AssertionError("oversized outer package passed the build gate")

    assert_page_budget(b"x" * 65536)
    try:
        assert_page_budget(b"x" * 65537)
    except AssertionError as e:
        assert "65536" in str(e), str(e)
    else:
        raise AssertionError("ASP larger than 65536 bytes passed the page gate")

    install_text = (source / "install.sh").read_text()
    assert "13312" in install_text and "/jffs/routepanel-center/engine" in install_text and "约 20 MB" in install_text
    assert "needed=$(( 13312 + 2048 ))" in install_text and "cache_kb" not in install_text
    print("Size gates OK: center", len(center_current), "<=", CENTER_ARCHIVE_LIMIT,
          "outer", len(outer_current), "<=", PACKAGE_LIMIT, "ASP <=", ASP_LIMIT)


def writable_load_bytes(image):
    """Return total writable PT_LOAD memory size of a little-endian ARM ELF."""
    assert image[:6] == b"\x7fELF\x01\x01" and image[18:20] == b"\x28\x00"
    phoff = struct.unpack_from("<I", image, 28)[0]
    phentsize, phnum = struct.unpack_from("<HH", image, 42)
    assert phentsize == 32 and phnum <= 32
    total = 0
    for i in range(phnum):
        p_type, _, _, _, _, memsz, flags, _ = struct.unpack_from("<IIIIIIII", image, phoff + i * phentsize)
        if p_type == 1 and flags & 2:
            total += memsz
    return total


def assert_small_writable_load(image, label):
    writable = writable_load_bytes(image)
    assert writable <= 4 << 20, f"{label} writable segment {writable} B exceeds 4 MiB (unpatched Go FIPS BSS reservation?)"


def verify_center(blob):
    import standalone
    with tarfile.open(mode="r:gz", fileobj=io.BytesIO(blob)) as tar:
        members = tar.getmembers()
        contents = {item.name.removeprefix("routepanel/"): tar.extractfile(item).read() for item in members}
        assert all(m.isfile() and m.name.startswith("routepanel/") for m in members)
        assert len(members) == len(contents)
    assert contents.keys() == {".valid", "install.sh", "bin/routepanel-center.tar.gz", "scripts/routepanel_center.sh",
                                "scripts/routepanel_boot.sh", "scripts/routepanel_firewall.sh", "scripts/uninstall_routepanel.sh", "webs/Module_routepanel.asp",
                                "res/routepanel.css", "webs/Module_routepanel_parity.js",
                                "res/icon-routepanel.png", "res/routepanel-notices.txt"}
    assert contents[".valid"] == b"hnd\n" and b"go.yaml.in/yaml/v3" in contents["res/routepanel-notices.txt"]
    packed = contents["bin/routepanel-center.tar.gz"]
    assert len(packed) <= CENTER_ARCHIVE_LIMIT, f"center archive {len(packed)} B exceeds {CENTER_ARCHIVE_LIMIT} B"
    assert len(blob) <= PACKAGE_LIMIT, f"outer package {len(blob)} B exceeds {PACKAGE_LIMIT} B"
    if CENTER_ARCHIVE_LIMIT - len(packed) < 4096:
        print(f"WARNING: center archive headroom {CENTER_ARCHIVE_LIMIT - len(packed)} B < 4096 B", file=sys.stderr)
    if PACKAGE_LIMIT - len(blob) < 4096:
        print(f"WARNING: outer package headroom {PACKAGE_LIMIT - len(blob)} B < 4096 B", file=sys.stderr)
    with tarfile.open(mode="r:gz", fileobj=io.BytesIO(packed)) as inner:
        assert inner.getnames() == ["routepanel-center/manager"]
        manager = inner.extractfile("routepanel-center/manager").read()
    assert manager[:6] == b"\x7fELF\x01\x01" and manager[18:20] == b"\x28\x00"
    assert_small_writable_load(manager, "software-center manager")
    assert standalone.compressed.encode() in manager and standalone.engine.encode() in manager
    html = contents["webs/Module_routepanel.asp"]
    body, = re.findall(b"<script>(.*?)</script>", html, re.S)
    csp = b"script-src 'sha256-" + base64.b64encode(hashlib.sha256(body).digest()) + b"'"
    assert csp in html, "inline body differs from content security policy"
    css = contents["res/routepanel.css"]
    assert b"style-src 'self'" in html and b"<style>" not in html
    assert b'href="/res/routepanel.css"' in html and b"Module_routepanel.css" not in html
    assert b".parityBar" in css and b"#00594F" in css and b"@mintInk@" not in css
    assert b"unsafe-inline" not in html and b'fields:{}' in html and b'type="password"' in html
    assert b"localStorage" not in html and b"sessionStorage" not in html
    assert b"indexedDB" not in html and b"routepanel-enroll.asp" not in html
    assert b'id="pair"' not in html and b'id="enroll"' not in html
    assert_page_budget(html)
    if ASP_LIMIT - len(html) < 2048:
        print(f"WARNING: ASP headroom {ASP_LIMIT - len(html)} B < 2048 B", file=sys.stderr)
    parity_js = contents["webs/Module_routepanel_parity.js"]
    for retired in ("手工导入节点".encode(), b'id="edit"', b'type="file"'):
        assert retired not in html, f"retired string {retired!r} found in ASP"
        assert retired not in parity_js, f"retired string {retired!r} found in parity JS"
    assert b'id="loopbackPage"' in html and b'id="plain"' not in html and b'id="refresh"' not in html
    assert b'routerSourceManager' not in html
    assert b"Clash/Mihomo" not in html
    assert b'content="center-0.4.0"' in html and b"RoutePanel 0.4.0" in contents["install.sh"]
    for code in (b"feed_address", b"feed_connect", b"feed_certificate", b"feed_redirect", b"feed_denied",
                 b"feed_status", b"feed_size", b"feed_incomplete", b"feed_encoding", b"feed_usage",
                 b"feed_expired", b"feed_format", b"feed_nodes"):
        assert code in html, "missing fixed subscription failure message"
    for name, code in contents.items():
        if name.endswith(".sh"):
            subprocess.run(["sh", "-n"], check=True, input=code)
            assert not re.search(rb"@[A-Z]+@", code)
            assert digest(manager).encode() in code and digest(packed).encode() in code
            assert not any(s in code for s in (b"iptables", b"nvram set", b"services-start", b"reboot"))
    boot = contents["scripts/routepanel_boot.sh"]
    assert b"boot-enter" in boot and b"prepare-failed" in boot and b"restore-failed" in boot and b"trap '' HUP" in boot
    firewall = contents["scripts/routepanel_firewall.sh"]
    assert b"firewall-restore" in firewall and b"trap '' HUP" in firewall
    method = contents["scripts/routepanel_center.sh"]
    assert b"dbus" not in method and b"nvram" not in method and b"rp2.locked" in method
    assert b"in direct)" in method and b"challenge" not in method and b"invite" not in method
    print("Admin-session edition, ARM release, fixed methods, size gates and page hashes OK",
          digest(blob), len(blob), len(packed), len(html))


def verify_portable(tmp):
    import standalone
    wrong = tmp / "different.gz"
    with wrong.open("xb") as f:
        f.truncate(21064406)
    try:
        standalone.build(wrong)
    except ValueError as e:
        assert "digest" in str(e)
    else:
        raise AssertionError("unverified engine included")
    blob = standalone.build()
    names = {"STANDALONE.md", "profile.example.json", "SHA256SUMS", "bin/routepanel"}
    with tarfile.open(mode="r:gz", fileobj=io.BytesIO(blob)) as tar:
        assert sorted(tar.getnames()) == sorted(standalone.folder + "/" + n for n in names)
        files = {}
        for member in tar:
            name = member.name.split("/", 1)[1]
            assert member.isfile() and member.mode == (0o755 if name.startswith("bin/") else 0o644)
            files[name] = tar.extractfile(member).read()
    sums = files.pop("SHA256SUMS")
    assert sums == "".join(f"{digest(files[n])}  {n}\n" for n in sorted(files)).encode()
    arm = files["bin/routepanel"]
    assert arm[:6] == b"\x7fELF\x01\x01" and arm[18:20] == b"\x28\x00"
    assert_small_writable_load(arm, "standalone controller")
    assert b"routepanel serve" in arm and b"routepanel observe" in arm
    assert all(x not in arm.lower() for x in (b"merlinclash", b"routepanel_mc2_", b"routepanel_lan", b"bin/clash"))
    print("Standalone ARM controller, isolated payload and wrong core digest OK", digest(blob))
    entry = standalone.cold_start(blob)
    assert digest(blob).encode() in entry and digest(arm).encode() in entry
    assert b"@PACKAGE@" not in entry and b"@MANAGER@" not in entry
    assert b"cold-start" in arm and b"cold-start -state" in entry
    assert standalone.compressed.encode() in arm and standalone.engine.encode() in arm
    assert b"/releases/download/" + standalone.release.encode() + b"/mihomo-linux-armv7-" in arm
    subprocess.run(["sh", "-n"], input=entry, check=True)
    # Count whole 4 KiB blocks for the pair plus the largest input, two
    # full state files and the intent marker during replacement.
    blocks = sum((size + 4095) // 4096 for size in (len(blob), len(entry), 256 << 10, 768 << 10, 768 << 10, 64))
    assert blocks <= 1280, "controller and replacement state exceed 5 MiB"
    print("Cold entry and 5 MiB reservation OK", digest(entry), blocks * 4096)
    # A 14.75 MiB fixture retains a 2.75 MiB previous pair and 8 MiB free.
    available, previous = 15104 << 10, 2816 << 10
    free = available - previous - blocks * 4096
    assert free >= 8 << 20, "cold upgrade leaves less than 8 MiB with previous pair"
    print("Cold upgrade with previous pair OK", free, "bytes free")


def verify_cold_entry(tmp):
    import standalone
    home = tmp / "cold kit"
    home.mkdir(mode=0o700)
    state = home / "state"
    state.mkdir(mode=0o700)
    tools = home / "tools"
    tools.mkdir()
    for name in ("awk", "chmod", "gzip", "ln", "ls", "mkdir", "rm", "tar"):
        (tools / name).symlink_to(shutil.which(name))
    name = "sha256sum" if shutil.which("sha256sum") else "openssl"
    (tools / name).symlink_to(shutil.which(name))
    mounts = home / "mounts"
    valid = "tmpfs /tmp tmpfs rw,nosuid,nodev 0 0\n"
    mounts.write_text(valid)
    manager = b'#!/bin/sh\nprintf "%s\\n" "$@"\n'
    blob = standalone.archive({"bin/routepanel": manager}, standalone.folder)
    package = home / (standalone.folder + ".tar.gz")
    package.write_bytes(blob)
    entry = standalone.cold_start(blob).decode()
    assert "work=/tmp/routepanel-cold" in entry and "PATH=/usr/sbin:/usr/bin:/sbin:/bin" in entry
    entry = entry.replace("work=/tmp/routepanel-cold", 'work="$home/routepanel-cold"')
    entry = entry.replace("PATH=/usr/sbin:/usr/bin:/sbin:/bin", 'PATH="$TOOLS"')
    entry = entry.replace("/proc/self/mounts", '"$home/mounts"')
    script = home / "cold-start.sh"
    script.write_text(entry.replace('[ ! -L /tmp ]', '[ ! -L "$home" ]'))
    work = home / "routepanel-cold"
    binary = work / "routepanel"

    def run(ok=False):
        p = subprocess.run(["/bin/sh", script], env={"TOOLS": str(tools)}, capture_output=True, text=True)
        assert p.returncode == (0 if ok else 1), p.stderr
        assert p.stdout.splitlines() == (["cold-start", "-state", str(state), "-work", str(work)] if ok else [])

    run(True)
    assert binary.read_bytes() == manager and binary.stat().st_mode & 0o777 == 0o500
    assert list(work.iterdir()) == [binary]
    run(True)
    for invalid in (valid.replace("tmpfs", "ext4"), valid.replace("rw", "rw,noexec"),
                    valid + "other /tmp/routepanel-cold ext4 rw 0 0\n"):
        mounts.write_text(invalid)
        run()
    mounts.write_text(valid)
    for path in (home, state, work, binary):
        mode = path.stat().st_mode & 0o777
        path.chmod(0o755)
        run()
        path.chmod(mode)
    work.rename(home / "saved")
    work.symlink_to(home / "saved")
    run()
    work.unlink()
    (home / "saved").rename(work)
    os.link(binary, home / "alias")
    run()
    binary.unlink()
    binary.symlink_to(home / "alias")
    run()
    binary.unlink()
    binary.write_bytes(manager + b"exit 0\n")
    binary.chmod(0o500)
    run()
    binary.unlink()
    package.write_bytes(blob + b"x")
    run()
    assert not binary.exists()
    print("Cold entry without stat or mktemp, warm reuse and rejection cases OK")


def verify(tmp):
    stage = tmp / "tmp/routepanel"
    root = tmp / "koolshare"
    registry = tmp / "registry"
    registry.mkdir()
    payload = {"bin/routepanel", "webs/Module_routepanel.asp", "res/icon-routepanel.png",
               "scripts/routepanel_read.sh", "scripts/uninstall_routepanel.sh"}
    expected = payload | {".valid", "install.sh"}
    keys = tmp / "viewer"
    create = ["node", source / "pair.cjs", keys]
    subprocess.run(create, check=True, capture_output=True)
    assert subprocess.run(create, capture_output=True).returncode != 0
    private = keys / "routepanel.rpkey"
    assert private.stat().st_mode & 0o777 == 0o600 and len(private.read_bytes()) == 48
    archive = build(keys / "viewer.pub")
    with tarfile.open(mode="r:gz", fileobj=io.BytesIO(archive)) as tar:
        assert sorted(tar.getnames()) == sorted("routepanel/" + name for name in expected)
        for item in tar:
            assert item.isfile()
            path = stage / item.name.split("/", 1)[1]
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(tar.extractfile(item).read())
            path.chmod(item.mode)
    arm = (stage / "bin/routepanel").read_bytes()
    assert arm[:6] == b"\x7fELF\x01\x01" and arm[18:20] == b"\x28\x00"
    assert (keys / "viewer.pub").read_bytes().strip() in arm
    assert not any(x in arm for x in (b"ROUTEPANEL_MC2_PID", b"ROUTEPANEL_MC2_ENDPOINT", b"ROUTEPANEL_MIHOMO_TOKEN"))
    trial = (stage / "webs/Module_routepanel.asp").read_text()
    assert "私有采样已关闭" in trial and "<script" not in trial and "<input" not in trial
    method = (stage / "scripts/routepanel_read.sh").read_text()
    assert all(x not in method for x in ("pidof", "dbus", "nvram", "merlinclash", "bin/routepanel"))
    assert all(private.read_bytes()[-32:] not in (stage / path).read_bytes() for path in expected)
    assert (stage / ".valid").read_bytes() == b"hnd\n"
    for name in payload:
        (root / name).parent.mkdir(parents=True, exist_ok=True)
    (root / ".soft_ver").write_text("1.9.67\n")

    def stub(name, body):
        target = root / name
        target.write_text("#!/bin/sh\n" + body + "\n")
        target.chmod(0o755)

    stub("bin/uname", "echo armv7l")
    grant = tmp / "tmp/var/wwwext/routepanel-check.asp"
    grant.parent.mkdir(parents=True)
    state = tmp / "tmp/routepanel-live"
    anchor = state / grant.name
    stub("bin/platform", """set -euC
test "$(uname -m)" = armv7l || exit 1
case "$1" in
 lock-install|check-stage|sync-install) test "$FAULT" != "$1";;
 init-viewer)
   mkdir -m 700 "$STATE"
   if [ "$FAULT" = cut-ram ]; then exit 1; fi
   printf 'rp2.1800000000.84afd6b8d220e8be7a464e791c6ab7af\\n' > "$ANCHOR"
   ln "$ANCHOR" "$GRANT";;
 remove-viewer)
   if [ ! -e "$STATE" ] && [ ! -e "$GRANT" ]; then exit 0; fi
   if [ ! -e "$ANCHOR" ] && [ ! -e "$GRANT" ]; then rmdir "$STATE"; exit; fi
   test ! -L "$GRANT" && test "$ANCHOR" -ef "$GRANT" || exit 1
   rm "$GRANT" "$ANCHOR"
   rmdir "$STATE";;
 *) exit 1;;
esac""")
    stub("bin/df", 'echo "jffs 44100 24100 $FREE 55% /jffs"')
    for unavailable in ("stat", "id"):
        stub("bin/" + unavailable, 'exit 127')
    stub("bin/cp", """if [ "$FAULT" = "cut-${1##*/}" ]; then
  head -c 17 "$1" > "$2"
  exit 1
fi
exec /bin/cp "$@"
""")
    stub("bin/nvram", """case "$2" in
 productid) echo RT-AX82U;;
 firmver) echo "$FIRMVER";;
 buildno) echo "$BUILDNO";;
 extendno) echo "$EXTENDNO";;
 *) exit 1;;
esac
test "$FAULT" != "nvram-$2"
""")
    stub("bin/pidof", 'touch "$REG/core-query"; exit 1')
    stub("scripts/base.sh", 'http_response(){ printf "%s" "$1" > "$REG/response"; }\n[ -d "$REG/optional" ] && :')
    stub("bin/dbus", """
case "$1:$2" in
 get:merlinclash*) touch "$REG/core-query"; exit 1;;
 list:softcenter_module_routepanel_) ls -A "$REG";;
 list:softcenter_module_routepanel_*) if [ -f "$REG/$2" ]; then echo "$2"; fi;;
 list:routepanel) if [ "$FAULT" = foreign ]; then echo routepanel_external; fi;;
 get:softcenter_module_routepanel_*)
   if [ "$FAULT:$2" = partial:softcenter_module_routepanel_title ] && [ -d "$STATE" ]; then exit 1; fi
   cat "$REG/$2";;
 set:softcenter_module_routepanel_*=*)
   [ "$FAULT" != "${2%%=*}" ] || exit 1
   printf "%s" "${2#*=}" > "$REG/${2%%=*}";;
 remove:softcenter_module_routepanel_*)
   if [ "$FAULT:$2" = partial:softcenter_module_routepanel_name ]; then
     test -f "$REG/$2" && touch "$REG/../remove-failed"
     exit 1
   fi
   [ "$FAULT" != "$2" ] && rm -f "$REG/$2";;
 *) exit 1;;
esac""")

    target = ("3.0.0.4", "388.10", "2")

    def run(path, *args, ok=True, free=20000, fault="", firmware=target):
        assert re.fullmatch(r"[-+./\w]+", str(tmp))
        code = re.sub(r"(?:/tmp/routepanel/)?bin/routepanel (init-viewer|remove-viewer|lock-install|check-stage|sync-install)",
                      r"/koolshare/bin/platform \1", path.read_text())
        if fault.startswith("cut-"):
            # Emulate hard interruption without signalling the test runner.
            code = code.replace("trap cleanup EXIT", "trap : EXIT")
        if fault.startswith("term-"):
            # Only this disposable installer receives the signal, immediately after ln.
            code = """ln() {
    command ln "$@" || return 1
    if [ "$FAULT" = "term-$2" ]; then
        echo "linked $2"
        kill -TERM "$$"
    fi
}
""" + code
        code = re.sub(r"/(?:koolshare|tmp/routepanel|tmp/var/wwwext|jffs)\b", lambda m: str(tmp) + m[0], code)
        p = subprocess.run(["/bin/sh", "-c", code, "fixture", *args], cwd=tmp, capture_output=True,
                           env={"REG": str(registry), "GRANT": str(grant), "ANCHOR": str(anchor),
                                "STATE": str(state), "FREE": str(free), "FAULT": fault,
                                "FIRMVER": firmware[0], "BUILDNO": firmware[1], "EXTENDNO": firmware[2]}, timeout=15)
        assert (p.returncode == 0) == ok, (path.name, p.returncode, p.stdout[-200:], p.stderr[-200:])
        if path == install and (firmware != target or fault.startswith("nvram-")):
            assert "固件版本".encode() in p.stdout
        if fault.startswith("term-"):
            assert p.returncode == 1 and b"linked " + fault[5:].encode() in p.stdout.splitlines()
        return p

    install = stage / "install.sh"
    assert not any(name in install.read_text().lower() for name in ("merlinclash", "bin/clash", "pidof", "mc2"))
    assert not (root / "bin/clash").exists()
    uninstall = root / "scripts/uninstall_routepanel.sh"
    read = root / "scripts/routepanel_read.sh"
    page = root / "webs/Module_routepanel.asp"
    stub("bin/rm", """if [ "$FAULT" = file ]; then
  for f do
    if [ "$f" = webs/Module_routepanel.asp ]; then /bin/rm -f "$f"; exit 1; fi
  done
fi
exec /bin/rm "$@"
""")
    other = root / "init.d/S99other"
    other.parent.mkdir()
    other.symlink_to("other-missing")
    run(install, ok=False)
    assert other.is_symlink() and not grant.exists() and not state.exists()
    other.unlink()
    run(install, ok=False, fault="foreign")
    page.write_bytes(b"existing")
    run(install, ok=False)
    assert page.read_bytes() == b"existing"
    page.unlink()
    stub("bin/uname", "echo aarch64")
    run(install, ok=False)
    assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    stub("bin/uname", "echo armv7l")
    grant.write_bytes(b"not-ours")
    run(install, ok=False)
    assert grant.read_bytes() == b"not-ours"
    grant.unlink()
    low = run(install, ok=False, free=13311)
    assert b"13312" in low.stdout and b"13311" in low.stdout
    assert b"/jffs/routepanel-center/engine" in low.stdout and b"20 MB" in low.stdout
    cache_dir = tmp / "jffs/routepanel-center/engine"
    cache_dir.mkdir(parents=True)
    cache = cache_dir / "mihomo-v1.19.35.gz"
    with cache.open("wb") as f:
        f.truncate(21064406)
    cached_low = run(install, ok=False, free=15359)
    assert b"15359" in cached_low.stdout and b"15360" in cached_low.stdout
    assert (str(cache).encode() in cached_low.stdout and "移出".encode() in cached_low.stdout
            and "恢复".encode() in cached_low.stdout)
    for free in (15360, 20000):
        cached_ok = run(install, ok=False, free=free, fault="lock-install")
        assert str(cache).encode() not in cached_ok.stdout and b"13312" not in cached_ok.stdout
        assert "无法运行 ARMv7".encode() in cached_ok.stdout
    cache.unlink()
    cache_dir.rmdir()
    cache_dir.parent.rmdir()
    (tmp / "jffs").rmdir()
    for fault in ("lock-install", "sync-install"):
        run(install, ok=False, fault=fault)
        assert not grant.exists() and not state.exists() and not list(root.glob(".routepanel-*"))
        assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    run(install, ok=False, fault="softcenter_module_routepanel_version")
    assert not grant.exists() and not state.exists()
    assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    # Merlin's BusyBox base configuration omits sha256sum.
    stub("bin/sha256sum", "exit 127")
    run(install)
    assert grant.is_file() and grant.samefile(anchor) and grant.read_bytes().startswith(b"rp2.")
    assert all((root / name).read_bytes() == (stage / name).read_bytes() for name in payload)
    assert (registry / "softcenter_module_routepanel_install").read_text() == "1"
    run(install, ok=False)
    assert all((root / name).is_file() for name in payload) and grant.exists()
    run(read, "12345678", "unexpected", ok=False)
    run(read, "12345678", "sample", ok=False)
    run(read, "12345678", "sample", "1800000000", "x" * 128, ok=False)
    run(read, "12345678", "prepare", "1800000000", "b" * 128)
    assert (registry / "response").read_bytes() == b"rp1.locked" and not (registry / "core-query").exists()
    run(read, "12345678", "sample", "1800000000", "a" * 128)
    assert (registry / "response").read_bytes() == b"rp1.locked" and not (registry / "core-query").exists()
    (registry / "response").unlink()
    page.write_bytes(b"modified")
    run(uninstall, ok=False)
    assert page.read_bytes() == b"modified" and all((root / name).exists() for name in payload)
    page.write_bytes((stage / "webs/Module_routepanel.asp").read_bytes())
    grant.unlink()
    grant.write_bytes(b"not-ours")
    run(uninstall, ok=False)
    assert grant.read_bytes() == b"not-ours" and all((root / name).exists() for name in payload)
    grant.unlink()
    os.link(anchor, grant)
    grant.write_bytes(b"rp2.torn")
    other.symlink_to("other-missing")
    run(uninstall, ok=False)
    assert other.is_symlink() and grant.exists() and all((root / name).exists() for name in payload)
    other.unlink()
    run(uninstall, ok=False, fault="foreign")
    assert grant.exists() and all((root / name).exists() for name in payload)
    run(uninstall)
    assert not grant.exists() and not state.exists()
    assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    assert not (root / "bin/clash").exists() and (root / "scripts/base.sh").exists()
    stub("bin/clash", 'touch "$REG/core-query"; exit 1')
    unrelated = (root / "bin/clash").read_bytes()
    run(install)
    run(uninstall, ok=False, fault="softcenter_module_routepanel_version")
    assert (registry / "softcenter_module_routepanel_version").exists()
    assert all((root / name).exists() for name in payload)
    run(uninstall)
    assert not grant.exists() and not state.exists() and not list(registry.iterdir())
    assert not any((root / name).exists() for name in payload)
    for version in (("3.0.0.6", "388.10", "2"), ("3.0.0.4", "388", "2"),
                    ("3.0.0.4", "386.10", "2"), ("3.0.0.4", "388.11", "2"),
                    ("3.0.0.4", "388.10", "1"), ("3.0.0.4", "", "2"),
                    ("3.0.0.4", "388.10", "")):
        run(install, ok=False, firmware=version)
    run(install, ok=False, fault="nvram-buildno")
    assert not grant.exists() and not state.exists() and not list(registry.iterdir())
    assert not list(root.glob(".routepanel-*")) and not any((root / name).exists() for name in payload)
    run(install, ok=False, fault="partial")
    assert (tmp / "remove-failed").exists()
    assert (registry / "softcenter_module_routepanel_name").read_text() == "routepanel"
    assert uninstall.is_file(), "registration residue without a cleanup path"
    # An identical archive resumes cleanup only. Vendor must not register it.
    script = uninstall.read_bytes()
    uninstall.write_bytes(b"not this release")
    run(install, ok=False)
    assert uninstall.read_bytes() == b"not this release" and list(registry.iterdir())
    uninstall.write_bytes(script)
    run(install, ok=False)
    assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    assert not grant.exists() and not state.exists()
    run(install)
    run(uninstall, ok=False, fault="file")
    assert not page.exists() and uninstall.is_file()
    assert (registry / "softcenter_module_routepanel_install").is_file(), "lost uninstall entry"
    assert (registry / "softcenter_module_routepanel_install").read_text() == "1"
    page.symlink_to("missing")
    run(uninstall, ok=False)
    assert page.is_symlink() and uninstall.is_file()
    page.unlink()
    run(uninstall)
    assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    assert not grant.exists() and not state.exists()
    run(install)
    run(uninstall, ok=False, fault="file")
    run(install, ok=False)
    assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    assert (root / "bin/clash").read_bytes() == unrelated and (root / "scripts/base.sh").is_file()
    assert not (registry / "core-query").exists()

    def residue():
        assert not page.exists() and not page.is_symlink() and not grant.exists() and not state.exists()
        files = [root / name for name in payload if root / name != page] + list(registry.iterdir())
        assert all(p.is_file() and not p.is_symlink() for p in files)
        return {p: (p.stat().st_ino, p.stat().st_mode, digest(p.read_bytes())) for p in files}

    for changed in ({"firmware": ("3.0.0.4", "388.11", "2")}, {"fault": "nvram-buildno"}):
        run(install)
        run(uninstall, ok=False, fault="file")
        assert (registry / "softcenter_module_routepanel_install").read_text() == "1"
        before = residue()
        run(install, ok=False, **changed)
        assert residue() == before, "installer changed residue without matching firmware"
        run(uninstall, **changed)
        assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
        assert not grant.exists() and not state.exists() and not list(root.glob(".routepanel-*"))

    for name in sorted(payload):
        run(install, ok=False, fault="term-" + name)
        assert not any((root / f).exists() for f in payload), "published file left after TERM at " + name
        assert not list(root.glob(".routepanel-*")) and not list(registry.iterdir())
        assert not state.exists() and not grant.exists()
    for step in ["uninstall_routepanel.sh", "routepanel", "routepanel_read.sh",
                 "icon-routepanel.png", "Module_routepanel.asp", "ram"]:
        run(install, ok=False, fault="cut-" + step)
        assert all(not (root / f).exists() or (root / f).read_bytes() == (stage / f).read_bytes()
                   for f in payload), "partial payload published"
        assert not (tmp / "tmp/routepanel-install.lock").exists()
        assert not list(registry.iterdir())
        if step == "uninstall_routepanel.sh":
            pending, = root.glob(".routepanel-*")
            part = pending / step
            prefix = part.read_bytes()
            assert len(prefix) == 17
            run(install, ok=False, fault="check-stage")
            assert part.read_bytes() == prefix
            part.write_bytes(b"not this package")
            run(install, ok=False)
            assert part.read_bytes() == b"not this package"
            part.unlink()
            part.symlink_to(stage / "scripts" / step)
            run(install, ok=False)
            assert part.is_symlink()
            part.unlink()
            part.write_bytes(prefix)
        run(install, ok=False)
        assert not list(registry.iterdir()) and not any((root / f).exists() for f in payload)
        assert not state.exists() and not grant.exists() and not list(root.glob(".routepanel-*"))
    print("Merlin ARM package, locked reads, rollback and uninstall OK", digest(archive), len(archive))


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Verify without -O")
    if sys.argv[1:] == ["--size-gates"]:
        verify_size_gates()
    elif sys.argv[1:]:
        raise SystemExit("usage: verify.py [--size-gates]")
    else:
        import center
        with tempfile.TemporaryDirectory() as work:
            verify_size_gates()
            verify(Path(work).resolve())
            if os.uname().sysname == "Linux":
                verify_cold_entry(Path(work).resolve())
            verify_portable(Path(work).resolve())
            verify_center(center.build())
