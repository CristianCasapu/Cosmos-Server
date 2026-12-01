#!/bin/sh
# Run once at build (plan 58): what this image holds, for Cosmos to show
# what an update brings. Writes /usr/share/cosmos-openvpn/about.json:
#   {"openvpn":"2.6.23","alpine":"3.23.1","built":"2026-12-01T10:00:00Z",
#    "packages":{"openvpn":"2.6.23-r0","libssl3":"3.5.9-r0",...}}
set -eu
D=/usr/share/cosmos-openvpn
mkdir -p "$D"
ovpn=$(openvpn --version | sed -n '1s/^OpenVPN \([0-9][0-9.]*\).*/\1/p')
[ -n "$ovpn" ] || { echo "about.sh: no OpenVPN version" >&2; exit 1; }
alpine=$(cat /etc/alpine-release)
# apk info -v: name-version-rN; the name is all but the last two dash fields
pkgs=$(apk info -v 2>/dev/null | sort | awk '{
	n = split($0, f, "-"); if (n < 3) next
	name = f[1]; for (i = 2; i <= n - 2; i++) name = name "-" f[i]
	printf "%s\"%s\":\"%s-%s\"", (c++ ? "," : ""), name, f[n-1], f[n]
}')
printf '{"openvpn":"%s","alpine":"%s","built":"%s","packages":{%s}}\n' \
	"$ovpn" "$alpine" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$pkgs" > "$D/about.json"
# the OpenVPN ChangeLog sections the workflow fetched for this version
# (fork/openvpn/changes.txt); a local build has none
if [ -s /tmp/changes.txt ]; then
	head -c 262144 /tmp/changes.txt > "$D/changes.txt"
else
	echo "The OpenVPN changes are not known for this build." > "$D/changes.txt"
fi
cat "$D/about.json"
