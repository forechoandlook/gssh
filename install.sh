#!/bin/bash
set -e

INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"
REPO="forechoandlook/public_tools"
RELEASE_TAG="gssh-latest"

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# Detect platform
detect_platform() {
	OS=$(uname -s | tr '[:upper:]' '[:lower:]')
	ARCH=$(uname -m)

	case "$ARCH" in
	x86_64)
		ARCH="amd64"
		;;
	aarch64 | arm64)
		ARCH="arm64"
		;;
	*)
		echo -e "${RED}Error: Unsupported architecture: $ARCH${NC}"
		exit 1
		;;
	esac

	case "$OS" in
	darwin | linux)
		;;
	*)
		echo -e "${RED}Error: Unsupported OS: $OS${NC}"
		exit 1
		;;
	esac

	PLATFORM="${OS}-${ARCH}"
}

# Get release info from GitHub API
get_release_info() {
	curl -s "https://api.github.com/repos/${REPO}/releases/tags/${RELEASE_TAG}"
}

# Download file from URL
download_file() {
	local url="$1"
	local output="$2"
	curl -sL "$url" -o "$output"
}

# Extract version from downloaded version file
get_remote_version() {
	local version_url=$(get_release_info | grep -o '"browser_download_url": *"[^"]*version"' | head -1 | grep -o 'https://[^"]*')
	if [ -z "$version_url" ]; then
		return 1
	fi
	curl -sL "$version_url"
}

# Check if gssh is already installed and up to date
check_installed() {
	if ! command -v gssh &>/dev/null; then
		return 1 # Not installed
	fi

	CURRENT_VERSION=$(gssh --version 2>/dev/null | awk '{print $3}')
	REMOTE_VERSION=$(get_remote_version 2>/dev/null) || return 0

	if [ "$CURRENT_VERSION" = "$REMOTE_VERSION" ]; then
		echo -e "${GREEN}gssh $CURRENT_VERSION is already installed and up to date.${NC}"
		return 0
	fi
	return 1 # Need to update
}

# Install gssh
install() {
	echo "Installing gssh for ${PLATFORM}..."

	# Get release info
	RELEASE_JSON=$(get_release_info)
	TARBALL_URL=$(echo "$RELEASE_JSON" | grep -o '"browser_download_url": *"[^"]*gssh-'$PLATFORM'.tar.gz"' | head -1 | grep -o 'https://[^"]*')

	if [ -z "$TARBALL_URL" ]; then
		echo -e "${RED}Error: Could not find binary for platform $PLATFORM${NC}"
		exit 1
	fi

	# Create install directory
	mkdir -p "$INSTALL_DIR"

	# Download and extract
	TMP_DIR=$(mktemp -d)
	trap "rm -rf $TMP_DIR" EXIT

	echo "Downloading gssh..."
	download_file "$TARBALL_URL" "$TMP_DIR/gssh.tar.gz"

	echo "Extracting..."
	tar -xzf "$TMP_DIR/gssh.tar.gz" -C "$TMP_DIR"

	# Install binaries
	if [ -f "$TMP_DIR/gssh" ]; then
		cp "$TMP_DIR/gssh" "$INSTALL_DIR/gssh"
		chmod +x "$INSTALL_DIR/gssh"
	else
		echo -e "${RED}Error: gssh binary not found in archive${NC}"
		exit 1
	fi

	if [ -f "$TMP_DIR/gssh-daemon" ]; then
		cp "$TMP_DIR/gssh-daemon" "$INSTALL_DIR/gssh-daemon"
		chmod +x "$INSTALL_DIR/gssh-daemon"
	fi

	# Verify installation
	if ! "$INSTALL_DIR/gssh" --version &>/dev/null; then
		echo -e "${RED}Error: Installation verification failed${NC}"
		exit 1
	fi

	INSTALLED_VERSION=$("$INSTALL_DIR/gssh" --version | awk '{print $3}')
	echo -e "${GREEN}gssh $INSTALLED_VERSION installed successfully!${NC}"

	# Check if INSTALL_DIR is in PATH
	if [[ ":$PATH:" != *":$INSTALL_DIR:"* ]]; then
		echo -e "${YELLOW}Warning: $INSTALL_DIR is not in your PATH${NC}"
		echo "To use gssh, either:"
		echo "  1. Add $INSTALL_DIR to your PATH:"
		echo "     export PATH=\"\$PATH:$INSTALL_DIR\""
		echo "  2. Or use the full path: $INSTALL_DIR/gssh"
	fi
}

# Main
detect_platform
check_installed && exit 0 # Already up to date
install
