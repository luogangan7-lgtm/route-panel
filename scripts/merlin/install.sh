#!/bin/sh
set -eu
umask 022
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
fail() { echo "RoutePanel 安装停止。$1"; exit 1; }
[ "$#" = 0 ] || exit 1
cd /koolshare
case "$(nvram get productid)" in RT-AX82U|RT-AX82U_V2|RT-AX82U-V2) ;; *) fail '型号不匹配。';; esac
case "$(uname -m)" in armv7l|aarch64) ;; *) fail '需要 ARM 平台。';; esac
[ "$(nvram get buildno)" = 388 ] || fail '固件系列不匹配。'
[ "$(cat .soft_ver)" = 1.9.67 ] || fail '软件中心版本不匹配。'
[ "$(dbus get merlinclash_version)" = 1.3.1.A32 ] || fail 'MC2 版本不匹配。'
[ -x bin/clash ] && [ -r scripts/base.sh ] || fail '缺少运行依赖。'
@VERIFY@
(cd /tmp/routepanel && check_payload complete) || fail '安装文件不完整。'
mkdir /tmp/routepanel-install.lock || fail '安装正在进行。'
trap 'rmdir /tmp/routepanel-install.lock' EXIT
files="scripts/uninstall_routepanel.sh bin/routepanel scripts/routepanel_read.sh res/icon-routepanel.png webs/Module_routepanel.asp"
if [ -f scripts/uninstall_routepanel.sh ]; then
    installed=$(registered_value softcenter_module_routepanel_install) || fail '无法读取注册状态。'
    if [ "$installed" = 1 ]; then
        complete=1
        for file in $files; do [ -f "$file" ] || complete=0; done
        [ "$complete" = 0 ] || fail '已有完整安装，请从已安装列表卸载。'
    fi
    remove_owned
    # A zero exit would make the vendor register the just-removed package.
    fail '已清理同一版本的中断安装。本次不安装。'
fi
prior=$(dbus list softcenter_module_routepanel_) || fail '无法读取软件中心。'
[ -z "$prior" ] || fail '已有注册记录。'
[ ! -e /tmp/routepanel-live ] && [ ! -L /tmp/routepanel-live ] || fail '已有运行目录。'
grant=/tmp/var/wwwext/routepanel-check.asp
[ ! -e "$grant" ] && [ ! -L "$grant" ] || fail '已有同名验证页。'
free=$(df -k /jffs | awk 'END{print $(NF-2)}')
case "$free" in ''|*[!0-9]*) fail '无法读取空间。';; esac
[ "$free" -ge 13312 ] || fail '需保留至少 8 MiB 空间。'
for file in $files; do
    [ ! -e "$file" ] && [ ! -L "$file" ] || fail '目标已有文件，不覆盖。'
done
created=
registered=
initialized=
cleanup() {
    if [ -n "$registered" ]; then
        (remove_owned) || echo 'RoutePanel 回退未完成，保留卸载脚本。注册未完成时可用原包继续清理。'
    else
        if [ -n "$initialized" ]; then
            /tmp/routepanel/bin/routepanel remove-viewer || echo 'RoutePanel 临时页回退失败，请核对残留。'
        fi
        for file in $created; do rm -f "$file"; done
    fi
    rmdir /tmp/routepanel-install.lock
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
/tmp/routepanel/bin/routepanel init-viewer >/dev/null 2>&1 || fail '无法在内存中初始化 ARMv7 验证页。'
initialized=1
for file in $files; do
    (set -C; : > "$file") || fail '目标发生变化。'
    created="$file $created"
    cp "/tmp/routepanel/$file" "$file"
    case "$file" in bin/*|scripts/*) chmod 755 "$file";; *) chmod 644 "$file";; esac
done
check_payload complete
register() {
    registered=1
    dbus set "softcenter_module_routepanel_$1=$2"
    [ "$(dbus get "softcenter_module_routepanel_$1")" = "$2" ] || fail '软件中心注册失败。'
}
register name routepanel
register title RoutePanel
register description '访问验证版。私有采样已关闭，不读取流量或节点。'
register version 0.1.0
register install 1
created=
registered=
initialized=
echo 'RoutePanel 0.1.0 访问验证版安装成功。私有采样已关闭。'
