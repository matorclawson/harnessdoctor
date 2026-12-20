#!/bin/sh
set -eu
version=$(git describe --tags --exact-match HEAD)
printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || { echo 'Check out a stable version tag first.' >&2; exit 1; }
commit=$(git rev-parse --verify 'HEAD^{commit}')
name=harnessdoctor-${version#v}
dest=$(pwd)/dist
mkdir -p "$dest"
: "${TMPDIR:?Set TMPDIR to a scratch directory under ZEO_ROOT}"
: "${ZEO_ROOT:?Set ZEO_ROOT to the host artifact root}"
stage=$(mktemp -d "${TMPDIR%/}/harnessdoctor-package.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
git archive --format=zip --prefix=harnessdoctor/ -o "$dest/$name-source.zip" HEAD
unzip -q "$dest/$name-source.zip" -d "$stage"
root="$stage/harnessdoctor"
expected_version=${version#v}
(cd "$root/web" && node -e '
 const expected = process.argv[1];
 const pkg = require("./package.json"), lock = require("./package-lock.json");
 if (pkg.version !== expected || lock.version !== expected || lock.packages?.["" ]?.version !== expected) {
   console.error("Web package versions do not match the release tag."); process.exit(1);
 }
' "$expected_version")
(cd "$root/web" && npm_config_cache="$ZEO_ROOT/cache/npm" NEXT_TELEMETRY_DISABLED=1 npm ci --ignore-scripts && npm_config_cache="$ZEO_ROOT/cache/npm" NEXT_TELEMETRY_DISABLED=1 npm run build)
test -f "$root/web/out/start/index.html"
rm -rf "$root/web/node_modules" "$root/web/.next"
mkdir -p "$root/bin"
for platform in linux-amd64 linux-arm64 darwin-arm64; do
 (cd "$root" && CGO_ENABLED=0 GOOS="${platform%-*}" GOARCH="${platform#*-}" go build -mod=vendor -trimpath -ldflags="-s -w -X main.version=${version#v} -X main.buildCommit=$commit" -o "$root/bin/harnessdoctor-$platform" .)
 cp "$root/bin/harnessdoctor-$platform" "$dest/$name-collector-$platform"
done
# Build-host receipts are not bound to this source or archive. Do not include
# them as release evidence; the release process must publish bound attestations.
if command -v sha256sum >/dev/null; then checksum=sha256sum; else checksum="shasum -a 256"; fi
(cd "$root" && find . -type f ! -name SHA256SUMS -exec $checksum {} + | LC_ALL=C sort > SHA256SUMS)
rm -f "$dest/$name.zip"
(cd "$stage" && zip -q -r "$dest/$name.zip" harnessdoctor)
(cd "$dest" && $checksum "$name.zip" "$name-source.zip" "$name-collector-linux-amd64" "$name-collector-linux-arm64" "$name-collector-darwin-arm64" > "$name-SHA256SUMS")
