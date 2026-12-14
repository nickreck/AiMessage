#!/usr/bin/env bash
# Decide what the release workflow does for TRIGGER_SHA and which version it ships.
# Never commits or pushes: the release workflow applies the bump itself and commits
# it together with the cask in one "Release X.Y.Z" commit.
#
# Writes to $GITHUB_OUTPUT:
#   action    release | skip
#   head_sha  the commit the release is built from (latest master, or TRIGGER_SHA)
#   version   the version that will be released
#   bumped    true when version is newer than the one in the files at head_sha
#   reason    one line explaining a skip
#
# DRY_RUN is accepted for compatibility and changes nothing.
#
# Rules, in order, against the latest origin/master:
#  - TRIGGER_SHA must still be master, or be followed only by github-actions[bot]
#    commits (cask / release commits). Anything else means a newer push owns the
#    release; skip.
#  - tag v<current> is at the head already: release as is (the workflow then
#    publishes, uploads or reconciles).
#  - tag v<current> does not exist: someone bumped by hand; release as is.
#  - tag v<current> exists elsewhere: skip when every commit since it says
#    [no release] or touches only docs, markdown, .cursor or Casks. Otherwise
#    bump (patch; minor/major when a commit since the tag says so).
set -euo pipefail
cd "$(dirname "$0")/.."

dry="${DRY_RUN:-0}"
[ "${1:-}" != "--dry-run" ] || dry=1
trigger="${TRIGGER_SHA:?TRIGGER_SHA is required}"
out="${GITHUB_OUTPUT:-/dev/null}"
bot='github-actions[bot]'

emit() { printf '%s\n' "$@" >> "$out"; }
skip() {
  echo "Skipping release: $1"
  emit "action=skip" "reason=$1"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ] && [ "$dry" != 1 ]; then
    printf '## Release skipped\n\n%s\n' "$1" >> "$GITHUB_STEP_SUMMARY"
  fi
  exit 0
}
current_version() { scripts/check-versions.sh --release; }

export GIT_AUTHOR_NAME="$bot" GIT_COMMITTER_NAME="$bot"
export GIT_AUTHOR_EMAIL=41898282+github-actions[bot]@users.noreply.github.com
export GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL

git fetch --quiet --force --tags origin +refs/heads/master:refs/remotes/origin/master
tip=$(git rev-parse origin/master)
base=$trigger
if [ "$tip" != "$trigger" ]; then
  git merge-base --is-ancestor "$trigger" "$tip" || skip "$trigger is no longer on master."
  if git log --format='%an' "$trigger..$tip" | grep -qvxF "$bot"; then
    skip "master moved past $trigger; the newer push releases it."
  fi
  base=$tip
fi
git checkout --quiet --detach "$base"

v=$(current_version)
tag="v$v"
tag_sha=$(git rev-parse -q --verify "refs/tags/$tag^{commit}" || true)

if [ "$tag_sha" = "$base" ]; then
  echo "$tag is already at $base; releasing it as is."
  emit "action=release" "head_sha=$base" "version=$v" "bumped=false"
  exit 0
fi
if [ -z "$tag_sha" ]; then
  echo "$tag does not exist yet (manual bump); releasing $v as is."
  emit "action=release" "head_sha=$base" "version=$v" "bumped=false"
  exit 0
fi

range="$tag_sha..$base"
echo "$tag exists at $tag_sha; commits since:"
git log --oneline --no-merges "$range"
if [ -z "$(git rev-list --no-merges "$range")" ]; then
  skip "no commits since $tag."
fi

worth=""
for c in $(git rev-list --no-merges "$range"); do
  if git log -1 --format=%B "$c" | grep -qF '[no release]'; then continue; fi
  files=$(git diff --name-only "$c^" "$c")
  if [ -n "$(printf '%s\n' "$files" | grep -vE '^(docs/|\.cursor/|Casks/)|\.md$' || true)" ]; then
    worth="$c"
    break
  fi
done
[ -n "$worth" ] || skip "every commit since $tag is marked [no release] or only touches docs, markdown, .cursor or Casks."

kind=patch
msgs=$(git log --format=%B "$range")
if printf '%s' "$msgs" | grep -qF '[major]'; then kind=major
elif printf '%s' "$msgs" | grep -qF '[minor]'; then kind=minor
fi

new=$(scripts/bump-version.sh "$kind" 2>/dev/null)
echo "Bumping $v -> $new ($kind), triggered by $worth."
git checkout --quiet -- internal/version/version.go cmd/agentctl/main.go
emit "action=release" "head_sha=$base" "version=$new" "bumped=true"
