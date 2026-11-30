package openvpn

// imageRef is the image the fork's CI built and published
// (.github/workflows/fork-openvpn-image.yml), by digest: a tag can move, a
// digest cannot. The weekly dependency update rebuilds the image and changes
// this line; nothing else may.
const imageRef = "ghcr.io/cristiancasapu/cosmos-openvpn@sha256:0000000000000000000000000000000000000000000000000000000000000000"
