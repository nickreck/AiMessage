#!/bin/bash
# Carries the Apple push keys that turn the cloud service's push notifications on from the deploy
# workflow's secrets to the service host, through Systems Manager Parameter Store. They never reach
# the OpenTofu state, a log, a plan comment or a command line.
#
#   push-keys.sh store            On the deploy runner (deploy.sh): GUILD_CLOUD_APNS_KEY,
#                                 GUILD_CLOUD_APNS_KEY_ID and GUILD_CLOUD_APNS_TEAM_ID from the
#                                 environment become SecureString parameters. An empty one deletes its
#                                 parameter, which turns push off.
#   push-keys.sh env-file <path>  On the host (host-setup.sh): the parameters become the service's
#                                 environment file, readable by root only. systemd reads it before it
#                                 starts the service as its own user.
#
# Needs aws and AWS_REGION; store also needs jq. The host reads the parameters with the
# AmazonSSMManagedInstanceCore policy its role already has, and the default aws/ssm key decrypts them.
set -euo pipefail

usage='usage: push-keys.sh store | env-file <path>'
names=(GUILD_CLOUD_APNS_KEY GUILD_CLOUD_APNS_KEY_ID GUILD_CLOUD_APNS_TEAM_ID)
prefix=/guild-cloud/apns/

fail() {
	echo "push-keys: $*" >&2
	exit 1
}

store() {
	local name given=0
	for name in "${names[@]}"; do
		if [ -z "${!name:-}" ]; then
			aws ssm delete-parameters --region "$region" --names "$prefix$name" >/dev/null
			continue
		fi
		# The value reaches aws through its standard input, never its command line.
		jq -n --arg name "$prefix$name" --arg var "$name" \
			'{Name: $name, Value: env[$var], Type: "SecureString", Overwrite: true}' |
			aws ssm put-parameter --region "$region" --cli-input-json file:///dev/stdin >/dev/null
		given=$((given + 1))
	done
	if [ "$given" -eq "${#names[@]}" ]; then
		echo "Push notifications are on."
	else
		echo "Push notifications are off. Set the repository secrets ${names[*]} to turn them on."
	fi
}

env_file() {
	local path=$1 tmp name value
	tmp=$(mktemp "$path.XXXXXX")
	trap 'rm -f "$tmp"' EXIT
	for name in "${names[@]}"; do
		value=$(aws ssm get-parameters --region "$region" --with-decryption --names "$prefix$name" \
			--query 'Parameters[0].Value' --output text)
		if [ "$value" = None ]; then
			continue
		fi
		# systemd keeps a single-quoted value as it is, the key's line breaks included.
		case $value in
		*"'"* | *\\*) fail "the parameter $prefix$name holds a quote or a backslash" ;;
		esac
		printf "%s='%s'\n" "$name" "$value" >>"$tmp"
	done
	chmod 600 "$tmp"
	mv -f "$tmp" "$path"
	trap - EXIT
}

region=${AWS_REGION:?set AWS_REGION}
case ${1:-} in
store) store ;;
env-file) env_file "${2:?$usage}" ;;
*) fail "$usage" ;;
esac
