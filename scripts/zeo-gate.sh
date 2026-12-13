#!/bin/sh
# Run the exact checked-out commit on ENG-UK under dt's host lock. All work,
# caches and receipts stay under that host's ZEO_ROOT. Go, Rust and Node test
# direct filesystem writes are sandboxed; indirect effects are outside scope.
set -eu
unset MAKEFLAGS MFLAGS MAKEOVERRIDES GNUMAKEFLAGS MAKEFILES MAKELEVEL MAKE_RESTARTS MAKE
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_CONFIG_COUNT GIT_CONFIG_PARAMETERS
root=/Users/Shared/zeo
case "$(hostname -s)" in ENG-UK*) ;; *) echo 'This gate runs on ENG-UK.' >&2; exit 2;; esac
[ "${ZEO_ROOT:-}" = "$root" ] || { echo 'ZEO_ROOT must be /Users/Shared/zeo.' >&2; exit 2; }
[ "$#" = 1 ] || { echo 'Usage: scripts/zeo-gate.sh FULL_COMMIT' >&2; exit 2; }
expected=$1
case "$expected" in ''|*[!0-9a-f]*) echo 'Expected a full lowercase commit hash.' >&2; exit 2;; esac
[ "${#expected}" = 40 ] || { echo 'Expected a full lowercase commit hash.' >&2; exit 2; }
source_dir=$(pwd -P)
case "$source_dir" in "$root"/work/harnessdoctor-maintainer/*) ;; *) echo 'Run from the maintainer worktree under ZEO_ROOT.' >&2; exit 2;; esac
[ -x "$root/bin/dt" ] && [ -d "$root/tmp" ] && [ -d "$root/jobs" ] || { echo 'Gate prerequisites unavailable.' >&2; exit 2; }
[ "$(git rev-parse HEAD)" = "$expected" ] || { echo 'Checked-out commit does not match.' >&2; exit 2; }
status=$(git status --porcelain) || { echo 'Cannot inspect worktree.' >&2; exit 2; }
[ -z "$status" ] || { echo 'Worktree has uncommitted changes.' >&2; exit 2; }
job=$(mktemp -d "$root/jobs/harnessdoctor-maintainer-gate.XXXXXXXX")
scratch=$(mktemp -d "$root/tmp/harnessdoctor-maintainer-gate.XXXXXXXX")
trap 'rm -rf "$scratch"' EXIT
trap 'exit 130' HUP INT TERM
mkdir -p "$scratch/tmp" "$scratch/go" "$scratch/gomod" "$scratch/gopath" "$scratch/cargo" "$scratch/target" "$scratch/npm" "$scratch/telemetry" "$scratch/xdg-cache" "$scratch/xdg-config"
export PATH=/opt/zeo/runtimes/rust-1.100.0/bin:/opt/zeo/runtimes/tmux-3.8-darwin-arm64/bin:/opt/zeo/runtimes/go1.27.0-darwin-arm64/bin:/opt/zeo/runtimes/node-v24.22.3-darwin-arm64/bin:/usr/bin:/bin:/usr/sbin:/sbin
export TMPDIR="$scratch/tmp" GOCACHE="$scratch/go" GOMODCACHE="$scratch/gomod" GOPATH="$scratch/gopath" CARGO_HOME="$scratch/cargo" CARGO_TARGET_DIR="$scratch/target" TEST_TELEMETRY_DIR="$scratch/telemetry" XDG_CACHE_HOME="$scratch/xdg-cache" XDG_CONFIG_HOME="$scratch/xdg-config"
export GOTELEMETRY=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOENV=off CI=1 NEXT_TELEMETRY_DISABLED=1 npm_config_cache="$scratch/npm" npm_config_userconfig="$scratch/npmrc" npm_config_globalconfig="$scratch/npmrc-global" npm_config_update_notifier=false npm_config_audit=false npm_config_fund=false
{
 date -u +%FT%TZ
 printf 'host=%s\nZEO_ROOT=%s\nsource=%s\n' "$(hostname -s)" "$ZEO_ROOT" "$source_dir"
 git rev-parse HEAD 'HEAD^{tree}'
 printf 'guards=scripts/guarded-go-tests.sh,scripts/guarded-rust-tests.sh,scripts/guarded-node-tests.sh\n'
 go version
 rustc --version
 node --version
} > "$job/receipt.txt"
printf 'Gate job: %s\n' "$job"
if "$root/bin/dt" host-lock --job=harnessdoctor-verify -- /bin/sh -c '
 actual=$(git rev-parse HEAD) || exit 2
 status=$(git status --porcelain) || exit 2
 [ "$actual" = "$1" ] && [ -z "$status" ] || exit 2
 tree=$(git rev-parse "$1^{tree}") || exit 2
 tracked=$(git ls-tree -r --name-only "$1" -- bin web/out web/.next web/node_modules web/tsconfig.tsbuildinfo) || exit 2
 [ -z "$tracked" ] || { echo "Build output path contains tracked source." >&2; exit 2; }
 snapshot="$2/source"
 mkdir -p "$snapshot" || exit 2
 export GIT_INDEX_FILE="$2/index"
 git read-tree "$1" || exit 2
 git checkout-index --all --prefix="$snapshot/" || exit 2
 unset GIT_INDEX_FILE
 mkdir -p "$snapshot/bin" "$snapshot/web/out" "$snapshot/web/.next" "$snapshot/web/node_modules" || exit 2
 printf "snapshot_commit=%s snapshot_tree=%s\n" "$1" "$tree"
 export HD_GATE_SOURCE="$snapshot"
 cd "$snapshot" || exit 2
 exec make verify
' gate "$expected" "$scratch" > "$job/verify.log" 2>&1 &&
   awk '/^PASS [0-9]+ guarded tests; package lists:/ {n++} END {exit n!=1}' "$job/verify.log" &&
   awk '/^PASS 1 direct Darwin real-process tests \(not filesystem-sandboxed\)$/ {n++} END {exit n!=1}' "$job/verify.log" &&
   awk '/^PASS [0-9]+ guarded Rust tests; ignored [0-9]+; package lists:/ {n++} END {exit n!=1}' "$job/verify.log" &&
   awk '/^PASS [0-9]+ guarded Node tests; logs:/ {n++} END {exit n!=1}' "$job/verify.log" &&
   actual=$(git rev-parse HEAD) && [ "$actual" = "$expected" ] &&
   status=$(git status --porcelain) && [ -z "$status" ]; then
 printf 'VERIFY PASSED (one Darwin real-process test direct; other Go, Rust and Node tests sandboxed)\n' >> "$job/receipt.txt"
 shasum -a 256 "$job/verify.log" >> "$job/receipt.txt"
 date -u +%FT%TZ >> "$job/receipt.txt"
 cat "$job/receipt.txt"
else
 printf 'VERIFY FAILED\n' >> "$job/receipt.txt"
 shasum -a 256 "$job/verify.log" >> "$job/receipt.txt"
 date -u +%FT%TZ >> "$job/receipt.txt"
 echo "Gate failed; inspect $job/verify.log" >&2
 exit 1
fi
