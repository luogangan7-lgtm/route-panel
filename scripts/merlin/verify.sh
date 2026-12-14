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
    [ -f "$2" ] && [ ! -L "$2" ] || exit 1
    if digest=$(sha256sum "$2" 2>/dev/null); then
        result=${digest%% *}
    else
        digest=$(openssl dgst -sha256 < "$2") || { echo 'RoutePanel 无法核验文件。'; exit 1; }
        result=${digest##* }
    fi
    [ "$result" = "$1" ] || { echo 'RoutePanel 文件已变化，保留原件。'; exit 1; }
}
