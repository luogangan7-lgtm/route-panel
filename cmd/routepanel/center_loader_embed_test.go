//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"strings"
	"testing"
)

// Compile-time copy of scripts/merlin/center-loader.sh. The offline ARMv7
// runner executes only the test binary, so the hash tests cannot stat the repo.
const embeddedCenterLoader = `# Included in installer, remover and the fixed software-center method.
work=/tmp/routepanel-center
manager=$work/manager
prepare_center() (
    set -efu
    umask 077
    export LC_ALL=C
    uid=$(awk '/^Uid:/ {print $3}' /proc/self/status) || exit 1
    owned() {
        [ ! -L "$1" ] || return 1
        info=$(ls -nd "$1") || return 1
        mode=$2
        set -- $info
        [ "$#" -ge 3 ] && [ "$1" = "$mode" ] && [ "$3" = "$uid" ] &&
            { [ "$mode" = drwx------ ] || [ "$2" = 1 ]; }
    }
    hash_limit=8
    digest_is() {
        [ -f "$1" ] && [ ! -L "$1" ] || return 1
        hash_tmp=.digest-$$
        rm -f "$hash_tmp"
        (
            if text=$(sha256sum < "$1" 2>/dev/null); then
                value=${text%% *}
            else
                text=$(openssl dgst -sha256 < "$1") || exit 1
                value=${text##* }
            fi
            printf '%s\n' "$value"
        ) > "$hash_tmp" &
        hash_pid=$!
        (
            sleep "$hash_limit"
            kill "$hash_pid" 2>/dev/null
        ) >/dev/null 2>&1 &
        watch_pid=$!
        if ! wait "$hash_pid"; then
            kill "$watch_pid" 2>/dev/null || :
            wait "$watch_pid" 2>/dev/null || :
            rm -f "$hash_tmp"
            return 1
        fi
        kill "$watch_pid" 2>/dev/null || :
        wait "$watch_pid" 2>/dev/null || :
        value=$(cat "$hash_tmp") || {
            rm -f "$hash_tmp"
            return 1
        }
        rm -f "$hash_tmp"
        [ -n "$value" ] && [ "$value" = "$2" ]
    }
    manager_digest_is() {
        stamp=$work/manager.ok
        current=$(stat -c '%i %s %Y' "$manager" 2>/dev/null) || current=
        if [ -n "$current" ] && [ -f "$stamp" ] && [ ! -L "$stamp" ] && owned "$stamp" -rw-------; then
            IFS=' ' read -r saved_inode saved_size saved_mtime saved_digest < "$stamp" || :
            if [ "$current" = "$saved_inode $saved_size $saved_mtime" ] && [ "$saved_digest" = '@MANAGER@' ]; then
                return 0
            fi
        fi
        digest_is "$manager" @MANAGER@ || return 1
        if [ -n "$current" ]; then
            stamp_tmp=$work/.manager.ok-$$
            rm -f "$stamp_tmp"
            if (umask 077; printf '%s %s\n' "$current" '@MANAGER@' > "$stamp_tmp") && chmod 600 "$stamp_tmp" && mv -f "$stamp_tmp" "$stamp"; then
                :
            else
                rm -f "$stamp_tmp"
            fi
        fi
        return 0
    }
    [ ! -L /tmp ] && [ ! -L /jffs ] && awk '
        $2 == "/tmp" && $3 == "tmpfs" && $4 !~ /(^|,)noexec(,|$)/ { ram++ }
        $2 == "/jffs" && $4 ~ /(^|,)rw(,|$)/ { disk++ }
        $2 ~ /^\/(tmp|jffs)\/routepanel-center(\/|$)/ { nested++ }
        END { exit !(ram == 1 && disk == 1 && !nested) }
    ' /proc/self/mounts || exit 1
    if [ ! -d "$work" ]; then mkdir "$work" || exit 1; fi
    [ ! -L "$work" ] && cd -P "$work" && [ "$(pwd -P)" = "$work" ] && owned . drwx------ || exit 1
    if [ ! -e manager ] && [ ! -L manager ]; then
        digest_is "$1" @PACKED@ || exit 1
        stage=.load-$$
        mkdir "$stage" || exit 1
        part=$stage/routepanel-center/manager
        trap 'rm -f "$part"; rmdir "$stage/routepanel-center" "$stage"' 0
        trap 'exit 1' 1 2 15
        (cd "$stage" && tar -xzf - routepanel-center/manager < "$1") || exit 1
        digest_is "$part" @MANAGER@ || exit 1
        chmod 500 "$part" && ln "$part" manager || exit 1
        rm -f "$part" && rmdir "$stage/routepanel-center" "$stage" || exit 1
        trap - 0 1 2 15
    fi
    owned manager -r-x------ && manager_digest_is && [ "$(pwd -P)" = "$work" ]
)
export GOMAXPROCS=2 GODEBUG=disablethp=1
`

func TestCenterLoaderManagerHashCacheFailsClosed(t *testing.T) {
	for _, required := range []string{
		"stat -c '%i %s %Y' \"$manager\"",
		"[ -f \"$stamp\" ] && [ ! -L \"$stamp\" ] && owned \"$stamp\" -rw-------",
		"[ \"$saved_digest\" = '@MANAGER@' ]",
		"digest_is \"$manager\" @MANAGER@ || return 1",
		"hash_limit=8",
	} {
		if !strings.Contains(embeddedCenterLoader, required) {
			t.Fatalf("manager hash cache missing fail-closed check %q", required)
		}
	}
}
