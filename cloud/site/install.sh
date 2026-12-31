#!/bin/sh
# Installs the revlock program into ~/.local/bin (or $REVLOCK_INSTALL_DIR). Nothing runs as root.
set -eu
base="${REVLOCK_BASE:-https://github.com/iwanskyy/revlock/releases/latest/download}"
dir="${REVLOCK_INSTALL_DIR:-$HOME/.local/bin}"
fail() { echo "error: $1" >&2; exit 1; }
main() {
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail "Revlock runs on macOS and Linux. On Windows, use WSL, or run in PowerShell: irm https://__HOST__/install.ps1 | iex" ;;
  esac
  case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    x86_64|amd64) arch=amd64 ;;
    *) fail "no build for $(uname -m)" ;;
  esac
  # A shell running under Rosetta reports Intel on an Apple silicon Mac.
  if [ "$os" = darwin ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null || echo 0)" = 1 ]; then arch=arm64; fi
  command -v curl >/dev/null || fail "curl is required"
  command -v git >/dev/null || fail "git is required"
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  v="$(curl -fsSL "$base/VERSION")" || fail "could not reach $base"
  case "$v" in v[0-9]*) ;; *) fail "unexpected version: $v" ;; esac
  f="revlock_${v}_${os}_${arch}.tar.gz"
  echo "Downloading revlock $v for $os/$arch"
  curl -fsSL "$base/$f" -o "$tmp/$f" || fail "download failed"
  curl -fsSL "$base/checksums_$v.txt" -o "$tmp/sums" || fail "download failed"
  want="$(awk -v f="$f" '$2 == f { print $1 }' "$tmp/sums")"
  if command -v sha256sum >/dev/null; then got="$(sha256sum "$tmp/$f" | cut -d' ' -f1)"; else got="$(shasum -a 256 "$tmp/$f" | cut -d' ' -f1)"; fi
  [ -n "$want" ] && [ "$want" = "$got" ] || fail "the checksum does not match, nothing was installed"
  tar -xzf "$tmp/$f" -C "$tmp" revlock
  mkdir -p "$dir"
  # Replacing by rename keeps a running copy intact.
  mv "$tmp/revlock" "$dir/.revlock.new" && chmod 755 "$dir/.revlock.new" && mv "$dir/.revlock.new" "$dir/revlock"
  "$dir/revlock" version >/dev/null || fail "the installed program does not start"
  echo "Installed $dir/revlock"
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) echo "Add it to your PATH:  export PATH=\"$dir:\$PATH\"" ;;
  esac
  if ! command -v docker >/dev/null && ! command -v podman >/dev/null; then
    echo "Checks run in containers, so you also need Docker, Colima or Podman."
  fi
  # Started by a person in a terminal, it goes straight on to the app.
  if [ -t 1 ] && [ -z "${CI:-}${REVLOCK_NO_OPEN:-}" ]; then
    "$dir/revlock" ui || echo "Open the app with:  $dir/revlock ui"
  else
    echo "Next: run 'revlock ui' to open the app."
  fi
}
main
