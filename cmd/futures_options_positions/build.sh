#!/bin/bash

# Build script for futures_options_positions
# Builds executables for macOS, Windows, and Linux

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
OUTPUT_DIR="$PROJECT_ROOT"

echo "Building futures_options_positions for all platforms..."
echo ""

cd "$PROJECT_ROOT"

# Build flags to minimize binary size (strip debug symbols)
# -s: omit symbol table and debug information
# -w: omit DWARF symbol table
LDFLAGS="-s -w"

# Build for macOS (amd64)
echo "Building for macOS (darwin/amd64)..."
GOOS=darwin GOARCH=amd64 go build -ldflags="$LDFLAGS" -o "$OUTPUT_DIR/futures_options_positions_darwin_amd64" ./cmd/futures_options_positions
echo "✓ Created: futures_options_positions_darwin_amd64"
echo ""

# Build for macOS (arm64)
echo "Building for macOS (darwin/arm64)..."
GOOS=darwin GOARCH=arm64 go build -ldflags="$LDFLAGS" -o "$OUTPUT_DIR/futures_options_positions_darwin_arm64" ./cmd/futures_options_positions
echo "✓ Created: futures_options_positions_darwin_arm64"
echo ""

# Build for Windows
echo "Building for Windows (windows/amd64)..."
GOOS=windows GOARCH=amd64 go build -ldflags="$LDFLAGS" -o "$OUTPUT_DIR/futures_options_positions_windows_amd64.exe" ./cmd/futures_options_positions
echo "✓ Created: futures_options_positions_windows_amd64.exe"
echo ""

# Build for Linux
echo "Building for Linux (linux/amd64)..."
GOOS=linux GOARCH=amd64 go build -ldflags="$LDFLAGS" -o "$OUTPUT_DIR/futures_options_positions_linux_amd64" ./cmd/futures_options_positions
echo "✓ Created: futures_options_positions_linux_amd64"
echo ""

# Show file info
echo "Build complete! Executables:"
ls -lh "$OUTPUT_DIR"/futures_options_positions_*
echo ""
echo "File types:"
file "$OUTPUT_DIR"/futures_options_positions_* 2>/dev/null || true
