#!/bin/bash
# Deploys the Guild cloud service to AWS: it creates or updates the CloudFormation stack, installs
# the binary built from one commit on the service host through Systems Manager, and checks /healthz
# through CloudFront. .github/workflows/cloud-deploy.yml runs it with AWS credentials and AWS_REGION
# in the environment; deploying an older commit the same way is the rollback.
#
#   deploy.sh <commit sha> <linux/arm64 guild-cloud binary>
#
# GUILD_CLOUD_ALERT_EMAIL is the address the budget alarm writes to. It is a repository variable and
# never part of the repository.
set -euo pipefail

usage='usage: deploy.sh <commit sha> <guild-cloud binary>'
sha=${1:?$usage}
binary=${2:?$usage}
here=$(cd "$(dirname "$0")" && pwd)
stack=guild-cloud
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

[[ $sha =~ ^[0-9a-f]{40}$ ]] || fail "not a full commit sha: $sha"
[ -f "$binary" ] || fail "no binary at $binary"
email=${GUILD_CLOUD_ALERT_EMAIL:-}
[ -n "$email" ] || fail "Set the repository variable GUILD_CLOUD_ALERT_EMAIL to the address the budget alarm should write to."

# stack_status prints the stack's status, or NONE when there is no stack yet. Any other error stops
# the deploy, so a failed lookup never passes for a missing stack.
stack_status() {
	local out
	if out=$(aws cloudformation describe-stacks --stack-name "$stack" --query 'Stacks[0].StackStatus' --output text 2>&1); then
		echo "$out"
	elif [[ $out == *"does not exist"* ]]; then
		echo NONE
	else
		fail "could not read the $stack stack: $out"
	fi
}

# deploy_stack <Key=Value...> creates or updates the stack. Parameters left out keep their values.
deploy_stack() {
	aws cloudformation deploy \
		--stack-name "$stack" \
		--template-file "$here/template.json" \
		--capabilities CAPABILITY_IAM \
		--no-fail-on-empty-changeset \
		--tags app=guild-cloud \
		--parameter-overrides "$@"
}

output() {
	aws cloudformation describe-stacks --stack-name "$stack" \
		--query "Stacks[0].Outputs[?OutputKey=='$1'].OutputValue" --output text
}

parameter() {
	aws cloudformation describe-stacks --stack-name "$stack" \
		--query "Stacks[0].Parameters[?ParameterKey=='$1'].ParameterValue" --output text
}

status=$(stack_status)
if [ "$status" = ROLLBACK_COMPLETE ]; then
	# A first create that failed leaves an empty stack that can only be deleted.
	echo "The first create of $stack failed earlier; deleting what is left of it."
	aws cloudformation delete-stack --stack-name "$stack"
	aws cloudformation wait stack-delete-complete --stack-name "$stack"
	status=NONE
fi

if [ "$status" = NONE ]; then
	# The machine image is chosen once, when the stack is created: a new image would replace both
	# instances. Later deploys keep it.
	image=$(aws ssm get-parameter --name /aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-arm64 \
		--query Parameter.Value --output text)
	echo "Creating the $stack stack in $region on $image."
	deploy_stack "AlertEmail=$email" "ImageId=$image"
else
	echo "Updating the $stack stack ($status)."
	deploy_stack "AlertEmail=$email"
fi

# The service accepts traffic only from the security group CloudFront creates for its VPC origin,
# which exists only once the stack has created the origin. Point the service's ingress rule at it.
vpc=$(output VpcId)
origin_group() {
	aws ec2 describe-security-groups \
		--filters "Name=vpc-id,Values=$vpc" "Name=group-name,Values=CloudFront-VPCOrigins-Service-SG*" \
		--query 'SecurityGroups[0].GroupId' --output text
}
found_origin_group() { [[ $(origin_group) == sg-* ]]; }
wait_until "CloudFront's VPC origin security group in $vpc" 600 found_origin_group
group=$(origin_group)
if [ "$(parameter CloudFrontOriginSecurityGroupId)" != "$group" ]; then
	echo "Letting CloudFront's VPC origin ($group) reach the service."
	deploy_stack "AlertEmail=$email" "CloudFrontOriginSecurityGroupId=$group"
fi

# Stage the release where the host can read it.
bucket=$(output DeployBucket)
prefix=releases/$sha
for file in "$binary" "$here/guild-cloud.service" "$here/host-setup.sh"; do
	aws s3 cp --only-show-errors "$file" "s3://$bucket/$prefix/$(basename "$file")"
done

instance=$(output InstanceId)
online() {
	[ "$(aws ssm describe-instance-information --filters "Key=InstanceIds,Values=$instance" \
		--query 'InstanceInformationList[0].PingStatus' --output text)" = Online ]
}
wait_until "$instance to reach Systems Manager" 900 online

# The host fetches the release and installs it with host-setup.sh.
parameters=$(jq -n --arg bucket "$bucket" --arg prefix "$prefix" --arg sha "$sha" \
	--arg volume "$(output DataVolumeId)" --arg region "$region" '{
	executionTimeout: ["900"],
	commands: [
		"set -eu",
		"dir=$(mktemp -d)",
		"trap '\''rm -rf \"$dir\"'\'' EXIT",
		"for f in guild-cloud guild-cloud.service host-setup.sh; do aws s3 cp --only-show-errors --region \($region) s3://\($bucket)/\($prefix)/$f \"$dir/$f\"; done",
		"bash \"$dir/host-setup.sh\" \"$dir\" \($sha) \($volume)"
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

url=$(output CloudFrontUrl)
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
	echo "Use $url as the cloud URL on each Mac (Settings, Cloud sync) and on the phone's sign-in screen."
} >>"$summary"
echo "Guild cloud release $sha answers at $url"
