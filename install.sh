#!/bin/sh
# Install the Harnessdoctor CLI from your own server, on macOS or Linux:
#   curl -fsSL https://SERVER/install.sh | sh -s -- https://SERVER
set -eu
umask 077
server=${1:-}
server=${server%/}
case "$server" in
 https://*|http://127.0.0.1:*|http://localhost:*) ;;
 *) echo "Run as: the account the CLI is for (sessions' account for a collector) · Where: that machine · sudo: no, do not use sudo" >&2; echo '  curl -fsSL https://SERVER/install.sh | sh -s -- https://SERVER' >&2; exit 1;;
esac
case "$(uname -s)/$(uname -m)" in
 Darwin/arm64) platform=darwin-arm64;;
 Linux/x86_64) platform=linux-amd64;;
 Linux/aarch64|Linux/arm64) platform=linux-arm64;;
 *) echo "There is no build for $(uname -s) on $(uname -m)." >&2; exit 1;;
esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsS "$server/download/SHA256SUMS" -o "$work/SHA256SUMS" || { echo "Could not download from $server. Check the address and your network." >&2; exit 1; }
curl -fsS "$server/download/harnessdoctor-$platform" -o "$work/harnessdoctor"
want=$(awk -v name="./bin/harnessdoctor-$platform" '$2 == name { print $1 }' "$work/SHA256SUMS")
if command -v sha256sum >/dev/null 2>&1; then got=$(sha256sum "$work/harnessdoctor"); else got=$(shasum -a 256 "$work/harnessdoctor"); fi
got=${got%% *}
if [ -z "$want" ] || [ "$want" != "$got" ]; then
 echo 'The download does not match SHA256SUMS. Nothing was installed. Run the command again.' >&2
 exit 1
fi
chmod 0755 "$work/harnessdoctor"
"$work/harnessdoctor" install --collector
bin=${HARNESSDOCTOR_BIN_DIR:-$HOME/.local/bin}
case ":$PATH:" in
 *":$bin:"*) echo 'Installed. Next, run the command your browser shows under Devices.'; exit 0;;
esac
case "${SHELL:-}" in
 */zsh) profile=$HOME/.zshrc;;
 */bash) if [ "$(uname -s)" = Darwin ]; then profile=$HOME/.bash_profile; else profile=$HOME/.bashrc; fi;;
 *) profile=$HOME/.profile;;
esac
answer=
if [ -z "${HARNESSDOCTOR_NO_PATH_PROMPT:-}" ] && (exec </dev/tty) 2>/dev/null; then
 printf 'Add %s to your PATH in %s? [y/N] ' "$bin" "$profile" >/dev/tty
 read -r answer </dev/tty || answer=
fi
case "$answer" in
 y|Y|yes)
  printf '\nexport PATH="%s:$PATH"\n' "$bin" >>"$profile"
  echo "Installed. Open a new Terminal window, then run the command your browser shows under Devices.";;
 *)
  echo "Installed. Before the next command:"; echo "Run as: the same account · Where: this machine · sudo: no, do not use sudo"; echo "  export PATH=\"$bin:\$PATH\"";;
esac
