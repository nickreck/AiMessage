#!/usr/bin/env bash
# Rewrite every version spot in one go and print the new version on stdout.
#
#   scripts/bump-version.sh patch|minor|major
#   scripts/bump-version.sh 1.2.0
#
# Spots: internal/version/version.go, cmd/agentctl/main.go, and
# CFBundleShortVersionString + CFBundleVersion in scripts/build-mac-app.sh.
# Never touches Casks/agentctl.rb (the release workflow owns it).
set -euo pipefail
cd "$(dirname "$0")/.."

arg="${1:-}"
[ -n "$arg" ] || { echo "usage: $0 <x.y.z|patch|minor|major>" >&2; exit 2; }

go_file=internal/version/version.go
main_file=cmd/agentctl/main.go
plist_file=scripts/build-mac-app.sh
semver='^[0-9]+\.[0-9]+\.[0-9]+$'

read_versions() {
  v=$(sed -nE 's/^var Version = "([^"]+)".*/\1/p' "$go_file")
  m=$(sed -nE 's/^var version = "([^"]+)".*/\1/p' "$main_file")
  p=$(sed -nE 's|.*<key>CFBundleShortVersionString</key><string>([^<]+)</string>.*|\1|p' "$plist_file")
  b=$(sed -nE 's|.*<key>CFBundleVersion</key><string>([^<]+)</string>.*|\1|p' "$plist_file")
}

read_versions
if [ "$v" != "$m" ] || [ "$v" != "$p" ] || [ "$v" != "$b" ]; then
  echo "version files disagree: version.go=$v main.go=$m plist=$p bundle=$b" >&2
  exit 1
fi
printf '%s' "$v" | grep -Eq "$semver" || { echo "current version '$v' is not x.y.z" >&2; exit 1; }

IFS=. read -r maj min pat <<< "$v"
case "$arg" in
  patch) new="$maj.$min.$((pat + 1))" ;;
  minor) new="$maj.$((min + 1)).0" ;;
  major) new="$((maj + 1)).0.0" ;;
  *) new="$arg" ;;
esac
printf '%s' "$new" | grep -Eq "$semver" || { echo "'$arg' is not x.y.z, patch, minor or major" >&2; exit 2; }

# -i.bak works the same on BSD (macOS) and GNU sed.
sed -E -i.bak "s/^(var Version = \")[^\"]*\"/\1$new\"/" "$go_file"
sed -E -i.bak "s/^(var version = \")[^\"]*\"/\1$new\"/" "$main_file"
sed -E -i.bak \
  -e "s|(<key>CFBundleShortVersionString</key><string>)[^<]*|\1$new|" \
  -e "s|(<key>CFBundleVersion</key><string>)[^<]*|\1$new|" "$plist_file"
rm -f "$go_file.bak" "$main_file.bak" "$plist_file.bak"

read_versions
if [ "$v" != "$new" ] || [ "$m" != "$new" ] || [ "$p" != "$new" ] || [ "$b" != "$new" ]; then
  echo "rewrite failed: version.go=$v main.go=$m plist=$p bundle=$b (wanted $new)" >&2
  exit 1
fi
echo "$v -> $new" >&2
echo "$new"
