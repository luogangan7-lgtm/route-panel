#!/bin/sh
set -efu
trap '' HUP
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 0 ] || exit 1
fw_note() {
    [ -d /jffs/routepanel-center ] && [ ! -L /jffs/routepanel-center ] || return 0
    log=/jffs/routepanel-center/firewall.log
    if [ -e "$log" ] || [ -L "$log" ]; then
        [ -f "$log" ] && [ ! -L "$log" ] || return 0
    fi
    if [ -f "$log" ] && [ ! -L "$log" ]; then
        size=$(wc -c < "$log") || size=0
        [ "$size" -lt 4080 ] || : > "$log" 2>/dev/null || true
    fi
    printf '%s\n' "$1" >> "$log" || true
    chmod 600 "$log" 2>/dev/null || true
}
fw_note fw-enter
@LOADER@
n=0
while [ "$n" -lt 8 ]; do
    if prepare_center /koolshare/bin/routepanel-center.tar.gz && "$manager" firewall-restore; then
        fw_note fw-ok
        exit 0
    fi
    n=$((n + 1))
    sleep 1
done
fw_note fw-failed
exit 1
