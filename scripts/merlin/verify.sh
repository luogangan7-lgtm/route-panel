# Inlined into both installers. Some firmware builds omit the sha256sum applet.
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
