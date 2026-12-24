#!/bin/sh
set -efu
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 3 ] && [ "${#1}" = 8 ] || exit 1
case "$1" in *[!0-9]*) exit 1;; esac
case "$2" in pair|challenge|call|invite) ;; *) exit 1;; esac
case "$3" in ''|*[!A-Za-z0-9_.-]*) exit 1;; esac
[ "${#3}" -le 16384 ] || exit 1
@LOADER@
exec 9</koolshare
if prepare_center /koolshare/bin/routepanel-center.tar.gz; then
    printf '%s' "$3" | "$manager" rpc "$2" "$1" >/dev/null 2>&1
    exit 0
fi
# The manager never ran. Only the fixed rejection can go through base.sh.
set +efu
. /koolshare/scripts/base.sh
set -efu
command -v http_response >/dev/null
http_response "rp2.locked" >/dev/null 2>&1
