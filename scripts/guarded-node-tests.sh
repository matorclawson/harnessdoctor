#!/bin/sh
# One test case per flat web/app/*.test.ts file; direct outside writes are denied. This
# does not detect ignored denials or indirect service/network effects.
set -eu
root=${ZEO_ROOT:-}
host_os=$(uname -s)
case "$host_os:$root" in
 Darwin:/Users/Shared/zeo|Darwin:/Volumes/ZeoWorkCS/zeo) [ -x /usr/bin/sandbox-exec ] || exit 2 ;;
 Linux:/srv/zeo) command -v bwrap >/dev/null 2>&1 || exit 2 ;;
 Linux:/srv/zeo-gates) [ ! -d /srv/zeo ] && command -v bwrap >/dev/null 2>&1 || exit 2 ;;
 *) echo 'ZEO_ROOT does not match this host.' >&2; exit 2;;
esac
[ -d "$root/tmp" ] && [ -d "$root/jobs" ] || exit 2
repo=$(pwd -P)
if [ -n "${HD_GATE_SOURCE:-}" ]; then
 [ "$repo" = "$(cd "$HD_GATE_SOURCE" && pwd -P)" ] || { echo 'Node guard snapshot mismatch.' >&2; exit 2; }
fi
job=$(mktemp -d "$root/jobs/hdnode.XXXXXXXX")
testroot=
cleanup() { [ -z "$testroot" ] || rm -rf "$testroot"; }
trap cleanup EXIT
trap 'exit 130' HUP INT TERM
run_guard() {
 if [ "$host_os" = Darwin ]; then /usr/bin/sandbox-exec -p "$profile" "$@"
 else bwrap --die-with-parent --ro-bind / / --ro-bind "$root" "$root" --ro-bind "$repo" "$repo" --bind "$testroot" "$testroot" --dev /dev --proc /proc -- "$@"; fi
}
passed=0
for file in web/app/*.test.ts; do
 [ -f "$file" ] || { echo 'No Node tests.' >&2; exit 1; }
 printf '%s\n' "$file" >> "$job/list"
 testroot=$(mktemp -d "$root/tmp/hdnt.XXXXXXXX")
 testroot=$(cd "$testroot" && pwd -P)
 profile="(version 1)(allow default)(deny file-write* (require-all (require-not (subpath \"$testroot\")) (require-not (literal \"/dev/null\")) (require-not (regex #\"^/dev/(ptmx|ttys[0-9]+)$\"))))"
 outside="$job/guard-denied"
 if ! run_guard /bin/sh -c 'printf ok > "$1"' guard "$testroot/allowed" 2>/dev/null || run_guard /bin/sh -c 'printf bad > "$1"' guard "$outside" 2>/dev/null || [ -e "$outside" ]; then echo 'Sandbox probe failed.' >&2; exit 1; fi
 ln -s "$job" "$testroot/escape"
 if run_guard /bin/sh -c 'printf bad > "$1"' guard "$testroot/escape/guard-symlink" 2>/dev/null || [ -e "$job/guard-symlink" ]; then echo 'Sandbox symlink probe failed.' >&2; exit 1; fi
 rm "$testroot/allowed" "$testroot/escape"
 if ! TMPDIR="$testroot" run_guard node --test --test-reporter=tap "$file" > "$testroot/test.log" 2>&1 ||
    ! grep -qx '# tests 1' "$testroot/test.log" || ! grep -qx '# pass 1' "$testroot/test.log" ||
    grep -Fxq "# Subtest: $file" "$testroot/test.log"; then
  cp "$testroot/test.log" "$job/$passed.log"
  echo "FAIL Node $file (one passing test per file required; log: $job/$passed.log)" >&2; exit 1
 fi
 rm -rf "$testroot"; testroot=
 passed=$((passed+1))
done
printf 'PASS %s guarded Node tests; logs: %s\n' "$passed" "$job"
