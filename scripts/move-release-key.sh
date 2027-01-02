#!/bin/sh
# Copy the approved release public key to the only path the verifier reads.
#   sudo sh scripts/move-release-key.sh FINGERPRINT OLD_KEY [TRUST_DIR]
# FINGERPRINT is the SHA-256 of the key's DER bytes, from the approved profile:
# never take it from the file being copied. The old file is left in place, and a
# different key already at the new path is never replaced.
set -eu
umask 022
fail() { echo "move-release-key: $*" >&2; exit 1; }
[ $# -ge 2 ] && [ $# -le 3 ] || { echo 'usage: move-release-key.sh FINGERPRINT OLD_KEY [TRUST_DIR]' >&2; exit 2; }
want=$1
old=$2
trust=${3:-/etc/ac.zeo/trust}
me=$(id -u)

# Owned by root or by whoever runs this, and writable by the owner alone.
safe() {
 ls -ldn "$1" | awk -v me="$me" '{exit !(($3 == 0 || $3 == me) && substr($1,6,1) != "w" && substr($1,9,1) != "w")}' ||
  fail "$1 has an unsafe owner or mode"
}
safe_folders() {
 d=$1
 while :; do
  safe "$d"
  [ "$d" != / ] || break
  d=$(dirname "$d")
 done
}
# The fingerprint of an Ed25519 public key, accepted only exactly as
# `openssl pkey -pubout` writes it, so the verifier can always read it.
fingerprint() {
 [ -f "$1" ] && [ ! -L "$1" ] || fail "$1 is not a regular file"
 [ "$(wc -c < "$1")" -le 1024 ] || fail "$1 is too large for a public key"
 [ "$(sed -n '1p' "$1")" = '-----BEGIN PUBLIC KEY-----' ] || fail "$1 is not a PEM public key"
 sed '/^-----/d' "$1" | openssl base64 -d > "$work/der"
 [ "$(wc -c < "$work/der" | tr -d ' ')" = 44 ] &&
  [ "$(od -An -tx1 -N12 "$work/der" | tr -d ' \n')" = 302a300506032b6570032100 ] ||
  fail "$1 is not an Ed25519 public key"
 printf '%s\n' '-----BEGIN PUBLIC KEY-----' "$(openssl base64 -A -in "$work/der")" '-----END PUBLIC KEY-----' |
  cmp -s - "$1" || fail "$1 is not written as openssl pkey -pubout writes it"
 openssl dgst -sha256 -r "$work/der" | cut -c1-64
}
matches() {
 got=$(fingerprint "$1")
 [ "$got" = "$want" ] || fail "$1 has fingerprint $got, which is not the approved one"
}

work=$(mktemp -d)
staged=
trap 'rm -rf "$work" ${staged:+"$staged"}' EXIT

[ -e "$trust" ] || [ -L "$trust" ] || {
 parent=$(dirname "$trust")
 [ -d "$parent" ] || mkdir -p "$parent"
 safe_folders "$(cd -P "$parent" && pwd -P)"
 mkdir "$trust"
}
[ -d "$trust" ] && [ ! -L "$trust" ] || fail "$trust is not a folder"
trust=$(cd -P "$trust" && pwd -P)
safe_folders "$trust"
new=$trust/release-trust.pub

if [ -e "$new" ] || [ -L "$new" ]; then
 safe "$new"
 matches "$new"
 echo "The approved key is already at $new."
 exit 0
fi

[ -f "$old" ] && [ ! -L "$old" ] || fail "no key file at $old"
safe "$old"
safe_folders "$(cd -P "$(dirname "$old")" && pwd -P)"
staged=$(mktemp "$trust/.release-trust.XXXXXX")
cat "$old" > "$staged"
chmod 0644 "$staged"
# Check the copy, so what is published is what was judged.
matches "$staged"
ln "$staged" "$new" || fail "$new appeared while copying"
echo "Copied the approved key to $new. $old is unchanged."
