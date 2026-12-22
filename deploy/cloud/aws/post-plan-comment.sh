#!/bin/bash
# Posts the plan comment on a pull request, or updates the one an earlier push posted, found by its
# marker. Run by .github/workflows/cloud-deploy.yml after plan.sh, with GH_TOKEN and
# GITHUB_REPOSITORY in the environment.
#
#   post-plan-comment.sh <pull request number> <comment file>
#
# A missing comment file (the plan step never ran, for example because AWS sign-in failed) posts a
# short note that points at the run.
set -euo pipefail

pr=${1:?usage: post-plan-comment.sh <pull request number> <comment file>}
file=${2:?usage: post-plan-comment.sh <pull request number> <comment file>}
repo=${GITHUB_REPOSITORY:?set GITHUB_REPOSITORY}
marker='<!-- guild-cloud-plan -->'

if [ ! -f "$file" ]; then
	file=$(mktemp)
	printf '%s\n### Cloud infrastructure plan\n\n**The plan did not run.** See the [workflow run](%s/%s/actions/runs/%s).\n' \
		"$marker" "${GITHUB_SERVER_URL:-https://github.com}" "$repo" "${GITHUB_RUN_ID:-}" >"$file"
fi

id=$(gh api "repos/$repo/issues/$pr/comments" --paginate \
	--jq ".[] | select(.body | contains(\"$marker\")) | .id" | head -1)
if [ -n "$id" ]; then
	gh api -X PATCH "repos/$repo/issues/comments/$id" -F body=@"$file" >/dev/null
else
	gh api -X POST "repos/$repo/issues/$pr/comments" -F body=@"$file" >/dev/null
fi
