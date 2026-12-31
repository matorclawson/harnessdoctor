#!/bin/sh
# Write DIR/MANIFEST.json (zeo.release-manifest/v1) for the release files in DIR.
#   sh scripts/write-manifest.sh DIR VERSION COMMIT RELEASED_AT
# The upgrade job reads it line by line once its signature holds, so the layout is
# part of the format: tests/release-signature-test.sh holds it.
set -eu
[ $# = 4 ] || { echo 'usage: write-manifest.sh DIR VERSION COMMIT RELEASED_AT' >&2; exit 2; }
dir=$1 version=$2 commit=$3 released=$4
# The manifest takes a release number of three parts and nothing else, as every
# reader of it does: a hotfix is the next number, not a suffix.
printf '%s\n' "$version" | grep -Eqx '(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)' ||
 { echo "A signed release is numbered N.N.N: $version is not." >&2; exit 1; }
sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
entry() { # PLATFORM FILE
 [ -f "$dir/$2" ] || { echo "No release file $dir/$2." >&2; exit 1; }
 digest=$(sum "$dir/$2")
 printf '"%s": {"file": "%s", "sha256": "%s", "sig_file": "%s.sig"}' "$1" "$2" "$digest" "$2"
}
name=harnessdoctor-$version
server=$(entry server "$name.zip")
amd=$(entry collector-linux-amd64 "$name-collector-linux-amd64")
arm=$(entry collector-linux-arm64 "$name-collector-linux-arm64")
mac=$(entry collector-darwin-arm64 "$name-collector-darwin-arm64")
cat > "$dir/MANIFEST.json" <<M
{
"schema": "zeo.release-manifest/v1",
"product": "harnessdoctor",
"version": "$version",
"commit": "$commit",
"released_at": "$released",
"artifacts": {
$server,
$amd,
$arm,
$mac
}
}
M
