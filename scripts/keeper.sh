#!/bin/sh
# Builds the keeper, the little program that owns Revlock's items in the login keychain (internal/vault/keeper/keeper.c).
# This was done once. The signed file is in git and goes into every version unchanged. macOS ties the items to exactly that
# file, so a new build of it would make macOS ask everybody again. Only run this if the keeper itself has a hole.
set -eu
cd "$(dirname "$0")/../internal/vault/keeper"
[ ! -f keeper ] || [ "${AGAIN:-}" = yes ] || { echo "there is a keeper already. Read the comment in scripts/keeper.sh"; exit 1; }
cc -Os -Wall -Wno-deprecated-declarations -arch arm64 -arch x86_64 -mmacosx-version-min=12.0 keeper.c -framework Security -framework CoreFoundation -o keeper
strip keeper
REVLOCK_SIGN=own ID=app.revlock.keeper sh ../../../scripts/sign.sh "$PWD/keeper"
