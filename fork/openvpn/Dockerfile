# The OpenVPN server Cosmos runs (plan 56). Built by .github/workflows/fork-openvpn-image.yml,
# pinned by digest in src/openvpn/image.go. Everything it runs comes from Alpine's main
# repository; the weekly dependency update rebuilds it for Alpine's security fixes.
#
# The container holds no state: Cosmos writes the configuration, the keys and the firewall
# rules into a folder mounted read-only at /etc/openvpn/cosmos and reads the management socket
# in the folder mounted at /run/openvpn-mgmt.
FROM alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2

RUN apk upgrade --no-cache \
 && apk add --no-cache openvpn iptables ip6tables \
 && openvpn --version | head -1 \
 && rm -rf /var/cache/apk/*

COPY entrypoint.sh /usr/local/bin/cosmos-openvpn
RUN chmod 0755 /usr/local/bin/cosmos-openvpn

LABEL org.opencontainers.image.title="cosmos-openvpn" \
      org.opencontainers.image.description="OpenVPN server managed by the Cosmos fork" \
      org.opencontainers.image.source="https://github.com/CristianCasapu/Cosmos-Server"

STOPSIGNAL SIGTERM
ENTRYPOINT ["/usr/local/bin/cosmos-openvpn"]
