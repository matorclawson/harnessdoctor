#!/bin/sh
# Builds hd-shadow inside the extracted, council-qualified Dostoevsky-v42.28
# workspace, so that its locked and vendored dependency set is the one that was
# qualified. Usage: build.sh PATH/TO/Dostoevsky-v42.28-Source.zip WORKDIR
# Prints the binary path and its SHA-256. Nothing is fetched: the build is offline.
set -eu
ZIP=$1 WORK=$2
WANT=e00747f1cd0815419194ee3967a9d2647b6f265e4a1805b338f49882ad31b419
HERE=$(cd "$(dirname "$0")" && pwd)
GOT=$(shasum -a 256 "$ZIP" | cut -d' ' -f1)
[ "$GOT" = "$WANT" ] || { echo "the source zip is not the qualified one: $GOT" >&2; exit 1; }
mkdir -p "$WORK/src"
[ -d "$WORK/src/dostoevsky/rust" ] || python3 -I -m zipfile -e "$ZIP" "$WORK/src"
R="$WORK/src/dostoevsky/rust"
rm -rf "$R/crates/hd-shadow"
mkdir -p "$R/crates/hd-shadow"
cp -R "$HERE/Cargo.toml" "$HERE/src" "$HERE/tests" "$R/crates/hd-shadow/"
if ! grep -q '"crates/hd-shadow"' "$R/Cargo.toml"; then
  sed 's#"crates/dostoevsky-wasm",#"crates/dostoevsky-wasm",\n    "crates/hd-shadow",#' "$R/Cargo.toml" > "$R/Cargo.toml.new" && mv "$R/Cargo.toml.new" "$R/Cargo.toml"
fi
cd "$R"
CARGO_TARGET_DIR="$WORK/target" cargo test --offline -p hd-shadow
CARGO_TARGET_DIR="$WORK/target" cargo build --release --offline -p hd-shadow
BIN="$WORK/target/release/hd-shadow"
echo "$BIN"
shasum -a 256 "$BIN"
