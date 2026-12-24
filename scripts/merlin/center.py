"""Build the independent paired edition for the ASUS software center."""
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

from package import archive, center_env, digest, env, installers, root, source


def stylesheet():
    tokens = json.loads((root / "docs/design/tokens.json").read_bytes())
    css = (source / "center.css").read_text()
    css = re.sub(r"@([a-zA-Z]+)@", lambda m: tokens["colors"][m[1]], css)
    if re.search(r"@[A-Za-z]+@", css):
        raise ValueError("unexpanded stylesheet token")
    return css.encode()


def page():
    js = (source / "center.js").read_text()
    html = (source / "center.html").read_text()
    digest = base64.b64encode(hashlib.sha256(js.encode()).digest()).decode("ascii")
    html = html.replace("@SCRIPTHASH@", digest).replace("@SCRIPT@", js)
    if re.search(r"@[A-Z]+@", html) or "<%" in html:
        raise ValueError("unexpanded or server-side markup")
    return html.encode()


def build():
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "manager"
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly",
                        "-gcflags=all=-l", "-gcflags=encoding/json=", "-tags=routepanel_center,nethttpomithttp2,routepanel_router",
                        "-ldflags=-s -w", "-o", binary, "./cmd/routepanel"],
                       cwd=root, env={**center_env, "GOOS": "linux", "GOARCH": "arm", "GOARM": "7"}, check=True)
        manager = binary.read_bytes()
    packed = archive({"manager": manager}, "routepanel-center")
    loader = (source / "center-loader.sh").read_text().replace("@MANAGER@", digest(manager))
    loader = loader.replace("@PACKED@", digest(packed))
    yaml = Path(subprocess.check_output(["go", "list", "-m", "-f", "{{.Dir}}", "go.yaml.in/yaml/v3"],
                                        cwd=root, env=env, text=True).strip())
    notice = b"go.yaml.in/yaml/v3\n" + (yaml / "NOTICE").read_bytes() + b"\n" + (yaml / "LICENSE").read_bytes()
    files = {
        "bin/routepanel-center.tar.gz": packed,
        "scripts/routepanel_center.sh": (source / "routepanel_center.sh").read_text().replace("@LOADER@", loader).encode(),
        "scripts/routepanel_boot.sh": (source / "routepanel_boot.sh").read_text().replace("@LOADER@", loader).encode(),
        "scripts/routepanel_firewall.sh": (source / "routepanel_firewall.sh").read_text().replace("@LOADER@", loader).encode(),
        "res/icon-routepanel.png": (source / "icon-routepanel.png").read_bytes(),
        "res/routepanel-notices.txt": notice,
        "webs/Module_routepanel.asp": page(),
        "res/routepanel.css": stylesheet(),
        "webs/Module_routepanel_parity.js": (source / "center-parity.js").read_bytes(),
    }
    installers(files, {
        "PAYLOAD": " ".join(files), "REMOVE": " ".join(reversed(files)),
        "PREPARE": loader + 'prepare_center /tmp/routepanel/bin/routepanel-center.tar.gz || exit 1',
        "UNPREPARE": loader + """exec 9<.
check_payload remaining
prepare_center /koolshare/bin/routepanel-center.tar.gz || exit 1
"$manager" lock-install || exit 1""",
        "HELPER": '"$manager"',
        "GUARD": """[ ! -e scripts/routepanel_read.sh ] && [ ! -L scripts/routepanel_read.sh ] || fail '请先核对旧版。'
grant=/tmp/var/wwwext/routepanel-enroll.asp""",
        "FREE": r'NF>=5 && $(NF-1) ~ /%$/ && $(NF-2) ~ /^[0-9]+$/ {v=$(NF-2);n++} END{if(n!=1)exit 1;print v}',
        "INIT": '"$manager" init-center >/dev/null 2>&1 || fail "无法准备本机配对。"',
        "FINISH": '    verify ' + digest(manager) + """ "$manager" complete
    rm -f "$manager" || exit 1
    rmdir "$work/engine/even" "$work/engine/odd" "$work/engine" "$work/broker" "$work" 2>/dev/null || :
    rmdir /jffs/routepanel-center/state /jffs/routepanel-center 2>/dev/null || :""",
        "CLEAN": """    "$manager" remove-center || { echo 'RoutePanel 正在工作或状态未确认。请先在插件中停止服务。'; exit 1; }""",
        "VERSION": "0.4.0", "DESC": "订阅管理、本机代理与路由模式。需要浏览器配对。",
        "SUCCESS": "RoutePanel 0.4.0 已安装。已有配对请用原浏览器打开，首次使用请在十分钟内配对。",
    }, reserve=(256 << 10, 768 << 10, 768 << 10, 64, 48 << 10, 48 << 10, 1024))
    return archive(files, "routepanel")


if __name__ == "__main__":
    if len(sys.argv) != 2 or Path(sys.argv[1]).name != "routepanel.tar.gz":
        sys.exit("Pass a new output path ending with routepanel.tar.gz")
    os.umask(0o077)
    blob = build()
    with open(sys.argv[1], "xb") as out:
        out.write(blob)
    print(digest(blob), len(blob), "bytes")
