"""Build a private, portable Linux ARMv7 runtime. No installer or network access."""
import gzip
import io
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile

from package import archive, digest, env, root


release = "v1.19.35"
compressed = "d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68"
engine = "a1b30e5c4c5fb9107e091ce0b236a99ef41b7d7fb8ae9b9cf0dee7cc81624f73"
folder = "routepanel-linux-armv7"


def build(core=None):
    files = {}
    if core is not None:
        if core.is_symlink() or not core.is_file() or core.stat().st_size != 21064406:
            raise ValueError("expected the original Linux ARMv7 gzip")
        raw = core.read_bytes()
        if digest(raw) != compressed:
            raise ValueError("unexpected Linux ARMv7 gzip digest")
        image = gzip.decompress(raw)
        if digest(image) != engine:
            raise ValueError("unexpected core image")
        files["bin/mihomo"] = image
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "routepanel"
        # Leave room for the previous kit, but keep inlining on the JSON sampling path.
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly",
                        "-gcflags=all=-l", "-gcflags=encoding/json=", "-tags=nethttpomithttp2",
                        "-ldflags=-s -w", "-o", binary, "./cmd/routepanel"],
                       cwd=root, env={**env, "GOOS": "linux", "GOARCH": "arm", "GOARM": "7"}, check=True)
        files["bin/routepanel"] = binary.read_bytes()
    for name in ("STANDALONE.md", "profile.example.json"):
        files[name] = (root / "docs/engineering" / name).read_bytes()
    files["SHA256SUMS"] = "".join(f"{digest(files[n])}  {n}\n" for n in sorted(files)).encode("ascii")
    return archive(files, folder)


def cold_start(blob):
    with tarfile.open(mode="r:gz", fileobj=io.BytesIO(blob)) as tar:
        manager = tar.extractfile(folder + "/bin/routepanel").read()
    template = Path(__file__).with_name("cold-start.sh").read_text()
    return template.replace("@PACKAGE@", digest(blob)).replace("@MANAGER@", digest(manager)).encode()


if __name__ == "__main__":
    if len(sys.argv) not in (2, 3) or Path(sys.argv[1]).name != folder + ".tar.gz":
        sys.exit("Pass a new routepanel-linux-armv7.tar.gz path and optionally --cold-start or the pinned upstream gzip")
    os.umask(0o077)
    output = Path(sys.argv[1])
    cold = sys.argv[2:] == ["--cold-start"]
    launcher = output.with_name("cold-start.sh")
    if cold and os.path.lexists(launcher):
        sys.exit("Use a new directory for the cold-start pair")
    core = Path(sys.argv[2]) if not cold and len(sys.argv) == 3 else None
    blob = build(core)
    with output.open("xb") as out:
        out.write(blob)
    print(digest(blob), len(blob), "bytes", release, "with-core" if core else "controller-only")
    if cold:
        script = cold_start(blob)
        with launcher.open("xb") as out:
            out.write(script)
        launcher.chmod(0o700)
        print(digest(script), len(script), "bytes", launcher.name)
