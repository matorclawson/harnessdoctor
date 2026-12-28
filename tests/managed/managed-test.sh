#!/bin/bash
set -euo pipefail
umask 077
cd "$1"
stage=$(pwd -P)
test "$(id -u)" = 0
os=$(uname -s)
case "$os:$(uname -m)" in Darwin:arm64|Linux:aarch64) ;; *) exit 74;; esac
# host guard
# On macOS, only on the machine named in HOST, which its operator writes. Both
# names must be read and HOST must not be empty.
if [[ "$os" = Darwin ]]; then
  here=$(hostname -s) && allowed=$(cat HOST) && [[ -n "$allowed" && "$here" = "$allowed" ]] || exit 74
fi
# end of host guard
test "$os" = Darwin || { test "$(cat /proc/1/comm)" = systemd; test "$(ls /sys/class/net)" = lo; }
for f in curl unzip python3; do command -v "$f" >/dev/null; done
sum(){ if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
sum -c PREVIOUS.sha256
sum -c CANDIDATE.sha256
sum -c JOB.sha256
for target in /etc/harnessdoctor /usr/local/bin/harnessdoctor-upgrade; do test ! -e "$target" && test ! -L "$target"; done
test -d /usr/local/bin && test ! -L /usr/local/bin
label=ac.zeo.harnessdoctor.gate-6714
if [[ "$os" = Darwin ]]; then
  launchctl print "system/$label" >/dev/null 2>&1 && exit 74
  unit=/Library/LaunchDaemons/$label.plist
  stop(){ launchctl bootout "system/$label"; }
  start(){ launchctl bootstrap system "$unit"; }
  pid(){ launchctl print "system/$label" | awk '/^[[:space:]]*pid =/{print $3}'; }
else
  label=harnessdoctor-gate-6714.service
  unit=/etc/systemd/system/$label
  stop(){ systemctl stop "$label"; }
  start(){ systemctl start "$label"; }
  pid(){ systemctl show -p MainPID --value "$label"; }
fi
test ! -e "$unit" && test ! -L "$unit"
work=$(mktemp -d /opt/harnessdoctor-managed-6714.XXXXXXXX)
work=$(cd "$work"; pwd -P)
unit_made=0 config_made=0
cleanup() {
  local rc=$? fault=0
  trap - EXIT
  if ((unit_made)); then
    if ((rc)) && [[ -s "$work/service.stderr" ]]; then tail -12 "$work/service.stderr" >&2; fi
    if ((rc)) && [[ -n "${url:-}" ]]; then
      for path in /api/health /api/version; do
        printf '%s ' "$path"
        curl -s --max-time 2 -o /dev/null -w 'http=%{response_code}\n' "$url$path" || true
      done
    fi
    stop >/dev/null 2>&1 || true
    p=$(pid 2>/dev/null || true)
    if [[ -n "$p" && "$p" != 0 ]]; then fault=1; fi
    rm -f "$unit" || fault=1
    if [[ "$os" = Linux ]]; then systemctl daemon-reload || fault=1; fi
  fi
  if ((config_made)); then
    rm -f /etc/harnessdoctor/upgrade.env /usr/local/bin/harnessdoctor-upgrade || fault=1
    rmdir /etc/harnessdoctor || fault=1
  fi
  if ((fault==0)); then find "$work" -xdev -depth -delete || fault=1; fi
  printf 'cleanup_exit=%s original_exit=%s\n' "$fault" "$rc"
  if ((fault)); then exit 91; fi
  exit "$rc"
}
trap cleanup EXIT
port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
test "$port" != 8812
url=http://127.0.0.1:$port
base=$work/base
mkdir -p "$base/releases" "$work/data" "$work/config" "$work/client" "$work/collector"
chmod 0755 "$work" "$base" "$base/releases"
printf '%s\n' '{"sessions":[],"staleSeconds":300,"contextFraction":0.85,"loopSamples":6,"alertSeconds":120}' > "$work/config/sessions.json"
chown nobody "$work/data" "$work/config" "$work/config/sessions.json"
: > "$work/service.stderr"
chown nobody "$work/service.stderr"
python3 -c 'import secrets; print(secrets.token_hex(32))' > "$work/config/owner.key"
chown nobody "$work/config/owner.key"
unzip -q harnessdoctor-0.4.3-rc.1.zip -d "$work/old"
unzip -q harnessdoctor-0.4.4-hotfix.1.zip -d "$work/new"
(cd "$work/old/harnessdoctor"; sum -c SHA256SUMS >/dev/null)
(cd "$work/new/harnessdoctor"; sum -c SHA256SUMS >/dev/null)
old=$("$work/old/harnessdoctor/run" discover | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])')
[[ "$old" = 0.4.3 || "$old" = 0.4.3-rc.1 ]]
new=0.4.4-hotfix.1
chmod -R a+rX,go-w "$work/old/harnessdoctor"
mv "$work/old/harnessdoctor" "$base/releases/$old"
ln -s "releases/$old" "$base/current"
mkdir -m 0755 /etc/harnessdoctor
config_made=1
cat > /etc/harnessdoctor/upgrade.env <<SETTINGS
HARNESSDOCTOR_BASE="$base"
HARNESSDOCTOR_DATA="$work/data"
HARNESSDOCTOR_CONFIG="$work/config"
HARNESSDOCTOR_HEALTH="$url"
HARNESSDOCTOR_SERVICE="$label"
HARNESSDOCTOR_UNIT="$unit"
SETTINGS
chmod 0600 /etc/harnessdoctor/upgrade.env
unit_made=1
if [[ "$os" = Darwin ]]; then
  cat > "$unit" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>$label</string>
<key>UserName</key><string>nobody</string>
<key>RunAtLoad</key><true/>
<key>StandardErrorPath</key><string>$work/service.stderr</string>
<key>EnvironmentVariables</key><dict><key>HOME</key><string>$work/data</string><key>LANG</key><string>en_US.UTF-8</string></dict>
<key>ProgramArguments</key><array><string>$base/current/run</string><string>server</string><string>-config</string><string>$work/config/sessions.json</string><string>-data</string><string>$work/data</string><string>-owner-secret-file</string><string>$work/config/owner.key</string><string>-listen</string><string>127.0.0.1:$port</string></array>
</dict></plist>
PLIST
  chmod 0644 "$unit"
  plutil -lint "$unit"
else
  cat > "$unit" <<UNIT
[Service]
User=nobody
Environment=HOME=$work/data
ExecStart=$base/current/run server -config $work/config/sessions.json -data $work/data -owner-secret-file $work/config/owner.key -listen 127.0.0.1:$port
UNIT
  chmod 0644 "$unit"
  systemctl daemon-reload
fi
start
export HOME="$work/client"
unset HARNESSDOCTOR_TEST_PREFIX HARNESSDOCTOR_TEST_FAIL
fail(){ printf 'FAIL %s\n' "$*" >&2; exit 1; }
wait_for(){ local i; for i in {1..60}; do if "$@" >/dev/null 2>&1; then return; fi; sleep 0.25; done; fail "timeout: $1"; }
version(){ curl -sS --max-time 2 "$url/api/version" | grep -Fq "\"version\":\"$1\""; }
claimed(){ curl -sS --max-time 2 "$url/api/health" | grep -Fq '"owned":true'; }
healthy(){ curl -sS --max-time 2 "$url/api/health" | grep -Eq '"owned":(false|true)'; }
wait_for healthy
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
 [ -n "$b" ] || { keep_log "$log"; fail 'no browser code'; }
 echo "$b" >&3
 exec 3>&-
 # Play the browser while the CLI waits: collector pair does not exit until
 # the browser has revisited this page.
 while kill -0 $cli 2>/dev/null; do
  curl -s -c "$jar" -b "$jar" -o /dev/null "$url/login/confirm" || :
  sleep 1
 done
 rc=0; wait $cli || rc=$?
 keep_log "$log"
 ((rc == 0)) || { cat "$stage/${log##*/}.redacted" >&2; fail "CLI failed ($rc): $*"; }
 curl -s -c "$jar" -b "$jar" -o /dev/null "$url/login/confirm"
}
# keep_log LOG: the CLI's output, stderr included, without codes or requests.
keep_log() {
 sed -E 's/[A-Z0-9]{4}(-[A-Z0-9]{4})+/[code]/g; s/request=[^ ]*/request=[redacted]/g' "$1" > "$stage/${1##*/}.redacted"
}
handshake "$work/claim.log" "$base/current/run" login --recovery-key-file "$work/config/owner.key" "$url"
handshake "$work/pair.log" env HARNESSDOCTOR_CONFIG_DIR="$work/collector" "$base/current/run" collector pair "$url"
identity=$(sum "$work/collector/collector.json")
assert_live(){
  if [[ "$1" = "$old" ]]; then wait_for healthy; else wait_for version "$1"; fi
  claimed
  test "$(sum "$work/collector/collector.json")" = "$identity"
  if [[ "$1" != "$old" ]]; then HARNESSDOCTOR_CONFIG_DIR="$work/collector" "$base/current/run" collector status | grep -Eq '^(paired|live|stale)$'; fi
  test "$(readlink "$base/current")" = "releases/$1"
  manager_pid=$(pid)
  [[ "$manager_pid" =~ ^[1-9][0-9]*$ ]]
  kill -0 "$manager_pid"
  test "$(ps -o user= -p "$manager_pid" | tr -d ' ')" = nobody
  printf 'version=%s pid=%s principal=nobody link=%s\n' "$1" "$manager_pid" "$(readlink "$base/current")"
}
assert_live "$old"
cp CANDIDATE.sha256 "$work/harnessdoctor-0.4.4-hotfix.1-SHA256SUMS"
cp harnessdoctor-0.4.4-hotfix.1.zip "$work/"
as_server_owner(){
  if command -v sudo >/dev/null 2>&1; then
    (cd /; sudo -n -u "#$(id -u nobody)" -- "$@")
  else
    (cd /; runuser -u nobody -- "$@")
  fi
}
test "$(as_server_owner id -u)" = "$(id -u nobody)"
chmod 0755 "$work/new"
chmod -R a+rX,go-w "$work/new/harnessdoctor"
pair_record=$work/data/live/collectors.json
test -f "$pair_record" && test ! -L "$pair_record"
test "$(as_server_owner "$work/new/harnessdoctor/run" count-pairings "$work/data")" = 1
printf '%s\n' 'PASS packaged pairing count is 1 as the service account'
saved_record=$work/data/live/collectors.fixture-original
inert_target=$work/data/live/collectors.fixture-inert
mv "$pair_record" "$saved_record"
install -m 0640 -o nobody /dev/null "$inert_target"
printf '%s\n' '{"Devices":{}}' > "$inert_target"
before_target=$(sum "$inert_target")
ln -s collectors.fixture-inert "$pair_record"
if as_server_owner "$work/new/harnessdoctor/run" count-pairings "$work/data" > "$stage/COUNT-LINK.out" 2> "$stage/COUNT-LINK.stderr"; then
  fail 'pairing helper followed a link in synthetic data'
fi
test ! -s "$stage/COUNT-LINK.out"
refusal=0
sh "$work/new/harnessdoctor/upgrade.sh" --allow-unsigned-bootstrap "$work/harnessdoctor-0.4.4-hotfix.1.zip" > "$stage/UPGRADE-LINK.log" 2>&1 || refusal=$?
cat "$stage/UPGRADE-LINK.log"
test "$refusal" = 1
grep -Fq 'The pairing record is not a readable regular file. Nothing changed' "$stage/UPGRADE-LINK.log"
if grep -Fq 'ROLLBACK' "$stage/UPGRADE-LINK.log"; then fail 'the refusal stopped the service'; fi
test "$(readlink "$base/current")" = "releases/$old"
test "$(sum "$inert_target")" = "$before_target"
wait_for healthy
stop
test -L "$pair_record"
rm "$pair_record" "$inert_target"
mv "$saved_record" "$pair_record"
start
assert_live "$old"
test "$(as_server_owner "$work/new/harnessdoctor/run" count-pairings "$work/data")" = 1
printf '%s\n' 'PASS managed upgrade refused a link to an inert fixture file and recovered the original pairing'
sh "$work/new/harnessdoctor/upgrade.sh" --allow-unsigned-bootstrap "$work/harnessdoctor-0.4.4-hotfix.1.zip" > "$stage/UPGRADE-COUNT.log" 2>&1
cat "$stage/UPGRADE-COUNT.log"
grep -Fq 'and 1 approved device pairings are on record as before' "$stage/UPGRADE-COUNT.log"
assert_live "$new"
candidate_pid=$manager_pid
test -x /usr/local/bin/harnessdoctor-upgrade
cmp /usr/local/bin/harnessdoctor-upgrade "$work/new/harnessdoctor/upgrade.sh"
grep -Fq '"rolledBack":false' "$base/state/upgrade.json"
/usr/local/bin/harnessdoctor-upgrade --allow-unsigned-bootstrap "$work/harnessdoctor-0.4.4-hotfix.1.zip" | grep -F "Already serving $new"
test "$candidate_pid" = "$(pid)"
install -m 0640 -o nobody /dev/null "$work/data/rollback-probe.txt"
printf '%s\n' rollback-fixture-data > "$work/data/rollback-probe.txt"
python3 "$stage/assert-restored-data.py" before "$work/data" "$stage/DATA-BEFORE.json" nobody
broken=$work/negative
mkdir -p "$broken/harnessdoctor"
cat > "$broken/harnessdoctor/run" <<BAD
#!/bin/sh
if [ "\$1" = discover ]; then printf '%s\n' '{"version":"9.9.9","count_pairings":true}'; exit 0; fi
if [ "\$1" = count-pairings ]; then exec "$base/releases/$new/run" "\$@"; fi
exit 1
BAD
chmod 0755 "$broken/harnessdoctor/run"
(cd "$broken/harnessdoctor"; sum ./run > SHA256SUMS)
python3 - "$broken" <<'PY'
import pathlib, sys, zipfile
root = pathlib.Path(sys.argv[1])
with zipfile.ZipFile(root / 'broken.zip', 'w') as out:
    for item in (root / 'harnessdoctor').iterdir():
        out.write(item, item.relative_to(root))
PY
(cd "$broken"; sum broken.zip > broken-SHA256SUMS)
if /usr/local/bin/harnessdoctor-upgrade --allow-unsigned-bootstrap "$broken/broken.zip" > "$work/rollback.log" 2>&1; then
  fail 'negative fixture unexpectedly succeeded'
fi
cat "$work/rollback.log"
grep -Fq 'Rolled back to 0.4.4-hotfix.1; it is serving' "$work/rollback.log"
assert_live "$new"
grep -Fq '"rolledBack":true' "$base/state/upgrade.json"
python3 "$stage/assert-restored-data.py" after "$work/data" "$stage/DATA-BEFORE.json" nobody
service_probe='
    set -eu
    IFS= read -r before < "$1/rollback-probe.txt"
    test "$before" = rollback-fixture-data
    printf "%s\n" write-verified > "$1/rollback-write.txt"
    IFS= read -r after < "$1/rollback-write.txt"
    test "$after" = write-verified
    rm "$1/rollback-write.txt"
'
if [[ "$os" = Darwin ]]; then
  (cd /; sudo -n -u nobody /bin/sh -c "$service_probe" probe "$work/data")
else
  (cd /; runuser -u nobody -- /bin/sh -c "$service_probe" probe "$work/data")
fi
printf '%s\n' 'PASS fixture service account read and write after rollback'
printf 'PASS %s real service manager: upgrade, no-op, rollback, claim and collector pairing\n' "$os"
if [[ "$os" = Linux ]]; then
  if ! command -v tmux >/dev/null || ! command -v loginctl >/dev/null; then
    printf '%s\n' 'SKIP collector user service: isolated guest lacks tmux or loginctl'
  else
    export work base url jar stage
    export -f handshake keep_log wait_for code_of fail
    optional_rc=0
    timeout --kill-after=8 110 bash <<'USER_SERVICE' || optional_rc=$?
set -euo pipefail
collector=rtcollector6714
home=/home/$collector
socket=$home/fixture.sock
runtime=
as_collector(){
  runuser -u "$collector" -- env HOME="$home" XDG_RUNTIME_DIR="$runtime" \
    DBUS_SESSION_BUS_ADDRESS="unix:path=$runtime/bus" HARNESSDOCTOR_CONFIG_DIR="$home/profile" "$@"
}
# This run makes the account, so it removes it and what was left in it.
remove_collector(){
  local id
  as_collector systemctl --user stop ac.zeo.harnessdoctor.collector.service || true
  as_collector tmux -S "$socket" kill-server || true
  loginctl disable-linger "$collector" || true
  if id=$(id -u "$collector"); then systemctl stop "user@$id.service" || true; fi
  userdel -r "$collector" || printf 'LEFT BEHIND user %s\n' "$collector"
}
useradd -m "$collector"
trap remove_collector EXIT
: > "$work/collector-made"
uid=$(id -u "$collector")
runtime=/run/user/$uid
loginctl enable-linger "$collector"
systemctl start "user@$uid.service"
wait_for test -S "$runtime/bus"
as_collector tmux -f /dev/null -S "$socket" new-session -d -s fixture 'sleep 90'
handshake "$work/resign.log" "$base/current/run" login --recovery-key-file "$work/config/owner.key" "$url"
handshake "$work/generated-pair.log" as_collector "$base/current/run" collector pair --tmux-socket "$socket" "$url"
test -f "$home/.config/systemd/user/ac.zeo.harnessdoctor.collector.service"
as_collector systemctl --user is-active --quiet ac.zeo.harnessdoctor.collector.service
delivered(){ as_collector "$base/current/run" collector status | grep -Fxq live; }
wait_for delivered
printf '%s\n' 'PASS generated systemd user unit is active and the fresh collector delivered data'
USER_SERVICE
    if ((optional_rc)); then printf 'INCONCLUSIVE generated systemd user unit exit=%s\n' "$optional_rc"; fi
    # Checked here, so that a killed or failed cleanup also fails the run.
    if [[ -e "$work/collector-made" ]] && id rtcollector6714 >/dev/null 2>&1; then
      fail 'the collector account was left behind'
    fi
  fi
fi
helper=/usr/local/bin/harnessdoctor-upgrade
selected_before=$(readlink "$base/current")
helper_before=$(sum "$helper")
record_before=$(sum "$base/state/upgrade.json")
stop
offline() { ! curl --noproxy '*' -s --max-time 1 -o /dev/null "$url/api/health"; }
wait_for offline
offline_rc=0
"$helper" "$work/harnessdoctor-0.4.4-hotfix.1.zip" > "$stage/OFFLINE-RERUN.log" 2>&1 || offline_rc=$?
cat "$stage/OFFLINE-RERUN.log"
test "$offline_rc" = 1 || fail "stopped same-version rerun exit was $offline_rc, expected 1"
grep -Fq 'NOT serving' "$stage/OFFLINE-RERUN.log"
grep -Fq '2. Check which release is selected:' "$stage/OFFLINE-RERUN.log"
grep -Fq '4. Check ' "$stage/OFFLINE-RERUN.log"
if [[ "$os" = Darwin ]]; then
  grep -Fq 'sudo launchctl bootstrap system ' "$stage/OFFLINE-RERUN.log"
else
  grep -Fq 'sudo systemctl start ' "$stage/OFFLINE-RERUN.log"
fi
if grep -Fq 'Already serving' "$stage/OFFLINE-RERUN.log"; then fail 'stopped rerun claimed success'; fi
offline
test "$(readlink "$base/current")" = "$selected_before"
test "$(sum "$helper")" = "$helper_before"
test "$(sum "$base/state/upgrade.json")" = "$record_before"
printf '%s\n' 'PASS stopped same-version rerun exited 1 with recovery instructions and made no changes'
