#!/bin/sh
# Builds the program for every platform and publishes it as a release on GitHub. The site is separate: scripts/site.sh.
# Usage: scripts/release.sh v0.1.0          needs: go, python3 and gh, signed in to GitHub
set -eu
v="${1:?usage: scripts/release.sh v0.1.0}"
repo="${REVLOCK_REPO:-iwanskyy/revlock}"
cd "$(dirname "$0")/.."
if [ -z "${BUILD_ONLY:-}" ]; then
  gh auth status >/dev/null 2>&1 || { echo "sign in first: gh auth login" >&2; exit 1; }
  [ -z "$(git status --porcelain)" ] || { echo "there are changes that are not committed" >&2; exit 1; }
  # A release belongs to code that people can read.
  gh api "repos/$repo/commits/$(git rev-parse HEAD)" >/dev/null 2>&1 || { echo "this commit is not on github.com/$repo yet: push it first" >&2; exit 1; }
fi
out="$(mktemp -d)"; trap 'rm -rf "$out"' EXIT
python3 scripts/notices.py
# A release with a known hole in one of its parts does not go out.
if command -v govulncheck >/dev/null 2>&1; then govulncheck ./...; else go run golang.org/x/vuln/cmd/govulncheck@latest ./...; fi
for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/amd64 windows/arm64; do
  os=${t%/*}; arch=${t#*/}; mkdir "$out/$os-$arch"; x=""; [ "$os" = windows ] && x=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$v" -o "$out/$os-$arch/revlock$x" ./cmd/revlock
done
sh scripts/sign.sh "$out/darwin-arm64/revlock" "$out/darwin-amd64/revlock"
sh scripts/app.sh "$v" "$out/darwin-arm64/revlock" "$out/darwin-amd64/revlock" "$out/Revlock.dmg"
for d in "$out"/*-*/; do
  d=${d%/}; t=$(basename "$d"); os=${t%-*}; arch=${t#*-}
  if [ "$os" = windows ]; then (cd "$d" && zip -q -X "$out/revlock_${v}_${os}_${arch}.zip" revlock.exe); continue; fi
  COPYFILE_DISABLE=1 tar -czf "$out/revlock_${v}_${os}_${arch}.tar.gz" -C "$out/$os-$arch" revlock
done
# Windows cannot open an archive that is cut short, so every archive is read back before it goes out.
for f in "$out"/*.zip; do python3 -c 'import sys, zipfile; sys.exit(zipfile.ZipFile(sys.argv[1]).testzip())' "$f" || { echo "$(basename "$f") is broken" >&2; exit 1; }; done
for f in "$out"/*.tar.gz; do tar -tzf "$f" >/dev/null || { echo "$(basename "$f") is broken" >&2; exit 1; }; done
(cd "$out" && shasum -a 256 *.tar.gz *.zip *.dmg > "checksums_$v.txt")
printf '%s\n' "$v" > "$out/VERSION"
[ -n "${BUILD_ONLY:-}" ] && { cp "$out"/*.tar.gz "$out"/*.zip "$out"/*.dmg "$out"/*.txt "$out/VERSION" "$BUILD_ONLY/"; exit 0; } # for trying a release out
# A draft first: nobody sees a release whose files are not all there yet.
gh release create "$v" --repo "$repo" --target "$(git rev-parse HEAD)" --title "Revlock $v" --generate-notes --draft "$out"/*.tar.gz "$out"/*.zip "$out"/*.dmg "$out"/*.txt "$out/VERSION"
gh release edit "$v" --repo "$repo" --draft=false --latest
echo "Published $v at https://github.com/$repo/releases/tag/$v"
echo "Then publish the site: scripts/site.sh"
