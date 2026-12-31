#!/bin/sh
# A release as it is published: the manifest that is written, signed by a throwaway
# key, then taken by upgrade-apply.sh with the real openssl. Where no openssl can
# sign with Ed25519 (macOS's own cannot) only the manifest's layout is checked;
# OPENSSL names one that can.
set -eu
cd "$(dirname "$0")/.."
root=$PWD
openssl=$(command -v "${OPENSSL:-openssl}") || openssl=openssl
P=$(mktemp -d); chmod 700 "$P"; P=$(cd "$P" && pwd -P)
trap 'rm -rf "$P"' EXIT
fail() { echo "FAIL $*"; exit 1; }
mkdir -p "$P/fix" "$P/etc" "$P/bin" "$P/data/live" "$P/base/releases/0.6.2" "$P/base/state"
for file in harnessdoctor-1.2.3.zip harnessdoctor-1.2.3-collector-linux-amd64 harnessdoctor-1.2.3-collector-linux-arm64 harnessdoctor-1.2.3-collector-darwin-arm64; do
 printf 'contents of %s\n' "$file" > "$P/fix/$file"
done
sh scripts/write-manifest.sh "$P/fix" 1.2.3 0123456789abcdef0123456789abcdef01234567 2026-01-02T03:04:05Z
for version in 1.2.3-hotfix.1 1.2 01.2.3; do
 ! sh scripts/write-manifest.sh "$P/fix" "$version" 0123456789abcdef0123456789abcdef01234567 2026-01-02T03:04:05Z >/dev/null 2>&1 || fail "a manifest was written for $version"
done
# Packaging refuses such a tag before it touches what an earlier run left.
mkdir -p "$P/tagged/scripts" "$P/tagged/dist"
cp scripts/package-release.sh "$P/tagged/scripts/"
tagged() { GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "$P/tagged" -c user.name=test -c user.email=test@example.invalid "$@"; }
tagged init -q
tagged add scripts
tagged commit -qm test
for tag in v1.2 v01.2.3 v1..2 v1.2.3. v1.2.3-hotfix.1; do
 echo signed > "$P/tagged/dist/earlier.sig"
 tagged tag "$tag" 2>/dev/null || continue
 ! (cd "$P/tagged" && GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 sh scripts/package-release.sh) > "$P/out" 2>&1 || fail "a release was packaged for $tag"
 grep -q 'numbered N.N.N' "$P/out" && [ -f "$P/tagged/dist/earlier.sig" ] && [ "$(ls "$P/tagged/dist")" = earlier.sig ] || fail "packaging $tag: $(cat "$P/out"; ls "$P/tagged/dist")"
 tagged tag -d "$tag" >/dev/null
done
# The Rust reader is given this same file (rust/crates/release/tests).
cmp "$P/fix/MANIFEST.json" contracts/v1/server/release-manifest-written.json || fail 'the manifest is not laid out as the contract has it'

printf '#!/bin/sh\necho "{\\"version\\":\\"0.6.2\\"}"\n' > "$P/base/releases/0.6.2/run"; chmod 700 "$P/base/releases/0.6.2/run"
ln -s releases/0.6.2 "$P/base/current"
printf 'HARNESSDOCTOR_BASE=%s/base\nHARNESSDOCTOR_DATA=%s/data\n' "$P" "$P" > "$P/etc/upgrade.env"; chmod 600 "$P/etc/upgrade.env"
printf '#!/bin/sh\necho x >> "%s/calls"\n' "$P" > "$P/bin/harnessdoctor-upgrade"; chmod 700 "$P/bin/harnessdoctor-upgrade"
printf '#!/bin/sh\ncp "%s/fix/$1" "$2"\n' "$P" > "$P/fetch"; chmod 700 "$P/fetch"
mkdir -p "$P/config" "$P/units"
if [ "$(uname -s)" = Darwin ]; then printf '<string>%s</string>\n' "$P/base/current/run" > "$P/units/unit"; else printf 'ExecStart=%s server\n' "$P/base/current/run" > "$P/units/unit"; fi
printf 'HARNESSDOCTOR_CONFIG=%s/config\nHARNESSDOCTOR_UNIT=%s/units/unit\n' "$P" "$P" >> "$P/etc/upgrade.env"
(cd "$P/fix" && if command -v sha256sum >/dev/null 2>&1; then sha256sum harnessdoctor-1.2.3.zip; else shasum -a 256 harnessdoctor-1.2.3.zip; fi > SHA256SUMS)
by_hand() { rm -rf "$P/base/upgrade.lock"; HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_TEST_OPENSSL=$openssl sh "$root/upgrade.sh" "$@" "$P/fix/harnessdoctor-1.2.3.zip" > "$P/out" 2>&1 || true; }
refused_by_hand() { by_hand; grep -q "$1" "$P/out" || fail "by hand, $2: $(cat "$P/out")"; }
# Without the release key nothing is installed unless that is asked for, by name.
by_hand
grep -q 'No release key' "$P/out" || fail "by hand, without a key: $(cat "$P/out")"
! grep -qi 'zip:\|unzip\|End-of-central' "$P/out" || fail "by hand, unpacked without a key: $(cat "$P/out")"
by_hand --allow-unsigned-bootstrap
grep -q 'WARNING.*unsigned-bootstrap' "$P/out" && grep -qi 'zip' "$P/out" || fail "by hand, the bootstrap was not taken: $(cat "$P/out")"
# An unpacked folder carries no signature.
unpacked() { rm -rf "$P/base/upgrade.lock"; HARNESSDOCTOR_TEST_PREFIX=$P sh "$root/upgrade.sh" "$@" > "$P/out" 2>&1 || true; }
unpacked
grep -q 'No release key' "$P/out" || fail "an unpacked folder without a key: $(cat "$P/out")"

if ! { "$openssl" genpkey -algorithm ed25519 -out "$P/key" && "$openssl" genpkey -algorithm ed25519 -out "$P/other"; } >/dev/null 2>&1; then
 echo 'SKIP release signature: this openssl has no Ed25519.'
 exit 0
fi
"$openssl" pkey -in "$P/key" -pubout -out "$P/etc/release-trust.pub"; chmod 644 "$P/etc/release-trust.pub"
! OPENSSL=$openssl sh scripts/sign-release.sh "$P/fix" "$P/other" "$P/etc/release-trust.pub" >/dev/null 2>&1 || fail 'a key the servers do not pin was accepted'
OPENSSL=$openssl sh scripts/sign-release.sh "$P/fix" "$P/key" "$P/etc/release-trust.pub" >/dev/null
[ -f "$P/fix/harnessdoctor-1.2.3.zip.sig" ] || fail 'the archive has no signature'

apply() {
 rm -f "$P/calls" "$P/base/state/upgrade-status.json"
 printf '{"version":"1.2.3","nonce":"0123456789abcdef0123456789abcdef","at":1,"by":"owner"}' > "$P/data/live/upgrade-request.json"
 HARNESSDOCTOR_TEST_PREFIX=$P HARNESSDOCTOR_APPLY_BEAT=1 HARNESSDOCTOR_APPLY_FETCH=$P/fetch HARNESSDOCTOR_APPLY_OPENSSL=$openssl sh "$root/upgrade-apply.sh" >/dev/null 2>&1 || true
}
apply
[ -f "$P/calls" ] || fail "a signed release was not installed: $(cat "$P/base/state/upgrade-status.json")"
cp "$P/fix/MANIFEST.json" "$P/kept"; echo >> "$P/fix/MANIFEST.json"; apply
[ ! -f "$P/calls" ] || fail 'an altered manifest was installed'
cp "$P/kept" "$P/fix/MANIFEST.json"; "$openssl" pkey -in "$P/other" -pubout -out "$P/etc/release-trust.pub"; apply
[ ! -f "$P/calls" ] || fail 'a release signed by another key was installed'

# The host's shared key, where there is one, decides for both ways of upgrading.
shared=$P/etc/ac.zeo/trust/release-trust.pub
mkdir -p "$P/etc/ac.zeo/trust"; chmod 755 "$P/etc/ac.zeo" "$P/etc/ac.zeo/trust"
"$openssl" pkey -in "$P/key" -pubout -out "$shared"; chmod 644 "$shared"
"$openssl" pkey -in "$P/other" -pubout -out "$P/etc/release-trust.pub"
apply
[ -f "$P/calls" ] || fail "the shared key was not read first: $(cat "$P/base/state/upgrade-status.json")"
by_hand
! grep -q 'MANIFEST\|signed manifest' "$P/out" || fail "by hand, the shared key was not read first: $(cat "$P/out")"
"$openssl" pkey -in "$P/other" -pubout -out "$shared"
"$openssl" pkey -in "$P/key" -pubout -out "$P/etc/release-trust.pub"
apply
[ ! -f "$P/calls" ] || fail 'the key beside upgrade.env overrode the shared key'
refused_by_hand 'not signed by the release key' 'a release the shared key did not sign'
# The key is judged only under folders already trusted: the folder is what refuses.
"$openssl" pkey -in "$P/key" -pubout -out "$shared"
chmod 777 "$P/etc/ac.zeo/trust"; chmod 666 "$shared"
refused_by_hand 'ac.zeo/trust: it must be a directory' 'the key was judged before its folder'
chmod 755 "$P/etc/ac.zeo/trust"; chmod 644 "$shared"
# openssl is given the path that was checked, not one that runs through a link.
"$openssl" pkey -in "$P/key" -pubout -out "$shared"
mv "$P/etc/ac.zeo" "$P/etc/real"; ln -s "$P/etc/real" "$P/etc/ac.zeo"
printf '#!/bin/sh\nprintf "%%s\\n" "$@" >> "%s/args"\nexec "%s" "$@"\n' "$P" "$(command -v "$openssl")" > "$P/logged"; chmod 700 "$P/logged"
real_openssl=$openssl; openssl=$P/logged
for way in apply by_hand; do
 rm -f "$P/args"; "$way"
 grep -qx "$(cd "$P" && pwd -P)/etc/real/trust/release-trust.pub" "$P/args" || fail "$way: openssl was not given the checked path: $(cat "$P/args")"
done
openssl=$real_openssl
rm "$P/etc/ac.zeo"; rm -r "$P/etc/real"

# The upgrade run by hand, on the same install. A signed archive gets as far as
# being unpacked, which this stand-in for one cannot be.
"$openssl" pkey -in "$P/key" -pubout -out "$P/etc/release-trust.pub"
by_hand
! grep -q 'MANIFEST\|signed manifest' "$P/out" || fail "by hand, a signed release was refused: $(cat "$P/out")"
grep -qi 'zip' "$P/out" || fail "by hand, unpacking was not reached: $(cat "$P/out")"
echo >> "$P/fix/MANIFEST.json"; refused_by_hand 'not signed by the release key' 'an altered manifest'
rm "$P/fix/MANIFEST.json"; refused_by_hand 'Put the release' 'no manifest'
cp "$P/kept" "$P/fix/MANIFEST.json"; echo more >> "$P/fix/harnessdoctor-1.2.3.zip"
(cd "$P/fix" && if command -v sha256sum >/dev/null 2>&1; then sha256sum harnessdoctor-1.2.3.zip; else shasum -a 256 harnessdoctor-1.2.3.zip; fi > SHA256SUMS)
refused_by_hand 'not the server archive' 'another archive'
sed 's/^"artifacts": {$/"artifacts": {}, "not": {/' "$P/kept" > "$P/fix/MANIFEST.json"
"$openssl" pkeyutl -sign -inkey "$P/key" -rawin -in "$P/fix/MANIFEST.json" -out "$P/raw"; "$openssl" base64 -A -in "$P/raw" > "$P/fix/MANIFEST.json.sig"
refused_by_hand 'not that of a Harnessdoctor release' 'a signed document of another shape'
cp "$P/kept" "$P/fix/MANIFEST.json"
for flag in '' --allow-unsigned-bootstrap; do
 unpacked $flag
 grep -q 'no signature to check' "$P/out" || fail "an unpacked folder was taken with a key pinned $flag: $(cat "$P/out")"
done
# The flag does not set the key aside.
echo >> "$P/fix/MANIFEST.json"; by_hand --allow-unsigned-bootstrap
grep -q 'not signed by the release key' "$P/out" || fail "by hand, the flag set the key aside: $(cat "$P/out")"
echo 'release signature: passed'
