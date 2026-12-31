#!/bin/sh
# Upgrade a Harnessdoctor server:   sudo harnessdoctor-upgrade RELEASE.zip
# Set the owner password:           sudo harnessdoctor-upgrade setup
# or, from an unpacked release:     sudo sh upgrade.sh RELEASE.zip
#
# Only a release that the key in release-trust.pub signed is installed. Where
# that key is not installed yet, --allow-unsigned-bootstrap, given first, takes a
# release on its checksums alone: for the one step onto signed releases.
#
# A managed install always needs root and reads its settings only from
# /etc/harnessdoctor/upgrade.env, which root must own. A test run sets
# HARNESSDOCTOR_TEST_PREFIX, must not be root, and keeps everything under it.
set -eu
umask 077
PATH=$PATH:/usr/sbin:/sbin
die() { echo "$*" >&2; exit 1; }
unsigned=
if [ "${1:-}" = --allow-unsigned-bootstrap ]; then unsigned=1; shift; fi
prefix=${HARNESSDOCTOR_TEST_PREFIX:-}
fault=
if [ -n "$prefix" ]; then
 [ "$(id -u)" != 0 ] || die 'A test run must not be root.'
 trusted=$(id -u)
 settings=$prefix/etc/upgrade.env
 shared_trust=$prefix/etc/ac.zeo/trust/release-trust.pub
 helper=$prefix/bin/harnessdoctor-upgrade
 fault=${HARNESSDOCTOR_TEST_FAIL:-}
 openssl=${HARNESSDOCTOR_TEST_OPENSSL:-openssl}
else
 [ "$(id -u)" = 0 ] || die "Run as: an administrator · On: the server · Needs sudo
  sudo $0 ${1:-RELEASE.zip}"
 trusted=0
 settings=/etc/harnessdoctor/upgrade.env
 shared_trust=/etc/ac.zeo/trust/release-trust.pub
 helper=/usr/local/bin/harnessdoctor-upgrade
 openssl=openssl
fi

# kept PATH: owned by the trusted account and not writable by group or others.
kept() {
 if [ "$(uname -s)" = Darwin ]; then set -- $(stat -f '%u %Lp' "$1"); else set -- $(stat -c '%u %a' "$1"); fi
 [ "$1" = "$trusted" ] || return 1
 case "$2" in *[2367]?|*[2367]) return 1;; esac
}
safe() { [ -f "$1" ] && [ ! -L "$1" ] && kept "$1"; }
safe_dir() { [ -d "$1" ] && [ ! -L "$1" ] && kept "$1"; }
who() { if [ "$trusted" = 0 ]; then echo root; else echo you; fi; }
# chain DIR: the folders of DIR exactly as it is written, a resolved path, checked
# from the top down. Nothing is resolved again: a link put in one since is refused.
chain() {
 [ "$1" = / ] || [ "$1" = "$prefix" ] || chain "$(dirname "$1")"
 safe_dir "$1" || die "Refusing $1: it must be a directory, not a link, owned by $(who) and not writable by group or others."
}
# trusted_dir DIR: DIR itself is not a link, and DIR and every directory above it
# are owned by the trusted account and not writable by others. A test run stops
# at its prefix.
trusted_dir() {
 [ -d "$1" ] && [ ! -L "$1" ] || die "Refusing $1: not a directory, or a link."
 chain "$(cd "$1" && pwd -P)"
}
trusted_file() {
 safe "$1" || die "Refusing $1: it must be a regular file owned by $(who), not writable by group or others."
 trusted_dir "$(dirname "$1")"
}
[ -z "$prefix" ] || prefix=$(cd "$prefix" && pwd -P)
unset HARNESSDOCTOR_BASE HARNESSDOCTOR_DATA HARNESSDOCTOR_CONFIG HARNESSDOCTOR_HEALTH HARNESSDOCTOR_SERVICE HARNESSDOCTOR_SERVICE_CMD HARNESSDOCTOR_UNIT
if [ -e "$settings" ] || [ -L "$settings" ]; then
 trusted_file "$settings"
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
[ -z "$hook" ] || trusted_file "$hook"
case "$data" in /*) ;; *) die "HARNESSDOCTOR_DATA must be an absolute path: $data";; esac
[ -d "$data" ] && [ ! -L "$data" ] || die "No data directory at $data (or it is a link). Set HARNESSDOCTOR_DATA in $settings."
[ ! -L "$config" ] || die "$config is a link. Set HARNESSDOCTOR_CONFIG to the real directory."
[ -L "$base/current" ] || die "No managed installation at $base. Link the running release first: ln -s releases/VERSION $base/current"
# The releases, the switch and the record are only as safe as their directory.
trusted_dir "$base"
trusted_dir "$base/releases"
# harnessdoctor-upgrade setup: print a single-use link for choosing the owner's
# password. The serving release runs as the account that owns the data, never as
# root, and shows the link only in a terminal.
if [ "${1:-}" = setup ]; then
 [ $# -eq 1 ] || die 'usage: harnessdoctor-upgrade setup'
 if [ "$(uname -s)" = Darwin ]; then account=$(stat -f %u "$data"); else account=$(stat -c %u "$data"); fi
 [ "$account" != 0 ] || die "setup never runs as root, and $data belongs to root. Give it to the account that runs the server."
 cd /
 if [ "$account" = "$(id -u)" ]; then exec "$base/current/run" setup "$data"
 elif command -v sudo >/dev/null 2>&1; then exec sudo -u "#$account" -- "$base/current/run" setup "$data"
 else exec runuser -u "$(id -nu "$account")" -- "$base/current/run" setup "$data"
 fi
fi
for path in "$base/state" "$base/backups"; do
 [ ! -e "$path" ] && [ ! -L "$path" ] || trusted_dir "$path"
done
mkdir -p "$(dirname "$helper")"
trusted_dir "$(dirname "$helper")"
# Switching the link only upgrades a service that runs through it.
[ -f "$unit" ] || die "No service file at $unit. Set HARNESSDOCTOR_UNIT in $settings."
trusted_file "$unit"
grep -Fq "$base/current/" "$unit" || die "The service file $unit does not run $base/current/run. Nothing changed."
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$@"; }; else sum() { shasum -a 256 "$@"; }; fi
semver() { printf '%s\n' "$1" | grep -Eqx '(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?'; }

control() {
 # A service started from here must not keep a lock open: this run's on 9, or the
 # apply job's, which it hands down on 8.
 if [ -n "$hook" ]; then "$hook" "$1" 8>&- 9>&-
 elif [ "$(uname -s)" = Darwin ]; then
  if [ "$1" = stop ]; then launchctl bootout "system/$service"; else launchctl bootstrap system "$unit"; fi
 else systemctl "$1" "$service"
 fi
}
version_of() { "$1/run" discover | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
served() { curl -s --max-time 2 "$health/api/version" || true; }
owned() { curl -s --max-time 2 "$health/api/health" | sed -n 's/.*"owned":true.*/true/p; s/.*"owned":false.*/false/p' | head -n 1; }
# devices [RELEASE] counts approved pairings. The service owns that record, so the
# new release reads it as the account that owns the data directory, never as root.
devices() {
 reader=${1:-$base/releases/$new}/run
 if [ "$(uname -s)" = Darwin ]; then account=$(stat -f %u "$data"); else account=$(stat -c %u "$data"); fi
 if [ "$account" = "$(id -u)" ]; then
  counted=$("$reader" count-pairings "$data") || counted=unreadable
 elif command -v sudo >/dev/null 2>&1; then
  counted=$(sudo -n -u "#$account" -- "$reader" count-pairings "$data") || counted=unreadable
 else
  counted=$(runuser -u "$(id -nu "$account")" -- "$reader" count-pairings "$data") || counted=unreadable
 fi
 case "$counted" in ''|*[!0-9]*) counted=unreadable;; esac
 echo "$counted"
}
# listing DIR: owner, group, mode and name of everything inside, and of DIR.
listing() {
 (cd "$1" && if [ "$(uname -s)" = Darwin ]; then find . -exec stat -f '%u %g %Lp %N' {} +; else find . -exec stat -c '%u %g %a %n' {} +; fi) | LC_ALL=C sort
}
answering() { curl -s --max-time 2 -o /dev/null "$health/api/health"; }
# confirm_stopped: the service manager and the port both say it is gone.
confirm_stopped() {
 n=0
 while :; do
  gone=1
  ! answering || gone=
  if [ -z "$hook" ]; then
   if [ "$(uname -s)" = Darwin ]; then ! launchctl print "system/$service" >/dev/null 2>&1 || gone=
   else ! systemctl is-active --quiet "$service" || gone=; fi
  fi
  [ -z "$gone" ] || return 0
  n=$((n+1))
  [ $n -lt 40 ] || return 1
  sleep 0.5
 done
}
# place FROM TO: rename onto TO, never into a directory that TO links to.
place() {
 if [ "$(uname -s)" = Darwin ]; then mv -h "$1" "$2"; else mv -T "$1" "$2"; fi
}
switch() {
 rm -f "$base/current.next" || return 1
 ln -s "releases/$1" "$base/current.next" || return 1
 if [ "$(uname -s)" = Darwin ]; then mv -fh "$base/current.next" "$base/current"; else mv -fT "$base/current.next" "$base/current"; fi
}

# The next upgrade's command is staged beside the old one and renamed over it,
# so the old one stays until the new one is complete.
install_helper() {
 [ "$fault" != helper ] || return 1
 [ ! -d "$helper" ] || return 1
 temporary=$(mktemp "$helper.XXXXXX") || return 1
 cp "$base/current/upgrade.sh" "$temporary" && chmod 0755 "$temporary" && mv -f "$temporary" "$helper" || { rm -f "$temporary"; return 1; }
}
helper_ok() { [ -x "$helper" ] && cmp -s "$base/current/upgrade.sh" "$helper"; }

# One upgrade at a time. On Linux the lock is held on an open file, which the
# system releases when this process ends: some mkdir programs there let two
# callers both succeed in making the same directory. The directory remains the
# lock that earlier versions of this command take, and the one used on macOS.
if [ "$(uname -s)" = Darwin ]; then
 /bin/mkdir "$base/upgrade.lock" 2>/dev/null || die "Another upgrade holds $base/upgrade.lock."
else
 command -v flock >/dev/null 2>&1 || die 'flock (from util-linux) is needed. Nothing changed.'
 [ ! -L "$base/upgrade.flock" ] || die "Refusing $base/upgrade.flock: it is a link."
 exec 9>>"$base/upgrade.flock"
 flock -n 9 || die "Another upgrade holds $base/upgrade.flock."
 mkdir "$base/upgrade.lock" 2>/dev/null || die "Another upgrade holds $base/upgrade.lock."
fi
stage=
probe=
stopped=
started=
finished=
older=
older_file=
cleanup() {
 status=$?
 trap - EXIT HUP INT TERM
 set +e
 # Anything that fails after the service stopped ends up here.
 [ -z "$stopped" ] || [ -n "$finished" ] || recover
 [ -z "$stage" ] || rm -rf "$stage"
 [ -z "$probe" ] || rm -rf "$probe"
 # An older command that was not replaced is enabled again; one installed in
 # its place keeps its own mode.
 if [ -n "$older" ] && [ -f "$helper" ] && [ "$(stat -c %i "$helper")" = "$older_file" ]; then
  chmod "$older" "$helper" || echo "Could not enable the earlier upgrade command again. Run: sudo chmod $older $helper" >&2
 fi
 rmdir "$base/upgrade.lock"
 exit $status
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
# An installed command from before the file lock knows only the directory, so
# on Linux nobody can start it while this runs.
if [ "$(uname -s)" != Darwin ] && [ -f "$helper" ] && [ ! -L "$helper" ] && [ -x "$helper" ] && ! grep -q 'upgrade\.flock' "$helper"; then
 older=$(stat -c %a "$helper")
 older_file=$(stat -c %i "$helper")
 chmod a-x "$helper"
fi
stage=$(mktemp -d "$base/.stage.XXXXXX")

# 1. Verify the release before anything runs from it. Where the release key is
# installed, only what it signed is installed, whatever was asked.
# The key shared by the host's products is read first. Where anything is there, it
# is the key: a file that cannot be trusted is refused, never passed over.
trust=$shared_trust
if [ ! -e "$trust" ] && [ ! -L "$trust" ]; then trust=$(dirname "$settings")/release-trust.pub; fi
keyed=
if [ -e "$trust" ] || [ -L "$trust" ]; then
 # Its folder is resolved once, so that the folders checked are those of the path
 # openssl is then given.
 folder=$(dirname "$trust")
 [ -d "$folder" ] && [ ! -L "$folder" ] || die "Refusing $folder: not a directory, or a link."
 folder=$(cd "$folder" && pwd -P)
 trust=$folder/release-trust.pub
 safe "$trust" || die "Refusing $trust: it must be a regular file owned by $(who), not writable by group or others."
 chain "$folder"
 keyed=1
fi
if [ -z "$keyed" ]; then
 [ -n "$unsigned" ] || die "No release key at $trust, so no signature can be checked. Nothing changed.
Install the release's public key there (DEPLOYMENT.md, Sign a release). To install
this one release on its checksums alone, give --allow-unsigned-bootstrap first."
 echo "WARNING: --allow-unsigned-bootstrap: no release key at $trust. This release's" >&2
 echo "signature is NOT checked; its checksums only show that it arrived whole." >&2
fi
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
 # What the key signed: MANIFEST.json and its signature, beside the archive.
 if [ -n "$keyed" ]; then
  [ -f "$folder/MANIFEST.json" ] && [ -f "$folder/MANIFEST.json.sig" ] ||
   die "Put the release's MANIFEST.json and MANIFEST.json.sig beside $name: $trust pins the release key. Nothing changed."
  cp "$folder/MANIFEST.json" "$folder/MANIFEST.json.sig" "$stage/"
  tr -d '\r\n' < "$stage/MANIFEST.json.sig" | "$openssl" base64 -d -A > "$stage/signature" 2>/dev/null || true
  "$openssl" pkeyutl -verify -pubin -inkey "$trust" -rawin -in "$stage/MANIFEST.json" -sigfile "$stage/signature" >/dev/null 2>&1 ||
   die 'MANIFEST.json is not signed by the release key, or this openssl cannot check Ed25519 (OpenSSL 3 can). Nothing changed.'
  # The whole document must be the one scripts/write-manifest.sh writes: with the
  # digests, the commit and the time masked, byte for byte, as upgrade-apply.sh has it.
  version=$(sed -n 's/^"version": "\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)",$/\1/p' "$stage/MANIFEST.json" | head -n 1)
  # What is masked below must first be what it stands for.
  [ "$(grep -c '"sha256": "[0-9a-f]\{64\}"' "$stage/MANIFEST.json")" = 4 ] &&
   grep -qx '"commit": "[0-9a-f]\{40\}",' "$stage/MANIFEST.json" &&
   grep -qx '"released_at": "[0-9]\{4\}-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z",' "$stage/MANIFEST.json" ||
   die 'The signed manifest is not that of a Harnessdoctor release. Nothing changed.'
  sed -e 's/"sha256": "[0-9a-f]\{64\}"/"sha256": "H"/' \
   -e 's/^"commit": "[0-9a-f]\{40\}",$/"commit": "C",/' \
   -e 's/^"released_at": "[0-9]\{4\}-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z",$/"released_at": "T",/' \
   "$stage/MANIFEST.json" > "$stage/shape"
  entry() { printf '"%s": {"file": "%s", "sha256": "H", "sig_file": "%s.sig"}' "$1" "$2" "$2"; }
  release=harnessdoctor-$version
  {
   printf '{\n"schema": "zeo.release-manifest/v1",\n"product": "harnessdoctor",\n"version": "%s",\n' "$version"
   printf '"commit": "C",\n"released_at": "T",\n"artifacts": {\n'
   printf '%s,\n' "$(entry server "$release.zip")" "$(entry collector-linux-amd64 "$release-collector-linux-amd64")" "$(entry collector-linux-arm64 "$release-collector-linux-arm64")"
   printf '%s\n}\n}\n' "$(entry collector-darwin-arm64 "$release-collector-darwin-arm64")"
  } > "$stage/expected"
  [ -n "$version" ] && cmp -s "$stage/shape" "$stage/expected" || die 'The signed manifest is not that of a Harnessdoctor release. Nothing changed.'
  [ "$(sed -n 's/^"server": {[^}]*"sha256": "\([0-9a-f]\{64\}\)".*/\1/p' "$stage/MANIFEST.json")" = "${got%% *}" ] ||
   die "$name is not the server archive the signed manifest names. Nothing changed."
 fi
 unzip -q "$stage/release.zip" -d "$stage"
 tree=$stage/harnessdoctor
 digest=$want
else
 [ -z "$keyed" ] || die "An unpacked folder has no signature to check, and $trust pins the release key. Nothing changed.
Give the release archive: sudo harnessdoctor-upgrade RELEASE.zip"
 tree=$(cd "$(dirname "$0")" && pwd)
 [ -f "$tree/SHA256SUMS" ] || die 'Run as: an administrator · On: the server · Needs sudo
  sudo harnessdoctor-upgrade RELEASE.zip'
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
# expected_serving: the selected version answers and reports whether it is owned.
# Releases up to 0.4.3 have no version route.
expected_serving() {
 [ -n "$(owned)" ] || return 1
 case "$(served)" in
  *"\"version\":\"$new\""*) return 0;;
  *'"version":'*) return 1;;
 esac
 case "$new" in 0.[0-3].*|0.4.[0-3]|0.4.[0-3]-*) return 0;; *) return 1;; esac
}
if [ "$new" = "$old" ]; then
 tries=0
 until expected_serving; do
  tries=$((tries+1))
  if [ $tries -ge 10 ]; then
   echo "$new is selected but it is NOT serving at $health. Nothing was changed." >&2
   echo "As $(who):" >&2
   echo "  1. If an earlier run printed ROLLBACK FAILED, follow the steps it printed first." >&2
   echo "  2. Check which release is selected: readlink $base/current" >&2
   if [ -n "$hook" ]; then echo "  3. Start the service: $hook start" >&2
   elif [ "$(uname -s)" = Darwin ]; then echo "  3. Start the service:" >&2; echo "   Run as: an administrator · On: the server · Needs sudo" >&2; echo "     sudo launchctl bootstrap system $unit" >&2
   else echo "  3. Start the service:" >&2; echo "   Run as: an administrator · On: the server · Needs sudo" >&2; echo "     sudo systemctl start $service" >&2; fi
   echo "  4. Check $health/api/version, then run this command again." >&2
   exit 1
  fi
  sleep 0.5
 done
 if [ -f "$base/current/upgrade.sh" ] && ! helper_ok; then
  install_helper || die "Already serving $new, but $helper could not be installed. Fix that path and run this again."
  echo "Already serving $new. Repaired $helper."
 else
  echo "Already serving $new. Nothing changed."
 fi
 exit 0
fi
before=$(owned)
[ -n "$before" ] || die "The server at $health is not answering. Fix it before upgrading. Nothing changed."

# A release without this command would treat it as a request to start a monitor.
"$tree/run" discover | grep -q '"count_pairings":true' || die "Release $new cannot count pairings, so it cannot be checked. Nothing changed."

# 3. Install side by side.
[ "$new" != "$previous" ] || die "releases/$new is already in use."
[ ! -L "$base/releases/$new" ] || die "releases/$new is a link. Remove it first."
# The pairing record, which also holds the claim, is read while the old release
# still serves. If it cannot be read, nothing may be stopped: going back would
# restart the old release on the same record. A kept copy of the new version may
# already be in releases, so the new release reads it from a place of its own.
probe=$(mktemp -d "$base/releases/.check.XXXXXX")
cp -R "$tree/." "$probe"
chmod -R a+rX,go-w "$probe"
[ "$(devices "$probe")" != unreadable ] || die 'The pairing record is not a readable regular file. Nothing changed: the running server was not stopped.'
rm -rf "$probe"
probe=
rm -rf "$base/releases/$new"
cp -R "$tree" "$base/releases/$new"
chmod -R a+rX,go-w "$base/releases/$new"

stamp=$(date -u +%Y%m%dT%H%M%SZ)
mkdir -p "$base/backups"
chmod 0700 "$base/backups"
trusted_dir "$base/backups"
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

# manual WHY: recovery could not be completed. Nothing is deleted.
manual() {
 echo "ROLLBACK FAILED: $1." >&2
 echo "Nothing was deleted. As $(who), finish by hand:" >&2
 echo "  1. Stop the service $service and confirm that nothing answers at $health." >&2
 echo "  Run as: an administrator · On: the server · Needs sudo (for steps 1 to 4)" >&2
 echo "  2. sudo ln -sfn releases/$previous $base/current    then: readlink $base/current" >&2
 if [ -n "$started" ] && [ ! -d "$backup/failed-data" ]; then
  echo "  3. sudo mv $data $backup/failed-data && sudo cp -Rp $backup/data $data" >&2
 elif [ -n "$started" ]; then
  echo "  3. The changed data is in $backup/failed-data. Make $data an exact copy (cp -Rp) of $backup/data." >&2
 else
  echo "  3. The data was not changed." >&2
 fi
 echo "  4. Start the service and check $health/api/health." >&2
 echo "Backup: $backup. The new release stays in $base/releases/$new." >&2
 return 1
}

recover() {
 echo "The upgrade failed. Rolling back to $old." >&2
 # Live data is only touched once the candidate is confirmed stopped.
 if [ -n "$started" ]; then
  control stop
  if [ "$fault" = recover-stop ] || ! confirm_stopped; then manual 'the new release could not be confirmed stopped'; return 1; fi
 fi
 if [ "$fault" = recover-switch ] || ! switch "$previous" || [ "$(readlink "$base/current")" != "releases/$previous" ]; then
  manual "$base/current could not be pointed back at releases/$previous"
  return 1
 fi
 if [ -n "$started" ]; then
  # The copy is prepared in the private stage, keeping owners and modes, and
  # then moved into place without following anything at the destination.
  if ! { mv "$data" "$backup/failed-data" && cp -Rp "$backup/data" "$stage/restore" && place "$stage/restore" "$data"; }; then
   manual 'the data could not be restored'
   return 1
  fi
  # The service account must find its directory and files as it left them.
  if [ "$(listing "$data")" != "$original" ]; then
   manual "the restored data's owner or mode differs from the original"
   return 1
  fi
 fi
 note true
 if ! control start; then manual 'the previous release could not be started'; return 1; fi
 i=0
 while :; do
  report=$(served)
  if [ -n "$had_version" ]; then
   case "$report" in *"\"version\":\"$old\""*) version_ok=1;; *) version_ok=;; esac
  else
   # That release has no version route: the link was checked above.
   case "$report" in *"\"version\":\"$new\""*) version_ok=;; *) version_ok=1;; esac
  fi
  [ "$(owned)" = "$before" ] || version_ok=
  [ -z "$version_ok" ] || break
  i=$((i+1))
  if [ $i -ge 60 ]; then manual "$old is not serving with the claim"; return 1; fi
  sleep 0.5
 done
 # Counted once. No count exists when the failure came before it was taken.
 if [ -n "$count" ] && [ "$(devices)" != "$count" ]; then manual "$old is serving, but its pairings differ from the $count recorded"; return 1; fi
 if [ "$(readlink "$base/current")" != "releases/$new" ] && [ ! -L "$base/releases/$new" ]; then rm -rf "$base/releases/$new"; fi
 kept_pairings=${count:+" and $count pairings"}
 if [ -n "$had_version" ]; then
  echo "Rolled back to $old; it is serving, with the claim$kept_pairings." >&2
 else
  echo "Rolled back to $old; it answers with the claim$kept_pairings (that release reports no version)." >&2
 fi
}

# 4. Stop, back up privately, switch, start and check.
had_version=
case "$(served)" in *"\"version\":\"$old\""*) had_version=1;; esac
count=
original=
stopped=1
control stop
confirm_stopped || die 'The running release could not be confirmed stopped.'
original=$(listing "$data")
cp -Rp "$data" "$backup/data"
[ ! -d "$config" ] || cp -Rp "$config" "$backup/config"
count=$(devices)
[ "$count" != unreadable ] || { count=; die 'The pairing record is not a readable regular file.'; }
[ "$fault" != switch ] || die 'Injected failure while switching.'
switch "$new"
note false
started=1
control start
i=0
until served | grep -q "\"version\":\"$new\"" && [ "$(owned)" = "$before" ]; do
 i=$((i+1))
 [ $i -lt 60 ] || die 'The new release failed its health check.'
 sleep 0.5
done
[ "$(devices)" = "$count" ] || die 'The new release changed the approved pairings.'
finished=1

# 5. The command for the next upgrade, one rollback release and one backup.
helper_failed=
install_helper || helper_failed=1
for release in "$base"/releases/*; do
 name=$(basename "$release")
 if semver "$name" && [ -d "$release" ] && [ ! -L "$release" ] && [ "$name" != "$new" ] && [ "$name" != "$previous" ]; then rm -rf "$release"; fi
done
for kept in "$base"/backups/*; do
 if [ -d "$kept" ] && [ ! -L "$kept" ] && [ "$kept" != "$backup" ]; then rm -rf "$kept"; fi
done
echo "Upgraded $old to $new. Checked: the version is serving, ownership is $before as before, and $count approved device pairings are on record as before. Browsers sign in again."
[ -f "$data/live/owner-password.json" ] || echo "Set the owner password: sudo $helper setup"
if [ -n "$helper_failed" ]; then
 echo "The upgrade is done, but $helper could not be replaced. Fix that path, then:" >&2
 echo "Run as: an administrator · On: the server · Needs sudo" >&2
 echo "  sudo sh $base/current/upgrade.sh RELEASE.zip" >&2
 exit 1
fi
