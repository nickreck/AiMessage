#!/bin/sh
# Builds dist/Guild.app (or dist/"Guild Preview".app). Environment:
#   VERSION             version to stamp into the CLI and the plist; default: internal/version/version.go.
#                       May carry a suffix (1.2.3-pr7.45); the plist short version drops it.
#   BUNDLE_VERSION      CFBundleShortVersionString; default: VERSION without a "-suffix"
#   BUILD_NUMBER        CFBundleVersion; default: BUNDLE_VERSION
#   GUILD_PREVIEW=1  a distinct app for testing a pull request: name "Guild Preview" (shown as "Guild Preview"), bundle id
#                       ending in .preview, and its own data folder (~/.guild-preview)
#   GUILD_CLOUD_DOMAIN  host of the Guild cloud, optional :port; default: the address in internal/config
#   GUILD_CLI_BIN, GUILD_NO_ONNX, GUILD_REQUIRE_ONNX: see docs/development.md
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$root"
VERSION=${VERSION:-$(sed -nE 's/^var Version = "([^"]+)".*/\1/p' internal/version/version.go)}
BUNDLE_VERSION=${BUNDLE_VERSION:-${VERSION%%-*}}
BUILD_NUMBER=${BUILD_NUMBER:-$BUNDLE_VERSION}
if [ "${GUILD_PREVIEW:-0}" = "1" ]; then
  app_name="Guild Preview"
  display_name="Guild Preview"
  bundle_id="com.nickreck.guild.preview"
  home_entry='  <key>GuildHome</key><string>~/.guild-preview</string>'
else
  app_name="Guild"
  display_name="Guild"
  bundle_id="com.nickreck.guild"
  home_entry=''
fi
case "$VERSION$BUNDLE_VERSION$BUILD_NUMBER" in *[!A-Za-z0-9._+-]*) echo "bad version string" >&2; exit 2 ;; esac
ldflags="-X main.version=$VERSION"
cloud_domain=${GUILD_CLOUD_DOMAIN:-}
if [ -n "$cloud_domain" ]; then
  # grep matches line by line, so reject newlines and any other stray character first.
  case "$cloud_domain" in
    *[!A-Za-z0-9.:-]*) cloud_ok=no ;;
    *) printf '%s\n' "$cloud_domain" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$' && cloud_ok=yes || cloud_ok=no ;;
  esac
  if [ "$cloud_ok" != yes ]; then
    echo "bad GUILD_CLOUD_DOMAIN: want a host, with an optional :port" >&2
    exit 2
  fi
  ldflags="$ldflags -X github.com/nickreck/guild/internal/config.cloudURL=https://$cloud_domain"
fi
if [ -d /Applications/Xcode.app/Contents/Developer ]; then
  export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
fi
swift build --package-path apps/mac -c release
# GUILD_CLI_BIN lets a caller supply a prebuilt CLI instead of building one.
if [ -n "${GUILD_CLI_BIN:-}" ]; then
  cp "$GUILD_CLI_BIN" "$root/apps/mac/.build/release/guild-cli"
else
  go build -ldflags "$ldflags" -o "$root/apps/mac/.build/release/guild-cli" ./cmd/guild
fi
app="$root/dist/$app_name.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
# The volume is case-insensitive, so Guild and guild are one file.
# The CLI has to live under a different name or it replaces the app.
cp "$root/apps/mac/.build/release/Guild" "$app/Contents/MacOS/Guild"
cp "$root/apps/mac/.build/release/guild-cli" "$app/Contents/MacOS/guild-cli"
# ONNX Runtime powers real memory embeddings. It is fetched (and signed) when the fetch script
# exists. GUILD_NO_ONNX=1 skips it; GUILD_REQUIRE_ONNX=1 makes a failed fetch fatal.
if [ -x "$root/scripts/fetch-onnxruntime.sh" ] && [ "${GUILD_NO_ONNX:-0}" != "1" ]; then
  mkdir -p "$app/Contents/Frameworks"
  if "$root/scripts/fetch-onnxruntime.sh" "$app/Contents/Frameworks"; then
    codesign --force --sign - "$app/Contents/Frameworks/libonnxruntime.dylib"
  elif [ "${GUILD_REQUIRE_ONNX:-0}" = "1" ]; then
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
  <key>CFBundleExecutable</key><string>Guild</string>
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
test -x "$app/Contents/MacOS/Guild" && test -x "$app/Contents/MacOS/guild-cli"
codesign --force --sign - "$app"
echo "built $app"
