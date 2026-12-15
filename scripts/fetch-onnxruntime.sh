#!/bin/sh
# Download the official ONNX Runtime macOS arm64 release, verify its sha256,
# and install libonnxruntime.dylib into a directory.
#
#   scripts/fetch-onnxruntime.sh <dest-dir>
#
# The app bundle uses <app>/Contents/Frameworks as dest-dir; aimessage looks for
# ../Frameworks/libonnxruntime.dylib next to the CLI in Contents/MacOS.
# Downloads are cached in ${AIMESSAGE_CACHE:-~/.cache/aimessage}/onnxruntime.
set -eu

version="1.32.0"
sha256="8ddca23f532b9d4fbb279ba9b08dab6c0ac94fdc9aec2eb44a1db7049216c043"
url="https://github.com/microsoft/onnxruntime/releases/download/v${version}/onnxruntime-osx-arm64-${version}.tgz"

if [ $# -ne 1 ]; then
  echo "usage: $0 <dest-dir>" >&2
  exit 2
fi
dest=$1
cache=${AIMESSAGE_CACHE:-$HOME/.cache/aimessage}/onnxruntime
mkdir -p "$dest" "$cache"
tgz="$cache/onnxruntime-osx-arm64-${version}.tgz"

verify() { [ "$(shasum -a 256 "$1" | cut -d' ' -f1)" = "$sha256" ]; }

if [ ! -f "$tgz" ] || ! verify "$tgz"; then
  part=$(mktemp "$cache/download.XXXXXX")
  trap 'rm -f "$part"' EXIT
  curl -fsSL --retry 3 -o "$part" "$url"
  if ! verify "$part"; then
    echo "checksum mismatch for $url" >&2
    exit 1
  fi
  mv "$part" "$tgz"
  trap - EXIT
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar -xzf "$tgz" -C "$work" "onnxruntime-osx-arm64-${version}/lib/libonnxruntime.${version}.dylib"
# Copy the real file (not the symlinks) under the name aimessage loads.
cp "$work/onnxruntime-osx-arm64-${version}/lib/libonnxruntime.${version}.dylib" "$dest/libonnxruntime.dylib"
chmod 755 "$dest/libonnxruntime.dylib"
install_name_tool -id "@rpath/libonnxruntime.dylib" "$dest/libonnxruntime.dylib"
codesign --force --sign - "$dest/libonnxruntime.dylib" >/dev/null
echo "installed $dest/libonnxruntime.dylib (onnxruntime $version)"
