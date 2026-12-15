#!/usr/bin/env bash
# The one place that reads and checks the version. Prints the version on stdout;
# problems go to stderr as GitHub error annotations and exit 1.
#
#   scripts/check-versions.sh            version.go and main.go must agree
#   scripts/check-versions.sh --release  ...and the version must be x.y.z
#   scripts/check-versions.sh --cask     ...and Casks/aimessage.rb must not be ahead
#
# The Info.plist is stamped from the version at build time (scripts/build-mac-app.sh),
# so it is not a separate spot to keep in sync.
set -euo pipefail
cd "$(dirname "$0")/.."

release=0 cask=0
for a in "$@"; do
  case "$a" in
    --release) release=1 ;;
    --cask) cask=1 ;;
    *) echo "usage: $0 [--release] [--cask]" >&2; exit 2 ;;
  esac
done

v=$(sed -nE 's/^var Version = "([^"]+)".*/\1/p' internal/version/version.go)
m=$(sed -nE 's/^var version = "([^"]+)".*/\1/p' cmd/aimessage/main.go)
if [ -z "$v" ] || [ "$v" != "$m" ]; then
  echo "::error::internal/version/version.go ($v) and cmd/aimessage/main.go ($m) must agree" >&2
  exit 1
fi
if [ "$release" = 1 ] || [ "$cask" = 1 ]; then
  printf '%s' "$v" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "::error::Version '$v' is not x.y.z" >&2; exit 1; }
fi
if [ "$cask" = 1 ]; then
  c=$(sed -nE 's/^ *version "([^"]+)".*/\1/p' Casks/aimessage.rb | head -1)
  echo "version.go=$v main.go=$m cask=$c" >&2
  # The release workflow writes the cask after publishing, so it may trail but never lead.
  if [ "$(printf '%s\n%s\n' "$c" "$v" | sort -V | tail -1)" != "$v" ]; then
    echo "::error::Casks/aimessage.rb version $c is ahead of $v" >&2
    exit 1
  fi
fi
printf '%s\n' "$v"
