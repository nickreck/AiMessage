#!/bin/bash
# Prints the id of the Cloudflare zone that holds a domain, so the owner need not copy it into the
# repository variable GUILD_CLOUD_CLOUDFLARE_ZONE_ID. deploy.sh and plan.sh run it when that
# variable is empty. It asks Cloudflare for the domain itself, then for each parent name
# (api.guild.com, then guild.com), and prints the first zone found.
#
#   cloudflare-zone.sh <domain>
#
# Needs curl, jq and CLOUDFLARE_API_TOKEN. The token is passed to curl on its standard input, never
# as an argument. CLOUDFLARE_API_URL overrides the API's address.
set -euo pipefail

domain=${1:?usage: cloudflare-zone.sh <domain>}
token=${CLOUDFLARE_API_TOKEN:?set CLOUDFLARE_API_TOKEN}
api=${CLOUDFLARE_API_URL:-https://api.cloudflare.com/client/v4}

name=$domain
while [[ $name == *.* ]]; do
	if answer=$(printf 'Authorization: Bearer %s\n' "$token" |
		curl -fsS --max-time 30 -H @- "$api/zones?name=$name&status=active"); then
		id=$(jq -r '.result[0].id // empty' <<<"$answer")
		if [[ $id =~ ^[0-9a-f]{32}$ ]]; then
			echo "$id"
			exit 0
		fi
	else
		echo "Cloudflare refused the zone lookup for $name: check that CLOUDFLARE_API_TOKEN is valid." >&2
		exit 1
	fi
	name=${name#*.}
done
echo "No Cloudflare zone the token can see holds $domain. Give CLOUDFLARE_API_TOKEN access to the domain's zone, or set the repository variable GUILD_CLOUD_CLOUDFLARE_ZONE_ID to its zone id." >&2
exit 1
