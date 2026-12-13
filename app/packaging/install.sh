#!/bin/sh
# Installs Baseline Manager for the current user on Linux and adds it to the
# app launcher. Run from anywhere:  app/packaging/install.sh [binary]
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
APP=$(dirname "$HERE")
REPO=$(dirname "$APP")
BIN=${1:-}
if [ -z "$BIN" ]; then
  for b in "$APP/build/bin/baseline-manager-debian" "$APP/build/bin/baseline-manager"; do
    [ -x "$b" ] && BIN=$b && break
  done
fi
[ -n "$BIN" ] && [ -x "$BIN" ] || { echo "Build it first (make linux or packaging/build-debian.sh)"; exit 1; }

mkdir -p "$HOME/.local/bin" "$HOME/.local/share/applications" "$HOME/.local/share/icons/hicolor/scalable/apps"
install -m 755 "$BIN" "$HOME/.local/bin/baseline-manager"
install -m 644 "$HERE/baseline-manager.svg" "$HOME/.local/share/icons/hicolor/scalable/apps/baseline-manager.svg"
cat > "$HOME/.local/share/applications/baseline-manager.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Baseline Manager
Comment=Back up, compare and roll back the X32 baseline and presets
Exec=env BASELINE_REPO="$REPO" $HOME/.local/bin/baseline-manager
Icon=baseline-manager
Terminal=false
Categories=AudioVideo;Audio;
StartupWMClass=baseline-manager
DESKTOP
echo "Installed. Look for \"Baseline Manager\" in the app menu (repo: $REPO)."
