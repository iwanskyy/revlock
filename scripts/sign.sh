#!/bin/sh
# Signs macOS programs. With a Developer ID certificate from Apple in ~/.config/revlock (apple.key, apple.crt) it uses that
# one: macOS then knows who made the program, and Apple can check it (scripts/notarize.sh). Without it, or with
# REVLOCK_SIGN=own, it uses a certificate of Revlock's own, made once. The keeper of the key is always signed with that one.
set -eu
home="$HOME/.config/revlock"
mkdir -p "$home"; chmod 700 "$home"
key="$home/sign.key"; crt="$home/sign.crt"; when="--timestamp=none"
if [ -f "$home/apple.key" ] && [ -f "$home/apple.crt" ] && [ "${REVLOCK_SIGN:-}" != own ]; then
  key="$home/apple.key"; crt="$home/apple.crt"; when="--timestamp"
elif [ ! -f "$home/sign.key" ]; then
  umask 077
  /usr/bin/openssl req -x509 -newkey rsa:3072 -nodes -keyout "$home/sign.key.new" -out "$home/sign.crt" -days 7300 -subj "/CN=Revlock" \
    -addext "keyUsage=critical,digitalSignature" -addext "extendedKeyUsage=critical,codeSigning" 2>/dev/null
  mv "$home/sign.key.new" "$home/sign.key"
fi
t="$(mktemp -d)"; k="$t/sign.keychain-db"; p="$(/usr/bin/openssl rand -hex 24)"
trap 'security delete-keychain "$k" 2>/dev/null; rm -rf "$t"' EXIT
security create-keychain -p "$p" "$k"
security unlock-keychain -p "$p" "$k"
/usr/bin/openssl pkcs12 -export -inkey "$key" -in "$crt" -out "$t/c.p12" -passout "pass:$p"
security import "$t/c.p12" -k "$k" -P "$p" -T /usr/bin/codesign >/dev/null
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$p" "$k" >/dev/null 2>&1
id="$(/usr/bin/openssl x509 -in "$crt" -noout -fingerprint -sha1 | sed 's/.*=//;s/://g')"
codesign -f -s "$id" --keychain "$k" -i "${ID:-app.revlock}" --options runtime $when "$@" 2>"$t/said" || { cat "$t/said" >&2; exit 1; }
for f in "$@"; do codesign --verify --strict "$f"; done
