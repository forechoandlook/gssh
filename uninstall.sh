#!/bin/bash
set -e

INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

echo "Uninstalling gssh..."

# Remove binaries
if [ -f "$INSTALL_DIR/gssh" ]; then
	rm -f "$INSTALL_DIR/gssh"
	echo "Removed $INSTALL_DIR/gssh"
fi

if [ -f "$INSTALL_DIR/gssh-daemon" ]; then
	rm -f "$INSTALL_DIR/gssh-daemon"
	echo "Removed $INSTALL_DIR/gssh-daemon"
fi

# Optionally remove config directory
if [ -d "$HOME/.gssh" ]; then
	echo -e "${YELLOW}Config directory found at $HOME/.gssh${NC}"
	read -p "Remove config directory? (y/n) " -n 1 -r
	echo
	if [[ $REPLY =~ ^[Yy]$ ]]; then
		rm -rf "$HOME/.gssh"
		echo "Removed $HOME/.gssh"
	fi
fi

echo -e "${GREEN}gssh uninstalled successfully!${NC}"
