package main

// The compatibility server's set-up from the routes (plan 57).

import (
	"net/netip"
	"testing"

	"github.com/azukaar/cosmos-server/src/openvpn"
)

func TestVPNCompatSetupPicksAFreePortAndNetworkOnce(t *testing.T) {
	openvpn.SetBaseDir(t.TempDir())
	ps, pc := openvpn.GenServerTC2, openvpn.GenClientTC2
	openvpn.GenServerTC2 = func() (string, error) {
		return "-----BEGIN OpenVPN tls-crypt-v2 server key-----\nAAAA\n-----END OpenVPN tls-crypt-v2 server key-----\n", nil
	}
	t.Cleanup(func() { openvpn.GenServerTC2, openvpn.GenClientTC2 = ps, pc })
	set := openvpn.Settings{Port: 34567, Hostname: "vpn.example.org", Subnet: "10.8.0.0/24", Home: []string{"10.9.0.0/24"}, DNS: []string{"10.9.0.1"}}
	if _, err := openvpn.Configure(set); err != nil {
		t.Fatal(err)
	}
	if err := vpnCompatSetup(); err != nil {
		t.Fatal(err)
	}
	st, _ := openvpn.Load()
	c := st.Settings
	if c.CompatPort == 0 || c.CompatPort == c.Port || c.CompatPort == 1194 {
		t.Fatalf("compatibility port %d", c.CompatPort)
	}
	sub := netip.MustParsePrefix(c.CompatSubnet)
	for _, used := range []string{"10.8.0.0/24", "10.9.0.0/24"} {
		if sub.Overlaps(netip.MustParsePrefix(used)) {
			t.Fatalf("compatibility network %s overlaps %s", sub, used)
		}
	}
	if st.Keys.TLSAuth == "" {
		t.Fatal("no tls-auth key")
	}
	// once set, it stays: a second device and the settings form keep it
	if err := vpnCompatSetup(); err != nil {
		t.Fatal(err)
	}
	set.DNS = []string{"10.9.0.2"}
	if _, err := openvpn.Configure(set); err != nil {
		t.Fatal(err)
	}
	st2, _ := openvpn.Load()
	if st2.Settings.CompatPort != c.CompatPort || st2.Settings.CompatSubnet != c.CompatSubnet || st2.Keys.TLSAuth != st.Keys.TLSAuth {
		t.Fatalf("the compatibility server moved: %+v", st2.Settings)
	}
	// a home network that would overlap it is refused, not silently kept
	set.Home = []string{c.CompatSubnet}
	if _, err := openvpn.Configure(set); err == nil {
		t.Fatal("a home network over the compatibility network was accepted")
	}
}
