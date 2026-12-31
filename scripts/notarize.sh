#!/bin/sh
# Has Apple check a signed app, so that macOS opens it after a download without a warning. It uses the account that is
# signed in to Xcode, so no password is kept anywhere. The checked app, with Apple's ticket in it, replaces the one given.
# Usage: scripts/notarize.sh Revlock.app          needs Xcode with an account of the team
set -eu
app="$1"; home="$HOME/.config/revlock"; team="$(/usr/bin/openssl x509 -in "$home/apple.crt" -noout -subject | sed 's/.*OU *= *\([A-Z0-9]*\).*/\1/')"
get() { /usr/libexec/PlistBuddy -c "Print :$1" "$app/Contents/Info.plist"; }
t="$(mktemp -d)"; k="$t/n.keychain-db"; p="$(/usr/bin/openssl rand -hex 24)"; a="$t/Revlock.xcarchive"
# Xcode looks for the certificate in the person's list of keychains, so ours is on it for as long as this runs.
security list-keychains -d user | sed 's/^ *"//;s/"$//' > "$t/before"
back() { [ -d "$t" ] || return 0; mine; rm -rf "$t"; }
mine() { set --; while IFS= read -r l; do set -- "$@" "$l"; done < "$t/before"; security list-keychains -d user -s "$@"; security delete-keychain "$k" 2>/dev/null || true; }
trap back EXIT; trap 'exit 1' INT TERM
security create-keychain -p "$p" "$k"; security unlock-keychain -p "$p" "$k"; security set-keychain-settings "$k"
/usr/bin/openssl pkcs12 -export -inkey "$home/apple.key" -in "$home/apple.crt" -out "$t/c.p12" -passout "pass:$p"
security import "$t/c.p12" -k "$k" -P "$p" -T /usr/bin/codesign >/dev/null
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$p" "$k" >/dev/null 2>&1
set --; while IFS= read -r l; do set -- "$@" "$l"; done < "$t/before"; security list-keychains -d user -s "$@" "$k"
mkdir -p "$a/Products/Applications"; ditto "$app" "$a/Products/Applications/Revlock.app"
cat > "$a/Info.plist" <<P
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>ArchiveVersion</key><integer>2</integer><key>Name</key><string>Revlock</string><key>SchemeName</key><string>Revlock</string>
<key>CreationDate</key><date>$(date -u +%Y-%m-%dT%H:%M:%SZ)</date>
<key>ApplicationProperties</key><dict>
<key>ApplicationPath</key><string>Applications/Revlock.app</string>
<key>Architectures</key><array><string>arm64</string><string>x86_64</string></array>
<key>CFBundleIdentifier</key><string>$(get CFBundleIdentifier)</string>
<key>CFBundleShortVersionString</key><string>$(get CFBundleShortVersionString)</string>
<key>CFBundleVersion</key><string>$(get CFBundleVersion)</string>
<key>SigningIdentity</key><string>Developer ID Application</string><key>Team</key><string>$team</string>
</dict></dict></plist>
P
cat > "$t/how.plist" <<P
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>method</key><string>developer-id</string><key>destination</key><string>upload</string>
<key>signingStyle</key><string>manual</string><key>signingCertificate</key><string>Developer ID Application</string><key>teamID</key><string>$team</string></dict></plist>
P
xcodebuild -exportArchive -archivePath "$a" -exportOptionsPlist "$t/how.plist" -exportPath "$t/up" >"$t/said" 2>&1 || { /usr/bin/grep -v '^$' "$t/said" | tail -25 >&2; exit 1; }
mine
echo "Apple has it, waiting for the answer"
for i in $(seq 1 480); do
  if xcodebuild -exportNotarizedApp -archivePath "$a" -exportPath "$t/ok" >"$t/said" 2>&1; then
    rm -rf "$app"; ditto "$t/ok/Revlock.app" "$app"; xcrun stapler validate -q "$app"; echo "checked by Apple"; exit 0
  fi
  /usr/bin/grep -qiE "in progress|not finished|not ready|processing" "$t/said" || { tail -15 "$t/said" >&2; [ "$i" -gt 3 ] && exit 1; }
  sleep 15
done
echo "no answer from Apple in two hours" >&2; exit 1
