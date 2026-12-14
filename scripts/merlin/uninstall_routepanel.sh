#!/bin/sh
set -eu
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 0 ] || exit 1
cd /koolshare
@VERIFY@
remove_owned
echo 'RoutePanel 已卸载。'
