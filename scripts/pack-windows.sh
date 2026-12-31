#!/bin/sh
# Puts one zip for trying Revlock on Windows next to a built release.
# Usage: scripts/pack-windows.sh v0.1.0 dist/0.1.0
set -eu
v="${1#v}"; d="$(cd "$2" && pwd)"; here="$(cd "$(dirname "$0")" && pwd)/windows"
t="$(mktemp -d)"; p="$t/Revlock-$v-Windows"; mkdir "$p"
sed "s/@V@/$v/g" "$here/Revlock.cmd" | sed 's/$/\r/' > "$p/Revlock.cmd"
sed "s/@V@/$v/g" "$here/wsl.sh" > "$p/wsl.sh"
sed 's/$/\r/' "$here/CZYTAJ.txt" > "$p/CZYTAJ.txt"
for f in windows_amd64.zip windows_arm64.zip linux_amd64.tar.gz linux_arm64.tar.gz; do cp "$d/revlock_v${v}_$f" "$p/"; done
(cd "$t" && zip -q -r -X out.zip "Revlock-$v-Windows")
cp "$t/out.zip" "$d/Revlock-$v-Windows.zip"
