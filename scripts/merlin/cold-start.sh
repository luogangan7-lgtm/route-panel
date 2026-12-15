#!/bin/sh
# Optional foreground entry. This file is never registered by the packager.
set -eu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
fail() { echo "RoutePanel 冷启动准备失败，请核对私有目录、原包和临时内存盘。" >&2; exit 1; }
[ "$#" -eq 0 ] || fail
home=$(CDPATH='' cd -P "$(dirname "$0")" && pwd -P) || fail
work=/tmp/routepanel-cold
package=$home/routepanel-linux-armv7.tar.gz
bin=$work/routepanel
uid=$(id -u)
private_dir() {
    [ -d "$1" ] && [ ! -L "$1" ] && [ "$(stat -c '%u:%a' "$1")" = "$uid:700" ]
}
verify() {
    [ -f "$1" ] && [ ! -L "$1" ] || fail
    if value=$(sha256sum < "$1" 2>/dev/null); then
        sum=${value%% *}
    else
        value=$(openssl dgst -sha256 < "$1") || fail
        sum=${value##* }
    fi
    [ "$sum" = "$2" ] || fail
}
private_dir "$home" && private_dir "$home/state" || fail
[ ! -L /tmp ] && [ "$(stat -f -c %t /tmp)" = 1021994 ] || fail
if [ ! -d "$work" ]; then mkdir "$work" || fail; fi
private_dir "$work" && [ "$(stat -f -c %t "$work")" = 1021994 ] || fail
verify "$package" @PACKAGE@
if [ ! -e "$bin" ] && [ ! -L "$bin" ]; then
    part=$(mktemp "$work/.manager-XXXXXX") || fail
    trap 'rm -f "$part"' EXIT
    trap 'exit 1' INT TERM HUP
    tar -xzOf "$package" routepanel-linux-armv7/bin/routepanel > "$part" || fail
    verify "$part" @MANAGER@
    chmod 500 "$part" && ln "$part" "$bin" || fail
    rm -f "$part"
    trap - EXIT INT TERM HUP
fi
verify "$bin" @MANAGER@
[ "$(stat -c '%u:%a:%h' "$bin")" = "$uid:500:1" ] || fail
export GOMAXPROCS=2 GODEBUG=disablethp=1
exec "$bin" cold-start -state "$home/state" -work "$work"
