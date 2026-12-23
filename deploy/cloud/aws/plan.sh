#!/bin/bash
# Plans the Guild cloud's OpenTofu configuration for a pull request and writes the text of a pull
# request comment. It changes nothing in AWS. .github/workflows/cloud-deploy.yml runs it, then
# post-plan-comment.sh posts the comment.
#
#   plan.sh <commit sha> <run url>
#
# AWS credentials, AWS_REGION, GUILD_CLOUD_ALERT_EMAIL and GUILD_CLOUD_DOMAIN are in the environment,
# and with a domain also CLOUDFLARE_API_TOKEN and optionally GUILD_CLOUD_CLOUDFLARE_ZONE_ID (when it
# is empty, cloudflare-zone.sh looks the zone up with the token).
# It writes plan.txt and plan-comment.md to $PLAN_OUT (default: the current folder). The repository
# is public, so the comment never carries the AWS account id or the alert email.
set -euo pipefail

marker='<!-- guild-cloud-plan -->'
limit=${PLAN_LIMIT:-60000} # GitHub allows 65,536 characters in a comment

# mask_secrets hides the account id (any 12-digit number) and the alert email in what it reads.
mask_secrets() {
	local text email=${TF_VAR_alert_email:-}
	text=$(cat)
	if [ -n "$email" ]; then
		text=${text//"$email"/<email>}
	fi
	printf '%s\n' "$text" | sed -E \
		-e 's/(^|[^0-9])[0-9]{12}([^0-9]|$)/\1<account>\2/g' \
		-e 's/(^|[^0-9])[0-9]{12}([^0-9]|$)/\1<account>\2/g'
}

# cut_to_limit prints what it reads, cut at whole lines to the limit with a note when it was longer.
cut_to_limit() {
	local text
	text=$(cat)
	if ((${#text} <= limit)); then
		printf '%s\n' "$text"
		return
	fi
	printf '%s\n' "${text:0:limit}" | sed '$d'
	echo
	echo "... cut here, the comment is too long. The whole plan is in the workflow run."
}

# comment <summary> <note> <fence text file> writes plan-comment.md.
comment() {
	{
		echo "$marker"
		echo "### Cloud infrastructure plan"
		echo
		echo "$1"
		echo
		echo "Commit \`${sha:0:7}\` · [workflow run]($run_url)"
		if [ -n "$2" ]; then
			echo
			echo "$2"
		fi
		echo
		echo "<details><summary>Full plan</summary>"
		echo
		echo '```'
		cut_to_limit <"$3"
		echo '```'
		echo
		echo "</details>"
	} >"$out/plan-comment.md"
}

# cannot_run <variable|secret> <name> writes the comment that the plan could not run because the
# repository setting <name> is missing, and stops.
cannot_run() {
	printf 'The repository %s %s is not set.\n' "$1" "$2" >"$out/plan.txt"
	comment "**The plan could not run.** Set the repository $1 \`$2\`." "" "$out/plan.txt"
	echo "::error::Set the repository $1 $2." >&2
	exit 1
}

# Sourced by the tests, which only want the functions.
if [[ ${BASH_SOURCE[0]} != "$0" ]]; then
	return 0
fi

sha=${1:?usage: plan.sh <commit sha> <run url>}
run_url=${2:?usage: plan.sh <commit sha> <run url>}
here=$(cd "$(dirname "$0")" && pwd)
out=${PLAN_OUT:-$PWD}
region=${AWS_REGION:?set AWS_REGION}
mkdir -p "$out"

email=${GUILD_CLOUD_ALERT_EMAIL:-}
[ -n "$email" ] || cannot_run variable GUILD_CLOUD_ALERT_EMAIL
if [ -n "${GUILD_CLOUD_DOMAIN:-}" ] && [ -z "${CLOUDFLARE_API_TOKEN:-}" ]; then
	cannot_run secret CLOUDFLARE_API_TOKEN
fi
zone_id=${GUILD_CLOUD_CLOUDFLARE_ZONE_ID:-}
if [ -n "${GUILD_CLOUD_DOMAIN:-}" ] && [ -z "$zone_id" ]; then
	if ! zone_id=$("$here/cloudflare-zone.sh" "$GUILD_CLOUD_DOMAIN" 2>"$out/plan.txt"); then
		comment "**The plan could not run.** The Cloudflare zone of the domain was not found. Give the token \`CLOUDFLARE_API_TOKEN\` access to the zone, or set the repository variable \`GUILD_CLOUD_CLOUDFLARE_ZONE_ID\`." "" "$out/plan.txt"
		echo "::error::$(cat "$out/plan.txt")" >&2
		exit 1
	fi
fi
export TF_VAR_alert_email="$email"
export TF_VAR_region="$region"
export TF_VAR_domain="${GUILD_CLOUD_DOMAIN:-}"
export TF_VAR_cloudflare_zone_id="$zone_id"

log=$(mktemp "${TMPDIR:-/tmp}/guild-plan.XXXXXX")
trap 'rm -f "$log" "$here/backend_override.tf" "$here/tfplan"' EXIT

fail_with_log() {
	tail -n 120 "$log" | mask_secrets >"$out/plan.txt"
	comment "**The plan failed.** The last lines of the output are below." "" "$out/plan.txt"
	cat "$out/plan.txt" >&2
	exit 1
}

if ! "$here/tofu-init.sh" no-create >"$log" 2>&1; then
	fail_with_log
fi
state=$(tail -n 1 "$log")

# -lock=false: a plan only reads, so it never blocks or waits for a deploy.
if ! tofu -chdir="$here" plan -input=false -lock=false -no-color -out="$here/tfplan" >>"$log" 2>&1; then
	fail_with_log
fi
tofu -chdir="$here" show -no-color "$here/tfplan" | mask_secrets >"$out/plan.txt"

summary=$(grep -E '^(Plan:|No changes)' "$out/plan.txt" | head -1 || true)
[ -n "$summary" ] || summary="No changes."
note=""
if [ "$state" = "state: none" ]; then
	note="Nothing is deployed yet, so this lists everything the first deploy will create."
fi
comment "**$summary**" "$note" "$out/plan.txt"
{
	echo "### Cloud infrastructure plan"
	echo "$summary"
} >>"${GITHUB_STEP_SUMMARY:-/dev/null}"
echo "$summary"
