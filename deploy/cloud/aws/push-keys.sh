#!/bin/bash
# Carries the Apple push keys that turn the cloud service's push notifications on from the deploy
# workflow's secrets to the service host, through Systems Manager Parameter Store. They never reach
# the OpenTofu state, a log, a plan comment or a command line.
#
#   push-keys.sh store                 On the deploy runner (deploy.sh): GUILD_CLOUD_APNS_KEY,
#                                      GUILD_CLOUD_APNS_KEY_ID and GUILD_CLOUD_APNS_TEAM_ID from the
#                                      environment become SecureString parameters, and an empty one
#                                      deletes its parameter. With none set it calls nothing at all,
#                                      so a deploy without push needs no Parameter Store access.
#   push-keys.sh env-file <dir> <user> On the host (host-setup.sh): the key becomes <dir>/apns.p8,
#                                      which only <user> can read, and the service's environment
#                                      file <dir>/push.env, which only root can read, names it with
#                                      the key id and team id. systemd reads that file before it
#                                      starts the service as <user>.
#
# Needs aws and AWS_REGION; store also needs jq. The host reads the parameters with the
# AmazonSSMManagedInstanceCore policy its role already has, and the default aws/ssm key decrypts them.
set -euo pipefail

usage='usage: push-keys.sh store | env-file <dir> <user>'
names=(GUILD_CLOUD_APNS_KEY GUILD_CLOUD_APNS_KEY_ID GUILD_CLOUD_APNS_TEAM_ID)
prefix=/guild-cloud/apns/

fail() {
	echo "push-keys: $*" >&2
	exit 1
}

store() {
	local name given=0
	for name in "${names[@]}"; do
		if [ -n "${!name:-}" ]; then
			given=$((given + 1))
		fi
	done
	if [ "$given" -eq 0 ]; then
		echo "Push secrets not set, push stays off."
		return
	fi
	for name in "${names[@]}"; do
		if [ -n "${!name:-}" ]; then
			put "$name"
		else
			forget "$name"
		fi
	done
	if [ "$given" -eq "${#names[@]}" ]; then
		echo "Push notifications are on."
	else
		echo "Push notifications are off. Set all of the repository secrets ${names[*]} to turn them on."
	fi
}

# put stores the secret in the variable $1. Its value reaches aws through its standard input, never
# its command line.
put() {
	jq -n --arg name "$prefix$1" --arg var "$1" \
		'{Name: $name, Value: env[$var], Type: "SecureString", Overwrite: true}' |
		aws ssm put-parameter --region "$region" --cli-input-json file:///dev/stdin >/dev/null
}

# forget deletes the parameter of the secret $1. Credentials that may not delete it leave it as it
# was, with a warning: push is off anyway while a secret is missing.
forget() {
	local out
	if ! out=$(aws ssm delete-parameters --region "$region" --names "$prefix$1" 2>&1 >/dev/null); then
		case $out in
		*AccessDenied*) echo "push-keys: warning: not allowed to delete $prefix$1, so it stays: $out" >&2 ;;
		*) fail "deleting $prefix$1: $out" ;;
		esac
	fi
}

# parameter prints the stored value of the secret $1, or None.
parameter() {
	aws ssm get-parameters --region "$region" --with-decryption --names "$prefix$1" \
		--query 'Parameters[0].Value' --output text
}

env_file() {
	local dir=$1 user=$2 env key name value
	env=$(mktemp "$dir/push.env.XXXXXX")
	key=$(mktemp "$dir/apns.p8.XXXXXX")
	trap 'rm -f "$env" "$key"' EXIT
	value=$(parameter GUILD_CLOUD_APNS_KEY)
	if [ "$value" != None ]; then
		printf '%s\n' "$value" >"$key"
		echo "GUILD_CLOUD_APNS_KEY_FILE=$dir/apns.p8" >>"$env"
	fi
	for name in GUILD_CLOUD_APNS_KEY_ID GUILD_CLOUD_APNS_TEAM_ID; do
		value=$(parameter "$name")
		if [ "$value" = None ]; then
			continue
		fi
		case $value in
		*[!A-Za-z0-9]*) fail "the parameter $prefix$name is not only letters and digits" ;;
		esac
		echo "$name=$value" >>"$env"
	done
	# Everything is checked before anything is replaced.
	chmod 600 "$env" "$key"
	if [ -s "$key" ]; then
		chown "$user" "$key"
		mv -f "$key" "$dir/apns.p8"
	else
		rm -f "$key" "$dir/apns.p8"
	fi
	mv -f "$env" "$dir/push.env"
	trap - EXIT
}

region=${AWS_REGION:?set AWS_REGION}
case ${1:-} in
store) store ;;
env-file) env_file "${2:?$usage}" "${3:?$usage}" ;;
*) fail "$usage" ;;
esac
