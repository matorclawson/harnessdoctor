#!/bin/sh
set -eu
version=$(git describe --tags --exact-match HEAD)
case "$version" in v[0-9]*) :;; *) echo 'Check out a version tag first.' >&2; exit 1;; esac
# Refused before anything in dist is touched: the number write-manifest.sh takes.
printf '%s\n' "${version#v}" | grep -Eqx '(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)' ||
 { echo "A signed release is numbered N.N.N: $version is not." >&2; exit 1; }
name=harnessdoctor-${version#v}
dest=$(pwd)/dist
mkdir -p "$dest"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
git archive --format=zip --prefix=harnessdoctor/ -o "$dest/$name-source.zip" HEAD
unzip -q "$dest/$name-source.zip" -d "$stage"
root="$stage/harnessdoctor"
test -f web/out/start/index.html
mkdir -p "$root/bin"
for platform in linux-amd64 linux-arm64 darwin-arm64; do
 CGO_ENABLED=0 GOOS="${platform%-*}" GOARCH="${platform#*-}" go build -mod=vendor -trimpath -ldflags='-s -w' -o "$root/bin/harnessdoctor-$platform" .
 cp "$root/bin/harnessdoctor-$platform" "$dest/$name-collector-$platform"
done
cp -R web/out "$root/web/"
# What a reverse proxy serves at /health (DEPLOYMENT.md). released_at is the time
# of the tagged commit, in UTC.
released=$(TZ=UTC0 git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)
printf '{"status":"ok","version":"%s","commit":"%s","released_at":"%s"}\n' "$version" "$(git rev-parse HEAD)" "$released" > "$root/health.json"
if [ -d receipts ]; then
 mkdir -p "$root/receipts"
 for receipt in go-test race browser onboarding; do if [ -f "receipts/$receipt.txt" ]; then cp "receipts/$receipt.txt" "$root/receipts/"; fi; done
fi
if command -v sha256sum >/dev/null; then checksum=sha256sum; else checksum="shasum -a 256"; fi
(cd "$root" && find . -type f ! -name SHA256SUMS -exec $checksum {} + | LC_ALL=C sort > SHA256SUMS)
rm -f "$dest/$name.zip"
(cd "$stage" && zip -q -r "$dest/$name.zip" harnessdoctor)
(cd "$dest" && $checksum "$name.zip" "$name-source.zip" "$name"-collector-* > "$name-SHA256SUMS")
# Unsigned until the key holder runs scripts/sign-release.sh: no server installs
# it from Settings before that.
rm -f "$dest"/*.sig
sh scripts/write-manifest.sh "$dest" "${version#v}" "$(git rev-parse HEAD)" "$released"
