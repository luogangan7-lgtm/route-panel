# Included in installer, remover and the fixed software-center method.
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
        before_stat=
        after_stat=
        now=
        mtime=
        ctime=
        saved_inode= saved_size= saved_mtime= saved_ctime= saved_digest=
        stamp_hit=0
        before_stat=$(stat -c '%i %s %Y %Z' "$manager" 2>/dev/null) || before_stat=
        now=$(date +%s 2>/dev/null || :)
        case "$before_stat" in ''|*[!0-9\ ]*) before_stat= ;; esac
        case "$now" in ''|*[!0-9]*) now= ;; esac
        if [ -n "$before_stat" ] && [ -n "$now" ]; then
            mtime=${before_stat% *}
            mtime=${mtime##* }
            ctime=${before_stat##* }
            case "$mtime" in ''|*[!0-9]*) mtime= ;; esac
            case "$ctime" in ''|*[!0-9]*) ctime= ;; esac
            if [ -n "$mtime" ] && [ -n "$ctime" ] && [ "$mtime" -lt "$now" ] && [ "$ctime" -lt "$now" ] &&
                [ -f "$stamp" ] && [ ! -L "$stamp" ] && owned "$stamp" -rw-------; then
                saved_inode= saved_size= saved_mtime= saved_ctime= saved_digest=
                if IFS=' ' read -r saved_inode saved_size saved_mtime saved_ctime saved_digest < "$stamp" 2>/dev/null; then
                    if [ "$saved_inode $saved_size $saved_mtime $saved_ctime" = "$before_stat" ] &&
                        [ "$saved_digest" = '@MANAGER@' ]; then
                        stamp_hit=1
                    fi
                fi
            fi
        fi
        if [ "$stamp_hit" = 1 ]; then
            return 0
        fi
        digest_is "$manager" @MANAGER@ || return 1
        after_stat=$(stat -c '%i %s %Y %Z' "$manager" 2>/dev/null) || after_stat=
        now=$(date +%s 2>/dev/null || :)
        case "$after_stat" in ''|*[!0-9\ ]*) after_stat= ;; esac
        case "$now" in ''|*[!0-9]*) now= ;; esac
        if [ -n "$before_stat" ] && [ -n "$after_stat" ] && [ "$after_stat" = "$before_stat" ] && [ -n "$now" ]; then
            mtime=${after_stat% *}
            mtime=${mtime##* }
            ctime=${after_stat##* }
            case "$mtime" in ''|*[!0-9]*) mtime= ;; esac
            case "$ctime" in ''|*[!0-9]*) ctime= ;; esac
            if [ -n "$mtime" ] && [ -n "$ctime" ] && [ "$mtime" -lt "$now" ] && [ "$ctime" -lt "$now" ]; then
                stamp_tmp=$work/.manager.ok-$$
                rm -f "$stamp_tmp"
                if (umask 077; printf '%s %s\n' "$after_stat" '@MANAGER@' > "$stamp_tmp") && chmod 600 "$stamp_tmp" && mv -f "$stamp_tmp" "$stamp"; then
                    :
                else
                    rm -f "$stamp_tmp"
                fi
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
