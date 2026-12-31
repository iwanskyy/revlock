#!/bin/sh
# Publishes the site, plain files, at revlock.app. It says which version is the newest, so run it after scripts/release.sh.
# Usage: scripts/site.sh          needs: python3, curl, git, wrangler (or WRANGLER=/path/to/wrangler). CHECK=1 only builds.
set -eu
host="${REVLOCK_HOST:-revlock.app}"; repo="${REVLOCK_REPO:-iwanskyy/revlock}"
cd "$(dirname "$0")/.."
t="$(mktemp -d)"; trap 'rm -rf "$t"' EXIT
get() { curl -fsSL "https://github.com/$repo/releases/latest/download/$1"; }
v="$(get VERSION)"; case "$v" in v[0-9]*) ;; *) echo "unexpected version: $v" >&2; exit 1 ;; esac
get "checksums_$v.txt" > "$t/sums"
rm -rf cloud/public; mkdir cloud/public
SITE=1 python3 cloud/site/build.py "$host" "$v"
REVLOCK_HOST="$host" sh scripts/brew.sh "$v" "$t/sums" cloud/public
[ -n "${CHECK:-}" ] && { echo "Built in cloud/public"; exit 0; }
"${WRANGLER:-wrangler}" deploy --config cloud/site/wrangler.jsonc
echo "Published https://$host"
