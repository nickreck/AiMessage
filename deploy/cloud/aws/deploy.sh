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
# turn push notifications on; push-keys.sh carries them to the host.
set -euo pipefail

usage='usage: deploy.sh <commit sha> <guild-cloud binary>'
sha=${1:?$usage}
binary=${2:?$usage}
here=$(cd "$(dirname "$0")" && pwd)
region=${AWS_REGION:?set AWS_REGION}
summary=${GITHUB_STEP_SUMMARY:-/dev/stdout}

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

[[ $sha =~ ^([0-9a-f]{40}|[0-9a-f]{64})$ ]] || fail "not a full commit sha: $sha"
[ -f "$binary" ] || fail "no binary at $binary"
email=${GUILD_CLOUD_ALERT_EMAIL:-}
[ -n "$email" ] || fail "Set the repository variable GUILD_CLOUD_ALERT_EMAIL to the address the budget alarm should write to."

# The state lives in a private S3 bucket that tofu-init.sh creates on the first deploy.
"$here/tofu-init.sh" create
tofu_here() { tofu -chdir="$here" "$@"; }
output() { tofu_here output -raw "$1"; }

export TF_VAR_alert_email="$email"
export TF_VAR_region="$region"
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
healthy() { [ "$(curl -fsS --max-time 10 "$url/healthz" 2>/dev/null)" = ok ]; }
wait_until "$url/healthz to answer" 900 healthy

{
	echo "### Guild cloud deployed"
	echo
	echo "| | |"
	echo "| --- | --- |"
	echo "| URL | $url |"
	echo "| Commit | \`$sha\` |"
	echo
	shipped=$(sed -nE 's/^const DefaultCloudURL = "([^"]*)"$/\1/p' "$here/../../../internal/config/config.go")
	if [ "$shipped" = "$url" ]; then
		echo "Guild already ships this address, so nobody has to enter it."
	else
		echo "**Guild does not ship this address yet.** Set \`DefaultCloudURL\` in \`internal/config/config.go\` and \`GuildCloudURL\` in \`apps/ios/GuildMobile/Info.plist\` to \`$url\` (a test keeps the two equal), then release. Until then, enter it on each Mac (Settings, Cloud sync) and on the phone's sign-in screen."
	fi
} >>"$summary"
echo "Guild cloud release $sha answers at $url"
