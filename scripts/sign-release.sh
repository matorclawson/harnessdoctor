#!/bin/sh
# Sign a release's MANIFEST.json and the files it names, with the release key.
#   sh scripts/sign-release.sh DIR PRIVATE_KEY.pem PUBLIC_KEY.pem
# For the holder of the key, on the machine that keeps it. Each .sig is the base64
# Ed25519 signature of its file's bytes. PUBLIC_KEY is the one servers pin: a
# signature it does not accept is an error. Needs OpenSSL 3 (OPENSSL names another).
set -eu
[ $# = 3 ] || { echo 'usage: sign-release.sh DIR PRIVATE_KEY.pem PUBLIC_KEY.pem' >&2; exit 2; }
dir=$1 key=$2 public=$3
openssl=${OPENSSL:-openssl}
[ -f "$dir/MANIFEST.json" ] || { echo "No $dir/MANIFEST.json." >&2; exit 1; }
raw=$(mktemp)
trap 'rm -f "$raw"' EXIT
sign() { # FILE
 "$openssl" pkeyutl -sign -inkey "$key" -rawin -in "$1" -out "$raw"
 "$openssl" pkeyutl -verify -pubin -inkey "$public" -rawin -in "$1" -sigfile "$raw" >/dev/null ||
  { echo "The key that signed $1 is not the one $public names." >&2; exit 1; }
 "$openssl" base64 -A -in "$raw" > "$1.sig"
}
files=$(sed -n 's/^"[a-z0-9-]*": {"file": "\([A-Za-z0-9._-]*\)",.*/\1/p' "$dir/MANIFEST.json")
[ -n "$files" ] || { echo "$dir/MANIFEST.json names no file." >&2; exit 1; }
for file in $files; do sign "$dir/$file"; done
sign "$dir/MANIFEST.json"
echo "Signed MANIFEST.json and the files it names in $dir."
