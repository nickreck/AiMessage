#!/usr/bin/env bash
# Decide what the release workflow does for TRIGGER_SHA, and bump the version
# when the current one is already released.
#
# Writes to $GITHUB_OUTPUT:
#   action    release | skip
#   head_sha  the commit to build and tag (the bump commit when one was made)
#   version   the version that will be released
#   bumped    true | false
#   reason    one line explaining a skip
#
# DRY_RUN=1 (or --dry-run) computes the same answer without committing or pushing:
# `version` is the version the release would have, and `head_sha` is the base commit.
# CI uses it to build the release bundle before the bump commit exists.
#
# Rules, in order, against the latest origin/master:
#  - TRIGGER_SHA must still be master, or be followed only by github-actions[bot]
#    commits (cask / release commits). Anything else means a newer push owns the
#    release; skip.
#  - tag v<current> is at the head already: release as is (the workflow then
#    publishes, uploads or reconciles).
#  - tag v<current> does not exist: someone bumped by hand; release as is.
#  - tag v<current> exists elsewhere: skip when every commit since it says
#    no-release or touches only docs, markdown, .cursor or Casks. Otherwise
#    bump by the biggest kind among the commits since the tag (see below), commit
#    "Release X.Y.Z [skip ci]" as the bot and push to master, retrying when
#    master moved (the version is re-read from the new tip each time).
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

# Commits are authored as github-actions[bot] because the checks above identify
# bot commits by that name. The push credential (the release GitHub App token
# from actions/checkout) is separate from the author.
export GIT_AUTHOR_NAME="$bot" GIT_COMMITTER_NAME="$bot"
export GIT_AUTHOR_EMAIL=41898282+github-actions[bot]@users.noreply.github.com
export GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL

for attempt in 1 2 3 4 5; do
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

  # One kind per commit, the biggest wins. Sources, strongest first:
  #   1. the release label on the PR that brought the commit in (CI requires one)
  #   2. a [major] / [minor] / [no release] marker in the commit message (direct pushes)
  #   3. unlabeled: patch, unless the commit only touches docs, markdown, .cursor or Casks
  kind=none worth=""
  rank() { case "$1" in major) echo 3 ;; minor) echo 2 ;; patch) echo 1 ;; *) echo 0 ;; esac; }
  for c in $(git rev-list --no-merges "$range"); do
    k=unlabeled
    if [ -n "${GITHUB_REPOSITORY:-}" ] && command -v gh >/dev/null; then
      labels=$(gh api "repos/$GITHUB_REPOSITORY/commits/$c/pulls" --jq '.[].labels[].name' 2>/dev/null || true)
      k=$(printf '%s\n' "$labels" | scripts/bump-kind.sh)
    fi
    if [ "$k" = unlabeled ]; then
      body=$(git log -1 --format=%B "$c")
      if printf '%s' "$body" | grep -qF '[no release]'; then k=none
      elif printf '%s' "$body" | grep -qF '[major]'; then k=major
      elif printf '%s' "$body" | grep -qF '[minor]'; then k=minor
      else
        files=$(git diff --name-only "$c^" "$c")
        if [ -n "$(printf '%s\n' "$files" | grep -vE '^(docs/|\.cursor/|Casks/)|\.md$' || true)" ]; then k=patch; else k=none; fi
      fi
    fi
    echo "  $(git log -1 --format='%h %s' "$c") -> $k"
    if [ "$(rank "$k")" -gt "$(rank "$kind")" ]; then kind=$k; worth=$c; fi
  done
  [ "$kind" != none ] || skip "no commit since $tag asks for a release (all are no-release, docs-only or Casks)."

  new=$(scripts/bump-version.sh "$kind")
  echo "Bumping $v -> $new ($kind), triggered by $worth."
  if [ "$dry" = 1 ]; then
    git checkout --quiet -- internal/version/version.go cmd/agentctl/main.go
    echo "Dry run: not committing."
    emit "action=release" "head_sha=$base" "version=$new" "bumped=true"
    exit 0
  fi
  git add internal/version/version.go cmd/agentctl/main.go
  git commit --quiet -m "Release $new [skip ci]"
  if git push origin HEAD:refs/heads/master; then
    emit "action=release" "head_sha=$(git rev-parse HEAD)" "version=$new" "bumped=true"
    exit 0
  fi
  echo "Push failed (attempt $attempt); master probably moved. Retrying from the new tip."
  sleep $((attempt * 3))
done
echo "::error::Could not push the version bump after 5 attempts"
exit 1
