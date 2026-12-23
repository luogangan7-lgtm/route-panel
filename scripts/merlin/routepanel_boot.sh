#!/bin/sh
set -efu
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 0 ] || exit 1
@LOADER@
(
    n=0
    ready=0
    while [ "$n" -lt 60 ]; do
        if prepare_center /koolshare/bin/routepanel-center.tar.gz; then
            ready=1
            break
        fi
        n=$((n + 1))
        sleep 2
    done
    [ "$ready" = 1 ] || exit 1
    "$manager" boot-restore
) </dev/null >/dev/null 2>&1 &
exit 0
