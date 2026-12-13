#!/bin/sh
# Run each top-level Go test in a distinct ZEO_ROOT/tmp directory with OS
# sandbox enforcement. Writes outside that directory are denied, including in
# child processes; this prevents writes even if a test ignores an error.
set -eu
root=${ZEO_ROOT:-}
host_os=$(uname -s)
case "$host_os:$root" in
 Darwin:/Users/Shared/zeo|Darwin:/Volumes/ZeoWorkCS/zeo) [ -x /usr/bin/sandbox-exec ] || { echo 'sandbox-exec is required.' >&2; exit 2; } ;;
 Linux:/srv/zeo) command -v bwrap >/dev/null 2>&1 || { echo 'bubblewrap is required.' >&2; exit 2; } ;;
 Linux:/srv/zeo-gates) [ ! -d /srv/zeo ] || { echo '/srv/zeo exists; use it.' >&2; exit 2; }; command -v bwrap >/dev/null 2>&1 || { echo 'bubblewrap is required.' >&2; exit 2; } ;;
 *) echo 'ZEO_ROOT does not match this host.' >&2; exit 2;;
esac
[ -d "$root/tmp" ] && [ -d "$root/jobs" ] || { echo 'ZEO_ROOT tmp and jobs must exist.' >&2; exit 2; }
run_guard() {
 if [ "$host_os" = Darwin ]; then /usr/bin/sandbox-exec -p "$profile" "$@"
 else bwrap --die-with-parent --ro-bind / / --bind "$testroot" "$testroot" --dev /dev --proc /proc -- "$@"; fi
}
pattern=${1:-'^(Test|Fuzz|Example)'}
job=$(mktemp -d "$root/jobs/hdguard.XXXXXXXX")
build=$(mktemp -d "$root/tmp/hdgb.XXXXXXXX")
trap 'rm -rf "$build"' EXIT HUP INT TERM
mkdir -p "$build/cache"
GOTELEMETRY=off TMPDIR="$build" GOCACHE="$build/cache" go test -mod=vendor -race -c -o "$job/tests" .
testroot=$(mktemp -d "$root/tmp/hdgt.XXXXXXXX")
profile="(version 1)(allow default)(deny file-write* (require-all (require-not (subpath \"$testroot\")) (require-not (literal \"/dev/null\")) (require-not (regex #\"^/dev/(ptmx|ttys[0-9]+)$\"))))"
GOTELEMETRY=off TMPDIR="$testroot" run_guard "$job/tests" -test.list "$pattern" > "$testroot/list"
awk '/^(Test|Fuzz|Example)[[:alnum:]_]+$/' "$testroot/list" > "$job/list"
rm -rf "$testroot"
[ -s "$job/list" ] || { echo 'No tests matched.' >&2; exit 2; }
passed=0
while IFS= read -r name; do
 testroot=$(mktemp -d "$root/tmp/hdgt.XXXXXXXX")
 profile="(version 1)(allow default)(deny file-write* (require-all (require-not (subpath \"$testroot\")) (require-not (literal \"/dev/null\")) (require-not (regex #\"^/dev/(ptmx|ttys[0-9]+)$\"))))"
 # The negative probe targets a sibling inside ZEO_ROOT, so a broken sandbox
 # cannot write outside the host's permitted volume.
 outside="$build/guard-denied"
 rm -f "$outside"
 if ! run_guard /bin/sh -c 'printf ok > "$1"' guard "$testroot/allowed" 2>/dev/null ||
    run_guard /bin/sh -c 'printf bad > "$1"' guard "$outside" 2>/dev/null || [ -e "$outside" ]; then
  echo 'Sandbox guard probe failed.' >&2; rm -rf "$testroot"; exit 1
 fi
 # A symlink under the test root must not widen the writable scope.
 ln -s "$build" "$testroot/escape"
 if run_guard /bin/sh -c 'printf bad > "$1"' guard "$testroot/escape/guard-symlink" 2>/dev/null || [ -e "$build/guard-symlink" ]; then
  echo 'Sandbox symlink probe failed.' >&2; rm -rf "$testroot"; exit 1
 fi
 mkdir -p "$testroot/cache" "$testroot/telemetry"
 if ! GOTELEMETRY=off TMPDIR="$testroot" GOCACHE="$testroot/cache" TEST_TELEMETRY_DIR="$testroot/telemetry" npm_config_cache="$testroot/npm" run_guard "$job/tests" -test.run "^${name}$" -test.timeout 10m > "$testroot/test.log" 2>&1; then
  cp "$testroot/test.log" "$job/$name.log"
  echo "FAIL $name (log: $job/$name.log)" >&2
  rm -rf "$testroot"; exit 1
 fi
 rm -rf "$testroot"
 passed=$((passed+1))
done < "$job/list"
printf 'PASS %s guarded tests; list: %s/list\n' "$passed" "$job"
