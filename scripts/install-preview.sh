#!/usr/bin/env bash
# Install the preview build of a pull request, built by CI, next to the real app.
#
#   scripts/install-preview.sh <PR number>     download, install, open
#   scripts/install-preview.sh --uninstall     quit the preview and remove it
#
# Options:
#   --zip <path>   install this zip instead of downloading (testing)
#   --dest <dir>   install into <dir> instead of /Applications
#   --no-open      do not launch after installing
#   --purge        with --uninstall, also delete the preview's data (~/.guild-preview)
#   --repo <o/r>   repository to download from (default: the current gh repo)
#
# The preview is "Guild Preview.app": its own bundle id, daemon and data folder
# (~/.guild-preview), so it never touches the installed app or ~/.guild.
set -euo pipefail

name="Guild Preview"
dest=/Applications
home="$HOME/.guild-preview"
pr="" zip="" repo="" open_app=1 uninstall=0 purge=0

while [ $# -gt 0 ]; do
  case "$1" in
    --uninstall) uninstall=1 ;;
    --purge) purge=1 ;;
    --no-open) open_app=0 ;;
    --zip) zip=${2:?--zip needs a path}; shift ;;
    --dest) dest=${2:?--dest needs a folder}; shift ;;
    --repo) repo=${2:?--repo needs owner/name}; shift ;;
    -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
    -*) echo "unknown option $1" >&2; exit 2 ;;
    *) pr=$1 ;;
  esac
  shift
done

app="$dest/$name.app"
sock="$home/daemon/daemon.sock"

quit_preview() {
  # Ask the preview's daemon to quit (it may be an older build), then the app.
  if [ -S "$sock" ]; then
    curl -sS --max-time 3 --unix-socket "$sock" -X POST -H 'Content-Type: application/json' \
      -d '{}' http://guild/v1/quit >/dev/null 2>&1 || true
  fi
  osascript -e 'tell application id "com.nickreck.guild.preview" to quit' >/dev/null 2>&1 || true
  for _ in $(seq 1 30); do
    pgrep -f "$name.app/Contents/MacOS" >/dev/null 2>&1 || return 0
    sleep 0.2
  done
  pkill -f "$name.app/Contents/MacOS" 2>/dev/null || true
}

# Previews built under the product's earlier names (agentctl, then aimessage) have a data folder
# in another place, which the new preview moves. Retire them first so none is left running against it.
retire_legacy_preview() {
  local entry legacy folder bundle lsock
  for entry in "Agentctl Preview:.agentctl-preview:com.nickreck.agentctl.preview" \
               "AiMessage Preview:.aimessage-preview:com.nickreck.aimessage.preview"; do
    legacy="${entry%%:*}"; entry="${entry#*:}"; folder="${entry%%:*}"; bundle="${entry#*:}"
    lsock="$HOME/$folder/daemon/daemon.sock"
    if [ -S "$lsock" ]; then
      curl -sS --max-time 3 --unix-socket "$lsock" -X POST -H 'Content-Type: application/json' \
        -d '{}' http://x/v1/quit >/dev/null 2>&1 || true
    fi
    osascript -e "tell application id \"$bundle\" to quit" >/dev/null 2>&1 || true
    for _ in $(seq 1 30); do
      pgrep -f "$legacy.app/Contents/MacOS" >/dev/null 2>&1 || break
      sleep 0.2
    done
    pkill -f "$legacy.app/Contents/MacOS" 2>/dev/null || true
    if [ -d "$dest/$legacy.app" ]; then
      rm -rf "$dest/$legacy.app"
      echo "Removed the old $legacy.app (it is now $name.app)"
    fi
  done
}

# Older previews wired their own binary into ~/.claude and ~/.grok. Point those
# entries back at the installed app, or remove them when there is none.
clean_hooks() {
  grep -qs "Guild Preview.app\|Agentctl Preview.app\|AiMessage Preview.app" "$HOME/.claude/settings.json" "$HOME/.claude.json" \
    "$HOME/.grok/hooks/guild.json" "$HOME/.grok/mcp.json" || return 0
  local main="/Applications/Guild.app/Contents/MacOS/guild-cli"
  if [ -x "$main" ]; then
    "$main" memory wire >/dev/null && echo "Pointed guild's hooks back at the installed app"
  elif [ -x "$app/Contents/MacOS/guild-cli" ]; then
    "$app/Contents/MacOS/guild-cli" memory unwire >/dev/null && echo "Removed the hooks the preview had installed"
  fi
}

if [ "$uninstall" = 1 ]; then
  quit_preview
  # The preview's own CLI refuses to wire, so unwire still needs it before it is deleted.
  clean_hooks
  rm -rf "$app"
  echo "Removed $app"
  if [ "$purge" = 1 ]; then
    rm -rf "$home"
    echo "Removed $home"
  elif [ -d "$home" ]; then
    echo "Kept the preview's data in $home (--purge deletes it)."
  fi
  exit 0
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/guild-preview.XXXXXX")
trap 'rm -rf "$work"' EXIT

if [ -z "$zip" ]; then
  [[ "$pr" =~ ^[0-9]+$ ]] || { echo "usage: $0 <PR number> | --uninstall" >&2; exit 2; }
  command -v gh >/dev/null || { echo "gh is required: brew install gh" >&2; exit 1; }
  artifact="Guild-Preview-pr$pr"
  # The newest unexpired artifact with that name; it exists only when the CI job passed.
  slug=${repo:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}
  run_id=$(gh api "repos/$slug/actions/artifacts?name=$artifact&per_page=30" \
    --jq '[.artifacts[] | select(.expired | not)] | sort_by(.created_at) | last | .workflow_run.id // empty')
  [ -n "$run_id" ] || { echo "No preview artifact $artifact found (expired, or CI has not passed on the PR yet)." >&2; exit 1; }
  echo "Downloading $artifact from run $run_id"
  gh run download "$run_id" -R "$slug" -n "$artifact" -D "$work/dl"
  zip=$(find "$work/dl" -name '*.zip' | head -1)
  [ -n "$zip" ] || { echo "The artifact has no zip" >&2; exit 1; }
  sumfile=$(find "$work/dl" -name '*.sha256' | head -1)
  if [ -n "$sumfile" ]; then
    want=$(awk '{print $1}' "$sumfile")
    got=$(shasum -a 256 "$zip" | awk '{print $1}')
    [ "$want" = "$got" ] || { echo "sha256 mismatch: $got, expected $want" >&2; exit 1; }
  fi
fi

mkdir -p "$work/x"
ditto -x -k "$zip" "$work/x"
src="$work/x/$name.app"
[ -d "$src" ] || { echo "$zip does not contain $name.app" >&2; exit 1; }
codesign --verify --deep --strict "$src"

retire_legacy_preview
quit_preview
clean_hooks
mkdir -p "$dest"
rm -rf "$app"
ditto "$src" "$app"
# Not notarized, like the cask: clear quarantine for this app only.
xattr -dr com.apple.quarantine "$app" 2>/dev/null || true

v=$("$app/Contents/MacOS/guild-cli" version)
echo "Installed $app ($v)"
echo "Data: $home (separate from ~/.guild)"
# GUILD_NO_WIRE keeps the preview's daemon from rewiring the global Claude/Grok config.
[ "$open_app" = 0 ] || open --env GUILD_NO_WIRE=1 "$app"
