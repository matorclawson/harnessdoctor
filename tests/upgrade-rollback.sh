#!/bin/sh
# Prove the server upgrade on macOS and Linux, without root:
#   sh tests/upgrade-rollback.sh PREVIOUS.zip CANDIDATE.zip
# Uses the documented explicit-base settings file and a real launchd plist or
# systemd unit under a temporary prefix; a script stands in for the service
# manager. Covers: refusal of unsafe settings, a failed link switch, a failed
# metadata write, an upgrade with data present, the installed helper for the
# next run, "already serving", a failed health check that rolls back, and a
# collector staying paired. It also installs the previous release's full "run"
# launcher in a temporary HOME, pairs a collector with it, leaves it running,
# installs the new CLI from the upgraded server and checks that the pairing and
# inventory survive. On macOS, when PREVIOUS.zip keeps its profile in ~/.config
# (0.5.x and earlier) it also checks that the profile moved, that a conflicting
# second copy stops the install and that the old directory became a link; a
# release that already keeps it in Library/Application Support has nothing to
# move, and the test says so on stderr. PREVIOUS.zip must be a release that has
# the full "run" launcher (0.4.3 or later). Real root and service managers are
# not covered.
set -eu
umask 022
for tool in curl unzip zip tmux; do command -v "$tool" >/dev/null 2>&1 || { echo "upgrade-rollback.sh needs $tool" >&2; exit 2; }; done
[ $# = 2 ] && [ -f "$1" ] && [ -f "$2" ] || { echo 'usage: upgrade-rollback.sh PREVIOUS.zip CANDIDATE.zip' >&2; exit 2; }
previous=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
candidate=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
work=$(mktemp -d)
port=$((20000 + $$ % 20000))
url=http://127.0.0.1:$port
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$@"; }; else sum() { shasum -a 256 "$@"; }; fi
fail() { echo "FAIL: $*" >&2; tail -n 20 "$work"/*.log >&2 2>/dev/null || true; exit 1; }
running=
# tmux sockets need a short path.
sockets=$(mktemp -d /tmp/hdt.XXXXXX)
stop_all() { [ -z "$running" ] || kill -CONT "$running" 2>/dev/null || true; [ -z "$running" ] || kill "$running" 2>/dev/null || true; env TMUX_TMPDIR="$sockets" TMUX= tmux kill-server 2>/dev/null || true; [ ! -f "$work/pid" ] || kill "$(cat "$work/pid")" 2>/dev/null || true; rm -rf "$work" "$sockets"; }
trap stop_all EXIT

work=$(cd "$work" && pwd -P)
mkdir -p "$work/base/releases" "$work/data" "$work/config" "$work/collector" "$work/etc" "$work/units" "$work/home"
chmod 0755 "$work/base" "$work/base/releases"
# A second person's account: its own HOME and tmux directory, no other settings.
# tmux runs session commands through SHELL, or the account's own shell; a
# service account's is often /usr/bin/false, which ends the session at once.
cat >"$work/full" <<FULL
#!/bin/sh
exec env HOME="$work/home" SHELL=/bin/sh TMUX_TMPDIR="$sockets" XDG_CONFIG_HOME= XDG_DATA_HOME= HARNESSDOCTOR_CONFIG_DIR= HARNESSDOCTOR_DATA_DIR= HARNESSDOCTOR_BIN_DIR= HARNESSDOCTOR_NO_PATH_PROMPT=1 TMUX= TMUX_PANE= "\$@"
FULL
chmod 0755 "$work/full"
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
chmod 0755 "$work/service"
if [ "$(uname -s)" = Darwin ]; then
 unit=$work/units/ac.zeo.harnessdoctor.server.plist
 printf '<?xml version="1.0" encoding="UTF-8"?>\n<plist version="1.0"><dict><key>Label</key><string>ac.zeo.harnessdoctor.server</string><key>ProgramArguments</key><array><string>%s</string><string>server</string></array></dict></plist>\n' "$work/base/current/run" >"$unit"
 plutil -lint "$unit" >/dev/null
else
 unit=$work/units/harnessdoctor.service
 printf '[Service]\nExecStart=%s server\n' "$work/base/current/run" >"$unit"
fi
cat >"$work/etc/upgrade.env" <<SETTINGS
HARNESSDOCTOR_BASE="$work/base"
HARNESSDOCTOR_DATA="$work/data"
HARNESSDOCTOR_CONFIG="$work/config"
HARNESSDOCTOR_HEALTH="$url"
HARNESSDOCTOR_SERVICE_CMD="$work/service"
HARNESSDOCTOR_UNIT="$unit"
SETTINGS
chmod 0600 "$work/etc/upgrade.env"
export HARNESSDOCTOR_TEST_PREFIX="$work"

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
 # A CLI that finishes the collector waits for the browser page, so the page
 # is fetched while it runs, not after it has ended.
 i=0
 while kill -0 "$cli" 2>/dev/null; do
  i=$((i+1))
  [ $i -le 300 ] || { kill "$cli" 2>/dev/null || true; wait "$cli" 2>/dev/null || true; fail "CLI did not finish: $*"; }
  curl -s --max-time 5 -c "$jar" -b "$jar" -o /dev/null "$url/login/confirm" || true
  sleep 0.3
 done
 # Finishing the collector also starts a background service, which a job with
 # no login session cannot do. The handshake is done; service managers are not
 # covered here, and the test runs its own collector below.
 if ! wait $cli; then
  case "$*" in
   *"collector pair"*) grep -q 'could not start the background service' "$log" || fail "CLI failed: $*";;
   *) fail "CLI failed: $*";;
  esac
 fi
 curl -s --max-time 5 -c "$jar" -b "$jar" -o /dev/null "$url/login/confirm" || true
}
echo '1. claim, then pair a collector' >&2
handshake "$work/claim.log" "$work/base/current/run" login --recovery-key-file "$work/config/owner.key" "$url"
handshake "$work/pair.log" "$work/full" env HARNESSDOCTOR_CONFIG_DIR="$work/collector" "$work/base/current/run" collector pair "$url"
[ -f "$work/collector/collector.json" ] || fail 'collector not paired'
identity=$(sum "$work/collector/collector.json")

echo '1b. pair a collector with the full launcher and leave it running' >&2
"$work/full" sh "$work/old/harnessdoctor/install" >"$work/install.log" 2>&1 || fail 'full install failed'
launcher=$work/home/.local/bin/harnessdoctor
old_run=$(readlink "$launcher")
old_config=$work/home/.config/harnessdoctor
handshake "$work/full.log" "$work/full" "$launcher" collector pair "$url"
# Releases before the one that moved profiles keep them in ~/.config on macOS and
# are moved by the install below; later ones already use the user config directory.
legacy=1
if [ ! -f "$old_config/collector.json" ] && [ -f "$work/home/Library/Application Support/harnessdoctor/collector.json" ]; then
 old_config="$work/home/Library/Application Support/harnessdoctor"
 legacy=0
fi
[ -f "$old_config/collector.json" ] || fail 'the full launcher did not keep its profile where expected'
if [ "$(uname -s)" = Darwin ]; then
 if [ $legacy = 1 ]; then echo '1b. previous release keeps its profile in ~/.config: the move, the conflict and the link are checked' >&2
 else echo '1b. previous release already keeps its profile in Library/Application Support: no move to check' >&2; fi
fi
printf '{"sessions":[{"id":"full-one","host":"full-host","cli":"Codex","pane":"%%999"}],"staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120}\n' >"$old_config/sessions.json"
chmod 0600 "$old_config/sessions.json"
full_identity=$(sum <"$old_config/collector.json")
full_inventory=$(sum <"$old_config/sessions.json")
"$work/full" "$launcher" collector --config "$old_config/sessions.json" >"$work/running.log" 2>&1 &
running=$!

unzip -q "$candidate" -d "$work/new"
new=$("$work/new/harnessdoctor/run" discover | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')
name=$(basename "$candidate")
(cd "$(dirname "$candidate")" && sum "$name") >"$work/SHA256SUMS"
cp "$candidate" "$work/$name"
paired() { HARNESSDOCTOR_CONFIG_DIR="$work/collector" "$work/new/harnessdoctor/run" collector status | grep -Eq '^(paired|live|stale)$'; }
serving() { curl -s "$url/api/version" | grep -q "\"version\":\"$new\""; }

upgrade=$work/new/harnessdoctor/upgrade.sh
serving_old() { curl -s "$url/api/health" | grep -q '"owned":true' && [ "$(basename "$(readlink "$work/base/current")")" = "$old" ]; }

echo '1c. the pairing record is read without following links' >&2
counter=$work/new/harnessdoctor/run
probe=$work/probe
mkdir -p "$probe/live"
printf '{"Devices":{"a":{"Status":"approved"}}}' >"$probe/live/collectors.json"
[ "$("$counter" count-pairings "$probe")" = 1 ] || fail 'count of a good record'
refused() { if "$counter" count-pairings "$probe" >"$work/count.out" 2>"$work/count.log"; then fail "accepted $1"; fi; [ ! -s "$work/count.out" ] || fail "printed a count for $1"; }
rm "$probe/live/collectors.json"
if [ "$(uname -s)" = Darwin ]; then ln -s /etc/master.passwd "$probe/live/collectors.json"; else ln -s /etc/shadow "$probe/live/collectors.json"; fi
refused 'a link to a root-only file'
rm "$probe/live/collectors.json"
mkfifo "$probe/live/collectors.json"
refused 'a FIFO'
rm "$probe/live/collectors.json"
dd if=/dev/zero of="$probe/live/collectors.json" bs=1048576 count=17 2>/dev/null
refused 'an oversized record'

echo '1d. an unreadable pairing record is refused while the service still runs' >&2
# A restart would read the same record, so nothing may be stopped for it.
record=$work/data/live/collectors.json
kill -STOP "$running"
sleep 1
serving_pid=$(cat "$work/pid")
mv "$record" "$work/data/live/collectors.saved"
printf '{"Devices":{}}' >"$work/data/live/collectors.elsewhere"
ln -s collectors.elsewhere "$record"
# A copy of the new version kept from an earlier switch must survive the refusal.
mkdir "$work/base/releases/$new"
echo kept >"$work/base/releases/$new/marker"
refusal=0
sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" >"$work/linked.out" 2>"$work/linked.log" || refusal=$?
cat "$work/linked.log" >&2
curl -s "$url/api/health" >&2; echo >&2
rm "$record" "$work/data/live/collectors.elsewhere"
mv "$work/data/live/collectors.saved" "$record"
kill -CONT "$running"
[ "$refusal" != 0 ] || fail 'a linked pairing record was accepted'
grep -q 'The pairing record is not a readable regular file. Nothing changed' "$work/linked.log" || fail 'not refused before the service stopped'
grep -q 'ROLLBACK' "$work/linked.log" && fail 'a rollback was attempted'
[ "$(cat "$work/pid")" = "$serving_pid" ] || fail 'the running service was restarted'
serving_old || fail 'a refusal changed something'
[ "$(cat "$work/base/releases/$new/marker" 2>/dev/null)" = kept ] || fail 'the kept copy of the new version was replaced or removed'
[ -z "$(find "$work/base/releases" -maxdepth 1 -name '.check.*')" ] || fail 'the copy used for the check was left behind'
rm -rf "$work/base/releases/$new"

echo '1e. a second upgrade is refused while one holds the lock' >&2
mkdir "$work/base/upgrade.lock"
if sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" 2>"$work/locked.log"; then fail 'upgraded past the lock directory'; fi
grep -q 'Another upgrade holds' "$work/locked.log" || fail 'no refusal for the lock directory'
rmdir "$work/base/upgrade.lock"
if [ "$(uname -s)" != Darwin ]; then
 # The open-file lock alone refuses, and is gone with its holder.
 # The holder waits for the lock: one of the probes below can hold it for the
 # moment in which a holder that does not wait would give up.
 flock "$work/base/upgrade.flock" sleep 60 &
 holder=$!
 i=0; while flock -n "$work/base/upgrade.flock" true 2>/dev/null; do i=$((i+1)); [ $i -lt 100 ] || fail 'the lock was not taken'; sleep 0.1; done
 if sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" 2>"$work/flocked.log"; then fail 'upgraded past a held lock'; fi
 grep -q 'upgrade.flock' "$work/flocked.log" || fail 'no refusal for the held lock'
 [ ! -e "$work/base/upgrade.lock" ] || fail 'a refused run left the lock directory'
 pkill -P "$holder" 2>/dev/null || true; kill "$holder" 2>/dev/null || true; wait "$holder" 2>/dev/null || true
fi
serving_old || fail 'a refusal changed something'

if [ "$(uname -s)" != Darwin ]; then
 echo '1f. an older installed command cannot be started while this one runs' >&2
 older=$work/bin/harnessdoctor-upgrade
 mkdir -p "$work/bin"
 printf '#!/bin/sh\nexit 0\n' >"$older"
 chmod 0755 "$older"
 cp "$work/service" "$work/service.saved"
 { echo '#!/bin/sh'; echo "[ ! -x \"$older\" ] || echo \"\$1\" >>\"$work/older.enabled\""; sed 1d "$work/service.saved"; } >"$work/service"
 if HARNESSDOCTOR_TEST_FAIL=switch sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" 2>"$work/older.log"; then fail 'injected switch failure ignored'; fi
 cp "$work/service.saved" "$work/service"
 [ ! -e "$work/older.enabled" ] || fail 'the older command was enabled during the upgrade'
 [ -x "$older" ] || fail 'the older command was not enabled again'
 rm "$older"
 wait_for serving_old
fi

echo '2. unsafe settings are refused' >&2
chmod 0620 "$work/etc/upgrade.env"
if sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" 2>"$work/unsafe.log"; then fail 'group-writable settings accepted'; fi
grep -q 'Refusing' "$work/unsafe.log" || fail 'no refusal message'
chmod 0600 "$work/etc/upgrade.env"
chmod 0775 "$work/base"
if sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" 2>"$work/unsafe-base.log"; then fail 'group-writable base accepted'; fi
grep -q 'Refusing' "$work/unsafe-base.log" || fail 'no refusal for the base directory'
chmod 0755 "$work/base"

mkdir -p "$work/base/backups"
chmod 0777 "$work/base/backups"
if sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" 2>"$work/unsafe-backups.log"; then fail 'writable backup directory accepted'; fi
grep -q 'Refusing' "$work/unsafe-backups.log" || fail 'no refusal for the backup directory'
chmod 0700 "$work/base/backups"
serving_old || fail 'a refusal changed something'

echo '3. a failed link switch restarts the previous release' >&2
if HARNESSDOCTOR_TEST_FAIL=switch sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" 2>"$work/switch.log"; then fail 'injected switch failure ignored'; fi
grep -q "Rolled back to $old" "$work/switch.log" || fail 'switch failure not rolled back'
wait_for serving_old
paired || fail 'collector lost its pairing after a failed switch'

echo '4. upgrade with data present, with a failing metadata write' >&2
# A directory where the record file belongs makes the write itself fail.
rm -f "$work/base/state/upgrade.json"
mkdir -p "$work/base/state/upgrade.json"
sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" >"$work/upgrade.log" 2>"$work/record.log" || fail 'upgrade failed'
grep -q '2 approved device pairings' "$work/upgrade.log" || fail 'pairings not counted'
grep -q 'record could not be written' "$work/record.log" || fail 'metadata failure not reported'
rmdir "$work/base/state/upgrade.json"
serving || fail 'new version is not serving'
curl -s "$url/api/health" | grep -q '"owned":true' || fail 'claim lost'
paired || fail 'collector lost its pairing'
[ "$identity" = "$(sum "$work/collector/collector.json")" ] || fail 'collector profile changed'
next=$work/bin/harnessdoctor-upgrade
[ -x "$next" ] || fail 'the command for the next upgrade was not installed'

echo '4. the setup command prints no link outside a terminal' >&2
if sh "$next" setup >"$work/setup.log" 2>&1; then fail 'setup wrote a link to a file'; fi
grep -q 'only in a terminal' "$work/setup.log" || fail 'setup did not reach the release'
grep -q "running as uid $(id -u))" "$work/setup.log" || fail 'setup did not run as the owner of the data'
grep -q '/setup#' "$work/setup.log" && fail 'a link reached the log'

echo '4a. a missing or broken upgrade command is repaired' >&2
echo broken >"$next"
sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" | grep -q 'Repaired' || fail 'broken helper not repaired'
rm -f "$next"
sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" | grep -q 'Repaired' || fail 'missing helper not repaired'
[ -x "$next" ] && cmp -s "$next" "$work/base/current/upgrade.sh" || fail 'helper still wrong'

echo '4a2. the same version, not serving, is not success' >&2
"$work/service" stop
rm -f "$next"
if sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" >"$work/offline.out" 2>"$work/offline.log"; then fail 'an offline release reported success'; fi
grep -q 'NOT serving' "$work/offline.log" || fail 'no recovery instructions'
grep -q 'Already serving' "$work/offline.out" && fail 'claimed to be serving'
[ ! -e "$next" ] || fail 'changed something while offline'
"$work/service" start
wait_for serving
sh "$upgrade" --allow-unsigned-bootstrap "$work/$name" | grep -q 'Repaired' || fail 'did not repair once serving'

echo '4b. install the new CLI over the full launcher, with its collector running' >&2
if [ "$(uname -s)" = Darwin ] && [ $legacy = 1 ]; then
 # Two copies of the inventory block the install before the launcher changes.
 conflict="$work/home/Library/Application Support/harnessdoctor"
 mkdir -p "$conflict"
 cp "$old_config/sessions.json" "$conflict/sessions.json"
 before_link=$(readlink "$launcher")
 if "$work/full" sh -c "curl -fsS '$url/install.sh' | sh -s -- '$url'" >"$work/conflict.log" 2>&1; then fail 'a conflicting install succeeded'; fi
 grep -q 'nothing was moved or replaced' "$work/conflict.log" || fail 'no resolution steps'
 [ "$(readlink "$launcher")" = "$before_link" ] && [ ! -L "$old_config" ] || fail 'a conflict still changed the installation'
 rm -rf "$conflict"
fi
"$work/full" sh -c "curl -fsS '$url/install.sh' | sh -s -- '$url'" >"$work/cli.log" 2>&1 || fail 'install from the server failed'
if [ "$(uname -s)" = Darwin ] && [ $legacy = 1 ]; then
 new_config="$work/home/Library/Application Support/harnessdoctor"
 [ -L "$old_config" ] || fail 'the profile was not moved'
else
 new_config=$old_config
fi
[ -f "$new_config/collector.json" ] && [ "$(sum <"$new_config/collector.json")" = "$full_identity" ] || fail 'full-launcher pairing lost'
[ -f "$new_config/sessions.json" ] && [ "$(sum <"$new_config/sessions.json")" = "$full_inventory" ] || fail 'full-launcher inventory lost'
[ "$(uname -s)" != Darwin ] || [ $legacy = 0 ] || [ -L "$old_config" ] || fail 'the old config directory is not a link'
case "$(readlink "$launcher")" in */collector) ;; *) fail 'the launcher was not replaced';; esac
kill -0 "$running" 2>/dev/null || fail 'the running collector stopped during the move'
live() { "$work/full" "$launcher" collector status | grep -qx live; }
wait_for live
kill "$running" 2>/dev/null || true
wait "$running" 2>/dev/null || true
running=

echo '4c. a registration through the old launcher reaches the new collector' >&2
mkdir -p "$work/oldbin"
ln -s "$old_run" "$work/oldbin/harnessdoctor"
"$work/full" tmux new-session -d -s old 'sleep 600'
pane=$("$work/full" tmux list-panes -a -F '#{pane_id}' | head -n 1)
"$work/full" "$work/oldbin/harnessdoctor" register --harness codex --pane "$pane" --id from-old --host full-host >"$work/register.log" 2>&1 || fail 'old launcher could not register'
grep -q 'from-old' "$new_config/sessions.json" || fail 'the old launcher wrote a separate inventory'
"$work/full" "$launcher" collector >"$work/newcollector.log" 2>&1 &
running=$!
handshake "$work/relogin.log" "$work/base/current/run" login --recovery-key-file "$work/config/owner.key" "$url"
wait_for sh -c "curl -s -b '$jar' '$url/api/sessions' | grep -q from-old"
kill "$running" 2>/dev/null || true
running=

echo '5. the installed command: already serving' >&2
"$next" --allow-unsigned-bootstrap "$work/$name" | grep -q "Already serving $new" || fail 'no no-op message'

echo '6. the installed command: a failed health check rolls back' >&2
broken=$work/broken
export REAL_RELEASE="$work/new/harnessdoctor"
mkdir -p "$broken"
cp -R "$work/new/harnessdoctor" "$broken/harnessdoctor"
cat >"$broken/harnessdoctor/run" <<'BROKEN'
#!/bin/sh
[ "$1" = discover ] && { echo '{"version":"9.9.9","count_pairings":true}'; exit 0; }
[ "$1" = count-pairings ] && exec "$REAL_RELEASE/run" "$@"
exit 1
BROKEN
(cd "$broken/harnessdoctor" && rm SHA256SUMS && find . -type f ! -name SHA256SUMS -exec sh -c 'if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi' sh {} + >SHA256SUMS)
(cd "$broken" && zip -q -r broken.zip harnessdoctor && sum broken.zip >SHA256SUMS)
# A recovery that cannot restore the link stops, deletes nothing and says how to finish.
if HARNESSDOCTOR_TEST_FAIL=recover-switch "$next" --allow-unsigned-bootstrap "$broken/broken.zip" 2>"$work/stuck.log"; then fail 'broken release was accepted'; fi
grep -q 'ROLLBACK FAILED' "$work/stuck.log" || fail 'failed recovery not announced'
grep -q 'Rolled back' "$work/stuck.log" && fail 'a failed recovery claimed success'
[ -d "$work/base/releases/9.9.9" ] && [ "$(readlink "$work/base/current")" = releases/9.9.9 ] || fail 'failed recovery deleted the release in use'
# The same package again must not call that success.
if "$next" --allow-unsigned-bootstrap "$broken/broken.zip" >"$work/again.out" 2>"$work/again.log"; then fail 'a rerun after failed recovery reported success'; fi
grep -q 'Already serving' "$work/again.out" && fail 'claimed to be serving after a failed recovery'
grep -q 'NOT serving' "$work/again.log" || fail 'no instructions on rerun'
# Finish by hand, as it said. The new release never served, so the data is intact.
"$work/service" stop
ln -sfn "releases/$new" "$work/base/current"
"$work/service" start
wait_for serving

if "$next" --allow-unsigned-bootstrap "$broken/broken.zip" 2>"$work/rollback.log"; then fail 'broken release was accepted'; fi
grep -q 'Rolled back' "$work/rollback.log" || fail 'rollback not announced'
wait_for serving
grep -q '"rolledBack":true' "$work/base/state/upgrade.json" || fail 'rollback not recorded'
paired || fail 'collector lost its pairing after rollback'
[ "$(basename "$(readlink "$work/base/current")")" = "$new" ] || fail 'current points elsewhere'
echo "PASS $(uname -s): $old to $new; refusal, failed switch, failed record, helper, no-op, rollback; collector stayed paired; full-launcher profile and inventory survived; helper repair and failed recovery"
