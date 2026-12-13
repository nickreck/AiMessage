#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$root"
if [ -d /Applications/Xcode.app/Contents/Developer ]; then
  export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
fi
swift build --package-path apps/mac -c release
# AGENTCTL_CLI_BIN lets a caller supply a prebuilt CLI instead of building one.
if [ -n "${AGENTCTL_CLI_BIN:-}" ]; then
  cp "$AGENTCTL_CLI_BIN" "$root/apps/mac/.build/release/agentctl-cli"
else
  go build -o "$root/apps/mac/.build/release/agentctl-cli" ./cmd/agentctl
fi
app="$root/dist/Agentctl.app"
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
cat > "$app/Contents/Info.plist" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>Agentctl</string>
  <key>CFBundleIdentifier</key><string>com.nickreck.agentctl</string>
  <key>CFBundleName</key><string>Agentctl</string>
  <key>CFBundleDisplayName</key><string>Agentctl</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.1.2</string>
  <key>CFBundleVersion</key><string>1.1.2</string>
  <key>LSMinimumSystemVersion</key><string>26.0</string>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
EOF
test -x "$app/Contents/MacOS/Agentctl" && test -x "$app/Contents/MacOS/agentctl-cli"
codesign --force --sign - "$app"
echo "built $app"
