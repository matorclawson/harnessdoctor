#!/bin/sh
# Isolate each Rust libtest invocation's direct filesystem writes. This does not
# observe writes denied and ignored by a test, or indirect service/network I/O.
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
case "$repo" in */rust) ;; *) echo 'Run from the rust workspace.' >&2; exit 2;; esac
if [ -n "${HD_GATE_SOURCE:-}" ]; then
 [ "$repo" = "$(cd "$HD_GATE_SOURCE/rust" && pwd -P)" ] || { echo 'Rust guard snapshot mismatch.' >&2; exit 2; }
fi
run_build() {
 if [ -n "${HD_GATE_SOURCE:-}" ]; then HD_GATE_SCRATCH="$build" "$repo/../scripts/guarded-build-command.sh" "$@"; else "$@"; fi
}
job=$(mktemp -d "$root/jobs/hdrust.XXXXXXXX")
build=$(mktemp -d "$root/tmp/hdrb.XXXXXXXX")
testroot=
cleanup() { [ -z "$testroot" ] || rm -rf "$testroot"; rm -rf "$build"; }
trap cleanup EXIT
trap 'exit 130' HUP INT TERM
export TMPDIR="$build" CARGO_HOME="$build/cargo" CARGO_TARGET_DIR="$build/target"
run_build cargo test --workspace --offline --locked --no-run --message-format=json > "$job/build.json"
run_build cargo test --workspace --offline --locked --doc -- --list > "$job/doc-list"
if ! awk '/^0 tests, 0 benchmarks$/ || /^$/ {next} {bad=1} END {exit bad}' "$job/doc-list"; then echo 'Rust doctests require isolated execution.' >&2; exit 1; fi
PYTHONDONTWRITEBYTECODE=1 python3 -c 'import json, os, sys
for line in open(sys.argv[1], encoding="utf-8"):
    item = json.loads(line)
    if item.get("reason") == "compiler-artifact" and item.get("profile", {}).get("test") and item.get("executable"):
        binary, directory = item["executable"], os.path.dirname(item["manifest_path"])
        if any(c in v for v in (binary, directory) for c in "\t\n"):
            raise ValueError("unsupported test path")
        print(binary, directory, sep="\t")' "$job/build.json" > "$job/binaries"
[ -s "$job/binaries" ] || { echo 'No Rust test binaries.' >&2; exit 1; }
run_guard() {
 if [ "$host_os" = Darwin ]; then /usr/bin/sandbox-exec -p "$profile" "$@"
 else bwrap --die-with-parent --ro-bind / / --ro-bind "$root" "$root" --ro-bind "$repo" "$repo" --bind "$testroot" "$testroot" --dev /dev --proc /proc -- "$@"; fi
}
new_root() {
 testroot=$(mktemp -d "$root/tmp/hdrt.XXXXXXXX")
 testroot=$(cd "$testroot" && pwd -P)
 profile="(version 1)(allow default)(deny file-write* (require-all (require-not (subpath \"$testroot\")) (require-not (literal \"/dev/null\")) (require-not (regex #\"^/dev/(ptmx|ttys[0-9]+)$\"))))"
}
passed=0
ignored=0
index=0
while IFS="$(printf '\t')" read -r binary package_dir; do
 index=$((index+1))
 new_root
 (cd "$package_dir" && CARGO_MANIFEST_DIR="$package_dir" TMPDIR="$testroot" run_guard "$binary" --list) > "$testroot/list"
 if ! awk '/: test$/ || /^[0-9]+ tests?, 0 benchmarks?$/ || /^$/ {next} {bad=1} END {exit bad}' "$testroot/list"; then echo 'Unexpected Rust test list.' >&2; exit 1; fi
 sed -n 's/: test$//p' "$testroot/list" > "$job/list-$index"
 rm -rf "$testroot"; testroot=
 while IFS= read -r name; do
  new_root
  outside="$build/guard-denied"
  if ! run_guard /bin/sh -c 'printf ok > "$1"' guard "$testroot/allowed" 2>/dev/null || run_guard /bin/sh -c 'printf bad > "$1"' guard "$outside" 2>/dev/null || [ -e "$outside" ]; then echo 'Sandbox probe failed.' >&2; exit 1; fi
  ln -s "$build" "$testroot/escape"
  if run_guard /bin/sh -c 'printf bad > "$1"' guard "$testroot/escape/guard-symlink" 2>/dev/null || [ -e "$build/guard-symlink" ]; then echo 'Sandbox symlink probe failed.' >&2; exit 1; fi
  rm "$testroot/allowed" "$testroot/escape"
  if ! (cd "$package_dir" && CARGO_MANIFEST_DIR="$package_dir" TMPDIR="$testroot" run_guard "$binary" --exact --test-threads=1 -- "$name") > "$testroot/test.log" 2>&1 || ! grep -Eq '^test result: ok\. (1 passed; 0 failed; 0 ignored|0 passed; 0 failed; 1 ignored);' "$testroot/test.log"; then
   cp "$testroot/test.log" "$job/$index-$passed.log"
   echo "FAIL Rust $name (log: $job/$index-$passed.log)" >&2; exit 1
  fi
  if grep -q '^test result: ok\. 1 passed;' "$testroot/test.log"; then
   passed=$((passed+1))
  else
   ignored=$((ignored+1))
  fi
  rm -rf "$testroot"; testroot=
 done < "$job/list-$index"
done < "$job/binaries"
[ "$passed" -gt 0 ] || { echo 'No Rust tests.' >&2; exit 1; }
printf 'PASS %s guarded Rust tests; ignored %s; package lists: %s\n' "$passed" "$ignored" "$job"
