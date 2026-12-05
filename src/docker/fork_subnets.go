package docker

// Fork addition (plan 62): choosing the subnet of a network Cosmos creates.
//
// Upstream's search started at 172.16.0.0/28 and skipped only Docker's own
// networks. On a server whose home network is 172.16.0.0/24 the first app
// network took 172.16.0.0/28 with the gateway 172.16.0.1: the router's
// address. The host then sent its DNS queries and part of its home traffic to
// the new bridge. The search here also skips every network the host is on or
// routes to, and each route's gateway.

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"strings"

	"github.com/docker/docker/api/types"
	network "github.com/docker/docker/api/types/network"
)

const (
	forkSubnetFirst = "172.16.0.0/28"
	// the search stays inside 172.16.0.0/12, the range upstream used
	forkSubnetRange = "172.16.0.0/12"
)

// forkParseNet reads "a.b.c.d/n" into its network (address masked); nil when
// it is empty or not a valid CIDR.
func forkParseNet(cidr string) *net.IPNet {
	cidr = strings.TrimSpace(cidr)
	if cidr == "" {
		return nil
	}
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		return nil
	}
	return n
}

// forkNetsOverlap: two networks share at least one address. Two CIDR blocks
// overlap exactly when one contains the other's first address. IPv4 and IPv6
// blocks never overlap.
func forkNetsOverlap(a, b *net.IPNet) bool {
	if a == nil || b == nil {
		return false
	}
	if (a.IP.To4() == nil) != (b.IP.To4() == nil) {
		return false
	}
	return a.Contains(b.IP) || b.Contains(a.IP)
}

func forkOverlapsAny(candidate *net.IPNet, taken []*net.IPNet) bool {
	for _, t := range taken {
		if forkNetsOverlap(candidate, t) {
			return true
		}
	}
	return false
}

// forkDockerSubnets: every subnet Docker's networks hold. Entries without a
// valid subnet are skipped (upstream dereferenced them and panicked).
func forkDockerSubnets(networks []types.NetworkResource) []*net.IPNet {
	out := []*net.IPNet{}
	for _, nw := range networks {
		for _, config := range nw.IPAM.Config {
			if n := forkParseNet(config.Subnet); n != nil {
				out = append(out, n)
			}
		}
	}
	return out
}

// forkParseRouteTable reads /proc/net/route (the main IPv4 table): every
// destination that is not the default route, and every gateway as a /32.
func forkParseRouteTable(r io.Reader) []*net.IPNet {
	out := []*net.IPNet{}
	scanner := bufio.NewScanner(r)
	first := true
	for scanner.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 8 {
			continue
		}
		dest, okD := forkProcRouteIP(fields[1])
		gw, okG := forkProcRouteIP(fields[2])
		mask, okM := forkProcRouteIP(fields[7])
		if !okD || !okG || !okM {
			continue
		}
		m := net.IPMask(mask.To4())
		if ones, _ := m.Size(); ones > 0 {
			out = append(out, &net.IPNet{IP: dest.Mask(m), Mask: m})
		}
		if !gw.Equal(net.IPv4zero) {
			out = append(out, &net.IPNet{IP: gw, Mask: net.CIDRMask(32, 32)})
		}
	}
	return out
}

// forkProcRouteIP decodes an address of /proc/net/route (8 hex digits, host
// byte order, which is little endian on every platform Cosmos is built for).
func forkProcRouteIP(h string) (net.IP, bool) {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 4 {
		return nil, false
	}
	v := binary.LittleEndian.Uint32(b)
	ip := make(net.IP, 4)
	binary.BigEndian.PutUint32(ip, v)
	return ip, true
}

// forkHostSubnets: the networks of the host's own addresses and its IPv4
// routes. Errors leave a part out; they never stop a network's creation, the
// Docker list still applies.
var forkHostSubnets = func() []*net.IPNet {
	out := []*net.IPNet{}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || ipn.IP.IsLoopback() {
				continue
			}
			out = append(out, &net.IPNet{IP: ipn.IP.Mask(ipn.Mask), Mask: ipn.Mask})
		}
	}
	if f, err := os.Open("/proc/net/route"); err == nil {
		out = append(out, forkParseRouteTable(f)...)
		f.Close()
	}
	return out
}

// forkPickSubnets chooses nb /28 subnets inside 172.16.0.0/12 that overlap
// nothing in taken nor each other.
func forkPickSubnets(nb int, taken []*net.IPNet) ([]string, error) {
	result := []string{}
	if nb <= 0 {
		return result, nil
	}
	_, space, _ := net.ParseCIDR(forkSubnetRange)
	_, cand, _ := net.ParseCIDR(forkSubnetFirst)
	ones, _ := cand.Mask.Size()
	step := uint32(1) << uint(32-ones)
	cur := ipToInt(cand.IP)
	end := ipToInt(space.IP) + (uint32(1) << uint(32-maskOnes(space))) // first address after the space
	busy := append([]*net.IPNet{}, taken...)
	for cur < end && cur >= ipToInt(space.IP) && len(result) < nb {
		c := &net.IPNet{IP: intToIP(cur), Mask: cand.Mask}
		if !forkOverlapsAny(c, busy) {
			result = append(result, c.String())
			busy = append(busy, c)
		}
		cur += step
	}
	if len(result) != nb {
		return []string{}, errors.New("Not enough subnets available. Try cleaning up networks.")
	}
	return result, nil
}

func maskOnes(n *net.IPNet) int {
	ones, _ := n.Mask.Size()
	return ones
}

// forkFillEmptySubnets gives every IPAM entry without a subnet one of picked,
// in order, writing into the slice itself (upstream wrote into a copy).
func forkFillEmptySubnets(configs []network.IPAMConfig, picked []string) {
	j := 0
	for i := range configs {
		if strings.TrimSpace(configs[i].Subnet) == "" && j < len(picked) {
			configs[i].Subnet = picked[j]
			j++
		}
	}
}

// forkExplicitSubnets: the subnets the request names itself, and how many
// entries have none.
func forkExplicitSubnets(configs []network.IPAMConfig) ([]*net.IPNet, int) {
	out := []*net.IPNet{}
	empty := 0
	for _, c := range configs {
		if strings.TrimSpace(c.Subnet) == "" {
			empty++
		} else if n := forkParseNet(c.Subnet); n != nil {
			out = append(out, n)
		}
	}
	return out, empty
}
