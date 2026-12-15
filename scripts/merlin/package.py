"""Build a deterministic first-install HND package without touching a router."""
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile


source = Path(__file__).resolve().parent
root = source.parents[1]
env = {**os.environ, "GOTOOLCHAIN": "local", "GOWORK": "off", "CGO_ENABLED": "0"}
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
        files[path] = script.replace("@VERIFY@", checks).encode()
    files[".valid"] = b"hnd\n"
    # Include 4 KiB allocation rounding and staging metadata in the gate.
    if sum((len(data) + 4095) // 4096 for data in files.values()) > 1280:
        raise ValueError("exceeds 5 MiB device budget")
    return archive(files, "routepanel")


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
