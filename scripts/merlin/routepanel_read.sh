#!/bin/sh
# No private actions until the firmware dispatcher is verified.
set -eu
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 4 ] || exit 1
case "$2" in prepare|sample) ;; *) exit 1;; esac
[ "${#1}" = 8 ] && [ "${#3}" = 10 ] && [ "${#4}" = 128 ] || exit 1
case "$1$3" in *[!0-9]*) exit 1;; esac
case "$4" in *[!0-9a-f]*) exit 1;; esac
# V1.9.67 ends with a test for optional /tmp/.xt.
. /koolshare/scripts/base.sh || command -v http_response >/dev/null
http_response "rp1.locked" >/dev/null 2>&1
