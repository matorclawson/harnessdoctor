#!/bin/sh
# Protect a committed source snapshot while allowing its generated outputs.
# Run one build command, not a per-test guard: macOS sandboxes cannot nest.
set -eu
root=${ZEO_ROOT:-}
source=${HD_GATE_SOURCE:-}
scratch=${HD_GATE_SCRATCH:-}
[ "$#" -gt 0 ] && [ -d "$source" ] && [ -d "$scratch" ] || { echo 'Missing snapshot, scratch or command.' >&2; exit 2; }
source=$(cd "$source" && pwd -P)
scratch=$(cd "$scratch" && pwd -P)
case "$(uname -s):$root:$source" in
 Darwin:/Users/Shared/zeo:/Users/Shared/zeo/tmp/*|Darwin:/Volumes/ZeoWorkCS/zeo:/Volumes/ZeoWorkCS/zeo/tmp/*) ;;
 Linux:/srv/zeo:/srv/zeo/tmp/*) ;;
 Linux:/srv/zeo-gates:/srv/zeo-gates/tmp/*) [ ! -d /srv/zeo ] || exit 2 ;;
 *) echo 'Snapshot is not in this host ZEO_ROOT/tmp.' >&2; exit 2;;
esac
case "$scratch" in "$root"/tmp/*) ;; *) echo 'Scratch is outside ZEO_ROOT/tmp.' >&2; exit 2;; esac
case "$source:$scratch" in *[!a-zA-Z0-9_./:-]*) echo 'Unsafe sandbox path.' >&2; exit 2;; esac
case "$source/" in "$scratch/"*) echo 'Scratch contains source.' >&2; exit 2;; esac
case "$scratch/" in "$source/"*) echo 'Scratch is inside source.' >&2; exit 2;; esac
cwd=$(pwd -P)
case "$cwd" in "$source"|"$source/rust"|"$source/web") ;; *) echo 'Build command is outside snapshot.' >&2; exit 2;; esac
[ -d "$source/web" ] && [ ! -L "$source/web" ] || exit 2
for output in bin web/out web/.next web/node_modules; do
 [ -d "$source/$output" ] && [ ! -L "$source/$output" ] || { echo 'Missing build output directory.' >&2; exit 2; }
done
[ -f "$source/web/tsconfig.tsbuildinfo" ] && [ ! -L "$source/web/tsconfig.tsbuildinfo" ] || exit 2
if [ "$(uname -s)" = Darwin ]; then
 [ -x /usr/bin/sandbox-exec ] || exit 2
 profile="(version 1)(allow default)(deny file-write* (require-all (require-not (subpath \"$scratch\")) (require-not (subpath \"$source/bin\")) (require-not (subpath \"$source/web/out\")) (require-not (subpath \"$source/web/.next\")) (require-not (subpath \"$source/web/node_modules\")) (require-not (literal \"$source/web/tsconfig.tsbuildinfo\")) (require-not (literal \"/dev/null\")) (require-not (regex #\"^/dev/(ptmx|ttys[0-9]+)$\"))))"
 exec /usr/bin/sandbox-exec -p "$profile" "$@"
fi
command -v bwrap >/dev/null 2>&1 || exit 2
exec bwrap --die-with-parent --ro-bind / / --ro-bind "$root" "$root" --bind "$scratch" "$scratch" --ro-bind "$source" "$source" --bind "$source/bin" "$source/bin" --bind "$source/web/out" "$source/web/out" --bind "$source/web/.next" "$source/web/.next" --bind "$source/web/node_modules" "$source/web/node_modules" --bind "$source/web/tsconfig.tsbuildinfo" "$source/web/tsconfig.tsbuildinfo" --dev /dev --proc /proc -- "$@"
