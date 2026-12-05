package docker

import (
	"net"
	"strings"
	"testing"

	"github.com/docker/docker/api/types"
	network "github.com/docker/docker/api/types/network"
)

func mustNets(t *testing.T, cidrs ...string) []*net.IPNet {
	t.Helper()
	out := []*net.IPNet{}
	for _, c := range cidrs {
		n := forkParseNet(c)
		if n == nil {
			t.Fatalf("bad test CIDR %q", c)
		}
		out = append(out, n)
	}
	return out
}

// The case of plan 62: a server on 172.16.0.0/24 must never get a subnet in it.
func TestAHostOn172_16_0_0_24DoesNotGetAnOverlappingSubnet(t *testing.T) {
	got, err := forkPickSubnets(1, mustNets(t, "172.16.0.0/24"))
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "172.16.1.0/28" {
		t.Fatalf("got %v, want 172.16.1.0/28", got)
	}
	if forkNetsOverlap(forkParseNet(got[0]), forkParseNet("172.16.0.0/24")) {
		t.Fatal("overlap")
	}
}

func TestARouteGatewayAloneIsSkipped(t *testing.T) {
	got, err := forkPickSubnets(1, mustNets(t, "172.16.0.1/32"))
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "172.16.0.16/28" {
		t.Fatalf("got %v", got)
	}
}

func TestSeveralSubnetsAreDistinct(t *testing.T) {
	got, err := forkPickSubnets(3, mustNets(t, "172.16.0.16/28"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"172.16.0.0/28", "172.16.0.32/28", "172.16.0.48/28"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
}

// Upstream tested only the candidate's two ends: a small network in the
// middle of the candidate was missed.
func TestASmallNetworkInsideTheCandidateIsSeen(t *testing.T) {
	got, err := forkPickSubnets(1, mustNets(t, "172.16.0.4/30"))
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "172.16.0.16/28" {
		t.Fatalf("got %v", got)
	}
}

func TestTheSearchStopsAtTheEndOfTheRange(t *testing.T) {
	if _, err := forkPickSubnets(1, mustNets(t, "172.16.0.0/12")); err == nil {
		t.Fatal("expected an error when 172.16.0.0/12 is all taken")
	}
	got, err := forkPickSubnets(1, mustNets(t, "172.16.0.0/13", "172.24.0.0/14", "172.28.0.0/15", "172.30.0.0/16", "172.31.0.0/17", "172.31.128.0/18", "172.31.192.0/19", "172.31.224.0/20", "172.31.240.0/21", "172.31.248.0/22", "172.31.252.0/23", "172.31.254.0/24", "172.31.255.0/25", "172.31.255.128/26", "172.31.255.192/27", "172.31.255.224/28"))
	if err != nil || got[0] != "172.31.255.240/28" {
		t.Fatalf("got %v %v, want the last /28", got, err)
	}
}

func TestDockerNetworksWithoutAValidSubnetDoNotPanic(t *testing.T) {
	nets := []types.NetworkResource{
		{IPAM: network.IPAM{Config: []network.IPAMConfig{{Subnet: ""}}}},
		{IPAM: network.IPAM{Config: []network.IPAMConfig{{Subnet: "garbage"}}}},
		{IPAM: network.IPAM{Config: []network.IPAMConfig{{Subnet: "fd00::/64"}, {Subnet: "172.16.0.0/28"}}}},
	}
	taken := forkDockerSubnets(nets)
	if len(taken) != 2 {
		t.Fatalf("got %d subnets", len(taken))
	}
	got, err := forkPickSubnets(1, taken)
	if err != nil || got[0] != "172.16.0.16/28" {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestRouteTableParsing(t *testing.T) {
	// a server on 172.16.0.0/24 via eno1, default via 172.16.0.1, a Docker
	// bridge 172.17.0.0/16, and a host route to 10.9.8.7 via 192.168.1.1
	table := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eno1\t00000000\t010010AC\t0003\t0\t0\t202\t00000000\t0\t0\t0\n" +
		"eno1\t000010AC\t00000000\t0001\t0\t0\t202\t00FFFFFF\t0\t0\t0\n" +
		"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n" +
		"eth9\t0708090A\t0101A8C0\t0007\t0\t0\t0\tFFFFFFFF\t0\t0\t0\n" +
		"broken\tzz\n"
	got := forkParseRouteTable(strings.NewReader(table))
	s := []string{}
	for _, n := range got {
		s = append(s, n.String())
	}
	want := "172.16.0.1/32,172.16.0.0/24,172.17.0.0/16,10.9.8.7/32,192.168.1.1/32"
	if strings.Join(s, ",") != want {
		t.Fatalf("got %v\nwant %v", strings.Join(s, ","), want)
	}
}

func TestTheDefaultRouteIsNotTakenAsEverything(t *testing.T) {
	table := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eno1\t00000000\t010010AC\t0003\t0\t0\t202\t00000000\t0\t0\t0\n"
	got, err := forkPickSubnets(1, forkParseRouteTable(strings.NewReader(table)))
	if err != nil || got[0] != "172.16.0.16/28" {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestFillOnlyTheEmptyEntries(t *testing.T) {
	cfg := []network.IPAMConfig{{Subnet: "10.5.0.0/24"}, {Subnet: ""}, {Subnet: " "}}
	explicit, empty := forkExplicitSubnets(cfg)
	if len(explicit) != 1 || empty != 2 {
		t.Fatalf("explicit %v empty %d", explicit, empty)
	}
	forkFillEmptySubnets(cfg, []string{"172.16.1.0/28", "172.16.1.16/28"})
	if cfg[0].Subnet != "10.5.0.0/24" || cfg[1].Subnet != "172.16.1.0/28" || cfg[2].Subnet != "172.16.1.16/28" {
		t.Fatalf("got %+v", cfg)
	}
}

func TestAnExplicitSubnetOfTheSameRequestIsAvoided(t *testing.T) {
	explicit, _ := forkExplicitSubnets([]network.IPAMConfig{{Subnet: "172.16.0.0/27"}, {}})
	got, err := forkPickSubnets(1, explicit)
	if err != nil || got[0] != "172.16.0.32/28" {
		t.Fatalf("got %v %v", got, err)
	}
}

// The host's real interfaces are read without error; whatever they are, a
// pick never overlaps them.
func TestThePickNeverOverlapsThisHost(t *testing.T) {
	host := forkHostSubnets()
	got, err := forkPickSubnets(2, host)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if forkOverlapsAny(forkParseNet(g), host) {
			t.Fatalf("%s overlaps the host's %v", g, host)
		}
	}
}
