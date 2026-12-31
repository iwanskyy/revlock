#!/bin/sh
# Uruchamia Revlock w WSL (albo w zwyklym Linuksie) z osobnymi danymi w ~/revlock-test.
cd "$(dirname "$0")" || exit 1
# Narzedzia z Windows widac w WSL, ale tu nie zadzialaja: zostaja tylko linuksowe.
PATH="$HOME/.local/bin:$(printf %s "$PATH" | tr ':' '\n' | grep -v '^/mnt/' | paste -sd: -)"
export PATH
if ! command -v git >/dev/null || ! command -v bwrap >/dev/null; then
  echo "Doinstalowuje git i bubblewrap. Linux moze poprosic o twoje haslo."
  sudo apt-get update && sudo apt-get install -y git bubblewrap || { echo "Nie udalo sie doinstalowac."; exit 1; }
fi
case "$(uname -m)" in aarch64|arm64) a=arm64 ;; *) a=amd64 ;; esac
b="$HOME/.revlock-try"
mkdir -p "$b" && tar -xzf "revlock_v@V@_linux_$a.tar.gz" -C "$b" || exit 1
export REVLOCK_HOME="$HOME/revlock-test" REVLOCK_NO_OPEN=1
"$b/revlock" daemon stop >/dev/null 2>&1
cd "$HOME" || exit 1
said=$("$b/revlock" ui --local) || { echo "$said"; exit 1; }
url=$(echo "$said" | grep -m1 -o 'http://[^ ]*')
echo "$said"
if command -v cmd.exe >/dev/null 2>&1; then cmd.exe /c start "" "$url" >/dev/null 2>&1
elif [ -x /mnt/c/Windows/System32/cmd.exe ]; then /mnt/c/Windows/System32/cmd.exe /c start "" "$url" >/dev/null 2>&1; fi
command -v claude >/dev/null || command -v codex >/dev/null || cat <<'T'

Nie ma tu jeszcze zadnego narzedzia AI. Zainstaluj je W TYM Linuksie i zaloguj sie, np. Claude Code:
  curl -fsSL https://claude.ai/install.sh | bash
T
echo
echo "Projekty z dysku Windows dodasz sciezka zaczynajaca sie od /mnt/c/"
echo "Revlock dziala, dopoki to okno jest otwarte. Enter konczy."
read -r _
"$b/revlock" daemon stop
