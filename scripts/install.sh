#!/bin/sh
# Install or update Threadkeep on macOS or Linux with one command:
#
#   curl -fsSL https://raw.githubusercontent.com/subaraxi/threadkeeper/main/scripts/install.sh | sh
#
# What it does:
#
#   1. Downloads the newest release for this computer from GitHub, with the
#      release's SHA256SUMS.txt, and checks the download against it.
#   2. Puts the program in ~/.local/bin/threadkeep. On Linux it also adds
#      Threadkeep to your app menu.
#   3. Starts Threadkeep, which opens it in your browser.
#
# It needs no administrator password and changes nothing outside your own
# home folder. Running it again updates Threadkeep to the newest version.
# Your settings and saved threads are never touched.

set -eu

REPO="subaraxi/threadkeeper"
BIN_DIR="$HOME/.local/bin"

say() { printf '%s\n' "$*"; }
die() { printf 'Threadkeep install: %s\n' "$*" >&2; exit 1; }

sha256() {
    if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1
    elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | cut -d' ' -f1
    else die "needs 'sha256sum' or 'shasum' to check the download"; fi
}

command -v curl >/dev/null 2>&1 || die "needs 'curl', which is not installed"
command -v tar >/dev/null 2>&1 || die "needs 'tar', which is not installed"

case "$(uname -s)-$(uname -m)" in
    Linux-x86_64|Linux-amd64) os=linux; name=threadkeep-linux ;;
    Darwin-arm64)             os=macos; name=threadkeep-macos-arm64 ;;
    Darwin-x86_64)            os=macos; name=threadkeep-macos-amd64 ;;
    *) die "there is no Threadkeep download for this computer ($(uname -s) $(uname -m)) yet" ;;
esac
archive="$name.tar.gz"
case "$name" in threadkeep-linux) archive=threadkeep-linux-amd64.tar.gz ;; esac

work=$(mktemp -d "${TMPDIR:-/tmp}/threadkeep-install.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM

say "Downloading Threadkeep..."
# THREADKEEP_RELEASE_URL is for the release workflow, which tests this script
# before the files are published.
base="${THREADKEEP_RELEASE_URL:-https://github.com/$REPO/releases/latest/download}"
curl -fsSLo "$work/$archive" "$base/$archive" || die "could not download $archive from GitHub"
curl -fsSLo "$work/SHA256SUMS.txt" "$base/SHA256SUMS.txt" || die "could not download SHA256SUMS.txt from GitHub"

say "Checking the download..."
want=$(awk -v f="$archive" '$2 == f { print $1 }' "$work/SHA256SUMS.txt")
[ -n "$want" ] || die "$archive is not listed in SHA256SUMS.txt"
[ "$(sha256 "$work/$archive")" = "$want" ] || die "the download does not match SHA256SUMS.txt (damaged or altered); nothing was installed"

tar -xzf "$work/$archive" -C "$work"
[ -f "$work/$name/threadkeep" ] || die "unexpected archive layout; nothing was installed"

say "Installing..."
running=no
if command -v pgrep >/dev/null 2>&1 && pgrep -x threadkeep >/dev/null 2>&1; then running=yes; fi

mkdir -p "$BIN_DIR"
# Copy next to the old program, then rename over it: a running Threadkeep
# keeps working and the next start uses the new one.
cp "$work/$name/threadkeep" "$BIN_DIR/.threadkeep.new"
chmod 755 "$BIN_DIR/.threadkeep.new"
mv -f "$BIN_DIR/.threadkeep.new" "$BIN_DIR/threadkeep"

if [ "$os" = linux ] && [ -f "$work/$name/install-desktop.sh" ] && command -v bash >/dev/null 2>&1; then
    # Adds the app menu entry and icon (it also copies the program again,
    # to the same place).
    bash "$work/$name/install-desktop.sh" >/dev/null && in_menu=yes || in_menu=no
else
    in_menu=no
fi

say ""
say "Installed $("$BIN_DIR/threadkeep" version 2>/dev/null || echo threadkeep) in $BIN_DIR/threadkeep"
if [ "$in_menu" = yes ]; then
    say "Open it any time from your app menu (search for \"Threadkeep\")."
fi
case ":$PATH:" in
    *":$BIN_DIR:"*) say "Or type: threadkeep" ;;
    *) say "Or type: $BIN_DIR/threadkeep" ;;
esac

if [ "$running" = yes ]; then
    say ""
    say "Threadkeep is already running. To use the new version, click"
    say "\"Stop threadkeep\" on its Settings page, then open it again."
else
    say ""
    say "Starting Threadkeep. It opens in your browser at http://127.0.0.1:8787/home"
    (cd "$HOME" && nohup "$BIN_DIR/threadkeep" >/dev/null 2>&1 &)
fi
