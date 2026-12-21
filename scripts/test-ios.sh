#!/usr/bin/env bash
# Builds and tests the iPhone app: GuildMobileKit's tests on an iOS Simulator, then the
# GuildMobile app for the simulator without signing.
#
#   scripts/test-ios.sh
#
# Environment:
#   DEVELOPER_DIR      the Xcode to use (default /Applications/Xcode.app/Contents/Developer)
#   IOS_DESTINATION    the xcodebuild -destination for the tests
#                      (default: the first available iPhone simulator)
set -euo pipefail
cd "$(dirname "$0")/../apps/ios"

export DEVELOPER_DIR=${DEVELOPER_DIR:-/Applications/Xcode.app/Contents/Developer}

if [ -z "${IOS_DESTINATION:-}" ]; then
    # Lines read "    iPhone 17 (UDID) (Shutdown)"; take the first iPhone's UDID.
    udid=$(xcrun simctl list devices available | sed -nE 's/^ +iPhone[^(]*\(([0-9A-F-]{36})\).*/\1/p' | head -n 1)
    [ -n "$udid" ] || { echo "no iPhone simulator is available; set IOS_DESTINATION" >&2; exit 2; }
    IOS_DESTINATION="id=$udid"
fi

echo "== GuildMobileKit tests on $IOS_DESTINATION"
(cd GuildMobileKit && xcodebuild test -quiet -scheme GuildMobileKit -destination "$IOS_DESTINATION")

echo "== GuildMobile app for the iOS Simulator"
xcodebuild build -quiet -project GuildMobile.xcodeproj -scheme GuildMobile \
    -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO

echo "ok"
