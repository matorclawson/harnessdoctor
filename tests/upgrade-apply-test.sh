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
echo called > "$P/helper-called"
case "\$(cat "$P/mode")" in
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
apply() { HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_FETCH=$P/fetch sh "$SCRIPT" > "$P/out" 2>&1 && rc=0 || rc=$?; }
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
mkdir "$P/base/state/upgrade-apply.lock"; echo "$live" > "$P/base/state/upgrade-apply.lock/pid"; apply
check "lock held: exit" "$rc" 75; check "lock held: request kept" "$(taken)" kept; check "lock held: helper" "$(called)" no
kill "$live" 2>/dev/null || true; wait "$live" 2>/dev/null || true
echo 99999999 > "$P/base/state/upgrade-apply.lock/pid"; apply
check "stale lock: state" "$(state)" succeeded; check "stale lock: released" "$([ -e "$P/base/state/upgrade-apply.lock" ] && echo held || echo free)" free

# An untrusted settings file is refused outright.
fresh; release 0.6.3; request "$(good 0.6.3)"; chmod 666 "$P/etc/upgrade.env"; apply
check "writable settings: exit" "$([ "$rc" != 0 ] && echo refused || echo ran)" refused; check "writable settings: helper" "$(called)" no

[ "$fail" = 0 ] && echo PASS upgrade-apply || { echo FAILED; exit 1; }
