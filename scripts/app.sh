#!/bin/sh
# Makes Revlock.dmg, the way to install without a terminal: open it, open Revlock.
# Usage: scripts/app.sh VERSION REVLOCK_ARM64 REVLOCK_AMD64 OUT.dmg          needs macOS
set -eu
v="${1#v}"; out="$4"; here="$(cd "$(dirname "$0")" && pwd)"
t="$(mktemp -d)"; trap 'rm -rf "$t"' EXIT
app="$t/d/Revlock.app/Contents"; mkdir -p "$app/MacOS" "$app/Resources" "$t/i.iconset"
lipo -create "$2" "$3" -output "$app/Resources/revlock"
# The program is signed by itself, so that its copy outside the app keeps a whole signature.
sh "$here/sign.sh" "$app/Resources/revlock"
# A real program, not a script, because Apple checks what an app starts with.
cat > "$t/open.c" <<'X'
#include <libgen.h>
#include <mach-o/dyld.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
int main(void) {
  char at[4096], full[4096], p[8192]; uint32_t n = sizeof at;
  if (_NSGetExecutablePath(at, &n) || !realpath(at, full)) return 1;
  snprintf(p, sizeof p, "%s/../Resources/revlock", dirname(full));
  execl(p, p, "app", (char *)0);
  return 1;
}
X
cc -arch arm64 -arch x86_64 -mmacosx-version-min=12.0 -Os -o "$app/MacOS/Revlock" "$t/open.c"
for s in 16 32 128 256 512; do
  sips -z $s $s "$here/../assets/app-icon.png" --out "$t/i.iconset/icon_${s}x$s.png" >/dev/null
  sips -z $((s*2)) $((s*2)) "$here/../assets/app-icon.png" --out "$t/i.iconset/icon_${s}x$s@2x.png" >/dev/null
done
iconutil -c icns "$t/i.iconset" -o "$app/Resources/icon.icns"
cat > "$app/Info.plist" <<X
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>app.revlock.open</string>
<key>CFBundleName</key><string>Revlock</string>
<key>CFBundleExecutable</key><string>Revlock</string>
<key>CFBundleIconFile</key><string>icon</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>$v</string>
<key>CFBundleVersion</key><string>$v</string>
<key>LSMinimumSystemVersion</key><string>12.0</string>
<key>LSArchitecturePriority</key><array><string>arm64</string><string>x86_64</string></array>
<key>LSUIElement</key><true/>
</dict></plist>
X
ID=app.revlock.open sh "$here/sign.sh" "$t/d/Revlock.app"
# TRY=1 leaves Apple out, for looking at the result while working on it.
apple="$HOME/.config/revlock/apple.crt"
if [ -f "$apple" ] && [ -z "${TRY:-}" ]; then sh "$here/notarize.sh" "$t/d/Revlock.app"; fi
ln -s /Applications "$t/d/Applications"
rm -f "$out"
hdiutil create -quiet -volname Revlock -srcfolder "$t/d" -fs HFS+ -format UDZO "$out"
if [ -f "$apple" ]; then ID=app.revlock.dmg sh "$here/sign.sh" "$out"; fi
