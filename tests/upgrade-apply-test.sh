#!/bin/sh
# Tests upgrade-apply.sh in a test prefix, without root: a stub stands in for the
# download and another for harnessdoctor-upgrade, which has its own tests.
set -eu
cd "$(dirname "$0")/.."
SCRIPT=$PWD/upgrade-apply.sh
fail=0
check() { if [ "$2" = "$3" ]; then :; else echo "FAIL $1: got '$2', want '$3'"; fail=1; fi; }
sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

fresh() {
 P=$(mktemp -d); chmod 700 "$P"; P=$(cd "$P" && pwd -P)
 mkdir -p "$P/etc" "$P/bin" "$P/data" "$P/fix" "$P/base/releases/0.6.2" "$P/base/state"
 printf '#!/bin/sh\necho "{\\"version\\":\\"0.6.2\\"}"\n' > "$P/base/releases/0.6.2/run"; chmod 700 "$P/base/releases/0.6.2/run"
 ln -s releases/0.6.2 "$P/base/current"
 printf 'HARNESSDOCTOR_BASE=%s/base\nHARNESSDOCTOR_DATA=%s/data\n' "$P" "$P" > "$P/etc/upgrade.env"; chmod 600 "$P/etc/upgrade.env"
 # the helper stub: its mode is in $P/mode
 cat > "$P/bin/harnessdoctor-upgrade" <<S
#!/bin/sh
echo called > "$P/helper-called"; echo x >> "$P/calls"
[ ! -f "$P/pause" ] || sleep "\$(cat "$P/pause")"
case "\$(cat "$P/mode")" in
 killapply) kill -9 \$PPID; sleep 1;;
 ok) v=\$(basename "\$1" .zip); v=\${v#harnessdoctor-}
     mkdir -p "$P/base/releases/\$v"; printf '#!/bin/sh\necho "{\\\\"version\\\\":\\\\"%s\\\\"}"\n' "\$v" > "$P/base/releases/\$v/run"; chmod 700 "$P/base/releases/\$v/run"
     ln -sfn "releases/\$v" "$P/base/current"; echo "Upgraded to \$v";;
 fail) echo "The new release did not start. Restored 0.6.2"; exit 1;;
 stuck) echo "ROLLBACK FAILED, steps follow"; exit 1;;
esac
S
 chmod 700 "$P/bin/harnessdoctor-upgrade"; echo ok > "$P/mode"
 cat > "$P/fetch" <<S
#!/bin/sh
[ ! -f "$P/killfetch" ] || kill -9 \$PPID
[ -f "$P/fix/\$1" ] || exit 1
cp "$P/fix/\$1" "\$2"
S
 chmod 700 "$P/fetch"
}
release() { # VERSION [wrong-sum]
 printf 'zip of %s\n' "$1" > "$P/fix/harnessdoctor-$1.zip"
 h=$(sum "$P/fix/harnessdoctor-$1.zip"); [ "${2:-}" != wrong ] || h=0000000000000000000000000000000000000000000000000000000000000000
 printf '%s  harnessdoctor-%s.zip\n' "$h" "$1" > "$P/fix/harnessdoctor-$1-SHA256SUMS"
}
request() { printf '%s' "$1" > "$P/data/upgrade-request.json"; chmod 600 "$P/data/upgrade-request.json"; }
good() { printf '{"version":"%s","nonce":"0123456789abcdef0123456789abcdef","at":1797950000,"by":"owner"}' "$1"; }
apply() { HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch sh "$SCRIPT" > "$P/out" 2>&1 && rc=0 || rc=$?; }
state() { sed -n 's/.*"state":"\([^"]*\)".*/\1/p' "$P/base/state/upgrade-status.json" 2>/dev/null || true; }
version() { "$P/base/current/run" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
called() { [ -e "$P/helper-called" ] && echo yes || echo no; }
taken() { [ -e "$P/data/upgrade-request.json" ] || [ -L "$P/data/upgrade-request.json" ] && echo kept || echo taken; }

fresh; release 0.6.3; request "$(good 0.6.3)"; apply
check "success: exit" "$rc" 0; check "success: state" "$(state)" succeeded; check "success: running" "$(version)" 0.6.3; check "success: request taken" "$(taken)" taken
check "success: status readable by the service" "$(ls -l "$P/base/state/upgrade-status.json" | cut -c1-10)" "-rw-r--r--"
grep -q '"to":"0.6.3"' "$P/base/state/upgrade-status.json" || { echo "FAIL success: to"; fail=1; }

fresh; release 0.6.3 wrong; request "$(good 0.6.3)"; apply
check "bad checksum: state" "$(state)" refused; check "bad checksum: helper" "$(called)" no; check "bad checksum: unchanged" "$(version)" 0.6.2

fresh; release 0.6.1; request "$(good 0.6.1)"; apply
check "older: state" "$(state)" refused; check "older: helper" "$(called)" no
fresh; release 0.6.2; request "$(good 0.6.2)"; apply
check "same: state" "$(state)" refused; check "same: helper" "$(called)" no

for bad in '{"version":"0.6.3-rc1","nonce":"0123456789abcdef0123456789abcdef","at":1,"by":"owner"}' \
           '{"version":"0.6.03x","nonce":"0123456789abcdef0123456789abcdef","at":1,"by":"owner"}' \
           '{"version":"0.6.3","nonce":"0123456789abcdef0123456789abcdef","at":1,"by":"owner","path":"/etc/passwd"}' \
           '{"version":"0.6.3","nonce":"short","at":1,"by":"owner"}' \
           '{"version":"../../0.6.3","nonce":"0123456789abcdef0123456789abcdef","at":1,"by":"owner"}' \
           'not json'; do
 fresh; release 0.6.3; request "$bad"; apply
 check "shape '$bad': state" "$(state)" refused; check "shape: helper" "$(called)" no
done

fresh; release 0.6.3; head -c 600 /dev/zero | tr '\0' x > "$P/data/upgrade-request.json"; apply
check "oversize: state" "$(state)" refused; check "oversize: helper" "$(called)" no

fresh; release 0.6.3; good 0.6.3 > "$P/elsewhere.json"; ln -s "$P/elsewhere.json" "$P/data/upgrade-request.json"; apply
check "symlinked request: state" "$(state)" refused; check "symlinked request: helper" "$(called)" no
check "symlinked request: target untouched" "$(cat "$P/elsewhere.json")" "$(good 0.6.3)"

fresh; release 0.6.3; request "$(good 0.6.3)"; echo fail > "$P/mode"; apply
check "helper fails: state" "$(state)" rolled-back; check "helper fails: still" "$(version)" 0.6.2
grep -q 'did not start' "$P/base/state/upgrade-status.json" || { echo "FAIL helper fails: log"; fail=1; }
fresh; release 0.6.3; request "$(good 0.6.3)"; echo stuck > "$P/mode"; apply
check "rollback failed: state" "$(state)" rollback-failed

fresh; request "$(good 0.6.3)"; apply
check "nothing to fetch: state" "$(state)" refused; check "nothing to fetch: helper" "$(called)" no

fresh; apply
check "no request: exit" "$rc" 0; check "no request: no status" "$(state)" ""

# A lock held by a live process is waited for; one a dead process left is taken over.
fresh; release 0.6.3; request "$(good 0.6.3)"; sleep 30 & live=$!
ln -s "$live" "$P/base/state/upgrade-apply.lock"; apply
check "lock held: exit" "$rc" 75; check "lock held: request kept" "$(taken)" kept; check "lock held: helper" "$(called)" no
kill "$live" 2>/dev/null || true; wait "$live" 2>/dev/null || true
rm -f "$P/base/state/upgrade-apply.lock"; ln -s 99999999 "$P/base/state/upgrade-apply.lock"; apply
check "stale lock: state" "$(state)" succeeded; check "stale lock: released" "$([ -e "$P/base/state/upgrade-apply.lock" ] && echo held || echo free)" free


# Eight runs started at once: one does the work.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo 1 > "$P/pause"
pids=
for i in 1 2 3 4 5 6 7 8; do HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch sh "$SCRIPT" > "$P/out.$i" 2>&1 & pids="$pids $!"; done
for p in $pids; do wait "$p" || true; done
check "concurrent: helper runs" "$(wc -l < "$P/calls" | tr -d ' ')" 1
check "concurrent: state" "$(state)" succeeded; check "concurrent: running" "$(version)" 0.6.3
check "concurrent: no lock left" "$([ -e "$P/base/state/upgrade-apply.lock" ] || [ -L "$P/base/state/upgrade-apply.lock" ] && echo left || echo none)" none

# While the work is under way the request stays, the status says running and a beat is kept.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo 3 > "$P/pause"
HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch sh "$SCRIPT" > "$P/out" 2>&1 & job=$!
n=0; while [ ! -e "$P/helper-called" ] && [ $n -lt 50 ]; do sleep 0.2; n=$((n+1)); done
check "in flight: request still there" "$(taken)" kept; check "in flight: status" "$(state)" running
check "in flight: beat kept" "$([ -f "$P/base/state/upgrade-heartbeat" ] && echo yes || echo no)" yes
wait "$job" || true
check "in flight: done" "$(state)" succeeded; check "in flight: request taken at the end" "$(taken)" taken

# A run killed at the download or while applying leaves running, never success; the next run says interrupted and does not run it again.
fresh; release 0.6.3; request "$(good 0.6.3)"; touch "$P/killfetch"; apply
check "killed in the download: state" "$(state)" running; check "killed in the download: request kept" "$(taken)" kept
rm -f "$P/killfetch"; apply
check "after the download: state" "$(state)" interrupted; check "after the download: request taken" "$(taken)" taken
check "after the download: not run" "$(called)" no; check "after the download: version" "$(version)" 0.6.2
check "after the download: staging cleaned" "$(ls "$P/base/state" | grep -c '^apply\.' || true)" 0
fresh; release 0.6.3; request "$(good 0.6.3)"; echo killapply > "$P/mode"; apply
check "killed while applying: state" "$(state)" running; check "killed while applying: helper once" "$(wc -l < "$P/calls" | tr -d ' ')" 1
echo ok > "$P/mode"; apply
check "after applying: state" "$(state)" interrupted; check "after applying: not run again" "$(wc -l < "$P/calls" | tr -d ' ')" 1
check "after applying: request taken" "$(taken)" taken
check "after applying: the log says why" "$(grep -c 'stopped before it finished' "$P/base/state/upgrade-status.json")" 1

# An untrusted settings file is refused outright.
fresh; release 0.6.3; request "$(good 0.6.3)"; chmod 666 "$P/etc/upgrade.env"; apply
check "writable settings: exit" "$([ "$rc" != 0 ] && echo refused || echo ran)" refused; check "writable settings: helper" "$(called)" no

[ "$fail" = 0 ] && echo PASS upgrade-apply || { echo FAILED; exit 1; }
