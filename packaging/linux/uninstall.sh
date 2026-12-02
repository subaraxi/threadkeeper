#!/usr/bin/env bash
set -euo pipefail

# Removes the Threadkeep desktop launcher and binary.
# Leaves your saved threads, images, and settings untouched.

rm -f "$HOME/.local/bin/threadkeep"
rm -f "$HOME/.local/share/applications/threadkeep.desktop"
rm -f "$HOME/.local/share/icons/hicolor/scalable/apps/threadkeep.svg"

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database "$HOME/.local/share/applications" >/dev/null 2>&1 || true
fi

echo "Threadkeep uninstalled. Your saved files in ~/.local/share/threadkeep were kept."
