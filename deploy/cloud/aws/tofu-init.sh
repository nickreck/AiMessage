#!/bin/bash
# Points OpenTofu at the Guild cloud's state and initializes it. deploy.sh (apply) and plan.sh (pull
# request plans) both run it, so they read the same state. The state lives in a private, versioned S3
# bucket named after the account and region. The account id is looked up here and never stored.
#
#   tofu-init.sh create      creates the state bucket when it is missing (deploys)
#   tofu-init.sh no-create   never writes to AWS: with no bucket yet it plans against empty local
#                            state instead, and prints "state: none" (pull request plans)
#
# AWS credentials and AWS_REGION are in the environment. It prints "state: bucket" or "state: none"
# as its last line, which plan.sh uses to say what the plan is measured against.
set -euo pipefail

mode=${1:?usage: tofu-init.sh create|no-create}
[[ $mode == create || $mode == no-create ]] || {
	echo "usage: tofu-init.sh create|no-create" >&2
	exit 2
}
here=$(cd "$(dirname "$0")" && pwd)
region=${AWS_REGION:?set AWS_REGION}

account=$(aws sts get-caller-identity --query Account --output text)
# The account id is not secret, but nothing needs it in a public job log or comment.
echo "::add-mask::$account"
state_bucket=guild-cloud-tfstate-$account-$region

# The files this script may leave in the folder; both are ignored by git.
override=$here/backend_override.tf
rm -f "$override"

if out=$(aws s3api head-bucket --bucket "$state_bucket" 2>&1); then
	have_bucket=true
elif [[ $out == *"404"* || $out == *"Not Found"* ]]; then
	have_bucket=false
else
	echo "::error::could not check the state bucket: $out" >&2
	exit 1
fi

if [ "$have_bucket" = false ] && [ "$mode" = create ]; then
	echo "Creating the state bucket."
	aws s3api create-bucket --bucket "$state_bucket" --region "$region" \
		--create-bucket-configuration "LocationConstraint=$region" >/dev/null
	aws s3api put-bucket-versioning --bucket "$state_bucket" --versioning-configuration Status=Enabled
	aws s3api put-bucket-encryption --bucket "$state_bucket" \
		--server-side-encryption-configuration '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}'
	aws s3api put-public-access-block --bucket "$state_bucket" \
		--public-access-block-configuration BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
	have_bucket=true
fi

if [ "$have_bucket" = true ]; then
	tofu -chdir="$here" init -input=false -reconfigure \
		-backend-config="bucket=$state_bucket" -backend-config="region=$region"
	echo "state: bucket"
else
	# Nothing has been deployed yet, so a plan shows everything the first deploy will create.
	printf 'terraform {\n  backend "local" {\n    path = "%s/local.tfstate"\n  }\n}\n' "${TMPDIR:-/tmp}" >"$override"
	tofu -chdir="$here" init -input=false -reconfigure
	echo "state: none"
fi
