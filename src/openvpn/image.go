package openvpn

import "strings"

// imageRef is the image the fork's CI built and published
// (.github/workflows/fork-openvpn-image.yml), by digest: a tag can move, a
// digest cannot. The weekly dependency update rebuilds the image and changes
// this line; nothing else may.
const imageRef = "ghcr.io/cristiancasapu/cosmos-openvpn@sha256:6e35d236714fd1a86a44c10f73a18e8b0bd101b197f44558ab2687e67610385f"

// ImagePublished: false while imageRef is the placeholder of a build made
// before the first image (review 6).
func ImagePublished() bool {
	return !strings.HasSuffix(Image, "@sha256:"+strings.Repeat("0", 64))
}
