#!/bin/sh
# Unsigned staging only. No installation, launchctl or network operations.
set -eu
test "$#" = 3 || { echo "usage: $0 amd64 arm64 output.dmg" >&2; exit 2; }
test "$(uname -s)" = Darwin
test ! -e "$3"
test ! -L "$3"
here=$(CDPATH= cd "$(dirname "$0")" && pwd)
stage=$(mktemp -d "${TMPDIR:-/tmp}/octact.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
app="$stage/Octact.app/Contents"
mkdir -p "$app/MacOS"
cp "$here/Info.plist" "$app/"
plutil -lint "$app/Info.plist" "$here/org.octact.node.plist"
lipo -verify_arch x86_64 "$1"
lipo -verify_arch arm64 "$2"
lipo -create "$1" "$2" -output "$app/MacOS/octact"
chmod 755 "$app/MacOS/octact"
lipo -verify_arch x86_64 arm64 "$app/MacOS/octact"
hdiutil create -volname Octact -srcfolder "$stage" -format UDZO "$3"
