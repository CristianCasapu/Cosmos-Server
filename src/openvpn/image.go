package openvpn

import "strings"

// imageRef is the image the fork's CI built and published
// (.github/workflows/fork-openvpn-image.yml), by digest: a tag can move, a
// digest cannot. The weekly dependency update rebuilds the image and changes
// this line; nothing else may.
const imageRef = "ghcr.io/cristiancasapu/cosmos-openvpn@sha256:d83c137f78a88fd270f7d5af038142edd096b8e2ca9f3ab35182a891abaa0a2d"

// ImagePublished: false while imageRef is the placeholder of a build made
// before the first image (review 6).
func ImagePublished() bool {
	return !strings.HasSuffix(Image, "@sha256:"+strings.Repeat("0", 64))
}
