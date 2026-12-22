#!/bin/bash
# Makes this Amazon Linux 2023 instance the NAT for the Guild cloud stack's private subnet, so the
# service host can reach GitHub, Systems Manager and S3 without a public address. It runs once, as
# the NAT instance's user data, and instances.tf replaces the NAT when this file changes.
set -euo pipefail

# Amazon Linux may be running its own dnf at boot, so a failed install is tried again.
for attempt in 1 2 3 4 5; do
	dnf install -y --setopt=install_weak_deps=False iptables-services && break
	[ "$attempt" = 5 ] && exit 1
	sleep 15
done
systemctl enable --now iptables

echo 'net.ipv4.ip_forward = 1' > /etc/sysctl.d/90-guild-nat.conf
sysctl -p /etc/sysctl.d/90-guild-nat.conf

# Masquerade on the interface that holds the default route, and forward everything the
# security group lets in (only the private subnet).
nic=$(ip -o route show default | awk '{print $5; exit}')
iptables -t nat -A POSTROUTING -o "$nic" -j MASQUERADE
iptables -F FORWARD
service iptables save
