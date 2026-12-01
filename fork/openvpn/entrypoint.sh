#!/bin/sh
# Entry point of the cosmos-openvpn image (plan 56). Cosmos writes everything in
# /etc/openvpn/cosmos (read-only here):
#   server.conf      OpenVPN's configuration (it names the keys beside it)
#   server-compat.conf  the compatibility server's, only while Cosmos has a
#                    device with OpenVPN 2.3/2.4 (plan 57)
#   firewall.rules   iptables-restore input: the NAT and what each client may reach
# The image adds nothing of its own: no file in that folder means no start.
set -eu
C=/etc/openvpn/cosmos

if [ "${1:-}" = "--genkey-server" ] || [ "${1:-}" = "--genkey-client" ]; then
	# One-shot use by Cosmos to make tls-crypt-v2 keys (OpenVPN's own format).
	# Output on stdout only; nothing is written in the container.
	t=$(mktemp -d)
	trap 'rm -rf "$t"' EXIT
	if [ "$1" = "--genkey-server" ]; then
		openvpn --genkey tls-crypt-v2-server "$t/k" >/dev/null
	else
		# the server key comes on stdin
		umask 077
		cat > "$t/s"
		openvpn --tls-crypt-v2 "$t/s" --genkey tls-crypt-v2-client "$t/k" >/dev/null
	fi
	cat "$t/k"
	exit 0
fi

if [ "${1:-}" = "--firewall" ]; then
	# Cosmos runs this (docker exec) after a change of the clients: the
	# rules are replaced at once, the connections stay.
	[ -f "$C/firewall.rules" ] || { echo "cosmos-openvpn: no $C/firewall.rules" >&2; exit 64; }
	exec iptables-restore < "$C/firewall.rules"
fi

if [ "${1:-}" = "--version" ]; then
	exec openvpn --version
fi

# what the image holds and the OpenVPN changes (plan 58), for Cosmos
if [ "${1:-}" = "--about" ]; then
	exec cat /usr/share/cosmos-openvpn/about.json
fi
if [ "${1:-}" = "--changes" ]; then
	exec cat /usr/share/cosmos-openvpn/changes.txt
fi

[ -f "$C/server.conf" ] || { echo "cosmos-openvpn: no $C/server.conf, Cosmos has not configured this server" >&2; exit 64; }
[ -c /dev/net/tun ] || { echo "cosmos-openvpn: /dev/net/tun is missing (the container needs the device)" >&2; exit 65; }

if [ -f "$C/firewall.rules" ]; then
	iptables-restore < "$C/firewall.rules"
fi
# no IPv6 through the tunnel (plan 56, not here)
ip6tables -P FORWARD DROP 2>/dev/null || true

mkdir -p /run/openvpn-mgmt
if [ ! -f "$C/server-compat.conf" ]; then
	exec openvpn --config "$C/server.conf"
fi

# The compatibility server (plan 57) beside the modern one, for devices with
# OpenVPN 2.3/2.4. Both run as children of this shell: a stop reaches both,
# and when one ends the other is stopped too, so the container ends and its
# restart policy starts the pair again.
openvpn --config "$C/server.conf" &
main=$!
openvpn --config "$C/server-compat.conf" &
compat=$!
trap 'kill -TERM "$main" "$compat" 2>/dev/null' TERM INT
while kill -0 "$main" 2>/dev/null && kill -0 "$compat" 2>/dev/null; do
	sleep 1
done
kill -TERM "$main" "$compat" 2>/dev/null || true
wait
echo "cosmos-openvpn: a server ended, stopping both" >&2
exit 1
