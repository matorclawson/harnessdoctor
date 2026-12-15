#!/bin/sh
# Isolated demonstration of current helper rollback ordering. No real server,
# account or credentials are used; the candidate's security change is simulated.
set -eu
: "${TMPDIR:?Set TMPDIR to an approved scratch directory}"
mode=${1:-interrupt}
case "$mode" in interrupt|health-timeout|kill) ;; *) echo 'usage: upgrade-restore-synthetic.sh [interrupt|health-timeout|kill]' >&2; exit 2;; esac
work=$(mktemp -d "${TMPDIR%/}/hdrestore.XXXXXX")
pid=
upgrade=
cleanup() { [ -z "$upgrade" ] || kill "$upgrade" 2>/dev/null || true; [ -z "$upgrade" ] || wait "$upgrade" 2>/dev/null || true; [ -z "$pid" ] || kill "$pid" 2>/dev/null || true; [ -z "$pid" ] || wait "$pid" 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT HUP INT TERM
mkdir -p "$work/base/releases/1.0.0" "$work/data" "$work/config" "$work/etc" "$work/units" "$work/asset/harnessdoctor"
printf 'old-security-state\n' > "$work/data/security"
mkdir "$work/data/fixture-extra"
printf 'retained-fixture-data\n' > "$work/data/fixture-extra/value"
if [ -n "${HD_REPRO_CONTROL:-}" ]; then
 cp "$HD_REPRO_CONTROL/collectors.json" "$HD_REPRO_CONTROL/owner-password.json" "$work/data/"
 printf '%s\n' "$work" > "$HD_REPRO_CONTROL/work"
fi
printf 'old\n' > "$work/state"
ln -s releases/1.0.0 "$work/base/current"
cat > "$work/base/releases/1.0.0/run" <<'RUN'
#!/bin/sh
[ "$1" != discover ] || { echo '{"version":"1.0.0","count_pairings":true}'; exit; }
[ "$1" != count-pairings ] || { echo 0; exit; }
exit 1
RUN
cat > "$work/asset/harnessdoctor/run" <<'RUN'
#!/bin/sh
[ "$1" != discover ] || { echo '{"version":"2.0.0","count_pairings":true}'; exit; }
[ "$1" != count-pairings ] || { echo 0; exit; }
exit 1
RUN
chmod 755 "$work/base/releases/1.0.0/run" "$work/asset/harnessdoctor/run"
if command -v sha256sum >/dev/null; then checksum=sha256sum; else checksum='shasum -a 256'; fi
(cd "$work/asset/harnessdoctor" && $checksum run > SHA256SUMS)
(cd "$work/asset" && zip -qr "$work/release.zip" harnessdoctor)
(cd "$work" && $checksum release.zip > SHA256SUMS)
cat > "$work/server_fixture.py" <<'PY'
import http.server, pathlib, sys, urllib.request, urllib.error
root = pathlib.Path(sys.argv[1])
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        state = (root / 'state').read_text().strip()
        if state == 'stopped':
            self.close_connection = True; return
        candidate = root / 'candidate-url'
        if state == 'candidate' and candidate.exists():
            try:
                with urllib.request.urlopen(candidate.read_text() + self.path, timeout=2) as response:
                    body, code = response.read(), response.status
            except urllib.error.HTTPError as response:
                body, code = response.read(), response.code
            except OSError:
                self.close_connection = True; return
            if self.path == '/api/version':
                (root / 'candidate-probe.tmp').write_bytes(body)
                (root / 'candidate-probe.tmp').replace(root / 'candidate-probe')
            if self.path == '/api/health' and (root / 'drop-candidate-health').exists():
                (root / 'candidate-health.tmp').write_bytes(body)
                (root / 'candidate-health.tmp').replace(root / 'candidate-health')
                self.close_connection = True; return
            self.send_response(code); self.end_headers(); self.wfile.write(body); return
        self.send_response(200); self.end_headers()
        self.wfile.write(b'{"owned":true}' if self.path == '/api/health' else b'{"version":"1.0.0"}')
    def log_message(self, *args): pass
server = http.server.HTTPServer(('127.0.0.1', 0), Handler)
(root / 'port').write_text(str(server.server_port))
server.serve_forever()
PY
if [ "${HD_REPRO_DROP_HEALTH:-}" = 1 ]; then touch "$work/drop-candidate-health"; fi
python3 "$work/server_fixture.py" "$work" & pid=$!
i=0
while [ ! -s "$work/port" ]; do i=$((i+1)); [ "$i" -lt 100 ] || exit 1; sleep 0.1; done
url="http://127.0.0.1:$(cat "$work/port")"
cat > "$work/service" <<SERVICE
#!/bin/sh
if [ "\$1" = stop ]; then
 if [ -f '$work/candidate-pid' ]; then
  kill -TERM "\$(cat '$work/candidate-pid')" || exit 1
  i=0
  while [ ! -f '$work/candidate-exited' ]; do
   i=\$((i+1)); [ "\$i" -lt 100 ] || exit 1; sleep 0.1
  done
  rm '$work/candidate-pid'
 fi
 printf 'stopped\\n' > '$work/state'; exit
fi
if [ "\$(readlink '$work/base/current')" = releases/2.0.0 ]; then
 printf 'new-security-state\\n' > '$work/data/security'
 printf 'candidate\\n' > '$work/state'
 touch '$work/mutation'
else
 printf 'old\\n' > '$work/state'
fi
SERVICE
chmod 755 "$work/service"
printf '%s/current/run server\n' "$work/base" > "$work/units/service"
cat > "$work/etc/upgrade.env" <<SETTINGS
HARNESSDOCTOR_BASE="$work/base"
HARNESSDOCTOR_DATA="$work/data"
HARNESSDOCTOR_CONFIG="$work/config"
HARNESSDOCTOR_HEALTH="$url"
HARNESSDOCTOR_SERVICE_CMD="$work/service"
HARNESSDOCTOR_UNIT="$work/units/service"
SETTINGS
chmod 600 "$work/etc/upgrade.env"
# The candidate deliberately reports the wrong version. Exercise either TERM
# after its simulated mutation, or the helper's natural health-check timeout.
HARNESSDOCTOR_TEST_PREFIX="$work" sh upgrade.sh "$work/release.zip" > "$work/out" 2>&1 & upgrade=$!
i=0
while [ ! -e "$work/mutation" ]; do
 i=$((i+1)); if [ "$i" -ge 200 ] || ! kill -0 "$upgrade" 2>/dev/null; then cat "$work/out" >&2; exit 1; fi
 sleep 0.1
done
if [ -n "${HD_REPRO_CONTROL:-}" ]; then
 touch "$HD_REPRO_CONTROL/candidate"
 i=0
 while [ ! -e "$HD_REPRO_CONTROL/continue" ]; do
  i=$((i+1)); [ "$i" -lt 300 ] || { echo 'HTTP fixture timed out' >&2; exit 1; }; sleep 0.1
 done
fi
if [ "$mode" = interrupt ]; then kill -TERM "$upgrade"; fi
if [ "$mode" = kill ]; then kill -KILL "$upgrade"; fi
wait "$upgrade" && { echo 'failed upgrade succeeded' >&2; exit 1; }
upgrade=
if [ "$mode" = kill ]; then
 [ "$(readlink "$work/base/current")" = releases/2.0.0 ] || { cat "$work/out" >&2; exit 1; }
 [ "$(cat "$work/data/security")" = new-security-state ] || { cat "$work/out" >&2; exit 1; }
 [ -d "$work/base/upgrade.lock" ] || { cat "$work/out" >&2; exit 1; }
 set -- "$work"/base/backups/*/data/security
 [ "$#" = 1 ] && [ -f "$1" ] && [ "$(cat "$1")" = old-security-state ] || { echo 'fixture backup missing or changed' >&2; exit 1; }
 fixture_backup=$1
 if HARNESSDOCTOR_TEST_PREFIX="$work" sh upgrade.sh "$work/release.zip" > "$work/retry" 2>&1; then
  echo 'retry unexpectedly succeeded after helper kill' >&2; exit 1
 fi
 grep -q 'Another upgrade holds' "$work/retry" || { cat "$work/retry" >&2; exit 1; }
 [ "$(readlink "$work/base/current")" = releases/2.0.0 ] && [ "$(cat "$work/data/security")" = new-security-state ] || exit 1
 # Remove only this disposable fixture's stale directory to model manual
 # intervention, then observe whether a retry reconciles the interrupted job.
 rmdir "$work/base/upgrade.lock"
 if HARNESSDOCTOR_TEST_PREFIX="$work" sh upgrade.sh "$work/release.zip" > "$work/retry-cleared" 2>&1; then
  echo 'retry after fixture lock removal unexpectedly succeeded' >&2; exit 1
 fi
 grep -q 'NOT serving' "$work/retry-cleared" || { cat "$work/retry-cleared" >&2; exit 1; }
 [ "$(readlink "$work/base/current")" = releases/2.0.0 ] && [ "$(cat "$work/data/security")" = new-security-state ] || exit 1
 [ -f "$fixture_backup" ] && [ "$(cat "$fixture_backup")" = old-security-state ] || { echo 'retry changed the fixture backup' >&2; exit 1; }
 echo 'Retries did not recover the interrupted job; the synthetic backup remained intact.'
 exit 0
fi
if [ "$mode" = health-timeout ]; then grep -q 'failed its health check' "$work/out" || { cat "$work/out" >&2; exit 1; }; fi
grep -q 'Rolled back' "$work/out" || { cat "$work/out" >&2; exit 1; }
[ "$(cat "$work/data/security")" = old-security-state ] || { cat "$work/out" >&2; exit 1; }
if [ -n "${HD_REPRO_CONTROL:-}" ]; then
 cp "$work/data/collectors.json" "$work/data/owner-password.json" "$HD_REPRO_CONTROL/"
 cp -Rp "$work/data" "$HD_REPRO_CONTROL/restored-data"
fi
echo 'Synthetic candidate security mutation was overwritten by helper recovery.'
