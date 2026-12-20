#!/bin/sh
# Installs findmy-mqtt as a LaunchAgent for the current user.
# Run from the extracted release archive:  ./install.sh
set -eu

LABEL=io.github.mcapra.findmy-mqtt
HERE=$(cd "$(dirname "$0")" && pwd)
BIN=/usr/local/bin/findmy-mqtt
CONFIG_DIR="$HOME/.config/findmy-mqtt"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"

# Find the plist whether we're run from the repo or a release archive.
PLIST_SRC="$HERE/$LABEL.plist"
[ -f "$PLIST_SRC" ] || PLIST_SRC="$HERE/launchd/$LABEL.plist"

echo "Installing binary to $BIN (may prompt for your password)"
sudo mkdir -p "$(dirname "$BIN")"
sudo install -m 755 "$HERE/findmy-mqtt" "$BIN"
# Binaries downloaded with a browser are quarantined by Gatekeeper.
sudo xattr -d com.apple.quarantine "$BIN" 2>/dev/null || true

mkdir -p "$CONFIG_DIR"
if [ ! -f "$CONFIG_DIR/config.yaml" ]; then
	cp "$HERE/config.example.yaml" "$CONFIG_DIR/config.yaml"
	chmod 600 "$CONFIG_DIR/config.yaml"
	echo
	echo "Created $CONFIG_DIR/config.yaml"
	echo "Edit it (at least mqtt.broker), then run this script again."
	exit 0
fi

echo "Installing LaunchAgent $PLIST"
mkdir -p "$(dirname "$PLIST")" "$HOME/Library/Logs"
sed "s|__HOME__|$HOME|g" "$PLIST_SRC" > "$PLIST"

# Reload: bootout fails harmlessly if it was not loaded.
launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
launchctl bootstrap "gui/$(id -u)" "$PLIST"

echo
echo "findmy-mqtt is running. Logs: tail -f ~/Library/Logs/findmy-mqtt.log"
echo
echo "If this is a new install or an upgrade, grant Full Disk Access to $BIN in"
echo "System Settings > Privacy & Security > Full Disk Access (remove and re-add it"
echo "after an upgrade). Until then the log shows an access error."
