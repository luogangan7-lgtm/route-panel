#!/bin/sh
# Only a signed page challenge and a signed read are accepted.
set -eu
umask 077
PATH=/koolshare/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" = 4 ] || exit 1
case "$2" in prepare|sample) ;; *) exit 1;; esac
[ "${#1}" = 8 ] && [ "${#3}" = 10 ] && [ "${#4}" = 128 ] || exit 1
case "$1$3" in *[!0-9]*) exit 1;; esac
case "$4" in *[!0-9a-f]*) exit 1;; esac
export ROUTEPANEL_VIEW_REQUEST="$1.$3.$4"
export GOMAXPROCS=1 GOMEMLIMIT=12MiB GOTRACEBACK=none
unset http_proxy HTTP_PROXY https_proxy HTTPS_PROXY all_proxy ALL_PROXY
# V1.9.67 ends with a test for optional /tmp/.xt.
. /koolshare/scripts/base.sh || command -v http_response >/dev/null

read_frame() (
    ROUTEPANEL_MC2_PID=$(pidof clash) || exit 1
    case "$ROUTEPANEL_MC2_PID" in ''|*[!0-9]*) exit 1;; esac
    name=$(dbus get merlinclash_set_yamlsel_start) || exit 1
    case "$name" in ''|.*|*/*) exit 1;; esac
    cfg="/koolshare/merlinclash/yaml_use/$name.yaml"
    [ -f "$cfg" ] && [ ! -L "$cfg" ] || exit 1
    # MC2 1.3.1 writes one top-level numeric IPv4 controller. No YAML evaluation.
    ROUTEPANEL_MC2_ENDPOINT=$(awk '/^external-controller:[[:space:]]/ {gsub(/["\047]/, "", $2); print $2}' "$cfg")
    ROUTEPANEL_LAN=$(nvram get lan_ipaddr)
    export ROUTEPANEL_MC2_PID ROUTEPANEL_MC2_ENDPOINT ROUTEPANEL_LAN
    ROUTEPANEL_MIHOMO_TOKEN=$(dbus get merlinclash_set_dashboard_password) || exit 1
    export ROUTEPANEL_MIHOMO_TOKEN
    exec /koolshare/bin/routepanel device
)

if [ "$2" = prepare ]; then
    result=rp1.viewer
    if /koolshare/bin/routepanel prepare-viewer >/dev/null 2>&1; then result=rp1.ready; fi
elif /koolshare/bin/routepanel check-viewer >/dev/null 2>&1; then
    result=$(read_frame 2>/dev/null) || result=rp1.offline
else
    result=rp1.viewer
fi
case "$result" in rp1.*) ;; *) result=rp1.offline;; esac
http_response "$result" >/dev/null 2>&1
