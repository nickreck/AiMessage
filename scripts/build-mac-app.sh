#!/bin/sh
# Builds dist/Agentctl.app (or dist/"Agentctl Preview".app). Environment:
#   VERSION             version to stamp into the CLI and the plist; default: internal/version/version.go.
#                       May carry a suffix (1.2.3-pr7.45); the plist short version drops it.
#   BUNDLE_VERSION      CFBundleShortVersionString; default: VERSION without a "-suffix"
#   BUILD_NUMBER        CFBundleVersion; default: BUNDLE_VERSION
#   AGENTCTL_PREVIEW=1  a distinct app for testing a pull request: name "Agentctl Preview", bundle id
#                       ending in .preview, and its own data folder (~/.agentctl-preview)
#   AGENTCTL_CLI_BIN, AGENTCTL_NO_ONNX, AGENTCTL_REQUIRE_ONNX: see docs/development.md
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$root"
VERSION=${VERSION:-$(sed -nE 's/^var Version = "([^"]+)".*/\1/p' internal/version/version.go)}
BUNDLE_VERSION=${BUNDLE_VERSION:-${VERSION%%-*}}
BUILD_NUMBER=${BUILD_NUMBER:-$BUNDLE_VERSION}
if [ "${AGENTCTL_PREVIEW:-0}" = "1" ]; then
  app_name="Agentctl Preview"
  bundle_id="com.nickreck.agentctl.preview"
  home_entry='  <key>AgentctlHome</key><string>~/.agentctl-preview</string>'
else
  app_name="Agentctl"
  bundle_id="com.nickreck.agentctl"
  home_entry=''
fi
case "$VERSION$BUNDLE_VERSION$BUILD_NUMBER" in *[!A-Za-z0-9._+-]*) echo "bad version string" >&2; exit 2 ;; esac
if [ -d /Applications/Xcode.app/Contents/Developer ]; then
  export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
fi
swift build --package-path apps/mac -c release
# AGENTCTL_CLI_BIN lets a caller supply a prebuilt CLI instead of building one.
if [ -n "${AGENTCTL_CLI_BIN:-}" ]; then
  cp "$AGENTCTL_CLI_BIN" "$root/apps/mac/.build/release/agentctl-cli"
else
  go build -ldflags "-X main.version=$VERSION" -o "$root/apps/mac/.build/release/agentctl-cli" ./cmd/agentctl
fi
app="$root/dist/$app_name.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
# The volume is case-insensitive, so Agentctl and agentctl are one file.
# The CLI has to live under a different name or it replaces the app.
cp "$root/apps/mac/.build/release/Agentctl" "$app/Contents/MacOS/Agentctl"
cp "$root/apps/mac/.build/release/agentctl-cli" "$app/Contents/MacOS/agentctl-cli"
# ONNX Runtime powers real memory embeddings. It is fetched (and signed) when the fetch script
# exists. AGENTCTL_NO_ONNX=1 skips it; AGENTCTL_REQUIRE_ONNX=1 makes a failed fetch fatal.
if [ -x "$root/scripts/fetch-onnxruntime.sh" ] && [ "${AGENTCTL_NO_ONNX:-0}" != "1" ]; then
  mkdir -p "$app/Contents/Frameworks"
  if "$root/scripts/fetch-onnxruntime.sh" "$app/Contents/Frameworks"; then
    codesign --force --sign - "$app/Contents/Frameworks/libonnxruntime.dylib"
  elif [ "${AGENTCTL_REQUIRE_ONNX:-0}" = "1" ]; then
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
  <key>CFBundleExecutable</key><string>Agentctl</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundleIdentifier</key><string>$bundle_id</string>
  <key>CFBundleName</key><string>$app_name</string>
  <key>CFBundleDisplayName</key><string>$app_name</string>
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
test -x "$app/Contents/MacOS/Agentctl" && test -x "$app/Contents/MacOS/agentctl-cli"
codesign --force --sign - "$app"
echo "built $app"
