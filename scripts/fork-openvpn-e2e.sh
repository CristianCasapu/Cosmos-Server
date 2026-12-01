#!/bin/sh
# End-to-end test of the VPN (plan 56): builds fork/openvpn as a local image,
# then runs src/openvpn's TestEndToEnd (build tag openvpne2e) in a golang
# container with the Docker socket. It makes containers and networks named
# ovpne2e-* and a work folder under /storage/dev/.cache, all removed at the
# end. It publishes two random UDP ports (40000-60000) on the host while it
# runs. Needs root (the Docker socket) and /dev/net/tun.
# COSMOS_OVPN_E2E_OLD: the older clients' images (made here).
set -eu
W=$(cd "$(dirname "$0")/.." && pwd)
CACHE=${CACHE:-/storage/dev/.cache}  # on a runner: CACHE=$RUNNER_TEMP
# IMAGE=<ref>: test that image (already built or pulled) instead of building one
DIR=$CACHE/ovpne2e-$$
mkdir -p "$DIR" "$CACHE/go-mod"
if [ -n "${IMAGE:-}" ]; then
	TAG=$IMAGE
	OWN=
else
	TAG=cosmos-openvpn:e2e-$$
	OWN=1
fi
# Older OpenVPN clients for the compatibility server (plan 57), as on
# routers' stock firmware: 2.3.18 (Alpine 3.4, amd64 only) and 2.4.4
# (Alpine 3.6), by digest; packages from Alpine's archived branches.
# Two images made from the one under test for the update test (plan 58):
# NEXT says it is OpenVPN 2.6.99 with one more package and a ChangeLog
# section of its own; BROKEN answers --about but its server never starts.
NEXT=ovpne2e-next:$$
BROKEN=ovpne2e-broken:$$
OLD23=ovpne2e-old23:$$
OLD24=ovpne2e-old24:$$
OLD=
trap 'docker rm -f $(docker ps -aq --filter name=ovpne2e-) >/dev/null 2>&1 || true; docker network rm ovpne2e-home ovpne2e-out ovpne2e-wan >/dev/null 2>&1 || true; [ -n "$OWN" ] && docker rmi -f "$TAG" >/dev/null 2>&1; docker rmi -f "$OLD23" "$OLD24" "$NEXT" "$BROKEN" >/dev/null 2>&1; rm -rf "$DIR"' EXIT
[ -n "$OWN" ] && docker build -q -t "$TAG" "$W/fork/openvpn" >/dev/null
mkdir -p "$DIR/next" "$DIR/broken"
cat > "$DIR/next/Dockerfile" <<'EOF2'
ARG BASE
FROM ${BASE}
RUN A=/usr/share/cosmos-openvpn \
 && sed -i -e 's/"openvpn":"[0-9.]*"/"openvpn":"2.6.99"/' -e 's/"packages":{/"packages":{"e2e-extra":"1.0-r0",/' "$A/about.json" \
 && { printf '2099.01.01 -- Version 2.6.99\n\nE2E (1):\n      a change only the test makes\n\n\n'; cat "$A/changes.txt"; } > /tmp/c \
 && mv /tmp/c "$A/changes.txt"
EOF2
cat > "$DIR/broken/entrypoint" <<'EOF2'
#!/bin/sh
# the modes Cosmos asks (--about, --changes, ...) answer; the server never starts
case "${1:-}" in --*) exec /usr/local/bin/cosmos-openvpn.real "$@" ;; esac
echo "broken on purpose" >&2
exit 1
EOF2
cat > "$DIR/broken/Dockerfile" <<'EOF2'
ARG BASE
FROM ${BASE}
RUN mv /usr/local/bin/cosmos-openvpn /usr/local/bin/cosmos-openvpn.real
COPY entrypoint /usr/local/bin/cosmos-openvpn
RUN chmod 0755 /usr/local/bin/cosmos-openvpn
EOF2
docker build -q --build-arg BASE="$TAG" -t "$NEXT" "$DIR/next" >/dev/null
docker build -q --build-arg BASE="$NEXT" -t "$BROKEN" "$DIR/broken" >/dev/null
docker run --rm "$NEXT" --about | grep -q '"openvpn":"2.6.99"'
docker run --rm "$BROKEN" --about | grep -q '"e2e-extra"'
oldclient() { # tag base
	printf 'FROM %s\nRUN apk add --no-cache openvpn && openvpn --version | head -n 1\n' "$2" |
		docker build -q -t "$1" - >/dev/null
}
if [ "$(uname -m)" = x86_64 ]; then
	oldclient "$OLD23" alpine:3.4@sha256:b733d4a32c4da6a00a84df2ca32791bb03df95400243648d8c539e7b4cce329c
	OLD=$OLD23
fi
oldclient "$OLD24" alpine:3.6@sha256:66790a2b79e1ea3e1dabac43990c54aca5d1ddf268d9a5a0285e4167c8b24475
OLD="$OLD $OLD24"
docker run --rm -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOFLAGS=-buildvcs=false \
	-e COSMOS_OVPN_E2E_DIR="$DIR" -e COSMOS_OVPN_E2E_IMAGE="$TAG" -e COSMOS_OVPN_E2E_OLD="$OLD" -e COSMOS_OVPN_E2E_NEXT="$NEXT" -e COSMOS_OVPN_E2E_BROKEN="$BROKEN" \
	-v /var/run/docker.sock:/var/run/docker.sock -v "$DIR":"$DIR" \
	-v "$W":/src:ro -v "$CACHE/go-mod":/go/pkg/mod -w /src golang:1.27 \
	go test -tags openvpne2e -run TestEndToEnd -count=1 -v -timeout 15m ./src/openvpn/
