#!/bin/bash
# Makes this Amazon Linux 2023 instance the NAT for the Guild cloud stack's private subnet, so the
# service host can reach GitHub, Systems Manager and S3 without a public address. It runs once, as
# the NAT instance's user data; template.json carries a copy that template_test.go keeps in step.
set -euo pipefail

dnf install -y iptables-services
systemctl enable --now iptables

echo 'net.ipv4.ip_forward = 1' > /etc/sysctl.d/90-guild-nat.conf
sysctl -p /etc/sysctl.d/90-guild-nat.conf

# Masquerade on the interface that holds the default route, and forward everything the
# security group lets in (only the private subnet).
nic=$(ip -o route show default | awk '{print $5; exit}')
iptables -t nat -A POSTROUTING -o "$nic" -j MASQUERADE
iptables -F FORWARD
service iptables save
