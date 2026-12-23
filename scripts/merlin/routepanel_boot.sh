#!/bin/sh
set -efu
trap '' HUP
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 0 ] || exit 1
@LOADER@
boot_note() {
    [ -d /jffs/routepanel-center ] && [ ! -L /jffs/routepanel-center ] || return 0
    log=/jffs/routepanel-center/boot.log
    if [ -f "$log" ] && [ ! -L "$log" ]; then
        size=$(wc -c < "$log") || size=0
        [ "$size" -le 4096 ] || : > "$log"
    fi
    printf '%s\n' "$1" >> "$log" || true
    chmod 600 "$log" 2>/dev/null || true
}
boot_note boot-enter
trap '' HUP
(
    trap '' HUP
    n=0
    ready=0
    while [ "$n" -lt 90 ]; do
        if prepare_center /koolshare/bin/routepanel-center.tar.gz; then
            ready=1
            break
        fi
        n=$((n + 1))
        sleep 2
    done
    if [ "$ready" != 1 ]; then
        boot_note prepare-failed
        exit 1
    fi
    boot_note prepare-ok
    if "$manager" boot-restore; then
        boot_note restore-ok
    else
        boot_note restore-failed
        exit 1
    fi
) </dev/null >/dev/null 2>&1 &
boot_note boot-spawned
exit 0
