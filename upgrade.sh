#!/bin/sh
# Upgrade a Harnessdoctor server:   sudo harnessdoctor-upgrade RELEASE.zip
# or, from an unpacked release:     sudo ./upgrade.sh
# Settings come from the environment or /etc/harnessdoctor/upgrade.env.
set -eu
umask 077
die() { echo "$*" >&2; exit 1; }
[ ! -r /etc/harnessdoctor/upgrade.env ] || . /etc/harnessdoctor/upgrade.env
base=${HARNESSDOCTOR_BASE:-/opt/harnessdoctor}
data=${HARNESSDOCTOR_DATA:-/var/lib/harnessdoctor}
config=${HARNESSDOCTOR_CONFIG:-/etc/harnessdoctor}
health=${HARNESSDOCTOR_HEALTH:-http://127.0.0.1:8812}
service=${HARNESSDOCTOR_SERVICE:-}
hook=${HARNESSDOCTOR_SERVICE_CMD:-}
[ -n "${HARNESSDOCTOR_BASE:-}" ] || [ "$(id -u)" = 0 ] || die 'Run with sudo.'
[ -d "$data" ] || die "No data directory at $data. Set HARNESSDOCTOR_DATA in /etc/harnessdoctor/upgrade.env."
[ -L "$base/current" ] || die "No managed installation at $base. Link the running release first: ln -s releases/VERSION $base/current"
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$@"; }; else sum() { shasum -a 256 "$@"; }; fi

control() {
 if [ -n "$hook" ]; then "$hook" "$1"
 elif [ "$(uname -s)" = Darwin ]; then
  label=${service:-ac.zeo.harnessdoctor.server}
  if [ "$1" = stop ]; then launchctl bootout "system/$label"; else launchctl bootstrap system "/Library/LaunchDaemons/$label.plist"; fi
 else systemctl "$1" "${service:-harnessdoctor.service}"
 fi
}
version_of() { "$1/run" discover | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
served() { curl -s --max-time 2 "$health/api/version" || true; }
owned() { curl -s --max-time 2 "$health/api/health" | sed -n 's/.*"owned":true.*/true/p; s/.*"owned":false.*/false/p' | head -n 1; }
switch() {
 rm -f "$base/current.next"
 ln -s "releases/$1" "$base/current.next"
 if [ "$(uname -s)" = Darwin ]; then mv -fh "$base/current.next" "$base/current"; else mv -fT "$base/current.next" "$base/current"; fi
}

mkdir "$base/upgrade.lock" 2>/dev/null || die "Another upgrade holds $base/upgrade.lock."
stage=$(mktemp -d "$base/.stage.XXXXXX")
trap 'rm -rf "$stage"; rmdir "$base/upgrade.lock"' EXIT
trap 'exit 1' HUP INT TERM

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
 got=$(sum "$archive")
 [ -n "$want" ] && [ "$want" = "${got%% *}" ] || die "$name does not match SHA256SUMS. Nothing changed."
 cp "$archive" "$stage/release.zip"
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
case "$new" in ''|*[!0-9A-Za-z.-]*) die 'The release does not report a usable version.';; esac

# 2. Compare with what is serving.
old=$(version_of "$base/current")
[ -n "$old" ] || die "Cannot read the version in $base/current."
if [ "$new" = "$old" ]; then echo "Already serving $new. Nothing changed."; exit 0; fi
before=$(owned)
[ -n "$before" ] || die "The server at $health is not answering. Fix it before upgrading. Nothing changed."

# 3. Install side by side.
previous=$(basename "$(readlink "$base/current")")
[ "$new" != "$previous" ] || die "releases/$new is already in use."
rm -rf "$base/releases/$new"
cp -R "$tree" "$base/releases/$new"
chmod -R a+rX,go-w "$base/releases/$new"

# 4. Stop, back up privately, switch.
stamp=$(date -u +%Y%m%dT%H%M%SZ)
backup=$base/backups/$old-to-$new-$stamp
mkdir -p "$backup"
chmod 0700 "$base/backups" "$backup"
control stop
cp -Rp "$data" "$backup/data" || { control start; die 'Backup failed. The old release was restarted. Nothing changed.'; }
[ ! -d "$config" ] || cp -Rp "$config" "$backup/config" || { control start; die 'Backup failed. The old release was restarted. Nothing changed.'; }

record() {
 printf '{"from":"%s","to":"%s","sha256":"%s","at":%s,"rolledBack":%s}\n' "$old" "$new" "$digest" "$(date +%s)" "$1" >"$data/upgrade.json"
 chmod 0644 "$data/upgrade.json"
}
rollback() {
 echo "The new release failed its health check. Rolling back to $old." >&2
 control stop || true
 mv "$data" "$backup/failed-data"
 cp -Rp "$backup/data" "$data"
 switch "$previous"
 rm -rf "$base/releases/$new"
 record true
 control start || die "Rollback could not start the service. Data is restored from $backup/data; start it by hand."
 i=0
 while [ -z "$(owned)" ]; do i=$((i+1)); [ $i -lt 60 ] || die "Rolled back to $old, but it is not answering. Check the service."; sleep 0.5; done
 echo "Upgrade failed. Rolled back to $old; data restored." >&2
 exit 1
}

switch "$new"
record false
control start || rollback
i=0
until served | grep -q "\"version\":\"$new\"" && [ "$(owned)" = "$before" ]; do
 i=$((i+1))
 [ $i -lt 60 ] || rollback
 sleep 0.5
done

# 5. Keep the current release and one rollback, and one backup.
for release in "$base"/releases/*; do
 case "$(basename "$release")" in "$new"|"$previous") ;; *) rm -rf "$release";; esac
done
for kept in "$base"/backups/*; do [ "$kept" = "$backup" ] || rm -rf "$kept"; done
if [ "$(id -u)" = 0 ] && [ -z "${HARNESSDOCTOR_BASE:-}" ]; then install -m 0755 "$base/releases/$new/upgrade.sh" /usr/local/bin/harnessdoctor-upgrade; fi
echo "Upgraded $old to $new. Pairings, the claim and data are kept. Browsers sign in again."
