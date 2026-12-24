#!/bin/sh
set -efu
trap '' HUP
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 0 ] || exit 1
@LOADER@
n=0
while [ "$n" -lt 8 ]; do
    if prepare_center /koolshare/bin/routepanel-center.tar.gz && "$manager" firewall-restore; then
        exit 0
    fi
    n=$((n + 1))
    sleep 1
done
exit 1
