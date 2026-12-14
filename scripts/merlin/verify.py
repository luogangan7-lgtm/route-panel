"""Run the installer only in a private staging root with synthetic firmware tools."""
import io
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile

from package import build, digest, source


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
    stub("bin/platform", """test "$1" = init-viewer && test "$(uname -m)" = armv7l || exit 1
set -C
printf 'rp2.1800000000.84afd6b8d220e8be7a464e791c6ab7af\\n' > "$GRANT" """)
    stub("bin/df", 'echo "jffs 44100 24100 $FREE 55% /jffs"')
    stub("bin/nvram", 'case "$2" in productid) echo RT-AX82U;; buildno) echo 388;; *) exit 1;; esac')
    stub("bin/clash", "exit 1")
    stub("bin/pidof", 'touch "$REG/core-query"; exit 1')
    stub("scripts/base.sh", 'http_response(){ printf "%s" "$1" > "$REG/response"; }\n[ -d "$REG/optional" ] && :')
    stub("bin/dbus", """
case "$1:$2" in
 get:merlinclash_version) echo 1.3.1.A32;;
 list:softcenter_module_routepanel_) ls -A "$REG";;
 get:softcenter_module_routepanel_*) cat "$REG/$2";;
 set:softcenter_module_routepanel_*=*)
   [ "$FAULT" != "${2%%=*}" ] || exit 1
   printf "%s" "${2#*=}" > "$REG/${2%%=*}";;
 remove:softcenter_module_routepanel_*) rm -f "$REG/$2";;
 *) exit 1;;
esac""")

    def run(path, *args, ok=True, free=20000, fault=""):
        assert re.fullmatch(r"[-+./\w]+", str(tmp))
        code = path.read_text().replace("/tmp/routepanel/bin/routepanel init-viewer", "/koolshare/bin/platform init-viewer")
        code = re.sub(r"/(?:koolshare|tmp/routepanel|tmp/var/wwwext|jffs)\b", lambda m: str(tmp) + m[0], code)
        p = subprocess.run(["/bin/sh", "-c", code, "fixture", *args], cwd=tmp, capture_output=True,
                           env={"REG": str(registry), "GRANT": str(grant), "FREE": str(free), "FAULT": fault}, timeout=15)
        assert (p.returncode == 0) == ok, (path.name, p.returncode, p.stdout[-200:], p.stderr[-200:])

    install = stage / "install.sh"
    uninstall = root / "scripts/uninstall_routepanel.sh"
    read = root / "scripts/routepanel_read.sh"
    page = root / "webs/Module_routepanel.asp"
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
    run(install, ok=False, free=13311)
    run(install, ok=False, fault="softcenter_module_routepanel_version")
    assert not grant.exists() and not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    # Merlin's BusyBox base configuration omits sha256sum.
    stub("bin/sha256sum", "exit 127")
    run(install)
    assert grant.is_file() and grant.read_bytes().startswith(b"rp2.")
    assert all((root / name).read_bytes() == (stage / name).read_bytes() for name in payload)
    assert (registry / "softcenter_module_routepanel_install").read_text() == "1"
    run(install, ok=False)
    run(read, "12345678", "unexpected", ok=False)
    run(read, "12345678", "sample", ok=False)
    run(read, "12345678", "sample", "1800000000", "x" * 128, ok=False)
    (root / "bin/routepanel").unlink()
    stub("bin/routepanel", 'test "$1" = check-viewer && exit 1; exit 2')
    run(read, "12345678", "prepare", "1800000000", "b" * 128)
    assert (registry / "response").read_bytes() == b"rp1.viewer" and not (registry / "core-query").exists()
    run(read, "12345678", "sample", "1800000000", "a" * 128)
    assert (registry / "response").read_bytes() == b"rp1.viewer" and not (registry / "core-query").exists()
    (registry / "response").unlink()
    (root / "bin/routepanel").write_bytes(arm)
    page.write_bytes(b"modified")
    run(uninstall, ok=False)
    assert page.read_bytes() == b"modified" and all((root / name).exists() for name in payload)
    page.write_bytes((stage / "webs/Module_routepanel.asp").read_bytes())
    run(uninstall)
    assert not grant.exists()
    assert not list(registry.iterdir()) and not any((root / name).exists() for name in payload)
    assert (root / "bin/clash").exists() and (root / "scripts/base.sh").exists()
    print("Merlin ARM package, read, rollback and uninstall OK", digest(archive), len(archive))


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Verify without -O")
    with tempfile.TemporaryDirectory() as work:
        verify(Path(work).resolve())
