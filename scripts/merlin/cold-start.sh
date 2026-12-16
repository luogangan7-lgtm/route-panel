#!/bin/sh
# Optional foreground entry. This file is never registered by the packager.
set -efu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
CDPATH=''
export PATH LC_ALL=C
fail() { echo "RoutePanel 冷启动准备失败，请核对私有目录、原包和临时内存盘。" >&2; exit 1; }
[ "$#" -eq 0 ] || fail
case $0 in */*) dir=${0%/*} ;; *) dir=. ;; esac
home=$(cd -P "${dir:-/}" && pwd -P) || fail
work=/tmp/routepanel-cold
package=$home/routepanel-linux-armv7.tar.gz
bin=./routepanel
uid=$(awk '/^Uid:/ {print $3}' /proc/self/status) || fail
private() {
    [ ! -L "$1" ] || return 1
    info=$(ls -nd "$1") || return 1
    mode=$2
    set -- $info
    [ "$#" -ge 3 ] && [ "$1" = "$mode" ] && [ "$3" = "$uid" ] &&
        { [ "$mode" = drwx------ ] || [ "$2" = 1 ]; }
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
private "$home" drwx------ && private "$home/state" drwx------ || fail
[ ! -L /tmp ] && awk '
    $2 == "/tmp" { n++; ok = ($3 == "tmpfs" && $4 !~ /(^|,)noexec(,|$)/) }
    $2 ~ /^\/tmp\/routepanel-cold(\/|$)/ { nested = 1 }
    END { exit !(n == 1 && ok && !nested) }
' /proc/self/mounts || fail
if [ ! -d "$work" ]; then mkdir "$work" || fail; fi
# Pin the checked directory even when the parent is writable by other users.
[ ! -L "$work" ] && cd -P "$work" && [ "$(pwd -P)" = "$work" ] && private . drwx------ || fail
verify "$package" @PACKAGE@
if [ ! -e "$bin" ] && [ ! -L "$bin" ]; then
    stage=.manager-$$
    mkdir "$stage" || fail
    trap 'rm -rf "$stage"' 0
    trap 'exit 1' 1 2 15
    member=routepanel-linux-armv7/bin/routepanel
    part=$stage/$member
    (cd "$stage" && tar -xzf - "$member" < "$package") || fail
    verify "$part" @MANAGER@
    chmod 500 "$part" && ln "$part" "$bin" || fail
    rm -rf "$stage" || fail
    trap - 0 1 2 15
fi
verify "$bin" @MANAGER@
private "$bin" -r-x------ && [ "$(pwd -P)" = "$work" ] || fail
export GOMAXPROCS=2 GODEBUG=disablethp=1
exec "$bin" cold-start -state "$home/state" -work "$work"
