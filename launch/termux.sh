#!/data/data/com.termux/files/usr/bin/sh
set -eu
installer=$(dirname "$0")/../docs/t
if [ -f "$installer" ]; then
  exec sh "$installer"
fi
curl -fsSL https://coneldiablo.github.io/ice/t | sh
