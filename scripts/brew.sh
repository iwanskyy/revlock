#!/bin/sh
# Writes the Homebrew formula for a version and puts the tap, a plain git repository, among the site's files.
# Usage: scripts/brew.sh v0.8.0 checksums.txt public-folder
set -eu
v="$1"; sums="$2"; out="$3"; host="${REVLOCK_HOST:-revlock.app}"
tap="${REVLOCK_TAP:-$HOME/.config/revlock/tap}"
sha() { awk -v f="revlock_${v}_$1.tar.gz" '$2 == f { print $1 }' "$sums"; }
# The history goes on from what people already have, or their `brew update` would fail.
if [ ! -d "$tap/.git" ]; then
  mkdir -p "$(dirname "$tap")"
  git clone -q "https://$host/brew.git" "$tap" 2>/dev/null || git init -q -b main "$tap"
fi
mkdir -p "$tap/Formula"
cat > "$tap/Formula/revlock.rb" <<F
class Revlock < Formula
  desc "Local checks, signed releases and rollbacks, with a gate for AI agents"
  homepage "https://$host"
  license "AGPL-3.0-only"
  version "${v#v}"

  on_macos do
    on_arm do
      url "https://github.com/iwanskyy/revlock/releases/download/${v}/revlock_${v}_darwin_arm64.tar.gz"
      sha256 "$(sha darwin_arm64)"
    end
    on_intel do
      url "https://github.com/iwanskyy/revlock/releases/download/${v}/revlock_${v}_darwin_amd64.tar.gz"
      sha256 "$(sha darwin_amd64)"
    end
  end
  on_linux do
    on_arm do
      url "https://github.com/iwanskyy/revlock/releases/download/${v}/revlock_${v}_linux_arm64.tar.gz"
      sha256 "$(sha linux_arm64)"
    end
    on_intel do
      url "https://github.com/iwanskyy/revlock/releases/download/${v}/revlock_${v}_linux_amd64.tar.gz"
      sha256 "$(sha linux_amd64)"
    end
  end

  def install
    bin.install "revlock"
  end

  def caveats
    "Open the app with: revlock ui"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/revlock version")
  end
end
F
grep -q 'sha256 ""' "$tap/Formula/revlock.rb" && { echo "a checksum is missing" >&2; exit 1; }
g() { git -C "$tap" -c user.name=Revlock -c user.email="noreply@$host" -c commit.gpgsign=false -c core.hooksPath=/dev/null "$@"; }
g add -A; g diff --cached --quiet || g commit -qm "revlock ${v#v}"
rm -rf "$out/brew.git"
git clone -q --bare "$tap" "$out/brew.git"
git -C "$out/brew.git" repack -adq
git -C "$out/brew.git" remote remove origin
git -C "$out/brew.git" update-server-info
rm -rf "$out/brew.git/hooks" "$out/brew.git/description" "$out/brew.git/info/exclude"
