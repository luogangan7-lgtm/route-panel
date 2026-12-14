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
    if [ -f bin/routepanel ]; then
        bin/routepanel remove-viewer || { echo 'RoutePanel 验证页归属或清理失败，请核对残留。'; exit 1; }
    else
        for path in /tmp/routepanel-live /tmp/var/wwwext/routepanel-check.asp; do
            [ ! -e "$path" ] && [ ! -L "$path" ] || exit 1
        done
    fi
    unregister version 0.1.0
    rm -f webs/Module_routepanel.asp scripts/routepanel_read.sh res/icon-routepanel.png bin/routepanel || exit 1
    unregister description '访问验证版。私有采样已关闭，不读取流量或节点。'
    unregister title RoutePanel
    unregister name routepanel
    unregister install 1
    remaining=$(dbus list softcenter_module_routepanel_) || exit 1
    [ -z "$remaining" ] || { echo 'RoutePanel 注册仍有残留，请核对。'; exit 1; }
    rm -f scripts/uninstall_routepanel.sh || exit 1
}
