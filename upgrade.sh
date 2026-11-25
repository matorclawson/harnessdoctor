#!/bin/sh
# Upgrade a Harnessdoctor server:   sudo harnessdoctor-upgrade RELEASE.zip
# or, from an unpacked release:     sudo sh upgrade.sh [RELEASE.zip]
#
# A managed install always needs root and reads its settings only from
# /etc/harnessdoctor/upgrade.env, which root must own. A test run sets
# HARNESSDOCTOR_TEST_PREFIX, must not be root, and keeps everything under it.
set -eu
umask 077
PATH=$PATH:/usr/sbin:/sbin
die() { echo "$*" >&2; exit 1; }
prefix=${HARNESSDOCTOR_TEST_PREFIX:-}
fault=
if [ -n "$prefix" ]; then
 [ "$(id -u)" != 0 ] || die 'A test run must not be root.'
 trusted=$(id -u)
 settings=$prefix/etc/upgrade.env
 helper=$prefix/bin/harnessdoctor-upgrade
 fault=${HARNESSDOCTOR_TEST_FAIL:-}
else
 [ "$(id -u)" = 0 ] || die 'Run with sudo.'
 trusted=0
 settings=/etc/harnessdoctor/upgrade.env
 helper=/usr/local/bin/harnessdoctor-upgrade
fi

# kept PATH: owned by the trusted account and not writable by group or others.
kept() {
 if [ "$(uname -s)" = Darwin ]; then set -- $(stat -f '%u %Lp' "$1"); else set -- $(stat -c '%u %a' "$1"); fi
 [ "$1" = "$trusted" ] || return 1
 case "$2" in *[2367]?|*[2367]) return 1;; esac
}
safe() { [ -f "$1" ] && [ ! -L "$1" ] && kept "$1"; }
safe_dir() { [ -d "$1" ] && [ ! -L "$1" ] && kept "$1"; }
unset HARNESSDOCTOR_BASE HARNESSDOCTOR_DATA HARNESSDOCTOR_CONFIG HARNESSDOCTOR_HEALTH HARNESSDOCTOR_SERVICE HARNESSDOCTOR_SERVICE_CMD HARNESSDOCTOR_UNIT
if [ -e "$settings" ] || [ -L "$settings" ]; then
 safe "$settings" || die "Refusing $settings: it must be a regular file owned by $([ "$trusted" = 0 ] && echo root || echo you), not writable by group or others."
 . "$settings"
fi
base=${HARNESSDOCTOR_BASE:-/opt/harnessdoctor}
data=${HARNESSDOCTOR_DATA:-/var/lib/harnessdoctor}
config=${HARNESSDOCTOR_CONFIG:-/etc/harnessdoctor}
health=${HARNESSDOCTOR_HEALTH:-http://127.0.0.1:8812}
hook=${HARNESSDOCTOR_SERVICE_CMD:-}
if [ "$(uname -s)" = Darwin ]; then
 service=${HARNESSDOCTOR_SERVICE:-ac.zeo.harnessdoctor.server}
 unit=${HARNESSDOCTOR_UNIT:-/Library/LaunchDaemons/$service.plist}
else
 service=${HARNESSDOCTOR_SERVICE:-harnessdoctor.service}
 unit=${HARNESSDOCTOR_UNIT:-/etc/systemd/system/$service}
fi
if [ -n "$prefix" ]; then
 for path in "$base" "$data" "$config" "$unit"; do
  case "$path" in "$prefix"/*) ;; *) die "A test run keeps every path under $prefix: $path";; esac
 done
fi
[ -z "$hook" ] || safe "$hook" || die "Refusing the service command $hook: wrong owner or writable by others."
[ -d "$data" ] && [ ! -L "$data" ] || die "No data directory at $data (or it is a link). Set HARNESSDOCTOR_DATA in $settings."
[ ! -L "$config" ] || die "$config is a link. Set HARNESSDOCTOR_CONFIG to the real directory."
[ -L "$base/current" ] || die "No managed installation at $base. Link the running release first: ln -s releases/VERSION $base/current"
# The releases, the switch and the record are only as safe as their directory.
for path in "$base" "$base/releases"; do
 safe_dir "$path" || die "Refusing $path: it must be a directory owned by $([ "$trusted" = 0 ] && echo root || echo you), not writable by group or others."
done
[ ! -e "$base/state" ] && [ ! -L "$base/state" ] || safe_dir "$base/state" || die "Refusing $base/state: wrong owner, writable by others or not a directory."
# Switching the link only upgrades a service that runs through it.
[ -f "$unit" ] && grep -Fq "$base/current/" "$unit" || die "The service file $unit does not run $base/current/run. Nothing changed."
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$@"; }; else sum() { shasum -a 256 "$@"; }; fi
semver() { printf '%s\n' "$1" | grep -Eqx '(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?'; }

control() {
 if [ -n "$hook" ]; then "$hook" "$1"
 elif [ "$(uname -s)" = Darwin ]; then
  if [ "$1" = stop ]; then launchctl bootout "system/$service"; else launchctl bootstrap system "$unit"; fi
 else systemctl "$1" "$service"
 fi
}
version_of() { "$1/run" discover | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
served() { curl -s --max-time 2 "$health/api/version" || true; }
owned() { curl -s --max-time 2 "$health/api/health" | sed -n 's/.*"owned":true.*/true/p; s/.*"owned":false.*/false/p' | head -n 1; }
# devices counts the approved pairings the server has on record.
devices() { { grep -o '"Status":"approved"' "$data/live/collectors.json" 2>/dev/null || true; } | wc -l | tr -d ' '; }
switch() {
 rm -f "$base/current.next" || return 1
 ln -s "releases/$1" "$base/current.next" || return 1
 if [ "$(uname -s)" = Darwin ]; then mv -fh "$base/current.next" "$base/current"; else mv -fT "$base/current.next" "$base/current"; fi
}

mkdir "$base/upgrade.lock" 2>/dev/null || die "Another upgrade holds $base/upgrade.lock."
stage=
stopped=
started=
finished=
cleanup() {
 status=$?
 trap - EXIT HUP INT TERM
 set +e
 # Anything that fails after the service stopped ends up here.
 [ -z "$stopped" ] || [ -n "$finished" ] || recover
 [ -z "$stage" ] || rm -rf "$stage"
 rmdir "$base/upgrade.lock"
 exit $status
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
stage=$(mktemp -d "$base/.stage.XXXXXX")

# 1. Verify the archive before anything runs from it.
if [ $# -ge 1 ]; then
 archive=$1
 [ -f "$archive" ] || die "No such file: $archive"
 folder=$(cd "$(dirname "$archive")" && pwd)
 name=$(basename "$archive")
 manifest=$folder/${name%.zip}-SHA256SUMS
 [ -f "$manifest" ] || manifest=$folder/SHA256SUMS
 [ -f "$manifest" ] || die "Put the release's SHA256SUMS file beside $name."
 want=$(awk -v name="$name" '$2 == name { print $1 }' "$manifest")
 cp "$archive" "$stage/release.zip"
 got=$(sum "$stage/release.zip")
 [ -n "$want" ] && [ "$want" = "${got%% *}" ] || die "$name does not match SHA256SUMS. Nothing changed."
 unzip -q "$stage/release.zip" -d "$stage"
 tree=$stage/harnessdoctor
 digest=$want
else
 tree=$(cd "$(dirname "$0")" && pwd)
 [ -f "$tree/SHA256SUMS" ] || die 'Run: sudo harnessdoctor-upgrade RELEASE.zip'
 digest=$(sum "$tree/SHA256SUMS"); digest=${digest%% *}
fi
(cd "$tree" && sum -c SHA256SUMS >/dev/null 2>&1) || die 'The release files do not match their SHA256SUMS. Nothing changed.'
new=$(version_of "$tree")
semver "$new" || die 'The release does not report a usable version.'

# 2. Compare with what is serving.
old=$(version_of "$base/current")
semver "$old" || die "Cannot read the version in $base/current."
previous=$(basename "$(readlink "$base/current")")
semver "$previous" || die "$base/current must link to releases/VERSION."
[ -d "$base/releases/$previous" ] && [ ! -L "$base/releases/$previous" ] || die "releases/$previous is not a directory."
if [ "$new" = "$old" ]; then echo "Already serving $new. Nothing changed."; exit 0; fi
before=$(owned)
[ -n "$before" ] || die "The server at $health is not answering. Fix it before upgrading. Nothing changed."

# 3. Install side by side.
[ "$new" != "$previous" ] || die "releases/$new is already in use."
[ ! -L "$base/releases/$new" ] || die "releases/$new is a link. Remove it first."
rm -rf "$base/releases/$new"
cp -R "$tree" "$base/releases/$new"
chmod -R a+rX,go-w "$base/releases/$new"

stamp=$(date -u +%Y%m%dT%H%M%SZ)
mkdir -p "$base/backups"
chmod 0700 "$base/backups"
# Unique even when a retry starts within the same second.
backup=$(mktemp -d "$base/backups/$old-to-$new-$stamp.XXXXXX")

# The record lives in a root-owned directory, never in the service's data.
record() {
 mkdir -p "$base/state" && chmod 0755 "$base/state" || return 1
 # Written beside the record and renamed over it.
 [ ! -d "$base/state/upgrade.json" ] || return 1
 temporary=$(mktemp "$base/state/.upgrade.XXXXXX") || return 1
 printf '{"from":"%s","to":"%s","sha256":"%s","at":%s,"rolledBack":%s}\n' "$old" "$new" "$digest" "$(date +%s)" "$1" >"$temporary" &&
 chmod 0644 "$temporary" &&
 mv -f "$temporary" "$base/state/upgrade.json" || { rm -f "$temporary"; return 1; }
}
note() { record "$1" 2>/dev/null || echo 'Warning: the upgrade record could not be written.' >&2; }

recover() {
 echo "The upgrade failed. Rolling back to $old." >&2
 if [ -n "$started" ]; then
  control stop
  # Only a release that ran can have changed the data.
  if mv "$data" "$backup/failed-data" && mkdir "$data" && cp -Rp "$backup/data/." "$data/"; then :; else
   echo "Data could not be restored. The copy is $backup/data; restore it by hand before starting." >&2
   return 1
  fi
 fi
 switch "$previous"
 [ -L "$base/releases/$new" ] || rm -rf "$base/releases/$new"
 note true
 control start || { echo "Rollback could not start the service. Start it by hand." >&2; return 1; }
 i=0
 while [ -z "$(owned)" ]; do
  i=$((i+1))
  [ $i -lt 60 ] || { echo "Rolled back to $old, but it is not answering. Check the service." >&2; return 1; }
  sleep 0.5
 done
 echo "Rolled back to $old; it is serving again." >&2
}

# 4. Stop, back up privately, switch, start and check.
stopped=1
control stop
count=$(devices)
cp -Rp "$data" "$backup/data"
[ ! -d "$config" ] || cp -Rp "$config" "$backup/config"
[ "$fault" != switch ] || die 'Injected failure while switching.'
switch "$new"
note false
started=1
control start
i=0
until served | grep -q "\"version\":\"$new\"" && [ "$(owned)" = "$before" ] && [ "$(devices)" = "$count" ]; do
 i=$((i+1))
 [ $i -lt 60 ] || die 'The new release failed its health check.'
 sleep 0.5
done
finished=1

# 5. The command for the next upgrade, one rollback release and one backup.
mkdir -p "$(dirname "$helper")"
rm -f "$helper"
cp "$base/releases/$new/upgrade.sh" "$helper"
chmod 0755 "$helper"
for release in "$base"/releases/*; do
 name=$(basename "$release")
 if semver "$name" && [ -d "$release" ] && [ ! -L "$release" ] && [ "$name" != "$new" ] && [ "$name" != "$previous" ]; then rm -rf "$release"; fi
done
for kept in "$base"/backups/*; do
 if [ -d "$kept" ] && [ ! -L "$kept" ] && [ "$kept" != "$backup" ]; then rm -rf "$kept"; fi
done
echo "Upgraded $old to $new. Checked: the version is serving, ownership is $before as before, and $count approved device pairings are on record as before. Browsers sign in again."
