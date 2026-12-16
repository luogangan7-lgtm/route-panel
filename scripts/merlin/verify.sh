# Inlined into both installers. Some firmware builds omit the sha256sum applet.
# The vendor remover also purges prefix keys and dangling startup links.
extras=$(dbus list routepanel) || exit 1
[ -z "$extras" ] || { echo 'RoutePanel 存在同名前缀的其他设置，已停止。'; exit 1; }
for link in /koolshare/init.d/*; do
    if [ -L "$link" ] && [ ! -f "$link" ]; then
        echo '软件中心可能清理其他启动链接，已停止。'
        exit 1
    fi
done
verify() {
    if [ "$3" = remaining ] && [ ! -e "$2" ] && [ ! -L "$2" ]; then return 0; fi
    [ -f "$2" ] && [ ! -L "$2" ] || exit 1
    if digest=$(sha256sum "$2" 2>/dev/null); then
        result=${digest%% *}
    else
        digest=$(openssl dgst -sha256 < "$2") || { echo 'RoutePanel 无法核验文件。'; exit 1; }
        result=${digest##* }
    fi
    [ "$result" = "$1" ] || { echo 'RoutePanel 文件已变化，保留原件。'; exit 1; }
}

registered_value() {
    found=$(dbus list "$1") || return 1
    if [ -n "$found" ]; then dbus get "$1"; fi
}

unregister() {
    key="softcenter_module_routepanel_$1"
    current=$(registered_value "$key") || exit 1
    [ -z "$current" ] && return 0
    [ "$current" = "$2" ] || { echo 'RoutePanel 注册已变化，保留原件。'; exit 1; }
    dbus remove "$key" || { echo 'RoutePanel 注册清理中断，请核对。'; exit 1; }
}

# Keep the uninstall entry until all other files are gone. The same package
# can resume cleanup even when registration never reached install=1.
remove_owned() {
    check_payload remaining
@CLEAN@
    unregister version @VERSION@
    rm -f @REMOVE@ || exit 1
    unregister description '@DESC@'
    unregister title RoutePanel
    unregister name routepanel
    unregister install 1
    remaining=$(dbus list softcenter_module_routepanel_) || exit 1
    [ -z "$remaining" ] || { echo 'RoutePanel 注册仍有残留，请核对。'; exit 1; }
    rm -f scripts/uninstall_routepanel.sh || exit 1
@FINISH@
}
