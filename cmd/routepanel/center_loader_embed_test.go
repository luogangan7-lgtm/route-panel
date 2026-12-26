//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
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
`

func TestPanelCenterLoaderManagerHashCacheFailsClosed(t *testing.T) {
	for _, required := range []string{
		"stat -c '%i %s %Y %Z' \"$manager\"",
		"now=$(date +%s 2>/dev/null || :)",
		"saved_inode= saved_size= saved_mtime= saved_ctime= saved_digest=",
		"if IFS=' ' read -r saved_inode saved_size saved_mtime saved_ctime saved_digest < \"$stamp\" 2>/dev/null; then",
		"[ -f \"$stamp\" ] && [ ! -L \"$stamp\" ] && owned \"$stamp\" -rw-------",
		"[ \"$saved_digest\" = '@MANAGER@' ]",
		"digest_is \"$manager\" @MANAGER@ || return 1",
		"after_stat=$(stat -c '%i %s %Y %Z' \"$manager\" 2>/dev/null) || after_stat=",
		"[ \"$after_stat\" = \"$before_stat\" ]",
		"[ \"$mtime\" -lt \"$now\" ] && [ \"$ctime\" -lt \"$now\" ]",
		"hash_limit=8",
	} {
		if !strings.Contains(embeddedCenterLoader, required) {
			t.Fatalf("manager hash cache missing fail-closed check %q", required)
		}
	}
	if runtime.GOOS != "linux" {
		t.Skip("center-loader hash behavior requires Linux stat -c")
	}
	start := strings.Index(embeddedCenterLoader, "    manager_digest_is() {")
	if start < 0 {
		t.Fatal("manager digest functions are missing")
	}
	end := strings.Index(embeddedCenterLoader[start:], "    [ ! -L /tmp ]")
	if end < 0 {
		t.Fatal("manager digest functions are missing")
	}
	functions := embeddedCenterLoader[start : start+end]
	original := []byte("verified manager")
	sum := sha256.Sum256(original)
	expected := hex.EncodeToString(sum[:])
	root := t.TempDir()
	manager := filepath.Join(root, "manager")
	if err := os.WriteFile(manager, original, 0500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(manager, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	count := filepath.Join(root, "hash-count")
	script := managerHashHarness(functions, expected) + `
hash_count() { wc -l < "$HASH_COUNT" | tr -d ' \n'; }
manager_digest_is
[ -f "$work/manager.ok" ]
[ "$(hash_count)" -eq 1 ]
[ "$(command stat -c %a "$work/manager.ok")" = 600 ]
manager_digest_is
[ "$(hash_count)" -eq 1 ]
chmod 600 "$manager"
printf 'verified manageX' > "$manager"
chmod 500 "$manager"
if manager_digest_is; then exit 21; fi
[ "$(hash_count)" -eq 2 ]
chmod 600 "$manager"
printf '%s' "$ORIGINAL" > "$manager"
chmod 500 "$manager"
manager_digest_is
[ "$(hash_count)" -eq 3 ]
printf 'tampered manager' > "$work/replacement"
chmod 500 "$work/replacement"
mv -f "$work/replacement" "$manager"
if manager_digest_is; then exit 22; fi
[ "$(hash_count)" -eq 4 ]
chmod 600 "$manager"
printf '%s' "$ORIGINAL" > "$manager"
chmod 500 "$manager"
printf 'target\n' > "$work/stamp-target"
chmod 600 "$work/stamp-target"
rm -f "$work/manager.ok"
ln -s "$work/stamp-target" "$work/manager.ok"
manager_digest_is
[ "$(hash_count)" -eq 5 ]
[ ! -L "$work/manager.ok" ]
printf 'tampered stamp\n' > "$work/manager.ok"
chmod 600 "$work/manager.ok"
manager_digest_is
[ "$(hash_count)" -eq 6 ]
`
	runManagerHashShell(t, script, root, count, expected, "")

	for name, modes := range map[string][2]string{
		"missing-stat": {"missing", "future"},
		"racy-second":  {"ok", "stat"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "manager"), original, 0500); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(dir, "manager"), time.Now().Add(-time.Minute), time.Now().Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
			extra := `
hash_count() { wc -l < "$HASH_COUNT" | tr -d ' \n'; }
manager_digest_is
[ ! -e "$work/manager.ok" ]
[ "$(hash_count)" -eq 1 ]
manager_digest_is
[ ! -e "$work/manager.ok" ]
[ "$(hash_count)" -eq 2 ]
`
			caseScript := managerHashHarness(functions, expected) + extra
			if out, err := runManagerHashShellOutput(caseScript, dir, filepath.Join(dir, "hash-count"), expected, modes[0], modes[1]); err != nil {
				t.Fatalf("case failed: %v\n%s", err, out)
			}
		})
	}
}

func managerHashHarness(functions, expected string) string {
	functions = strings.ReplaceAll(functions, "@MANAGER@", expected)
	return `set -efu
work=$TEST_WORK
manager=$work/manager
uid=$(awk '/^Uid:/ {print $3}' /proc/self/status)
owned() {
    [ ! -L "$1" ] || return 1
    info=$(ls -nd "$1") || return 1
    mode=$2
    set -- $info
    [ "$#" -ge 3 ] && [ "$1" = "$mode" ] && [ "$3" = "$uid" ] && { [ "$mode" = drwx------ ] || [ "$2" = 1 ]; }
}
digest_is() {
    [ -f "$1" ] && [ ! -L "$1" ] || return 1
    text=$(sha256sum < "$1") || return 1
    value=${text%% *}
    [ "$value" = "$2" ]
}
sha256sum() { printf 'x\n' >> "$HASH_COUNT"; command sha256sum "$@"; }
stat() { [ "${STAT_MODE:-ok}" != missing ] || return 1; command stat "$@"; }
date() {
    [ "$1" = +%s ] || return 1
    if [ "${DATE_MODE:-future}" = stat ]; then command stat -c %Z "$manager"; else printf '%s\n' "$TEST_NOW"; fi
}
` + functions
}

func runManagerHashShell(t *testing.T, script, root, count, expected, statMode string) {
	t.Helper()
	out, err := runManagerHashShellOutput(script, root, count, expected, statMode, "future")
	if err != nil {
		t.Fatalf("manager digest execution failed: %v\n%s", err, out)
	}
}

func runManagerHashShellOutput(script, root, count, expected, statMode, dateMode string) ([]byte, error) {
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(),
		"TEST_WORK="+root,
		"HASH_COUNT="+count,
		"TEST_NOW="+strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10),
		"ORIGINAL=verified manager",
		"EXPECTED="+expected,
		"STAT_MODE="+statMode,
		"DATE_MODE="+dateMode,
	)
	return cmd.CombinedOutput()
}
