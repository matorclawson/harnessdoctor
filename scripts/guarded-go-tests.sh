#!/bin/sh
# Run each top-level Go test in a distinct ZEO_ROOT/tmp directory. Direct
# filesystem writes are sandboxed except for the reported Darwin live-ps test.
# A test can ignore a denial; host services and network effects are outside
# this filesystem guard's scope.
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
repo=$(pwd -P)
if [ -n "${HD_GATE_SOURCE:-}" ]; then
 [ "$repo" = "$(cd "$HD_GATE_SOURCE" && pwd -P)" ] || { echo 'Go guard snapshot mismatch.' >&2; exit 2; }
fi
run_build() {
 if [ -n "${HD_GATE_SOURCE:-}" ]; then HD_GATE_SCRATCH="$build" "$repo/scripts/guarded-build-command.sh" "$@"; else "$@"; fi
}
run_guard() {
 if [ "$host_os" = Darwin ]; then /usr/bin/sandbox-exec -p "$profile" "$@"
 else bwrap --die-with-parent --ro-bind / / --ro-bind "$root" "$root" --ro-bind "$repo" "$repo" --bind "$testroot" "$testroot" --dev /dev --proc /proc -- "$@"; fi
}
new_root() {
 testroot=$(mktemp -d "$root/tmp/hdgt.XXXXXXXX")
 testroot=$(cd "$testroot" && pwd -P)
 profile="(version 1)(allow default)(deny file-write* (require-all (require-not (subpath \"$testroot\")) (require-not (literal \"/dev/null\")) (require-not (regex #\"^/dev/(ptmx|ttys[0-9]+)$\"))))"
}
pattern=${1:-'^(Test|Fuzz|Example)'}
job=$(mktemp -d "$root/jobs/hdguard.XXXXXXXX")
build=$(mktemp -d "$root/tmp/hdgb.XXXXXXXX")
testroot=
cleanup() { [ -z "$testroot" ] || rm -rf "$testroot"; rm -rf "$build"; }
trap cleanup EXIT
trap 'exit 130' HUP INT TERM
mkdir -p "$build/cache"
GOTELEMETRY=off TMPDIR="$build" GOCACHE="$build/cache" run_build go list -mod=vendor -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./... > "$job/packages"
passed=0
direct=0
package_index=0
while IFS= read -r package; do
 [ -n "$package" ] || continue
 package_index=$((package_index+1))
 GOTELEMETRY=off TMPDIR="$build" GOCACHE="$build/cache" run_build go test -mod=vendor -race -c -o "$build/tests" "$package"
 package_dir=$(GOTELEMETRY=off TMPDIR="$build" GOCACHE="$build/cache" run_build go list -mod=vendor -f '{{.Dir}}' "$package")
 new_root
 (cd "$package_dir" && GOTELEMETRY=off TMPDIR="$testroot" run_guard "$build/tests" -test.list "$pattern") > "$testroot/list"
 # The test binary must not silently emit names we fail to run.
 if ! awk 'NF && $0 !~ /^(Test|Fuzz|Example)[[:alnum:]_]*$/ {bad=1} END {exit bad}' "$testroot/list"; then
  echo "Unrecognized test list output for $package." >&2; exit 1
 fi
 awk 'NF' "$testroot/list" > "$job/list-$package_index"
 rm -rf "$testroot"; testroot=
 while IFS= read -r name; do
  new_root
  # The negative probes target siblings inside ZEO_ROOT, so even a broken
  # sandbox cannot write outside the host's permitted volume.
  outside="$build/guard-denied"
  rm -f "$outside"
  if ! run_guard /bin/sh -c 'printf ok > "$1"' guard "$testroot/allowed" 2>/dev/null ||
     run_guard /bin/sh -c 'printf bad > "$1"' guard "$outside" 2>/dev/null || [ -e "$outside" ]; then
   echo 'Sandbox guard probe failed.' >&2; exit 1
  fi
  ln -s "$build" "$testroot/escape"
  if run_guard /bin/sh -c 'printf bad > "$1"' guard "$testroot/escape/guard-symlink" 2>/dev/null || [ -e "$build/guard-symlink" ]; then
   echo 'Sandbox symlink probe failed.' >&2; exit 1
  fi
  rm "$testroot/allowed" "$testroot/escape"
  mkdir -p "$testroot/cache" "$testroot/telemetry"
  # Darwin sandbox-exec refuses the system's setuid ps. This one live-process
  # integration test uses only t.TempDir for its writes and must exercise the
  # real process table. It is direct, not filesystem-sandboxed; report it.
  runner=guarded
  if [ "$host_os" = Darwin ] && [ "$package" = github.com/rodriveracom/harnessdoctor ] && [ "$name" = TestARealProcessNamedAsAHarnessIsRecognized ]; then runner=direct; fi
  if ! (cd "$package_dir" && export GOTELEMETRY=off TMPDIR="$testroot" GOCACHE="$testroot/cache" TEST_TELEMETRY_DIR="$testroot/telemetry" npm_config_cache="$testroot/npm" &&
    if [ "$runner" = direct ]; then "$build/tests" -test.v -test.run "^${name}$" -test.timeout 10m; else run_guard "$build/tests" -test.run "^${name}$" -test.timeout 10m; fi) > "$testroot/test.log" 2>&1; then
   cp "$testroot/test.log" "$job/$package_index-$name.log"
   echo "FAIL $package $name (log: $job/$package_index-$name.log)" >&2; exit 1
  fi
  if [ "$runner" = direct ] && ! grep -q '^--- PASS: TestARealProcessNamedAsAHarnessIsRecognized (' "$testroot/test.log"; then
   cp "$testroot/test.log" "$job/$package_index-$name.log"
   echo "Real-process test did not execute successfully (log: $job/$package_index-$name.log)" >&2; exit 1
  fi
  rm -rf "$testroot"; testroot=
  if [ "$runner" = direct ]; then direct=$((direct+1)); else passed=$((passed+1)); fi
 done < "$job/list-$package_index"
done < "$job/packages"
[ $((passed+direct)) -gt 0 ] || { echo 'No tests matched.' >&2; exit 2; }
printf 'PASS %s guarded tests; package lists: %s\n' "$passed" "$job"
printf 'PASS %s direct Darwin real-process tests (not filesystem-sandboxed)\n' "$direct"
