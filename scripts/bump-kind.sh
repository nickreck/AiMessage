#!/usr/bin/env bash
# Turn release labels into a bump kind. Labels come one per line on stdin.
#
#   major | minor | patch   bump that part of the version
#   none                    the `no-release` label: nothing to release
#   unlabeled               no release label at all (lenient mode only)
#
# Lenient (default, used by release-decide.sh): several labels resolve to the
# biggest bump; `no-release` only wins when nothing else is present.
# --strict (used by the PR check): exactly one release label, else exit 1.
set -euo pipefail

strict=0
[ "${1:-}" != "--strict" ] || strict=1

found=()
while IFS= read -r l; do
  l=$(printf '%s' "$l" | tr -d '\r' | tr 'A-Z' 'a-z')
  case "$l" in
    major | minor | patch | no-release) found+=("$l") ;;
  esac
done

if [ "$strict" = 1 ] && [ "${#found[@]}" -ne 1 ]; then
  if [ "${#found[@]}" -eq 0 ]; then
    echo "::error::Add exactly one release label: major, minor, patch or no-release." >&2
  else
    echo "::error::Use exactly one release label, found: ${found[*]}" >&2
  fi
  exit 1
fi

has() { local x; for x in ${found[@]+"${found[@]}"}; do [ "$x" = "$1" ] && return 0; done; return 1; }
if has major; then echo major
elif has minor; then echo minor
elif has patch; then echo patch
elif has no-release; then echo none
else echo unlabeled
fi
