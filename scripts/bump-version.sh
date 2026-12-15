#!/usr/bin/env bash
# Rewrite every version spot in one go and print the new version on stdout.
#
#   scripts/bump-version.sh patch|minor|major
#   scripts/bump-version.sh 1.2.0
#
# Spots: internal/version/version.go and cmd/aimessage/main.go. The Info.plist is
# stamped from the version when scripts/build-mac-app.sh runs. Never touches Casks/aimessage.rb (the release workflow owns it).
set -euo pipefail
cd "$(dirname "$0")/.."

arg="${1:-}"
[ -n "$arg" ] || { echo "usage: $0 <x.y.z|patch|minor|major>" >&2; exit 2; }

go_file=internal/version/version.go
main_file=cmd/aimessage/main.go
semver='^[0-9]+\.[0-9]+\.[0-9]+$'

read_versions() {
  v=$(sed -nE 's/^var Version = "([^"]+)".*/\1/p' "$go_file")
  m=$(sed -nE 's/^var version = "([^"]+)".*/\1/p' "$main_file")
}

read_versions
if [ "$v" != "$m" ]; then
  echo "version files disagree: version.go=$v main.go=$m" >&2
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
rm -f "$go_file.bak" "$main_file.bak"

read_versions
if [ "$v" != "$new" ] || [ "$m" != "$new" ]; then
  echo "rewrite failed: version.go=$v main.go=$m (wanted $new)" >&2
  exit 1
fi
echo "$v -> $new" >&2
echo "$new"
