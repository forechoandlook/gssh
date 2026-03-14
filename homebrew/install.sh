#!/bin/bash
# gssh service installation script

set -e

# Detect architecture
ARCH=$(uname -m)
if [ "$ARCH" = "arm64" ]; then
    PREFIX="/opt/homebrew"
else
    PREFIX="/usr/local"
fi

DAEMON_BIN="$PREFIX/bin/gssh-daemon"
CLI_BIN="$PREFIX/bin/gssh"

echo "Installing gssh to $PREFIX/bin/..."

# Copy binaries
cp bin/daemon "$DAEMON_BIN"
cp bin/gssh "$CLI_BIN"

chmod +x "$DAEMON_BIN" "$CLI_BIN"

# Install launchd plist
PLIST_DIR="$HOME/Library/LaunchAgents"
mkdir -p "$PLIST_DIR"
cp homebrew/gssh.plist "$PLIST_DIR/"

echo "Loading gssh service..."
launchctl load "$PLIST_DIR/gssh.plist"

echo "gssh installed successfully!"
echo ""
echo "Usage:"
echo "  Start:   launchctl start com.gssh.daemon"
echo "  Stop:    launchctl stop com.gssh.daemon"
echo "  Status:  launchctl list | grep gssh"
echo ""
echo "Or use Homebrew services:"
echo "  brew services start gssh"
echo "  brew services stop gssh"
echo "  brew services list"
