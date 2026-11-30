#!/bin/sh
# End-to-end test of the VPN (plan 56): builds fork/openvpn as a local image,
# then runs src/openvpn's TestEndToEnd (build tag openvpne2e) in a golang
# container with the Docker socket. It makes containers and networks named
# ovpne2e-* and a work folder under /storage/dev/.cache, all removed at the
# end. It publishes one random UDP port (40000-59999) on the host while it
# runs. Needs root (the Docker socket) and /dev/net/tun.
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
trap 'docker rm -f $(docker ps -aq --filter name=ovpne2e-) >/dev/null 2>&1 || true; docker network rm ovpne2e-home ovpne2e-out ovpne2e-wan >/dev/null 2>&1 || true; [ -n "$OWN" ] && docker rmi -f "$TAG" >/dev/null 2>&1; rm -rf "$DIR"' EXIT
[ -n "$OWN" ] && docker build -q -t "$TAG" "$W/fork/openvpn" >/dev/null
docker run --rm -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOFLAGS=-buildvcs=false \
	-e COSMOS_OVPN_E2E_DIR="$DIR" -e COSMOS_OVPN_E2E_IMAGE="$TAG" \
	-v /var/run/docker.sock:/var/run/docker.sock -v "$DIR":"$DIR" \
	-v "$W":/src:ro -v "$CACHE/go-mod":/go/pkg/mod -w /src golang:1.27 \
	go test -tags openvpne2e -run TestEndToEnd -count=1 -v -timeout 15m ./src/openvpn/
