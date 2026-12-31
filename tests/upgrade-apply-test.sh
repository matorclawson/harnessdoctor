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
 mkdir -p "$P/etc" "$P/bin" "$P/data/live" "$P/fix" "$P/base/releases/0.6.2" "$P/base/state"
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
 fail) echo "The upgrade failed. Rolling back to 0.6.2." >&2; echo "The new release did not start." >&2; echo "Rolled back to 0.6.2; it is serving, with the claim and 3 pairings." >&2; exit 1;;
 refuse) echo "The running release could not be confirmed stopped." >&2; exit 1;;
 odd) echo "Segmentation fault"; exit 139;;
 claim) echo "Rolled back to 0.6.2; it is serving, with the claim." >&2; ln -sfn releases/0.6.2 "$P/base/current"; exit 0;;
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
 # A stand-in openssl: a signature holds if it is the text "signed " and the
 # digest of the manifest. tests/release-signature-test.sh uses the real one.
 cat > "$P/openssl" <<'S'
#!/bin/sh
digest() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
case "$1" in
 base64) cat;;
 pkeyutl) shift; while [ $# -gt 0 ]; do case "$1" in -in) in=$2; shift;; -sigfile) sig=$2; shift;; -inkey) echo "$2" > "$(dirname "$0")/inkey"; shift;; esac; shift; done
  [ "$(cat "$sig")" = "signed $(digest "$in")" ];;
 *) exit 2;;
esac
S
 chmod 700 "$P/openssl"
 echo 'test key' > "$P/etc/release-trust.pub"; chmod 644 "$P/etc/release-trust.pub"
}
sign() { printf 'signed %s\n' "$(sum "$P/fix/MANIFEST.json")" > "$P/fix/MANIFEST.json.sig"; }
release() { # VERSION [wrong-sum]
 printf 'zip of %s\n' "$1" > "$P/fix/harnessdoctor-$1.zip"
 h=$(sum "$P/fix/harnessdoctor-$1.zip"); for p in linux-amd64 linux-arm64 darwin-arm64; do echo "$p" > "$P/fix/harnessdoctor-$1-collector-$p"; done
 sh scripts/write-manifest.sh "$P/fix" "$1" 0123456789abcdef0123456789abcdef01234567 2026-01-02T03:04:05Z
 [ "${2:-}" != wrong ] || { sed "s/$h/0000000000000000000000000000000000000000000000000000000000000000/" "$P/fix/MANIFEST.json" > "$P/fix/wrong" && mv "$P/fix/wrong" "$P/fix/MANIFEST.json"; }
 sign
}
request() { printf '%s' "$1" > "$P/data/live/upgrade-request.json"; chmod 600 "$P/data/live/upgrade-request.json"; }
good() { printf '{"version":"%s","nonce":"0123456789abcdef0123456789abcdef","at":1797950000,"by":"owner"}' "$1"; }
apply() { HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch HARNESSDOCTOR_APPLY_OPENSSL=$P/openssl sh "$SCRIPT" > "$P/out" 2>&1 && rc=0 || rc=$?; }
state() { sed -n 's/.*"state":"\([^"]*\)".*/\1/p' "$P/base/state/upgrade-status.json" 2>/dev/null || true; }
version() { "$P/base/current/run" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
called() { [ -e "$P/helper-called" ] && echo yes || echo no; }
taken() { [ -e "$P/data/live/upgrade-request.json" ] || [ -L "$P/data/live/upgrade-request.json" ] && echo kept || echo taken; }

fresh; release 0.6.3; request "$(good 0.6.3)"; apply
check "success: exit" "$rc" 0; check "success: state" "$(state)" succeeded; check "success: running" "$(version)" 0.6.3; check "success: request taken" "$(taken)" taken
check "success: status readable by the service" "$(ls -l "$P/base/state/upgrade-status.json" | cut -c1-10)" "-rw-r--r--"
grep -q '"to":"0.6.3"' "$P/base/state/upgrade-status.json" || { echo "FAIL success: to"; fail=1; }

fresh; release 0.6.3 wrong; request "$(good 0.6.3)"; apply
check "bad checksum: state" "$(state)" refused; check "bad checksum: helper" "$(called)" no; check "bad checksum: unchanged" "$(version)" 0.6.2

# Only a manifest the release key signed, that names this version and this file.
refused() { check "$1: state" "$(state)" refused; check "$1: helper" "$(called)" no; check "$1: unchanged" "$(version)" 0.6.2; check "$1: request" "$(taken)" taken; }
fresh; release 0.6.3; request "$(good 0.6.3)"; rm "$P/etc/release-trust.pub"; apply; refused "no release key"
fresh; release 0.6.3; request "$(good 0.6.3)"; chmod 666 "$P/etc/release-trust.pub"; apply; refused "writable release key"
# The host's shared key is read first, and one that cannot be trusted is not
# passed over for the key beside upgrade.env.
shared() { mkdir -p "$P/etc/ac.zeo/trust"; chmod 755 "$P/etc/ac.zeo" "$P/etc/ac.zeo/trust"; echo 'test key' > "$P/etc/ac.zeo/trust/release-trust.pub"; chmod 644 "$P/etc/ac.zeo/trust/release-trust.pub"; }
fresh; release 0.6.3; request "$(good 0.6.3)"; shared; rm "$P/etc/release-trust.pub"; apply
check "shared key alone: state" "$(state)" succeeded; check "shared key alone: running" "$(version)" 0.6.3
fresh; release 0.6.3; request "$(good 0.6.3)"; shared; chmod 666 "$P/etc/ac.zeo/trust/release-trust.pub"; apply; refused "writable shared key"
fresh; release 0.6.3; request "$(good 0.6.3)"; shared; chmod 777 "$P/etc/ac.zeo/trust"; apply
refused "writable shared key folder"
check "writable shared key folder: says why" "$(grep -c 'Refused: Refusing .*/etc/ac.zeo/trust' "$P/base/state/upgrade-status.json")" 1
fresh; release 0.6.3; request "$(good 0.6.3)"; shared; mv "$P/etc/ac.zeo/trust" "$P/etc/kept"; ln -s "$P/etc/kept" "$P/etc/ac.zeo/trust"; apply; refused "linked shared key folder"
# The chain is checked as written: a link in it is refused, not followed, so what
# is checked is the path openssl is given.
for script in upgrade.sh upgrade-apply.sh; do
 fresh; shared; mv "$P/etc/ac.zeo" "$P/etc/real"; ln -s "$P/etc/real" "$P/etc/ac.zeo"
 (
  prefix=$P; trusted=$(id -u)
  eval "$(grep -E '^(stat_of|kept|safe_dir|who)\(\).*[}]$' "$script"; sed -n '/^kept() {$/,/^}/p; /^chain() {$/,/^}/p' "$script")"
  die() { exit 1; }
  chain "$P/etc/real/trust" || exit 2
  ( chain "$P/etc/ac.zeo/trust" ) && exit 3
  exit 0
 ) && rc=0 || rc=$?
 check "$script: chain as written" "$rc" 0
done
# openssl is given the path that was checked, not one that runs through a link.
fresh; release 0.6.3; request "$(good 0.6.3)"; shared; mv "$P/etc/ac.zeo" "$P/etc/real"; ln -s "$P/etc/real" "$P/etc/ac.zeo"; apply
check "key through a link: state" "$(state)" succeeded; check "key through a link: path given" "$(cat "$P/inkey")" "$P/etc/real/trust/release-trust.pub"
fresh; release 0.6.3; request "$(good 0.6.3)"; shared; rm "$P/etc/ac.zeo/trust/release-trust.pub"; ln -s "$P/etc/release-trust.pub" "$P/etc/ac.zeo/trust/release-trust.pub"; apply; refused "linked shared key"
fresh; release 0.6.3; request "$(good 0.6.3)"; rm "$P/fix/MANIFEST.json"; apply; refused "no manifest"
fresh; release 0.6.3; request "$(good 0.6.3)"; rm "$P/fix/MANIFEST.json.sig"; apply; refused "no signature"
fresh; release 0.6.3; request "$(good 0.6.3)"; echo >> "$P/fix/MANIFEST.json"; apply; refused "altered manifest"
fresh; release 0.6.2; cp "$P/fix/MANIFEST.json" "$P/old"; release 0.6.3; cp "$P/old" "$P/fix/MANIFEST.json"; sign; request "$(good 0.6.3)"; apply; refused "another version's manifest"
fresh; release 0.6.3; sed 's/"harnessdoctor",/"openpassword",/' "$P/fix/MANIFEST.json" > "$P/new"; cp "$P/new" "$P/fix/MANIFEST.json"; sign; request "$(good 0.6.3)"; apply; refused "another product's manifest"
fresh; release 0.6.3; echo tampered >> "$P/fix/harnessdoctor-0.6.3.zip"; request "$(good 0.6.3)"; apply; refused "another archive"

# Signed, but not the document the reader of the schema would take.
reshaped() { fresh; release 0.6.3; sed "$2" "$P/fix/MANIFEST.json" > "$P/new"; cp "$P/new" "$P/fix/MANIFEST.json"; sign; request "$(good 0.6.3)"; apply; refused "$1"; }
reshaped "another field" 's/^"artifacts": {$/"extra": "1",\
"artifacts": {/'
reshaped "the lines inside another object" 's/^"artifacts": {$/"artifacts": {}, "not": {/'
reshaped "no collector" '/^"collector-linux-arm64"/d'
reshaped "a bad commit" 's/^"commit": ".*",$/"commit": "main",/'
reshaped "the commit mask" 's/^"commit": ".*",$/"commit": "C",/'
reshaped "the time mask" 's/^"released_at": ".*",$/"released_at": "T",/'
reshaped "the digest mask" '/collector-linux-arm64/s/"sha256": "[0-9a-f]*"/"sha256": "H"/'

# The server's folder swapped for a link: root removes nothing through it.
victim() { mkdir "$P/victim"; good 0.6.3 > "$P/victim/upgrade-request.json"; }
kept_victim() { check "$1: the other folder's file" "$(cat "$P/victim/upgrade-request.json" 2>/dev/null)" "$(good 0.6.3)"; check "$1: helper" "$(called)" no; }
fresh; release 0.6.3; victim; rmdir "$P/data/live"; ln -s "$P/victim" "$P/data/live"; apply; kept_victim "a linked queue"
fresh; release 0.6.3; victim; request "$(good 0.6.3)"
printf '#!/bin/sh\nmv "%s/data/live" "%s/data/was" && ln -s "%s/victim" "%s/data/live"\n' "$P" "$P" "$P" "$P" > "$P/swap"; chmod 700 "$P/swap"
HARNESSDOCTOR_APPLY_BEFORE_OPEN=$P/swap; export HARNESSDOCTOR_APPLY_BEFORE_OPEN; apply; unset HARNESSDOCTOR_APPLY_BEFORE_OPEN; kept_victim "a queue swapped during the run"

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

fresh; release 0.6.3; head -c 600 /dev/zero | tr '\0' x > "$P/data/live/upgrade-request.json"; apply
check "oversize: state" "$(state)" refused; check "oversize: helper" "$(called)" no

fresh; release 0.6.3; good 0.6.3 > "$P/elsewhere.json"; ln -s "$P/elsewhere.json" "$P/data/live/upgrade-request.json"; apply
check "symlinked request: state" "$(state)" refused; check "symlinked request: helper" "$(called)" no
check "symlinked request: target untouched" "$(cat "$P/elsewhere.json")" "$(good 0.6.3)"

fresh; release 0.6.3; request "$(good 0.6.3)"; echo fail > "$P/mode"; apply
check "helper fails: state" "$(state)" rolled-back; check "helper fails: still" "$(version)" 0.6.2
grep -q 'did not start' "$P/base/state/upgrade-status.json" || { echo "FAIL helper fails: log"; fail=1; }
# A refusal before any swap is a failure that proved nothing about recovery, not a rollback.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo refuse > "$P/mode"; apply
check "refused before the swap: state" "$(state)" failed; check "refused before the swap: still" "$(version)" 0.6.2
check "refused before the swap: request taken" "$(taken)" taken
# So is a failure the helper did not classify, whatever its exit code.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo odd > "$P/mode"; apply
check "unclassified failure: state" "$(state)" failed; check "unclassified failure: still" "$(version)" 0.6.2
# A rollback line alone, from a helper that exited cleanly without reaching the new release, is not success.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo claim > "$P/mode"; apply
check "clean exit, not upgraded: state" "$(state)" failed
fresh; release 0.6.3; request "$(good 0.6.3)"; echo stuck > "$P/mode"; apply
check "rollback failed: state" "$(state)" rollback-failed

fresh; request "$(good 0.6.3)"; apply
check "nothing to fetch: state" "$(state)" refused; check "nothing to fetch: helper" "$(called)" no

fresh; apply
check "no request: exit" "$rc" 0; check "no request: no status" "$(state)" ""

# The lock is the kernel's: a live holder is waited for, a dead one leaves nothing behind.
holder() { perl -e 'use Fcntl qw(:flock); open(F, ">>", shift) or exit 1; flock(F, LOCK_EX) or exit 1; print "held\n"; $|=1; sleep 60' "$P/base/state/upgrade-apply.flock" > "$P/holder.out" & holding=$!
 n=0; while ! grep -q held "$P/holder.out" 2>/dev/null && [ $n -lt 50 ]; do sleep 0.1; n=$((n+1)); done; }
fresh; release 0.6.3; request "$(good 0.6.3)"; holder; apply
check "lock held: exit" "$rc" 75; check "lock held: request kept" "$(taken)" kept; check "lock held: helper" "$(called)" no
check "lock held: says so" "$(grep -c 'already being applied' "$P/out")" 1
kill -9 "$holding" 2>/dev/null || true; wait "$holding" 2>/dev/null || true
apply
check "dead holder: state" "$(state)" succeeded; check "dead holder: running" "$(version)" 0.6.3
# A stale takeover cannot happen: with the holder gone, many runs at once still do the work once (below), and an old-style lock link is not a lock.
fresh; release 0.6.3; request "$(good 0.6.3)"; ln -s 99999999 "$P/base/state/upgrade-apply.lock"; apply
check "leftover link: state" "$(state)" succeeded
fresh; release 0.6.3; request "$(good 0.6.3)"; ln -s "$P/elsewhere" "$P/base/state/upgrade-apply.flock"; apply
check "linked lock file: refused" "$([ "$rc" != 0 ] && echo refused || echo ran)" refused; check "linked lock file: helper" "$(called)" no; check "linked lock file: nothing made" "$([ -e "$P/elsewhere" ] && echo made || echo none)" none

# Eight runs started at once: one does the work.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo 1 > "$P/pause"
pids=
for i in 1 2 3 4 5 6 7 8; do HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch HARNESSDOCTOR_APPLY_OPENSSL=$P/openssl sh "$SCRIPT" > "$P/out.$i" 2>&1 & pids="$pids $!"; done
for p in $pids; do wait "$p" || true; done
check "concurrent: helper runs" "$(wc -l < "$P/calls" | tr -d ' ')" 1
check "concurrent: state" "$(state)" succeeded; check "concurrent: running" "$(version)" 0.6.3
check "concurrent: others told" "$(cat "$P"/out.* | grep -c 'already being applied')" 7

# While the work is under way the request stays, the status says running and a beat is kept.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo 3 > "$P/pause"
HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch HARNESSDOCTOR_APPLY_OPENSSL=$P/openssl sh "$SCRIPT" > "$P/out" 2>&1 & job=$!
n=0; while [ ! -e "$P/helper-called" ] && [ $n -lt 50 ]; do sleep 0.2; n=$((n+1)); done
check "in flight: request still there" "$(taken)" kept; check "in flight: status" "$(state)" running
check "in flight: beat kept" "$([ -f "$P/base/state/upgrade-heartbeat" ] && echo yes || echo no)" yes
wait "$job" || true
check "in flight: done" "$(state)" succeeded; check "in flight: request taken at the end" "$(taken)" taken

# A run killed at the download or while applying leaves running, never success; the next run says interrupted and does not run it again.
fresh; release 0.6.3; request "$(good 0.6.3)"; touch "$P/killfetch"; apply
check "killed in the download: state" "$(state)" running; check "killed in the download: request kept" "$(taken)" kept
rm -f "$P/killfetch"; sleep 2; apply
check "after the download: state" "$(state)" interrupted; check "after the download: request taken" "$(taken)" taken
check "after the download: not run" "$(called)" no; check "after the download: version" "$(version)" 0.6.2
check "after the download: staging cleaned" "$(ls "$P/base/state" | grep -c '^apply\.' || true)" 0
fresh; release 0.6.3; request "$(good 0.6.3)"; echo killapply > "$P/mode"; apply
check "killed while applying: state" "$(state)" running; check "killed while applying: helper once" "$(wc -l < "$P/calls" | tr -d ' ')" 1
echo ok > "$P/mode"; sleep 2; apply
check "after applying: state" "$(state)" interrupted; check "after applying: not run again" "$(wc -l < "$P/calls" | tr -d ' ')" 1
check "after applying: request taken" "$(taken)" taken
check "after applying: the log says why" "$(grep -c 'stopped before it finished' "$P/base/state/upgrade-status.json")" 1

# A refusal before any status can be written still takes the request, so nothing fires again.
fresh; release 0.6.3; request "$(good 0.6.3)"; chmod 777 "$P/bin/harnessdoctor-upgrade"; apply
check "unsafe helper: state" "$(state)" refused; check "unsafe helper: request taken" "$(taken)" taken; check "unsafe helper: helper" "$(called)" no
fresh; release 0.6.3; request "$(good 0.6.3)"; chmod 777 "$P/base/state"; apply
check "unsafe state dir: exit" "$([ "$rc" != 0 ] && echo refused || echo ran)" refused; check "unsafe state dir: request taken" "$(taken)" taken; check "unsafe state dir: helper" "$(called)" no
chmod 700 "$P/base/state"
# An error past the lock (the state directory cannot be written) still takes the request and runs nothing.
fresh; release 0.6.3; request "$(good 0.6.3)"; chmod 500 "$P/base/state"; apply
check "write error: exit" "$([ "$rc" != 0 ] && echo failed || echo ran)" failed; check "write error: request taken" "$(taken)" taken; check "write error: helper" "$(called)" no
chmod 700 "$P/base/state"
# The request is read once and bounded: a file that grows after its size was checked is refused as too large.
fresh; release 0.6.3; { printf '%s' "$(good 0.6.3)"; head -c 4000 /dev/zero | tr '\0' ' '; } > "$P/data/live/upgrade-request.json"; chmod 600 "$P/data/live/upgrade-request.json"; apply
check "padded request: state" "$(state)" refused; check "padded request: helper" "$(called)" no

# A run told to stop (SIGTERM) while the helper works ends through the trap: failed, request taken.
fresh; release 0.6.3; request "$(good 0.6.3)"; echo 5 > "$P/pause"
HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch HARNESSDOCTOR_APPLY_OPENSSL=$P/openssl sh "$SCRIPT" > "$P/out" 2>&1 & job=$!
n=0; while [ ! -e "$P/helper-called" ] && [ $n -lt 50 ]; do sleep 0.2; n=$((n+1)); done
kill -TERM "$job" 2>/dev/null; wait "$job" 2>/dev/null || true
check "terminated: state" "$(state)" failed; check "terminated: request taken" "$(taken)" taken
sleep 6

# The request is swapped just before it is opened (the hook runs in that exact gap): for a FIFO or a link the
# job is neither blocked nor led elsewhere, and the request is taken.
for swap in 'fifo' 'link' 'link-in-place'; do
 fresh; release 0.6.3; request "$(good 0.6.3)"
 case $swap in
  fifo) printf '#!/bin/sh\nrm -f "%s" && mkfifo "%s"\n' "$P/data/live/upgrade-request.json" "$P/data/live/upgrade-request.json" > "$P/swap";;
  link) good 0.6.3 > "$P/elsewhere.json"; printf '#!/bin/sh\nrm -f "%s" && ln -s "%s" "%s"\n' "$P/data/live/upgrade-request.json" "$P/elsewhere.json" "$P/data/live/upgrade-request.json" > "$P/swap";;
  link-in-place) good 0.6.3 > "$P/elsewhere.json"; rm -f "$P/data/live/upgrade-request.json"; ln -s "$P/elsewhere.json" "$P/data/live/upgrade-request.json"; printf '#!/bin/sh\nexit 0\n' > "$P/swap";;
 esac
 chmod 700 "$P/swap"
 ( HARNESSDOCTOR_APPLY_BEFORE_OPEN=$P/swap HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch HARNESSDOCTOR_APPLY_OPENSSL=$P/openssl sh "$SCRIPT" > "$P/out" 2>&1 ) & job=$!
 n=0; while kill -0 "$job" 2>/dev/null && [ $n -lt 100 ]; do sleep 0.1; n=$((n+1)); done
 if kill -0 "$job" 2>/dev/null; then echo "FAIL $swap: the job is blocked"; fail=1; pkill -P "$job" 2>/dev/null; kill -9 "$job" 2>/dev/null; else wait "$job" || true; fi
 check "$swap swap: state" "$(state)" refused; check "$swap swap: request taken" "$(taken)" taken; check "$swap swap: helper" "$(called)" no
done

# An untrusted settings file is refused outright.
fresh; release 0.6.3; request "$(good 0.6.3)"; chmod 666 "$P/etc/upgrade.env"; apply
check "writable settings: exit" "$([ "$rc" != 0 ] && echo refused || echo ran)" refused; check "writable settings: helper" "$(called)" no

# A service that a custom service command starts must not keep the apply job's lock,
# or every later upgrade says one is already being applied. The job takes its lock,
# and the helper starts the service with upgrade.sh's own control().
fresh; release 0.6.3; request "$(good 0.6.3)"
sed -n '/^control() {/,/^}/p' upgrade.sh > "$P/control.sh"
printf '#!/bin/sh\nsleep 30 </dev/null >/dev/null 2>&1 &\necho $! >> "%s/services"\n' "$P" > "$P/hook"; chmod 700 "$P/hook"
cat > "$P/bin/harnessdoctor-upgrade" <<'HELPER'
#!/bin/sh
P=$(cd "$(dirname "$0")/.." && pwd -P)
. "$P/control.sh"; hook=$P/hook; control start
HELPER
apply
check 'hook service: running' "$(kill -0 "$(tail -n 1 "$P/services")" 2>/dev/null && echo yes || echo no)" yes
request "$(good 0.6.3)"; apply
check 'hook service: second apply' "$([ "$rc" = 75 ] && echo locked-out || echo ran)" ran
check 'hook service: helper runs' "$(wc -l < "$P/services" | tr -d ' ')" 2
while read -r pid; do kill "$pid" 2>/dev/null || true; done < "$P/services"

# The lock is free the moment the job ends: nothing left behind may hold it, with or
# without pkill to end the heartbeat's sleep.
fresh; release 0.6.3; request "$(good 0.6.3)"
HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=20 HARNESSDOCTOR_APPLY_FETCH=$P/fetch HARNESSDOCTOR_APPLY_OPENSSL=$P/openssl sh "$SCRIPT" > "$P/out" 2>&1 || true
check 'ended job: apply lock' "$(perl -e 'use Fcntl qw(:flock); open(my $f, ">>", shift) or exit 1; print flock($f, LOCK_EX|LOCK_NB) ? "free" : "held"' "$P/base/state/upgrade-apply.flock")" free

[ "$fail" = 0 ] && echo PASS upgrade-apply || { echo FAILED; exit 1; }
