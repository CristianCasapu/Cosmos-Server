package openvpn

import "strings"

// imageRef is the image the fork's CI built and published
// (.github/workflows/fork-openvpn-image.yml), by digest: a tag can move, a
// digest cannot. The weekly dependency update rebuilds the image and changes
// this line; nothing else may.
const imageRef = "ghcr.io/cristiancasapu/cosmos-openvpn@sha256:47cd18bf9f01536edf974e2b6493a325ac4b7db3654133c0033c4ed91b0d8faa"

// ImagePublished: false while imageRef is the placeholder of a build made
// before the first image (review 6).
func ImagePublished() bool {
	return !strings.HasSuffix(Image, "@sha256:"+strings.Repeat("0", 64))
}
