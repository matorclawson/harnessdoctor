#!/bin/sh
# Prove the server upgrade on macOS and Linux, without root or a service manager:
#   sh tests/upgrade-rollback.sh PREVIOUS.zip CANDIDATE.zip
# Covers: upgrade with data present, "already serving", a failed health check
# that rolls back, and a collector staying paired. Each zip is a packaged release.
set -eu
[ $# = 2 ] && [ -f "$1" ] && [ -f "$2" ] || { echo 'usage: upgrade-rollback.sh PREVIOUS.zip CANDIDATE.zip' >&2; exit 2; }
previous=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
candidate=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
work=$(mktemp -d)
port=$((20000 + $$ % 20000))
url=http://127.0.0.1:$port
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$@"; }; else sum() { shasum -a 256 "$@"; }; fi
fail() { echo "FAIL: $*" >&2; tail -n 20 "$work"/*.log >&2 2>/dev/null || true; exit 1; }
stop_all() { [ ! -f "$work/pid" ] || kill "$(cat "$work/pid")" 2>/dev/null || true; rm -rf "$work"; }
trap stop_all EXIT

mkdir -p "$work/base/releases" "$work/data" "$work/config" "$work/collector" "$work/home"
od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$work/config/owner.key"
chmod 0600 "$work/config/owner.key"
cat >"$work/service" <<SERVICE
#!/bin/sh
if [ "\$1" = start ]; then
 "$work/base/current/run" server -data "$work/data" -owner-secret-file "$work/config/owner.key" -listen 127.0.0.1:$port >>"$work/server.log" 2>&1 &
 echo \$! >"$work/pid"
else
 [ ! -f "$work/pid" ] || { kill "\$(cat "$work/pid")" 2>/dev/null || true; i=0; while kill -0 "\$(cat "$work/pid")" 2>/dev/null && [ \$i -lt 100 ]; do sleep 0.1; i=\$((i+1)); done; rm -f "$work/pid"; }
fi
SERVICE
chmod +x "$work/service"
export HARNESSDOCTOR_BASE="$work/base" HARNESSDOCTOR_DATA="$work/data" HARNESSDOCTOR_CONFIG="$work/config" HARNESSDOCTOR_HEALTH="$url" HARNESSDOCTOR_SERVICE_CMD="$work/service"

unzip -q "$previous" -d "$work/old"
old=$("$work/old/harnessdoctor/run" discover | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')
cp -R "$work/old/harnessdoctor" "$work/base/releases/$old"
ln -s "releases/$old" "$work/base/current"
"$work/service" start
wait_for() { i=0; until "$@" >/dev/null 2>&1; do i=$((i+1)); [ $i -lt 100 ] || fail "timed out: $*"; sleep 0.2; done; }
wait_for curl -s "$url/api/health"

jar=$work/jar
code_of() { sed -n 's/.*<strong><code>\([^<]*\)<.*/\1/p'; }
# handshake LOG COMMAND...: run a CLI, play the browser, and finish.
handshake() {
 log=$1; shift
 rm -f "$work/in"; mkfifo "$work/in"
 "$@" <"$work/in" >"$log" 2>&1 &
 cli=$!
 exec 3>"$work/in"
 wait_for grep -q 'Code from your CLI: ' "$log"
 a=$(sed -n 's/.*Code from your CLI: \([0-9A-Z-]*\).*/\1/p' "$log" | head -n 1)
 csrf=$(curl -s -c "$jar" -b "$jar" "$url/login" | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p' | head -n 1)
 curl -s -c "$jar" -b "$jar" --data-urlencode "csrf=$csrf" --data-urlencode "code=$a" -o /dev/null "$url/login"
 b=$(curl -s -c "$jar" -b "$jar" "$url/login/confirm" | code_of | head -n 1)
 [ -n "$b" ] || fail 'no browser code'
 echo "$b" >&3
 exec 3>&-
 wait $cli || fail "CLI failed: $*"
 curl -s -c "$jar" -b "$jar" -o /dev/null "$url/login/confirm"
}
echo '1. claim, then pair a collector' >&2
handshake "$work/claim.log" "$work/base/current/run" login --recovery-key-file "$work/config/owner.key" "$url"
handshake "$work/pair.log" env HARNESSDOCTOR_CONFIG_DIR="$work/collector" "$work/base/current/run" collector pair "$url"
[ -f "$work/collector/collector.json" ] || fail 'collector not paired'
identity=$(sum "$work/collector/collector.json")

unzip -q "$candidate" -d "$work/new"
new=$("$work/new/harnessdoctor/run" discover | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')
name=$(basename "$candidate")
(cd "$(dirname "$candidate")" && sum "$name") >"$work/SHA256SUMS"
cp "$candidate" "$work/$name"
paired() { HARNESSDOCTOR_CONFIG_DIR="$work/collector" "$work/new/harnessdoctor/run" collector status | grep -Eq '^(paired|live|stale)$'; }
serving() { curl -s "$url/api/version" | grep -q "\"version\":\"$new\""; }

echo '2. upgrade with data present' >&2
sh "$work/new/harnessdoctor/upgrade.sh" "$work/$name" || fail 'upgrade failed'
serving || fail 'new version is not serving'
curl -s "$url/api/health" | grep -q '"owned":true' || fail 'claim lost'
paired || fail 'collector lost its pairing'
[ "$identity" = "$(sum "$work/collector/collector.json")" ] || fail 'collector profile changed'

echo '3. already serving' >&2
sh "$work/new/harnessdoctor/upgrade.sh" "$work/$name" | grep -q "Already serving $new" || fail 'no no-op message'

echo '4. a failed health check rolls back' >&2
broken=$work/broken
mkdir -p "$broken"
cp -R "$work/new/harnessdoctor" "$broken/harnessdoctor"
cat >"$broken/harnessdoctor/run" <<'BROKEN'
#!/bin/sh
[ "$1" = discover ] && { echo '{"version":"9.9.9"}'; exit 0; }
exit 1
BROKEN
(cd "$broken/harnessdoctor" && rm SHA256SUMS && find . -type f ! -name SHA256SUMS -exec sh -c 'if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi' sh {} + >SHA256SUMS)
(cd "$broken" && zip -q -r broken.zip harnessdoctor && sum broken.zip >SHA256SUMS)
if sh "$work/new/harnessdoctor/upgrade.sh" "$broken/broken.zip" 2>"$work/rollback.log"; then fail 'broken release was accepted'; fi
grep -q 'Rolled back' "$work/rollback.log" || fail 'rollback not announced'
wait_for serving
paired || fail 'collector lost its pairing after rollback'
[ "$(basename "$(readlink "$work/base/current")")" = "$new" ] || fail 'current points elsewhere'
echo "PASS $(uname -s): $old to $new, no-op, rollback, collector stayed paired"
