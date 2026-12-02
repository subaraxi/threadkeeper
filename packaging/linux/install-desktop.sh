#!/usr/bin/env bash
set -euo pipefail

# Installs Threadkeep into your user account (no sudo required) and adds
# a "Threadkeep" launcher to your Linux desktop application menu.

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
BIN_SRC="$SCRIPT_DIR/threadkeep"
ICON_SRC="$SCRIPT_DIR/threadkeep.svg"

if [[ ! -f "$BIN_SRC" ]]; then
  echo "Error: could not find 'threadkeep' next to install-desktop.sh." >&2
  exit 1
fi

BIN_DIR="$HOME/.local/bin"
ICON_DIR="$HOME/.local/share/icons/hicolor/scalable/apps"
APP_DIR="$HOME/.local/share/applications"

mkdir -p "$BIN_DIR" "$ICON_DIR" "$APP_DIR"
install -m 755 "$BIN_SRC" "$BIN_DIR/threadkeep"
if [[ -f "$ICON_SRC" ]]; then
  install -m 644 "$ICON_SRC" "$ICON_DIR/threadkeep.svg"
fi

cat > "$APP_DIR/threadkeep.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Threadkeep
Comment=Calm local imageboard browser, topic radar, and offline archiver
Exec=$BIN_DIR/threadkeep
Icon=threadkeep
Terminal=false
Categories=Network;Utility;
Keywords=imageboard;archive;offline;browser;
EOF

chmod 644 "$APP_DIR/threadkeep.desktop"
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database "$APP_DIR" >/dev/null 2>&1 || true
fi

echo "Threadkeep installed!"
echo "  App menu: search for 'Threadkeep' in your Applications launcher"
echo "  Binary:   $BIN_DIR/threadkeep"
echo "  To remove later: run ./uninstall.sh"
