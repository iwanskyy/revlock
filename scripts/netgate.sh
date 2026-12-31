#!/bin/sh
# Builds the helper that goes into check containers. Run it after a change in internal/netgate/mux.go or cmd/netgate.
set -eu
cd "$(dirname "$0")/.."
for a in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$a go build -trimpath -buildvcs=false -ldflags "-s -w" -o /tmp/netgate-$a ./cmd/netgate
  gzip -9nc /tmp/netgate-$a > internal/runner/gate/netgate-$a.gz
  rm /tmp/netgate-$a
done
