#!/bin/sh
set -eu
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 0 ] || exit 1
cd /koolshare
@VERIFY@
grant=/tmp/var/wwwext/routepanel-check.asp
if [ -f "$grant" ] && [ ! -L "$grant" ] && grep -Eq '^rp2\.[0-9]{10}\.[0-9a-f]{32}$' "$grant"; then
    rm -f "$grant"
fi
rm -f webs/Module_routepanel.asp scripts/routepanel_read.sh bin/routepanel res/icon-routepanel.png
if [ -d /tmp/routepanel-live ] && [ ! -L /tmp/routepanel-live ]; then
    rm -f /tmp/routepanel-live/frame
    rmdir /tmp/routepanel-live 2>/dev/null || :
fi
for field in install version name title description; do
    dbus remove "softcenter_module_routepanel_$field" || :
done
rm -f scripts/uninstall_routepanel.sh
echo 'RoutePanel 已卸载。'
