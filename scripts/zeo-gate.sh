#!/bin/sh
# Run the exact checked-out commit on ENG-UK under dt's host lock. All work,
# caches and receipts stay under that host's ZEO_ROOT. Tests run in direct-write
# sandboxes except the reported Darwin real-process test; indirect effects are
# outside sandbox scope.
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
trap '[ ! -d "$scratch/source" ] || chmod -R u+w "$scratch/source"; rm -rf "$scratch"' EXIT
trap 'exit 130' HUP INT TERM
mkdir -p "$scratch/work/tmp" "$scratch/work/go" "$scratch/work/gomod" "$scratch/work/gopath" "$scratch/work/cargo" "$scratch/work/target" "$scratch/work/npm" "$scratch/work/telemetry" "$scratch/work/xdg-cache" "$scratch/work/xdg-config"
export PATH=/opt/zeo/runtimes/rust-1.100.0/bin:/opt/zeo/runtimes/tmux-3.8-darwin-arm64/bin:/opt/zeo/runtimes/go1.27.0-darwin-arm64/bin:/opt/zeo/runtimes/node-v24.22.3-darwin-arm64/bin:/usr/bin:/bin:/usr/sbin:/sbin
export TMPDIR="$scratch/work/tmp" GOCACHE="$scratch/work/go" GOMODCACHE="$scratch/work/gomod" GOPATH="$scratch/work/gopath" CARGO_HOME="$scratch/work/cargo" CARGO_TARGET_DIR="$scratch/work/target" TEST_TELEMETRY_DIR="$scratch/work/telemetry" XDG_CACHE_HOME="$scratch/work/xdg-cache" XDG_CONFIG_HOME="$scratch/work/xdg-config"
export GOTELEMETRY=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOENV=off CI=1 NEXT_TELEMETRY_DISABLED=1 npm_config_cache="$scratch/work/npm" npm_config_userconfig="$scratch/work/npmrc" npm_config_globalconfig="$scratch/work/npmrc-global" npm_config_update_notifier=false npm_config_audit=false npm_config_fund=false
{
 date -u +%FT%TZ
 printf 'host=%s\nZEO_ROOT=%s\nsource=%s\n' "$(hostname -s)" "$ZEO_ROOT" "$source_dir"
 git rev-parse HEAD 'HEAD^{tree}'
 printf 'guards=scripts/guarded-go-tests.sh,scripts/guarded-rust-tests.sh,scripts/guarded-node-tests.sh\n'
 printf 'gate_scope=cooperating host-lock jobs and accidental writes; excludes unrelated same-account mutation\n'
 printf 'source_integrity=tracked files read-only, generated paths writable, guarded commands and pre/post checks; same-account changes during verify may evade detection\n'
 printf 'receipt_integrity=job files and scratch are writable by the gate account; not protected from unrelated same-account processes\n'
 printf 'same_account_boundary=separate macOS user per seat (item 9); not established by this gate\n'
 go version
 rustc --version
 node --version
} > "$job/receipt.txt"
printf 'Gate job: %s\n' "$job"
if "$root/bin/dt" host-lock --job=harnessdoctor-verify -- /bin/sh -c '
 actual=$(git rev-parse HEAD) || exit 2
 status=$(git status --porcelain) || exit 2
 [ "$actual" = "$1" ] && [ -z "$status" ] || exit 2
 gitdir=$(git rev-parse --absolute-git-dir) || exit 2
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
 : > "$snapshot/web/tsconfig.tsbuildinfo" || exit 2
 chmod -R a-w "$snapshot" || exit 2
 chmod u+w "$snapshot/bin" "$snapshot/web" "$snapshot/web/out" "$snapshot/web/.next" "$snapshot/web/node_modules" "$snapshot/web/tsconfig.tsbuildinfo" || exit 2
 GIT_INDEX_FILE="$2/index" git --git-dir="$gitdir" --work-tree="$snapshot" update-index --refresh || exit 2
 GIT_INDEX_FILE="$2/index" git --git-dir="$gitdir" --work-tree="$snapshot" diff-files --quiet || exit 2
 extras=$(GIT_INDEX_FILE="$2/index" git --git-dir="$gitdir" --work-tree="$snapshot" ls-files --others --exclude="/bin/" --exclude="/web/out/" --exclude="/web/.next/" --exclude="/web/node_modules/" --exclude="/web/tsconfig.tsbuildinfo") || exit 2
 [ -z "$extras" ] || { echo "Unexpected snapshot inputs." >&2; exit 2; }
 printf "snapshot_commit=%s snapshot_tree=%s\n" "$1" "$tree"
 export HD_GATE_SOURCE="$snapshot"
 export HD_GATE_SCRATCH="$2/work"
 cd "$snapshot" || exit 2
 make verify || exit $?
 GIT_INDEX_FILE="$2/index" git --git-dir="$gitdir" --work-tree="$snapshot" update-index --refresh &&
 GIT_INDEX_FILE="$2/index" git --git-dir="$gitdir" --work-tree="$snapshot" diff-files --quiet || { echo "Snapshot changed during verify." >&2; exit 2; }
 extras=$(GIT_INDEX_FILE="$2/index" git --git-dir="$gitdir" --work-tree="$snapshot" ls-files --others --exclude="/bin/" --exclude="/web/out/" --exclude="/web/.next/" --exclude="/web/node_modules/" --exclude="/web/tsconfig.tsbuildinfo") || exit 2
 [ -z "$extras" ] || { echo "Unexpected snapshot inputs after verify." >&2; exit 2; }
' gate "$expected" "$scratch" > "$job/verify.log" 2>&1 &&
   awk '/^PASS [1-9][0-9]* guarded tests; package lists:/ {n++} END {exit n!=1}' "$job/verify.log" &&
   awk '/^PASS 1 direct Darwin real-process tests \(not filesystem-sandboxed\)$/ {n++} END {exit n!=1}' "$job/verify.log" &&
   awk '/^PASS [1-9][0-9]* guarded Rust tests; ignored [0-9]+; package lists:/ {n++} END {exit n!=1}' "$job/verify.log" &&
   awk '/^PASS [1-9][0-9]* guarded Node tests; logs:/ {n++} END {exit n!=1}' "$job/verify.log" &&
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
