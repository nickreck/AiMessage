#!/bin/bash
# Deploys the Guild cloud service to AWS: it applies the OpenTofu configuration beside it, installs
# the binary built from one commit on the service host through Systems Manager, and checks /healthz
# through CloudFront. .github/workflows/cloud-deploy.yml runs it with AWS credentials and AWS_REGION
# in the environment; deploying an older commit the same way is the rollback.
#
#   deploy.sh <commit sha> <linux/arm64 guild-cloud binary>
#
# Needs tofu, aws, jq and curl. GUILD_CLOUD_ALERT_EMAIL is the address the budget alarm writes to. It is a repository variable and
# never part of the repository. GUILD_CLOUD_APNS_KEY, GUILD_CLOUD_APNS_KEY_ID and GUILD_CLOUD_APNS_TEAM_ID, repository secrets,
# turn push notifications on; push-keys.sh carries them to the host. GUILD_CLOUD_DOMAIN, an optional
# repository variable, is a host name such as api.example.com to serve the service at. With it, the
# secret CLOUDFLARE_API_TOKEN is required: the apply keeps the domain's records in Cloudflare and
# waits for ACM to issue its certificate. The optional variable GUILD_CLOUD_CLOUDFLARE_ZONE_ID names
# the domain's zone; when it is empty, cloudflare-zone.sh looks the zone up with the token.
set -euo pipefail

fail() {
	echo "::error::$*" >&2
	exit 1
}

# wait_until <what> <seconds> <command...> runs the command every 10 seconds until it succeeds.
wait_until() {
	local what=$1 deadline=$((SECONDS + $2))
	shift 2
	until "$@"; do
		((SECONDS < deadline)) || fail "timed out waiting for $what"
		sleep 10
	done
}

# answers <url> succeeds when <url>/healthz answers ok.
answers() { [ "$(curl -fsS --max-time 10 "$1/healthz" 2>/dev/null)" = ok ]; }

# domain_summary <domain> prints the job summary's section on the custom domain, or nothing when
# there is none. It never fails the deploy: new DNS records can take a few minutes to spread.
domain_summary() {
	local domain=$1
	[ -n "$domain" ] || return 0
	echo
	echo "### Custom domain"
	echo
	if answers "https://$domain"; then
		echo "\`https://$domain\` answers."
		return 0
	fi
	echo "**\`https://$domain\` does not answer yet.** DNS can take a few minutes to spread. Its record is managed by OpenTofu in Cloudflare, so do not change it there."
}

# Sourced by the tests, which only want the functions.
if [[ ${BASH_SOURCE[0]} != "$0" ]]; then
	return 0
fi

usage='usage: deploy.sh <commit sha> <guild-cloud binary>'
sha=${1:?$usage}
binary=${2:?$usage}
here=$(cd "$(dirname "$0")" && pwd)
region=${AWS_REGION:?set AWS_REGION}
summary=${GITHUB_STEP_SUMMARY:-/dev/stdout}

[[ $sha =~ ^([0-9a-f]{40}|[0-9a-f]{64})$ ]] || fail "not a full commit sha: $sha"
[ -f "$binary" ] || fail "no binary at $binary"
email=${GUILD_CLOUD_ALERT_EMAIL:-}
[ -n "$email" ] || fail "Set the repository variable GUILD_CLOUD_ALERT_EMAIL to the address the budget alarm should write to."
if [ -n "${GUILD_CLOUD_DOMAIN:-}" ] && [ -z "${CLOUDFLARE_API_TOKEN:-}" ]; then
	fail "Set the repository secret CLOUDFLARE_API_TOKEN: OpenTofu needs it to keep the records of GUILD_CLOUD_DOMAIN in Cloudflare."
fi
zone_id=${GUILD_CLOUD_CLOUDFLARE_ZONE_ID:-}
if [ -n "${GUILD_CLOUD_DOMAIN:-}" ] && [ -z "$zone_id" ]; then
	zone_id=$("$here/cloudflare-zone.sh" "$GUILD_CLOUD_DOMAIN") || fail "Could not find the Cloudflare zone of $GUILD_CLOUD_DOMAIN (see above)."
	echo "Found the Cloudflare zone of $GUILD_CLOUD_DOMAIN: $zone_id."
fi

# The state lives in a private S3 bucket that tofu-init.sh creates on the first deploy.
"$here/tofu-init.sh" create
tofu_here() { tofu -chdir="$here" "$@"; }
output() { tofu_here output -raw "$1"; }

export TF_VAR_alert_email="$email"
export TF_VAR_region="$region"
export TF_VAR_domain="${GUILD_CLOUD_DOMAIN:-}"
export TF_VAR_cloudflare_zone_id="$zone_id"
echo "Applying the OpenTofu configuration in $region."
tofu_here apply -input=false -auto-approve
"$here/push-keys.sh" store

# Stage the release where the host can read it.
bucket=$(output deploy_bucket)
prefix=releases/$sha
for file in "$binary" "$here/guild-cloud.service" "$here/host-setup.sh" "$here/push-keys.sh"; do
	aws s3 cp --only-show-errors "$file" "s3://$bucket/$prefix/$(basename "$file")"
done

instance=$(output instance_id)
online() {
	[ "$(aws ssm describe-instance-information --filters "Key=InstanceIds,Values=$instance" \
		--query 'InstanceInformationList[0].PingStatus' --output text)" = Online ]
}
wait_until "$instance to reach Systems Manager" 900 online

# The host fetches the release and installs it with host-setup.sh.
parameters=$(jq -n --arg bucket "$bucket" --arg prefix "$prefix" --arg sha "$sha" \
	--arg volume "$(output data_volume_id)" --arg region "$region" '{
	executionTimeout: ["900"],
	commands: [
		"set -eu",
		"dir=$(mktemp -d)",
		"trap '\''rm -rf \"$dir\"'\'' EXIT",
		"for f in guild-cloud guild-cloud.service host-setup.sh push-keys.sh; do aws s3 cp --only-show-errors --region \($region) s3://\($bucket)/\($prefix)/$f \"$dir/$f\"; done",
		"bash \"$dir/host-setup.sh\" \"$dir\" \($sha) \($volume) \($region)"
	]}')
command=$(aws ssm send-command --instance-ids "$instance" --document-name AWS-RunShellScript \
	--comment "guild-cloud ${sha:0:12}" --parameters "$parameters" \
	--query Command.CommandId --output text)

invocation() {
	aws ssm get-command-invocation --command-id "$command" --instance-id "$instance" \
		--query "$1" --output text 2>/dev/null
}
finished() {
	case $(invocation Status) in
	Success | Failed | Cancelled | TimedOut) return 0 ;;
	*) return 1 ;;
	esac
}
wait_until "the install on $instance" 1200 finished
echo "--- host output"
invocation StandardOutputContent
invocation StandardErrorContent >&2
result=$(invocation Status)
[ "$result" = Success ] || fail "installing release $sha on $instance ended with $result"

url=$(output cloudfront_url)
wait_until "$url/healthz to answer" 900 answers "$url"
public=$(output public_url)

{
	echo "### Guild cloud deployed"
	echo
	echo "| | |"
	echo "| --- | --- |"
	echo "| URL | $url |"
	echo "| Commit | \`$sha\` |"
	echo
	shipped=$(sed -nE 's/^const DefaultCloudURL = "([^"]*)"$/\1/p' "$here/../../../internal/config/config.go")
	if [ "$shipped" = "$public" ]; then
		echo "Guild already ships this address, so nobody has to enter it."
	else
		echo "**Guild does not ship this address yet.** Set \`DefaultCloudURL\` in \`internal/config/config.go\` and \`CloudDefaults.address\` in \`apps/mac/Sources/AgentKit/CloudDefaults.swift\` to \`$public\` (a test keeps the two equal), and \`GuildCloudURL\` in \`apps/ios/GuildMobile/Info.plist\` until the iPhone app reads CloudDefaults, then release. Until then, enter it on each Mac (Settings, Cloud sync) and on the phone's sign-in screen."
	fi
	domain_summary "$(output domain)"
} >>"$summary"
echo "Guild cloud release $sha answers at $url"
