#!/bin/bash
# Installs one release of the Guild cloud service on its Amazon Linux 2023 host. deploy.sh runs it
# through Systems Manager on every deploy, and running it again with the same release is harmless.
# It mounts the database volume, installs the binary and the systemd unit, restarts the service and
# checks /healthz. If the new release does not answer, it goes back to the previous one and fails.
#
#   host-setup.sh <folder holding guild-cloud, guild-cloud.service and push-keys.sh> <commit sha> <data volume id> <region>
set -euo pipefail

usage='usage: host-setup.sh <folder> <commit sha> <data volume id> <region>'
src=${1:?$usage}
sha=${2:?$usage}
volume=${3:?$usage}
region=${4:?$usage}

user=guild-cloud
data=/var/lib/guild-cloud
home=/opt/guild-cloud
health=http://127.0.0.1:8080/healthz

fail() {
	echo "host-setup: $*" >&2
	exit 1
}

[[ $sha =~ ^([0-9a-f]{40}|[0-9a-f]{64})$ ]] || fail "not a full commit sha: $sha"
[[ $volume =~ ^vol-[0-9a-f]+$ ]] || fail "not a volume id: $volume"
[[ $region =~ ^[a-z]{2}(-[a-z]+)+-[0-9]+$ ]] || fail "not a region: $region"

# The service runs as its own system user, with no login shell.
id -u "$user" >/dev/null 2>&1 || useradd --system --no-create-home --home-dir "$data" --shell /sbin/nologin "$user"

# The database lives on its own EBS volume, which Nitro instances show as an NVMe disk named after
# the volume id. OpenTofu may attach it a little after the instance starts.
disk=/dev/disk/by-id/nvme-Amazon_Elastic_Block_Store_${volume/-/}
for _ in $(seq 60); do
	[ -e "$disk" ] && break
	sleep 5
done
[ -e "$disk" ] || fail "the data volume $volume is not attached"
if [ -z "$(blkid -o value -s TYPE "$disk" || true)" ]; then
	# Without -f, mkfs.xfs refuses a disk that already holds a filesystem, so this never wipes data.
	mkfs.xfs -L guild-cloud "$disk"
fi
uuid=$(blkid -o value -s UUID "$disk")
mkdir -p "$data"
grep -q "^UUID=$uuid " /etc/fstab || echo "UUID=$uuid $data xfs defaults,noatime,nofail 0 2" >>/etc/fstab
mountpoint -q "$data" || mount "$data"
chown "$user:$user" "$data"
chmod 700 "$data"

# Each release keeps its own folder; "current" points at the one that runs.
release=$home/releases/$sha
previous=$(readlink "$home/current" || true)
install -d -m 755 "$release"
install -m 755 "$src/guild-cloud" "$release/guild-cloud"
touch "$release"

point_at() {
	ln -sfn "$1" "$home/current.new"
	mv -Tf "$home/current.new" "$home/current"
}

# The service's environment holds the push notification keys, when the deploy has them. They are
# written before the release goes live, so a failure here leaves the running release as it was.
install -d -m 750 -o root -g "$user" /etc/guild-cloud
AWS_REGION=$region bash "$src/push-keys.sh" env-file /etc/guild-cloud "$user"

point_at "$release"
install -m 644 "$src/guild-cloud.service" /etc/systemd/system/guild-cloud.service
systemctl daemon-reload
systemctl enable guild-cloud
systemctl restart guild-cloud

healthy() {
	for _ in $(seq 30); do
		[ "$(curl -fsS --max-time 2 "$health" 2>/dev/null)" = ok ] && return 0
		sleep 1
	done
	return 1
}

if ! healthy; then
	journalctl -u guild-cloud -n 50 --no-pager >&2 || true
	if [ -n "$previous" ] && [ "$previous" != "$release" ]; then
		echo "host-setup: going back to $previous" >&2
		point_at "$previous"
		systemctl restart guild-cloud
	fi
	fail "release $sha did not answer on $health"
fi

# Keep the five newest releases. The running one was touched above, so it is the newest.
# shellcheck disable=SC2012 # release folders are named after commit shas
ls -1dt "$home"/releases/* | tail -n +6 | xargs -r rm -rf --
echo "host-setup: release $sha is running"
