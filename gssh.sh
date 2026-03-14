#!/bin/bash
# gssh CLI wrapper

# Get the directory where this script is located
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Find the binary
if [ -f "$SCRIPT_DIR/bin/gssh" ]; then
    "$SCRIPT_DIR/bin/gssh" "$@"
elif command -v gssh &> /dev/null; then
    gssh "$@"
else
    echo "Error: gssh binary not found. Run 'npm install gssh' or build from source."
    exit 1
fi
