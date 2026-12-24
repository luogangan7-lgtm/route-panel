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
check_firmware() {
    value=$(nvram get "$1") && [ "$value" = "$2" ] || fail '无法确认固件版本 3004.388.10_2。'
}
check_firmware firmver 3.0.0.4
check_firmware buildno 388.10
check_firmware extendno 2
[ "$(cat .soft_ver)" = 1.9.67 ] || fail '软件中心版本不匹配。'
[ -r scripts/base.sh ] || fail '缺少运行依赖。'
@VERIFY@
(cd /tmp/routepanel && check_payload complete) || fail '安装文件不完整。'
exec 9<.
@PREPARE@
@HELPER@ lock-install <&9 || fail '无法运行 ARMv7、验证内存目录或独占安装。'
files="scripts/uninstall_routepanel.sh @PAYLOAD@"
clean_pending() {
    [ -d "$pending" ] && [ ! -L "$pending" ] || exit 1
    @HELPER@ check-stage < "$pending" || exit 1
    for file in $files; do
        part="$pending/${file##*/}"
        [ ! -L "$part" ] || exit 1
        [ -e "$part" ] || continue
        [ -f "$part" ] || exit 1
        size=$(wc -c < "$part") || exit 1
        head -c "$((size))" "/tmp/routepanel/$file" | cmp -s - "$part" || exit 1
        rm -f "$part" || exit 1
    done
    rmdir "$pending" || exit 1
}
if [ -e "$pending" ] || [ -L "$pending" ]; then
    check_payload remaining
    clean_pending
    [ -f scripts/uninstall_routepanel.sh ] || fail '已清理同一版本的中断安装。本次不安装。'
fi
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
@GUARD@
free=$(df -k /jffs | awk '@FREE@')
case "$free" in ''|*[!0-9]*) fail '无法读取空间。';; esac
if [ "$free" -lt 13312 ]; then
    fail "安装载荷需要至少 13312 KB 可用空间，当前 /jffs 可用 ${free} KB；/jffs/routepanel-center/engine 下的内核缓存可能占用约 20 MB。"
fi
cache=/jffs/routepanel-center/engine/mihomo-v1.19.35.gz
if [ -f "$cache" ]; then
    cache_size=$(wc -c < "$cache" | awk '{print $1}') || fail '无法读取内核缓存大小。'
    case "$cache_size" in ''|*[!0-9]*) fail '无法读取内核缓存大小。';; esac
    cache_kb=$(( (cache_size + 1023) / 1024 ))
    needed=$(( 13312 + cache_kb + 2048 ))
    if [ "$free" -lt "$needed" ]; then
        fail "检测到内核缓存 ${cache}（约 ${cache_kb} KB）。安装载荷 13312 KB 加恢复该缓存（另需 2 MiB 余量）共需至少 ${needed} KB 可用空间，当前 /jffs 可用 ${free} KB。请先将该缓存移出 /jffs，升级完成后再恢复。"
    fi
fi
for file in $files; do
    [ ! -e "$file" ] && [ ! -L "$file" ] || fail '目标已有文件，不覆盖。'
done
cleanup() {
    if [ -e "$pending" ]; then
        (clean_pending) || echo 'RoutePanel 暂存文件异常，已保留。'
    fi
    # The first published file is the last removed, even if a signal follows ln.
    if [ -f scripts/uninstall_routepanel.sh ]; then
        (remove_owned) || echo 'RoutePanel 回退未完成，保留卸载脚本。注册未完成时可用原包继续清理。'
    fi
}
mkdir -m 700 "$pending" || fail '无法独占暂存目录。'
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
for file in $files; do
    part="$pending/${file##*/}"
    cp "/tmp/routepanel/$file" "$part"
    case "$file" in bin/*|scripts/*) chmod 755 "$part";; *) chmod 644 "$part";; esac
    cmp -s "/tmp/routepanel/$file" "$part" || fail '暂存文件校验未通过。'
    @HELPER@ sync-install < "$part" || fail '无法确认暂存文件已写盘。'
    ln "$part" "$file" || fail '目标发生变化或不支持硬链接。'
    @HELPER@ sync-install < "${file%/*}" || fail '无法确认目标目录已写盘。'
    rm -f "$part"
done
rmdir "$pending"
check_payload complete
@INIT@
register() {
    dbus set "softcenter_module_routepanel_$1=$2"
    [ "$(dbus get "softcenter_module_routepanel_$1")" = "$2" ] || fail '软件中心注册失败。'
}
register name routepanel
register title RoutePanel
register description '@DESC@'
register version @VERSION@
register install 1
trap - EXIT HUP INT TERM
echo '@SUCCESS@'
