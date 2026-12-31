#!/bin/sh
# Builds the program for every platform, publishes it and deploys the site and API.
# Usage: scripts/release.sh v0.1.0          needs: go, python3, wrangler (or WRANGLER=/path/to/wrangler)
set -eu
v="${1:?usage: scripts/release.sh v0.1.0}"
host="${REVLOCK_HOST:-revlock.app}"
w="${WRANGLER:-wrangler}"
cd "$(dirname "$0")/.."
out="$(mktemp -d)"; trap 'rm -rf "$out"' EXIT
python3 scripts/notices.py
# A release with a known hole in one of its parts does not go out.
if command -v govulncheck >/dev/null 2>&1; then govulncheck ./...; else go run golang.org/x/vuln/cmd/govulncheck@latest ./...; fi
for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/amd64 windows/arm64; do
  os=${t%/*}; arch=${t#*/}; mkdir "$out/$os-$arch"; x=""; [ "$os" = windows ] && x=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$v -X main.cloudHost=$host" -o "$out/$os-$arch/revlock$x" ./cmd/revlock
done
sh scripts/sign.sh "$out/darwin-arm64/revlock" "$out/darwin-amd64/revlock"
sh scripts/app.sh "$v" "$out/darwin-arm64/revlock" "$out/darwin-amd64/revlock" "$out/Revlock.dmg"
for d in "$out"/*-*/; do
  d=${d%/}; t=$(basename "$d"); os=${t%-*}; arch=${t#*-}
  if [ "$os" = windows ]; then (cd "$d" && zip -q -X "$out/revlock_${v}_${os}_${arch}.zip" revlock.exe); continue; fi
  COPYFILE_DISABLE=1 tar -czf "$out/revlock_${v}_${os}_${arch}.tar.gz" -C "$out/$os-$arch" revlock
done
(cd "$out" && shasum -a 256 *.tar.gz *.zip *.dmg > "checksums_$v.txt")
printf '%s\n' "$v" > "$out/VERSION"
python3 cloud/site/build.py "$host" "$v"
REVLOCK_HOST="$host" sh scripts/brew.sh "$v" "$out/checksums_$v.txt" cloud/public
[ -n "${BUILD_ONLY:-}" ] && { cp "$out"/*.tar.gz "$out"/*.zip "$out"/*.dmg "$out"/*.txt "$out/VERSION" "$BUILD_ONLY/"; exit 0; } # for trying a release out
cd cloud
"$w" deploy
put() { "$w" r2 object put "revlock/dl/$(basename "$1")" --file "$1" --remote; }
pids=""
for f in "$out"/*.tar.gz "$out"/*.zip "$out"/*.dmg "$out/checksums_$v.txt"; do put "$f" & pids="$pids $!"; done
for p in $pids; do wait "$p"; done
# VERSION goes last, so an installer never sees a version whose files are not there yet.
put "$out/VERSION"
echo "Published $v at https://$host"
