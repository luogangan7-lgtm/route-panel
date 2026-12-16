#!/bin/sh
set -efu
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 3 ] && [ "${#1}" = 8 ] || exit 1
case "$1" in *[!0-9]*) exit 1;; esac
case "$2" in pair|challenge|call) ;; *) exit 1;; esac
case "$3" in ''|*[!A-Za-z0-9_.-]*) exit 1;; esac
[ "${#3}" -le 16384 ] || exit 1
@LOADER@
exec 9</koolshare
rp_answer=rp2.locked
if prepare_center /koolshare/bin/routepanel-center.tar.gz &&
    response=$(printf '%s' "$3" | "$manager" rpc "$2" 2>/dev/null); then
    case "$response" in rp2.?*) rp_answer=$response;; esac
fi
# V1.9.67 ends with a test for the optional /tmp/.xt file.
set +efu
. /koolshare/scripts/base.sh
set -efu
command -v http_response >/dev/null
http_response "$rp_answer" >/dev/null 2>&1
