#!/bin/sh
set -eu
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 0 ] || exit 1
cd /koolshare
@VERIFY@
bin/routepanel remove-viewer || { echo 'RoutePanel 验证页归属或清理失败，请核对残留。'; exit 1; }
for field in version name title description install; do
    dbus remove "softcenter_module_routepanel_$field" || { echo 'RoutePanel 注册清理中断，请核对。'; exit 1; }
done
remaining=$(dbus list softcenter_module_routepanel_) || exit 1
[ -z "$remaining" ] || { echo 'RoutePanel 注册仍有残留，请核对。'; exit 1; }
rm -f webs/Module_routepanel.asp scripts/routepanel_read.sh bin/routepanel res/icon-routepanel.png
rm -f scripts/uninstall_routepanel.sh
echo 'RoutePanel 已卸载。'
