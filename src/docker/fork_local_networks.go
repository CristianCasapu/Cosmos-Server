package docker

// Fork addition (plan 56): networks whose addresses are not local containers
// although they are local bridges. The VPN's container (src/openvpn) NATs the
// devices connected through it to its address on its own network: treated as
// a local container, a device on the VPN would pass what is kept for local
// containers (RestrictToConstellation, the shield's leniency).

// ForkVPNNetworkLabel is the label src/openvpn puts on its network.
const ForkVPNNetworkLabel = "cosmos-fork-openvpn"

func forkNotLocalNetwork(labels map[string]string) bool {
	return labels[ForkVPNNetworkLabel] == "true"
}
