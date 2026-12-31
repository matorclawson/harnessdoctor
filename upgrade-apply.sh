#!/bin/sh
# Apply the upgrade an owner asked for under Settings, Updates & About.
#
# Run as root by a job that watches DATA/live/upgrade-request.json (see
# DEPLOYMENT.md), DATA being the server's -data directory, to which it adds live;
# never by the service. The request is only an intent: a version and a nonce. This
# script does not trust any file the service account can write. It reads the
# request as a small, strictly shaped text, fetches the release itself from the
# fixed origin into a root-owned directory, and installs it only if the release's
# MANIFEST.json is signed by the release key an administrator put in
# release-trust.pub (the shared one, else the one beside upgrade.env), and names
# that very file. Then it hands it to
# harnessdoctor-upgrade, which keeps its own checks, its lock, its health check
# and its rollback. It writes its progress to
# BASE/state/upgrade-status.json, which only root can write and the service reads.
#
# A test run sets HARNESSDOCTOR_TEST_PREFIX, must not be root, keeps everything
# under it, and may name HARNESSDOCTOR_APPLY_FETCH, a program that stands in for
# the download: it is run as FETCH NAME DESTINATION. It may also name
# HARNESSDOCTOR_APPLY_OPENSSL in place of openssl.
set -eu
umask 077
PATH=/usr/bin:/bin:/usr/sbin:/sbin
# A request that was left waiting would fire the job again and again and show the owner
# "waiting" for ever, so a refusal that cannot write a status still takes the request.
queue=
# The server's folder is in a tree the service account can change, so the request is
# only ever named from inside it: entered, then proved to be that folder and no link
# to another. Whatever is swapped afterwards, ./ stays the folder that was entered.
enter() { cd "$queue" 2>/dev/null && [ "$(pwd -P)" = "$queue" ]; }
waiting() { ( enter && { [ -e upgrade-request.json ] || [ -L upgrade-request.json ]; } ); }
take() { ( enter && rm -f ./upgrade-request.json ) 2>/dev/null || true; }
die() { echo "$*" >&2; [ -z "$queue" ] || take; exit 1; }
prefix=${HARNESSDOCTOR_TEST_PREFIX:-}
if [ -n "$prefix" ]; then
 [ "$(id -u)" != 0 ] || die 'A test run must not be root.'
 trusted=$(id -u)
 settings=$prefix/etc/upgrade.env
 helper=$prefix/bin/harnessdoctor-upgrade
 fetch=${HARNESSDOCTOR_APPLY_FETCH:-}
 openssl=${HARNESSDOCTOR_APPLY_OPENSSL:-openssl}
else
 [ "$(id -u)" = 0 ] || die 'Run as root, by the upgrade job.'
 trusted=0
 settings=/etc/harnessdoctor/upgrade.env
 helper=/usr/local/bin/harnessdoctor-upgrade
 fetch=
 openssl=openssl
fi
stat_of() { if [ "$(uname -s)" = Darwin ]; then stat -f "$1" "$2"; else stat -c "$3" "$2"; fi; }
kept() { set -- $(stat_of '%u %Lp' "$1" '%u %a'); [ "$1" = "$trusted" ] || return 1; case "$2" in *[2367]?|*[2367]) return 1;; esac; }
safe() { [ -f "$1" ] && [ ! -L "$1" ] && kept "$1"; }
safe_dir() { [ -d "$1" ] && [ ! -L "$1" ] && kept "$1"; }
# chain DIR: the folders of DIR exactly as it is written, a resolved path, checked
# from the top down. Nothing is resolved again: a link put in one since is refused.
chain() {
 [ "$1" = / ] || [ "$1" = "$prefix" ] || chain "$(dirname "$1")"
 safe_dir "$1" || die "Refusing $1: it must be a directory, not a link, owned by the trusted account and not writable by group or others."
}
trusted_dir() {
 [ -d "$1" ] && [ ! -L "$1" ] || die "Refusing $1: not a directory, or a link."
 chain "$(cd "$1" && pwd -P)"
}
[ -z "$prefix" ] || prefix=$(cd "$prefix" && pwd -P)
unset HARNESSDOCTOR_BASE HARNESSDOCTOR_DATA
if [ -e "$settings" ] || [ -L "$settings" ]; then
 safe "$settings" || die "Refusing $settings: it must be a regular file owned by the trusted account, not writable by others."
 trusted_dir "$(dirname "$settings")"
 . "$settings"
fi
base=${HARNESSDOCTOR_BASE:-/opt/harnessdoctor}
data=${HARNESSDOCTOR_DATA:-/var/lib/harnessdoctor}
if [ -n "$prefix" ]; then
 for path in "$base" "$data"; do case "$path" in "$prefix"/*) ;; *) die "A test run keeps every path under $prefix: $path";; esac; done
fi
[ -d "$data" ] && [ ! -L "$data" ] || die "No data directory at $data."
# Where the server writes what it is asked: its -data directory and live. A server
# that has not made it yet has asked nothing.
live=$(cd "$data" && pwd -P)/live
[ -e "$live" ] || [ -L "$live" ] || exit 0
[ -d "$live" ] && [ ! -L "$live" ] || die "Refusing $live: not a directory, or a link."
queue=$live
trusted_dir "$base"
trusted_dir "$base/state"
origin=https://github.com/rodriveracom/harnessdoctor/releases/download
status=$base/state/upgrade-status.json
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$1" | cut -d' ' -f1; }; else sum() { shasum -a 256 "$1" | cut -d' ' -f1; }; fi
now() { date +%s; }

# Nothing waiting is not an error: the job may run for a file that was already taken.
waiting || exit 0

# One apply at a time, whatever starts it. The lock is a kernel lock on a file in the
# root-owned state directory, taken on descriptor 8 of this shell: it is held while
# this run or any process it starts is alive and is released by the kernel when the
# last of them ends, however it ends, so there is no lock left behind to judge dead
# and take over, and no moment at which two runs can both think they hold it. The
# number is fixed so that the upgrade command can close it before it starts a service.
gate=$base/state/upgrade-apply.flock
[ ! -L "$gate" ] || die "Refusing $gate: it is a link."
( : >> "$gate" ) 2>/dev/null || die "Cannot open $gate."
exec 8>>"$gate"
if command -v flock >/dev/null 2>&1; then
 if flock -n -E 75 8; then rc=0; else rc=$?; fi
elif command -v perl >/dev/null 2>&1; then
 if perl -e 'use Fcntl qw(:flock); open(my $f, ">>&=", 8) or exit 1; flock($f, LOCK_EX|LOCK_NB) or exit 75'; then rc=0; else rc=$?; fi
else
 die 'Neither flock nor perl is installed, so one apply at a time cannot be kept.'
fi
[ "$rc" != 75 ] || { echo 'An upgrade is already being applied.' >&2; exit 75; }
[ "$rc" = 0 ] || die "Cannot lock $gate."
stage=
beat=
cleanup() {
 [ -z "$beat" ] || { pkill -P "$beat" 2>/dev/null; kill "$beat" 2>/dev/null; } || true
 [ -z "$stage" ] || rm -rf "$stage"
}

from=unknown to=unknown
logfile=$base/state/upgrade-apply.log
# note LINE: a line for the log, as plain text the status can hold.
note() { printf '%s\n' "$*" | tr -cd 'A-Za-z0-9 .,:;/_=()+-' | cut -c1-200 >> "$logfile"; }
# write_status STATE: the file the service reads, replaced as a whole.
write_status() {
 tmp=$status.new.$$
 {
  printf '{"state":"%s","from":"%s","to":"%s","at":%s,"log":[' "$1" "$from" "$to" "$(now)"
  tail -n 40 "$logfile" | awk 'BEGIN{n=0}{printf "%s\"%s\"", (n++?",":""), $0}'
  printf ']}\n'
 } > "$tmp"
 chmod 644 "$tmp"
 mv -f "$tmp" "$status"
}
# Whatever stops this run past here, the request is taken and the status says so: an
# error in a write, a failed command, a signal. A request left behind would fire the
# job until its start limit and show "waiting" with nothing to clear it.
ended() {
 code=$?
 trap - EXIT
 cleanup
 if waiting; then
  if safe_dir "$base" && safe_dir "$base/state"; then
   note "The upgrade stopped on an error before it finished (exit $code). Check the server: sudo harnessdoctor-upgrade." 2>/dev/null || true
   write_status failed 2>/dev/null || true
  fi
  take
 fi
 exit "$code"
}
trap ended EXIT
# A signal ends the run through the same trap in every shell: dash runs no EXIT trap
# for a signal it was not told to handle. SIGKILL cannot be caught, and the next run
# reports that as interrupted.
trap 'exit 143' TERM
trap 'exit 130' INT
trap 'exit 129' HUP
: > "$logfile"
# refuse WHY: the request is taken and nothing is changed.
refuse() { note "Refused: $*"; write_status refused; take; echo "$*" >&2; exit 0; }

# A run that holds the lock is the only one. If the status still says an earlier run
# was working, that run died without finishing (the lock was its, and it is gone):
# say so, never guess how far it got, and do not run the request again by itself.
prev=$(sed -n 's/.*"state":"\([^"]*\)".*/\1/p' "$status" 2>/dev/null | head -n 1 || true)
case "$prev" in
 running|queued)
  from=$(sed -n 's/.*"from":"\([^"]*\)".*/\1/p' "$status" | head -n 1); to=$(sed -n 's/.*"to":"\([^"]*\)".*/\1/p' "$status" | head -n 1)
  [ -n "$from" ] || from=unknown; [ -n "$to" ] || to=unknown
  note "An earlier upgrade stopped before it finished. Check the server, then ask again."
  write_status interrupted
  rm -rf "$base"/state/apply.* 2>/dev/null || true
  take
  exit 0;;
esac

# The helper is checked where a refusal can be written down.
safe "$helper" || refuse "the upgrade helper must be a regular file owned by the trusted account, not writable by others"
[ -x "$helper" ] || refuse "the upgrade helper is not executable"

# The request: a regular file the service account owns, small, and exactly the
# shape the server writes.
# The request is opened exactly once, with one open that cannot block and cannot follow
# a link (O_NONBLOCK and O_NOFOLLOW), and is judged on that open descriptor, never on
# the path, which the service account can swap at any moment: it must be a regular file
# owned by the account that owns the data, and at most 512 bytes. The same process reads
# it, so nothing is opened twice. A file swapped for a FIFO or a link before the open is
# refused, and a FIFO cannot hold this job.
command -v perl >/dev/null 2>&1 || refuse 'perl is needed to read the request safely'
owner_of() { stat_of '%u' "$1" '%u'; }
[ -z "$prefix" ] || [ -z "${HARNESSDOCTOR_APPLY_BEFORE_OPEN:-}" ] || "$HARNESSDOCTOR_APPLY_BEFORE_OPEN"
owner=$(owner_of "$data")
if body=$(enter || exit 2; perl -e 'use Fcntl qw(:DEFAULT :mode); my ($p, $uid) = @ARGV; sysopen(my $f, $p, O_RDONLY|O_NONBLOCK|O_NOFOLLOW) or exit 2; my @s = stat($f); S_ISREG($s[2]) or exit 3; $s[4] == $uid or exit 4; my $n = sysread($f, my $b, 513); defined $n or exit 2; $n <= 512 or exit 5; binmode STDOUT; print $b' ./upgrade-request.json "$owner"); then :; else
 case $? in
  3) refuse 'the request is not a regular file';;
  4) refuse 'the request is not owned by the account that owns the data';;
  5) refuse 'the request is too large';;
  *) refuse 'the request could not be opened (it may be a link)';;
 esac
fi

want=$(printf '%s' "$body" | sed -n 's/^{"version":"\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)","nonce":"\([0-9a-f]\{32\}\)","at":[0-9][0-9]*,"by":"[a-z][a-z]*"}$/\1/p')
[ -n "$want" ] || refuse 'the request is not in the shape the server writes'
printf '%s\n' "$want" | grep -Eqx '(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)' || refuse 'the version is not a plain release number'
to=$want
[ -L "$base/current" ] || refuse "no managed installation at $base"
from=$("$base/current/run" discover 2>/dev/null | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')
[ -n "$from" ] || from=unknown
# Only a newer release: compared number by number.
newer=$(awk -v a="$to" -v b="$from" 'BEGIN{split(a,x,".");split(b,y,".");for(i=1;i<=3;i++){if(x[i]+0!=y[i]+0){print (x[i]+0>y[i]+0)?"yes":"no";exit}}print "no"}')
[ "$from" != unknown ] && [ "$newer" = yes ] || refuse "version $to is not newer than the one running ($from)"

# Without the release key nothing is installed.
# The key shared by the host's products is read first. Where anything is there, it
# is the key: a file that cannot be trusted is refused, never passed over.
trust=$prefix/etc/ac.zeo/trust/release-trust.pub
if [ ! -e "$trust" ] && [ ! -L "$trust" ]; then trust=$(dirname "$settings")/release-trust.pub; fi
[ -e "$trust" ] || [ -L "$trust" ] || refuse "no release key at $trust: see DEPLOYMENT.md"
# Its folder is resolved once, so that the folders checked are those of the path
# openssl is then given. A refusal here is written down like any other.
folder=$(dirname "$trust")
[ -d "$folder" ] && [ ! -L "$folder" ] || refuse "Refusing $folder: not a directory, or a link."
folder=$(cd "$folder" && pwd -P) || refuse "the folder of $trust cannot be entered"
why=$( (queue=; chain "$folder") 2>&1) || refuse "$why"
trust=$folder/release-trust.pub
safe "$trust" || refuse "$trust must be a regular file owned by the trusted account, not writable by others"
command -v "$openssl" >/dev/null 2>&1 || refuse 'openssl is needed to check the signature'

# Fetch into a directory only root can write, so that nothing can be swapped between
# the check and the use.
stage=$(mktemp -d "$base/state/apply.XXXXXX")
zip=harnessdoctor-$to.zip
get() {
 if [ -n "$fetch" ]; then "$fetch" "$1" "$stage/$1"
 else curl --proto '=https' --tlsv1.2 -fsSL --max-time 600 --max-filesize 67108864 -o "$stage/$1" "$origin/v$to/$1"
 fi
}
# While this run works it says so every few seconds, in a file only root writes, so
# that a status of running with no recent beat is known to be a dead run.
beatfile=$base/state/upgrade-heartbeat
every=5
[ -z "$prefix" ] || every=${HARNESSDOCTOR_APPLY_BEAT:-5}
parent=$$
( while kill -0 "$parent" 2>/dev/null; do now > "$beatfile.$parent" && chmod 644 "$beatfile.$parent" && mv -f "$beatfile.$parent" "$beatfile"; sleep "$every"; done ) 8>&- &
beat=$!
write_status running
note "Fetching $to from github.com/rodriveracom/harnessdoctor"
# reject WHY: as refuse, once the run has said it is working.
reject() { note "$*"; write_status refused; take; exit 0; }
for file in MANIFEST.json MANIFEST.json.sig "$zip"; do
 get "$file" >/dev/null 2>&1 || reject "Could not fetch $file"
done
# The signature is base64 Ed25519 over the manifest's bytes. Nothing in the manifest
# is read before it holds.
tr -d '\r\n' < "$stage/MANIFEST.json.sig" | "$openssl" base64 -d -A > "$stage/signature" 2>/dev/null || true
"$openssl" pkeyutl -verify -pubin -inkey "$trust" -rawin -in "$stage/MANIFEST.json" -sigfile "$stage/signature" >/dev/null 2>&1 ||
 reject "MANIFEST.json is not signed by the release key, or this openssl cannot check Ed25519 (OpenSSL 3 can)"
# The whole document must be the one scripts/write-manifest.sh writes for this
# version: with the digests, the commit and the time masked, byte for byte.
# What is masked below must first be what it stands for.
[ "$(grep -c '"sha256": "[0-9a-f]\{64\}"' "$stage/MANIFEST.json")" = 4 ] &&
 grep -qx '"commit": "[0-9a-f]\{40\}",' "$stage/MANIFEST.json" &&
 grep -qx '"released_at": "[0-9]\{4\}-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z",' "$stage/MANIFEST.json" ||
 reject "The signed manifest is not that of harnessdoctor $to"
sed -e 's/"sha256": "[0-9a-f]\{64\}"/"sha256": "H"/' \
 -e 's/^"commit": "[0-9a-f]\{40\}",$/"commit": "C",/' \
 -e 's/^"released_at": "[0-9]\{4\}-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z",$/"released_at": "T",/' \
 "$stage/MANIFEST.json" > "$stage/shape"
entry() { printf '"%s": {"file": "%s", "sha256": "H", "sig_file": "%s.sig"}' "$1" "$2" "$2"; }
name=harnessdoctor-$to
{
 printf '{\n"schema": "zeo.release-manifest/v1",\n"product": "harnessdoctor",\n"version": "%s",\n' "$to"
 printf '"commit": "C",\n"released_at": "T",\n"artifacts": {\n'
 printf '%s,\n' "$(entry server "$name.zip")" "$(entry collector-linux-amd64 "$name-collector-linux-amd64")" "$(entry collector-linux-arm64 "$name-collector-linux-arm64")"
 printf '%s\n}\n}\n' "$(entry collector-darwin-arm64 "$name-collector-darwin-arm64")"
} > "$stage/expected"
cmp -s "$stage/shape" "$stage/expected" || reject "The signed manifest is not that of harnessdoctor $to"
listed=$(sed -n 's/^"server": {[^}]*"sha256": "\([0-9a-f]\{64\}\)".*/\1/p' "$stage/MANIFEST.json")
[ -n "$listed" ] && [ "$listed" = "$(sum "$stage/$zip")" ] || reject "$zip is not the file the signed manifest names"
note "Checked $zip against the signed manifest"
# harnessdoctor-upgrade expects the archive's digest beside it.
printf '%s  %s\n' "$listed" "$zip" > "$stage/SHA256SUMS"
out=$base/state/upgrade-apply.out
if "$helper" "$stage/$zip" > "$out" 2>&1; then rc=0; else rc=$?; fi
while IFS= read -r line; do note "$line"; done < "$out"
now_version=$("$base/current/run" discover 2>/dev/null | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')
# Only what the helper itself proved is reported as recovered. It prints "Rolled back
# to FROM" after checking that FROM serves with the claim and the pairings it had; a
# failure without that line may have refused before changing anything, or stopped
# somewhere the helper did not classify, and is reported as failed, not as rolled back.
if [ "$rc" = 0 ] && [ "$now_version" = "$to" ]; then write_status succeeded
elif grep -q 'ROLLBACK FAILED' "$out"; then write_status rollback-failed
elif [ "$rc" != 0 ] && [ "$now_version" = "$from" ] && grep -q "^Rolled back to $from; " "$out"; then write_status rolled-back
else
 note "The upgrade did not finish, and the helper did not report a verified rollback. Check which release the server runs: sudo harnessdoctor-upgrade."
 write_status failed
fi
# The request is the claim on this upgrade, and it stays until the work is done.
take
