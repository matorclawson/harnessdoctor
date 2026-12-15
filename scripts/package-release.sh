#!/bin/sh
set -eu
version=$(git describe --tags --exact-match HEAD)
printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || { echo 'Check out a stable version tag first.' >&2; exit 1; }
commit=$(git rev-parse --verify 'HEAD^{commit}')
name=harnessdoctor-${version#v}
dest=$(pwd)/dist
mkdir -p "$dest"
: "${TMPDIR:?Set TMPDIR to a scratch directory under ZEO_ROOT}"
stage=$(mktemp -d "${TMPDIR%/}/harnessdoctor-package.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
git archive --format=zip --prefix=harnessdoctor/ -o "$dest/$name-source.zip" HEAD
unzip -q "$dest/$name-source.zip" -d "$stage"
root="$stage/harnessdoctor"
test -f web/out/start/index.html
mkdir -p "$root/bin"
for platform in linux-amd64 linux-arm64 darwin-arm64; do
 (cd "$root" && CGO_ENABLED=0 GOOS="${platform%-*}" GOARCH="${platform#*-}" go build -mod=vendor -trimpath -ldflags="-s -w -X main.version=${version#v} -X main.buildCommit=$commit" -o "$root/bin/harnessdoctor-$platform" .)
 cp "$root/bin/harnessdoctor-$platform" "$dest/$name-collector-$platform"
done
cp -R web/out "$root/web/"
if [ -d receipts ]; then
 mkdir -p "$root/receipts"
 for receipt in go-test race browser onboarding; do if [ -f "receipts/$receipt.txt" ]; then cp "receipts/$receipt.txt" "$root/receipts/"; fi; done
fi
if command -v sha256sum >/dev/null; then checksum=sha256sum; else checksum="shasum -a 256"; fi
(cd "$root" && find . -type f ! -name SHA256SUMS -exec $checksum {} + | LC_ALL=C sort > SHA256SUMS)
rm -f "$dest/$name.zip"
(cd "$stage" && zip -q -r "$dest/$name.zip" harnessdoctor)
(cd "$dest" && $checksum "$name.zip" "$name-source.zip" "$name"-collector-* > "$name-SHA256SUMS")
