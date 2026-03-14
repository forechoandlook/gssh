#!/bin/bash
# gssh-daemon wrapper

# Get the directory where this script is located
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Find the binary
if [ -f "$SCRIPT_DIR/bin/daemon" ]; then
    "$SCRIPT_DIR/bin/daemon" "$@"
elif command -v gssh-daemon &> /dev/null; then
    gssh-daemon "$@"
else
    echo "Error: gssh-daemon binary not found. Run 'npm install gssh' or build from source."
    exit 1
fi
