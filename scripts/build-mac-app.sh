#!/bin/sh
# Builds dist/AiMessage.app (or dist/"AiMessage Preview".app). Environment:
#   VERSION             version to stamp into the CLI and the plist; default: internal/version/version.go.
#                       May carry a suffix (1.2.3-pr7.45); the plist short version drops it.
#   BUNDLE_VERSION      CFBundleShortVersionString; default: VERSION without a "-suffix"
#   BUILD_NUMBER        CFBundleVersion; default: BUNDLE_VERSION
#   AIMESSAGE_PREVIEW=1  a distinct app for testing a pull request: name "AiMessage Preview" (shown as "Guild Preview"), bundle id
#                       ending in .preview, and its own data folder (~/.aimessage-preview)
#   AIMESSAGE_CLI_BIN, AIMESSAGE_NO_ONNX, AIMESSAGE_REQUIRE_ONNX: see docs/development.md
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$root"
VERSION=${VERSION:-$(sed -nE 's/^var Version = "([^"]+)".*/\1/p' internal/version/version.go)}
BUNDLE_VERSION=${BUNDLE_VERSION:-${VERSION%%-*}}
BUILD_NUMBER=${BUILD_NUMBER:-$BUNDLE_VERSION}
if [ "${AIMESSAGE_PREVIEW:-0}" = "1" ]; then
  app_name="AiMessage Preview"
  display_name="Guild Preview"
  bundle_id="com.nickreck.aimessage.preview"
  home_entry='  <key>AiMessageHome</key><string>~/.aimessage-preview</string>'
else
  app_name="AiMessage"
  display_name="Guild"
  bundle_id="com.nickreck.aimessage"
  home_entry=''
fi
case "$VERSION$BUNDLE_VERSION$BUILD_NUMBER" in *[!A-Za-z0-9._+-]*) echo "bad version string" >&2; exit 2 ;; esac
if [ -d /Applications/Xcode.app/Contents/Developer ]; then
  export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
fi
swift build --package-path apps/mac -c release
# AIMESSAGE_CLI_BIN lets a caller supply a prebuilt CLI instead of building one.
if [ -n "${AIMESSAGE_CLI_BIN:-}" ]; then
  cp "$AIMESSAGE_CLI_BIN" "$root/apps/mac/.build/release/aimessage-cli"
else
  go build -ldflags "-X main.version=$VERSION" -o "$root/apps/mac/.build/release/aimessage-cli" ./cmd/aimessage
fi
app="$root/dist/$app_name.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
# The volume is case-insensitive, so AiMessage and aimessage are one file.
# The CLI has to live under a different name or it replaces the app.
cp "$root/apps/mac/.build/release/AiMessage" "$app/Contents/MacOS/AiMessage"
cp "$root/apps/mac/.build/release/aimessage-cli" "$app/Contents/MacOS/aimessage-cli"
# ONNX Runtime powers real memory embeddings. It is fetched (and signed) when the fetch script
# exists. AIMESSAGE_NO_ONNX=1 skips it; AIMESSAGE_REQUIRE_ONNX=1 makes a failed fetch fatal.
if [ -x "$root/scripts/fetch-onnxruntime.sh" ] && [ "${AIMESSAGE_NO_ONNX:-0}" != "1" ]; then
  mkdir -p "$app/Contents/Frameworks"
  if "$root/scripts/fetch-onnxruntime.sh" "$app/Contents/Frameworks"; then
    codesign --force --sign - "$app/Contents/Frameworks/libonnxruntime.dylib"
  elif [ "${AIMESSAGE_REQUIRE_ONNX:-0}" = "1" ]; then
    echo "could not fetch onnxruntime" >&2
    exit 1
  else
    echo "warning: onnxruntime not bundled; memory falls back to hash embeddings" >&2
    rmdir "$app/Contents/Frameworks" 2>/dev/null || true
  fi
fi
# The app icon: assets/AppIcon.png (1024-class, transparent corners) becomes Resources/AppIcon.icns.
mkdir -p "$app/Contents/Resources"
iconset=$(mktemp -d)/AppIcon.iconset
mkdir -p "$iconset"
for size in 16 32 128 256 512; do
  sips -z $size $size "$root/assets/AppIcon.png" --out "$iconset/icon_${size}x${size}.png" >/dev/null
  sips -z $((size * 2)) $((size * 2)) "$root/assets/AppIcon.png" --out "$iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$iconset" -o "$app/Contents/Resources/AppIcon.icns"
rm -rf "$(dirname "$iconset")"
cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>AiMessage</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundleIdentifier</key><string>$bundle_id</string>
  <key>CFBundleName</key><string>$display_name</string>
  <key>CFBundleDisplayName</key><string>$display_name</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$BUNDLE_VERSION</string>
  <key>CFBundleVersion</key><string>$BUILD_NUMBER</string>
  <key>LSMinimumSystemVersion</key><string>26.0</string>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>NSHighResolutionCapable</key><true/>
$home_entry
</dict>
</plist>
EOF
test -x "$app/Contents/MacOS/AiMessage" && test -x "$app/Contents/MacOS/aimessage-cli"
codesign --force --sign - "$app"
echo "built $app"
