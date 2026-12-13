#!/bin/sh
# Protect a committed source snapshot while allowing its generated outputs.
# Run one build command, not a per-test guard: macOS sandboxes cannot nest.
set -eu
root=${ZEO_ROOT:-}
source=${HD_GATE_SOURCE:-}
[ "$#" -gt 0 ] && [ -d "$source" ] || { echo 'Missing snapshot or command.' >&2; exit 2; }
source=$(cd "$source" && pwd -P)
case "$(uname -s):$root:$source" in
 Darwin:/Users/Shared/zeo:/Users/Shared/zeo/tmp/*|Darwin:/Volumes/ZeoWorkCS/zeo:/Volumes/ZeoWorkCS/zeo/tmp/*) ;;
 Linux:/srv/zeo:/srv/zeo/tmp/*) ;;
 Linux:/srv/zeo-gates:/srv/zeo-gates/tmp/*) [ ! -d /srv/zeo ] || exit 2 ;;
 *) echo 'Snapshot is not in this host ZEO_ROOT/tmp.' >&2; exit 2;;
esac
[ -d "$source/web" ] && [ ! -L "$source/web" ] || exit 2
for output in bin web/out web/.next web/node_modules; do
 [ -d "$source/$output" ] && [ ! -L "$source/$output" ] || { echo 'Missing build output directory.' >&2; exit 2; }
done
if [ "$(uname -s)" = Darwin ]; then
 [ -x /usr/bin/sandbox-exec ] || exit 2
 profile="(version 1)(allow default)(deny file-write* (require-all (require-not (subpath \"$root/tmp\")) (require-not (subpath \"$root/jobs\")) (require-not (literal \"/dev/null\")) (require-not (regex #\"^/dev/(ptmx|ttys[0-9]+)$\"))))(deny file-write* (require-all (subpath \"$source\") (require-not (subpath \"$source/bin\")) (require-not (subpath \"$source/web/out\")) (require-not (subpath \"$source/web/.next\")) (require-not (subpath \"$source/web/node_modules\")) (require-not (literal \"$source/web/tsconfig.tsbuildinfo\"))))"
 exec /usr/bin/sandbox-exec -p "$profile" "$@"
fi
command -v bwrap >/dev/null 2>&1 || exit 2
exec bwrap --die-with-parent --ro-bind / / --bind "$root/tmp" "$root/tmp" --bind "$root/jobs" "$root/jobs" --ro-bind "$source" "$source" --bind "$source/bin" "$source/bin" --bind "$source/web/out" "$source/web/out" --bind "$source/web/.next" "$source/web/.next" --bind "$source/web/node_modules" "$source/web/node_modules" --dev /dev --proc /proc -- "$@"
