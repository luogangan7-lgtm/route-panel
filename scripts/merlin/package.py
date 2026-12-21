"""Build a deterministic first-install HND package without touching a router."""
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile


source = Path(__file__).resolve().parent
root = source.parents[1]
_overlays = []


def armv7_env(base):
    # Go 1.26/1.27 leaves a 32 MiB FIPS entropy scratch buffer in .noptrbss.
    # Strict-overcommit routers charge it at exec and refuse to start a binary
    # that worked before reboot (golang/go#81505). The device build never
    # enables FIPS mode, so shrink only the inert static reservation through
    # Go's supported overlay hook; Go 1.28+ already allocates it transiently.
    base["GOFIPS140"] = "off"
    if "-overlay" in base.get("GOFLAGS", ""):
        raise RuntimeError("GOFLAGS must not already select an overlay")
    goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], cwd=root, env=base, text=True).strip())
    entropy = goroot / "src/crypto/internal/entropy/v1.0.0/entropy.go"
    drbg = goroot / "src/crypto/internal/fips140/drbg/entropy_fips140.go"
    if not entropy.is_file() or not drbg.is_file():
        return base  # Go <1.26 has no FIPS buffer; verify's 4 MiB gate covers new layouts.
    text, drbg_text = entropy.read_text(), drbg.read_text()
    kind = "type ScratchBuffer [1 << 25]byte"
    mask = "idx := (lcgState >> 6) & (1<<25 - 1)"
    if kind not in text:
        if "scratch.Acquire" in drbg_text:
            return base
        raise RuntimeError("unsupported Go entropy buffer layout; update the ARMv7 build overlay")
    if mask not in text or "var memory entropy.ScratchBuffer" not in drbg_text:
        raise RuntimeError("unexpected Go FIPS scratch buffer layout; refusing to patch")
    overlay = tempfile.TemporaryDirectory(prefix="routepanel-go-overlay-")
    patched = Path(overlay.name) / "entropy.go"
    patched.write_text(text.replace(kind, "type ScratchBuffer [1 << 20]byte", 1).replace(
        mask, "idx := (lcgState >> 6) & (1<<20 - 1)", 1))
    spec = Path(overlay.name) / "overlay.json"
    spec.write_text(json.dumps({"Replace": {str(entropy): str(patched)}}))
    if any(c.isspace() for c in str(spec)):
        raise RuntimeError("overlay path must not contain whitespace")
    _overlays.append(overlay)
    base["GOFLAGS"] = (base.get("GOFLAGS", "") + " -overlay=" + str(spec)).strip()
    return base


env = armv7_env({**os.environ, "GOTOOLCHAIN": "local", "GOWORK": "off", "CGO_ENABLED": "0"})
env.pop("ROUTEPANEL_MIHOMO_TOKEN", None)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def build(public_file):
    if public_file.name != "viewer.pub" or public_file.stat().st_size != 65:
        raise ValueError("expected a viewer public key")
    key = public_file.read_text(encoding="ascii").rstrip("\n")
    if not re.fullmatch("[0-9a-f]{64}", key) or key == "0"*64:
        raise ValueError("invalid public key")
    verifier = "github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/merlin.viewerKey"
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "routepanel"
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly", "-tags=routepanel_trial",
                        f"-ldflags=-s -w -X {verifier}={key}", "-o", binary, "./cmd/routepanel"],
                       cwd=root, env={**env, "GOOS": "linux", "GOARCH": "arm", "GOARM": "7"}, check=True)
        files = {"bin/routepanel": binary.read_bytes()}
    files["webs/Module_routepanel.asp"] = subprocess.check_output(
        ["go", "run", "-trimpath", "-buildvcs=false", "-mod=readonly", "./cmd/routepanel", "device-page"],
        cwd=root, env=env)
    files["res/icon-routepanel.png"] = (source / "icon-routepanel.png").read_bytes()
    files["scripts/routepanel_read.sh"] = (source / "routepanel_read.sh").read_bytes()
    installers(files, {
        "PREPARE": "", "HELPER": "/tmp/routepanel/bin/routepanel",
        "PAYLOAD": "bin/routepanel scripts/routepanel_read.sh res/icon-routepanel.png webs/Module_routepanel.asp",
        "GUARD": """[ ! -e /tmp/routepanel-live ] && [ ! -L /tmp/routepanel-live ] || fail '已有运行目录。'
grant=/tmp/var/wwwext/routepanel-check.asp""",
        "FREE": "END{print $(NF-2)}",
        "INIT": "bin/routepanel init-viewer >/dev/null 2>&1 || fail '无法在内存中初始化 ARMv7 验证页。'",
        "DESC": "访问验证版。私有采样已关闭，不读取流量或节点。",
        "VERSION": "0.1.0", "SUCCESS": "RoutePanel 0.1.0 访问验证版安装成功。私有采样已关闭。",
        "REMOVE": "webs/Module_routepanel.asp scripts/routepanel_read.sh res/icon-routepanel.png bin/routepanel",
        "CLEAN": """    if [ -f bin/routepanel ]; then
        bin/routepanel remove-viewer || { echo 'RoutePanel 验证页归属或清理失败，请核对残留。'; exit 1; }
    else
        for path in /tmp/routepanel-live /tmp/var/wwwext/routepanel-check.asp; do
            [ ! -e "$path" ] && [ ! -L "$path" ] || exit 1
        done
    fi""",
    })
    return archive(files, "routepanel")


def installers(files, values, reserve=()):
    for k in ("PAYLOAD", "REMOVE"):
        if sorted(values[k].split()) != sorted(files):
            raise ValueError("inconsistent installation list")
    for path in ("scripts/uninstall_routepanel.sh", "install.sh"):
        checks = (source / "verify.sh").read_text()
        checks += "\ncheck_payload() {\n"
        checks += "".join(f'    verify {digest(data)} {name} "$1"\n' for name, data in files.items())
        checks += "}"
        if path == "install.sh":
            checks += "\npending=.routepanel-" + digest(files["scripts/uninstall_routepanel.sh"])
        script = (source / Path(path).name).read_text()
        if script.count("@VERIFY@") != 1:
            raise ValueError("verification block missing")
        script = script.replace("@VERIFY@", checks)
        if not values["PREPARE"]:
            for step in ("PREPARE", "UNPREPARE", "FINISH"):
                script = script.replace("@" + step + "@\n", "")
        files[path] = re.sub(r"@([A-Z]+)@", lambda m: values[m[1]], script).encode()
    files[".valid"] = b"hnd\n"
    # Include 4 KiB allocation rounding and staging metadata in the gate.
    sizes = [len(data) for data in files.values()] + list(reserve)
    if sum((size + 4095) // 4096 for size in sizes) > 1280:
        raise ValueError("exceeds 5 MiB device budget")


def archive(files, directory):
    buf = io.BytesIO()
    with tarfile.open(mode="w", fileobj=buf, format=tarfile.USTAR_FORMAT) as tar:
        for name, data in sorted(files.items()):
            m = tarfile.TarInfo(directory + "/" + name)
            m.size = len(data)
            m.mode = 0o755 if name.endswith(".sh") or name.startswith("bin/") else 0o644
            tar.addfile(m, io.BytesIO(data))
    return gzip.compress(buf.getvalue(), compresslevel=9, mtime=0)


if __name__ == "__main__":
    if len(sys.argv) != 3 or Path(sys.argv[1]).name != "routepanel.tar.gz":
        sys.exit("Pass a new output path ending with routepanel.tar.gz and the path to viewer.pub")
    os.umask(0o077)
    package = build(Path(sys.argv[2]))
    with open(sys.argv[1], "xb") as out:
        out.write(package)
    print(digest(package), len(package), "bytes")
