#!/bin/sh
# Fork addition (plan 60): the URL form with an app on the server's own
# network (Docker's "host" network), end to end. Sets up a docker:29-dind of
# its own on an --internal network (no way out), runs the test Cosmos inside
# it outside Docker (as on a bare-metal server, HTTPS 2053, self-signed), and
# one app there with --network host: busybox's httpd on 8765, its image
# declaring 8765 and 8899. Then scripts/fork-ui-check-host-network.mjs drives
# the panel in headless Chromium, Firefox and WebKit at 1366x900 and 390x844,
# and each URL it made is opened through Cosmos. Never the owner's server,
# Docker or network.
#
#   BIN=<cosmos built with CGO_ENABLED=0> STATIC=<built ./static> sh scripts/fork-ui-check-host-network.sh up
#   sh scripts/fork-ui-check-host-network.sh check     (ENGINES, SIZES)
#   sh scripts/fork-ui-check-host-network.sh clean
# Options: PREFIX=fork-hostnet, SCRATCH=/storage/dev/.cache/$PREFIX,
# SUBNET=172.31.66 (the server is .10), PLAYWRIGHT=1.65.1.
# Needs on the host: busybox:1.36 and the Playwright image (pulled if missing).
set -eu
here=$(cd "$(dirname "$0")" && pwd)
PREFIX=${PREFIX:-fork-hostnet}
SCRATCH=${SCRATCH:-/storage/dev/.cache/$PREFIX}
SUBNET=${SUBNET:-172.31.66}
PLAYWRIGHT=${PLAYWRIGHT:-1.65.1}
PW_IMAGE="mcr.microsoft.com/playwright:v$PLAYWRIGHT-noble"
D="$PREFIX-dind"
NET="$PREFIX-net"
IP="$SUBNET.10"

clean() {
  docker rm -f -v "$D" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  # the Docker in Docker's files are root's: removed from a container
  [ -d "$SCRATCH" ] && docker run --rm -v "$(dirname "$SCRATCH"):/w" busybox:1.36 rm -rf "/w/$(basename "$SCRATCH")" || true
}

up() {
  BIN=${BIN:-$here/../build/cosmos}
  STATIC=${STATIC:-$here/../static}
  test -x "$BIN" || { echo "no cosmos binary at $BIN (BIN=...)"; exit 2; }
  test -f "$STATIC/index.html" || { echo "no built panel at $STATIC (STATIC=...)"; exit 2; }
  docker image inspect busybox:1.36 >/dev/null 2>&1 || docker pull -q busybox:1.36 >/dev/null
  mkdir -p "$SCRATCH/dind" "$SCRATCH/app"
  docker network create --internal --subnet "$SUBNET.0/24" "$NET" >/dev/null
  docker run -d --name "$D" --privileged -e DOCKER_TLS_CERTDIR= --network "$NET" --ip "$IP" \
    -v "$SCRATCH/dind:/var/lib/docker" docker:29-dind >/dev/null
  for _ in $(seq 1 60); do docker exec "$D" docker info >/dev/null 2>&1 && break; sleep 1; done
  docker save busybox:1.36 | docker exec -i "$D" docker load -q >/dev/null
  printf 'FROM busybox:1.36\nEXPOSE 8765 8899\nRUN mkdir /www && echo hostnet-app-ok > /www/index.html\nCMD ["httpd", "-f", "-p", "8765", "-h", "/www"]\n' > "$SCRATCH/app/Dockerfile"
  docker cp "$SCRATCH/app/Dockerfile" "$D:/Dockerfile.app"
  docker exec "$D" sh -c 'mkdir -p /appctx && mv /Dockerfile.app /appctx/Dockerfile && docker build -q -t localtest/hostnet:1 /appctx >/dev/null && docker run -d --name hn-app --network host localtest/hostnet:1 >/dev/null'
  docker exec "$D" sh -c 'mkdir -p /cosmos/config /cosmos/static'
  docker cp "$BIN" "$D:/cosmos/cosmos"
  docker cp "$STATIC/." "$D:/cosmos/static/"
  docker exec "$D" sh -c 'echo "{\"version\":\"test\"}" > /cosmos/meta.json'
  docker exec -d "$D" sh -c 'cd /cosmos && while [ ! -e /cosmos/stop ]; do COSMOS_CONFIG_FOLDER=/cosmos/config/ COSMOS_HTTP_PORT=2052 COSMOS_HTTPS_PORT=2053 ./cosmos >> /cosmos/log 2>&1; sleep 1; done'
  for _ in $(seq 1 60); do docker exec "$D" wget -q -O /dev/null http://127.0.0.1:2052/cosmos-ui/ 2>/dev/null && break; sleep 1; done
  docker exec "$D" wget -q -O - http://127.0.0.1:8765/ | grep -q hostnet-app-ok && echo "up: test Cosmos at https://$IP:2053, hn-app on the host network at 8765"
}

check() {
  docker image inspect "$PW_IMAGE" >/dev/null 2>&1 || docker pull -q "$PW_IMAGE" >/dev/null
  # the playwright package, installed once with a way out; the check itself runs on the internal network
  mkdir -p "$SCRATCH/pw/shots"
  if [ ! -d "$SCRATCH/pw/node_modules/playwright" ]; then
    docker run --rm -v "$SCRATCH/pw:/work" -w /work "$PW_IMAGE" sh -c "npm init -y >/dev/null && npm i -s playwright@$PLAYWRIGHT >/dev/null"
  fi
  cp "$here/fork-ui-check-host-network.mjs" "$SCRATCH/pw/check.mjs"
  code=$(docker exec "$D" cat /cosmos/config/setup-code 2>/dev/null || true)
  status=0
  docker run --rm --network "$NET" --ipc=host -v "$SCRATCH/pw:/work" -w /work \
    -e SERVER_IP="$IP" -e SETUP_CODE="$code" -e ENGINES="${ENGINES:-chromium,firefox,webkit}" -e SIZES="${SIZES:-d,m}" \
    "$PW_IMAGE" node check.mjs || status=1
  # each URL the check saved opens the app through Cosmos
  for host in $(cat "$SCRATCH/pw/hosts.txt" 2>/dev/null); do
    if docker exec "$D" wget -q -O - --no-check-certificate --header "Host: $host" https://127.0.0.1:2053/ 2>/dev/null | grep -q hostnet-app-ok; then
      echo "  ok   https://$host:2053 opens the app on the host network through Cosmos"
    else
      echo "  FAIL https://$host:2053 does not open the app"; status=1
    fi
  done
  echo "screenshots: $SCRATCH/pw/shots"
  return $status
}

case "${1:-}" in
  up) up ;;
  check) check ;;
  clean) clean ;;
  *) sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
