package openvpn

import (
	"crypto/x509"
	"encoding/pem"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testSettings() Settings {
	return Settings{Port: 34567, Hostname: "vpn.example.org", Subnet: "10.8.0.0/24",
		Home: []string{"192.168.50.0/24"}, DNS: []string{"192.168.50.1"}, UPnP: true}
}

func fakeTC2(t *testing.T) {
	t.Helper()
	ps, pc := GenServerTC2, GenClientTC2
	genMu.Lock()
	defer genMu.Unlock()
	GenServerTC2 = func() (string, error) {
		return "-----BEGIN OpenVPN tls-crypt-v2 server key-----\nAAAA\n-----END OpenVPN tls-crypt-v2 server key-----\n", nil
	}
	GenClientTC2 = func(string) (string, error) {
		return "-----BEGIN OpenVPN tls-crypt-v2 client key-----\nBBBB\n-----END OpenVPN tls-crypt-v2 client key-----\n", nil
	}
	t.Cleanup(func() { genMu.Lock(); GenServerTC2, GenClientTC2 = ps, pc; genMu.Unlock() })
}

func parseCert(t *testing.T, p string) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode([]byte(p))
	if b == nil {
		t.Fatal("no PEM")
	}
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPKIChainAndCRL(t *testing.T) {
	ca, err := NewCA("vpn.example.org", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	srv, _, err := Issue(ca, "server", true, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cli, serial, err := Issue(ca, "phone-1a2b3c4d", false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parseCert(t, ca.Cert))
	if _, err := parseCert(t, srv.Cert).Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		t.Fatal("server:", err)
	}
	c := parseCert(t, cli.Cert)
	if _, err := c.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatal("client:", err)
	}
	if _, err := c.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
		t.Fatal("a client certificate must not serve as a server's")
	}
	crlPEM, err := CRL(ca, []string{serial}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := pem.Decode([]byte(crlPEM))
	crl, err := x509.ParseRevocationList(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := crl.CheckSignatureFrom(parseCert(t, ca.Cert)); err != nil {
		t.Fatal(err)
	}
	if len(crl.RevokedCertificateEntries) != 1 || crl.RevokedCertificateEntries[0].SerialNumber.Cmp(c.SerialNumber) != 0 {
		t.Fatal("the CRL does not list the revoked serial")
	}
	if crl.NextUpdate.Before(time.Now().AddDate(5, 0, 0)) {
		t.Fatal("the CRL must not expire before the certificates")
	}
	for _, bad := range []string{"", "Server", "a b", "-x", "x-", "a\nb", strings.Repeat("a", 41)} {
		if _, _, err := Issue(ca, bad, false, time.Now()); err == nil {
			t.Fatalf("name %q accepted", bad)
		}
	}
}

func TestSettingsRefuseInjection(t *testing.T) {
	ok := testSettings()
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Settings){
		"port 1194":       func(s *Settings) { s.Port = 1194 },
		"low port":        func(s *Settings) { s.Port = 80 },
		"newline in name": func(s *Settings) { s.Hostname = "vpn.example.org\nscript-security 3" },
		"space in name":   func(s *Settings) { s.Hostname = "vpn example.org" },
		"ipv6 name":       func(s *Settings) { s.Hostname = "::1" },
		"public subnet":   func(s *Settings) { s.Subnet = "8.8.8.0/24" },
		"/16 subnet":      func(s *Settings) { s.Subnet = "10.8.0.0/16" },
		"unmasked":        func(s *Settings) { s.Subnet = "10.8.0.5/24" },
		"home overlaps":   func(s *Settings) { s.Home = []string{"10.8.0.0/16"} },
		"home junk":       func(s *Settings) { s.Home = []string{"192.168.1.0/24\"\npush x"} },
		"dns junk":        func(s *Settings) { s.DNS = []string{"1.1.1.1 x"} },
		"dns v6":          func(s *Settings) { s.DNS = []string{"2606:4700::1111"} },
	}
	for name, change := range cases {
		s := testSettings()
		change(&s)
		if s.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := ServerConf(s); err == nil {
			t.Errorf("%s: ServerConf accepted", name)
		}
	}
}

func TestServerConfHardening(t *testing.T) {
	c, err := ServerConf(testSettings())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"port 34567\n", "proto udp4\n", "tls-crypt-v2 ", "crl-verify ", "ccd-exclusive\n",
		"management-client-auth\n", "management " + mgmtSocket + " unix\n", "user nobody\n", "server 10.8.0.0 255.255.255.0 nopool\n",
		"remote-cert-tls client\n", "connect-freq "} {
		if !strings.Contains(c, want) {
			t.Errorf("server.conf lacks %q", want)
		}
	}
	for _, never := range []string{"script-security", "comp-lzo", "compress", "duplicate-cn", "client-to-client", "management 127.", "1194"} {
		if strings.Contains(c, never) {
			t.Errorf("server.conf has %q", never)
		}
	}
}

func TestCCDAndFirewallPerTraffic(t *testing.T) {
	s := testSettings()
	home := Client{ID: "phone-00000001", Name: "Phone", User: "admin", Auth: AuthPassword2FA, Traffic: TrafficHome, Address: "10.8.0.10"}
	all := Client{ID: "laptop-00000002", Name: "Laptop", User: "admin", Auth: AuthPassword, Traffic: TrafficAll, Address: "10.8.0.11"}
	off := Client{ID: "old-00000003", Name: "Old", Auth: AuthCert, Traffic: TrafficAll, Address: "10.8.0.12", Revoked: 1}
	h, _ := CCD(s, home)
	if !strings.Contains(h, "ifconfig-push 10.8.0.10 255.255.255.0") || !strings.Contains(h, `push "route 192.168.50.0 255.255.255.0"`) || strings.Contains(h, "redirect-gateway") {
		t.Fatalf("home ccd:\n%s", h)
	}
	a, _ := CCD(s, all)
	if !strings.Contains(a, "redirect-gateway def1") {
		t.Fatalf("all ccd:\n%s", a)
	}
	r, err := FirewallRules(s, []Client{home, all, off})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r, ":FORWARD DROP") || !strings.Contains(r, "-s 10.8.0.10/32 -d 192.168.50.0/24 -j ACCEPT") ||
		!strings.Contains(r, "-s 10.8.0.11/32 ! -d 10.8.0.0/24 -j ACCEPT") || strings.Contains(r, "10.8.0.12") {
		t.Fatalf("rules:\n%s", r)
	}
	if strings.Count(r, "10.8.0.10/32") != 1 {
		t.Fatal("a home client must reach only the home networks")
	}
	bad := home
	bad.Address = "10.9.0.10"
	if _, err := CCD(s, bad); err == nil {
		t.Fatal("an address outside the tunnel accepted")
	}
}

func TestProposeSubnetAndAddresses(t *testing.T) {
	used := []netip.Prefix{netip.MustParsePrefix("10.8.0.0/24"), netip.MustParsePrefix("10.9.0.0/16"), netip.MustParsePrefix("172.16.0.0/24")}
	if got := ProposeSubnet(used); got != "10.10.0.0/24" {
		t.Fatalf("got %s", got)
	}
	if got := ProposeSubnet([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}); got != "" {
		t.Fatalf("got %s", got)
	}
	a, _ := NextAddress("10.8.0.0/24", nil)
	if a != "10.8.0.10" {
		t.Fatal(a)
	}
	a, _ = NextAddress("10.8.0.0/24", []Client{{Address: "10.8.0.10", Revoked: 1}, {Address: "10.8.0.11"}})
	if a != "10.8.0.12" {
		t.Fatal(a)
	}
}

func TestLifecycleFilesAndModes(t *testing.T) {
	dir := t.TempDir()
	SetBaseDir(filepath.Join(dir, "openvpn"))
	fakeTC2(t)
	if _, err := Configure(testSettings()); err != nil {
		t.Fatal(err)
	}
	users := func(u string) bool { return u == "admin" }
	if _, err := AddClient(NewClient{Name: "Phone", Auth: AuthPassword, Traffic: TrafficHome}, users); err == nil {
		t.Fatal("a password client without user accepted")
	}
	if _, err := AddClient(NewClient{Name: "Phone", User: "nobody", Auth: AuthPassword, Traffic: TrafficHome}, users); err == nil {
		t.Fatal("an unknown user accepted")
	}
	if _, err := AddClient(NewClient{Name: "Bad\nname", Auth: AuthCert, Traffic: TrafficHome}, users); err == nil {
		t.Fatal("a line break in a name accepted")
	}
	p, err := AddClient(NewClient{Name: "Phone", User: "admin", Auth: AuthPassword2FA, Traffic: TrafficHome}, users)
	if err != nil {
		t.Fatal(err)
	}
	r, err := AddClient(NewClient{Name: "Router", User: "admin", Auth: AuthCert, Traffic: TrafficAll}, users)
	if err != nil {
		t.Fatal(err)
	}
	if r.User != "" {
		t.Fatal("a certificate-only client keeps no user")
	}
	if _, err := AddClient(NewClient{Name: "phone", Auth: AuthCert, Traffic: TrafficHome}, users); err == nil {
		t.Fatal("a second client of the same name accepted")
	}
	prof, _, err := ProfileFor(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"remote vpn.example.org 34567\n", "auth-user-pass\n", "static-challenge", "<tls-crypt-v2>", "verify-x509-name server name"} {
		if !strings.Contains(prof, want) {
			t.Errorf("profile lacks %q", want)
		}
	}
	rp, _, _ := ProfileFor(r.ID)
	if strings.Contains(rp, "auth-user-pass") {
		t.Fatal("a certificate-only profile asks for a password")
	}
	mode := func(rel string) os.FileMode {
		st, err := os.Stat(filepath.Join(dir, "openvpn", rel))
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	for rel, want := range map[string]os.FileMode{".": 0o700, "state.json": 0o600, "server/server.key": 0o600, "server/tc2-server.key": 0o600,
		"server/server.conf": 0o644, "server/crl.pem": 0o644, "mgmt": 0o700, "server/ccd/" + p.ID: 0o644} {
		if got := mode(rel); got != want {
			t.Errorf("%s: %o, want %o", rel, got, want)
		}
	}
	srvDir, _ := os.ReadDir(filepath.Join(dir, "openvpn", "server"))
	for _, e := range srvDir {
		b, _ := os.ReadFile(filepath.Join(dir, "openvpn", "server", e.Name()))
		if strings.Contains(string(b), "BBBB") || (e.Name() != "server.key" && strings.Contains(string(b), "PRIVATE KEY")) {
			t.Errorf("%s holds a client's or the CA's secret", e.Name())
		}
	}
	// revoke: ccd removed, serial in the CRL, keys forgotten, address not reused
	if _, err := Revoke(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "openvpn", "server", "ccd", p.ID)); !os.IsNotExist(err) {
		t.Fatal("the revoked client's ccd file stays")
	}
	if _, _, err := ProfileFor(p.ID); err == nil {
		t.Fatal("a revoked client's profile served")
	}
	st, _ := Load()
	if _, ok := st.Keys.ClientCert[p.ID]; ok {
		t.Fatal("a revoked client's key kept")
	}
	if got := revokedSerials(st); len(got) != 1 || got[0] != p.Serial {
		t.Fatalf("revoked serials %v", got)
	}
	n, _ := AddClient(NewClient{Name: "Phone", User: "admin", Auth: AuthPassword, Traffic: TrafficHome}, users)
	if n.Address == p.Address {
		t.Fatal("a revoked client's address reused")
	}
	// disable: ccd removed, profile still there
	if _, err := EditClient(r.ID, func(c *Client) error { c.Disabled = true; return nil }, users); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "openvpn", "server", "ccd", r.ID)); !os.IsNotExist(err) {
		t.Fatal("the disabled client's ccd file stays")
	}
	// the subnet cannot move under clients
	s2 := testSettings()
	s2.Subnet = "10.20.0.0/24"
	if _, err := Configure(s2); err == nil {
		t.Fatal("the tunnel's network moved under existing clients")
	}
}

// review 1: a change whose files cannot be written is not kept, and the
// state stays usable (a revocation still goes through)
func TestABadClientIsRefusedAndTheStateStaysUsable(t *testing.T) {
	SetBaseDir(filepath.Join(t.TempDir(), "openvpn"))
	fakeTC2(t)
	if _, err := Configure(testSettings()); err != nil {
		t.Fatal(err)
	}
	users := func(u string) bool { return u == "admin" }
	good, err := AddClient(NewClient{Name: "Phone", User: "admin", Auth: AuthPassword, Traffic: TrafficHome}, users)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []NewClient{
		{Name: "X", Auth: AuthCert, Traffic: "x"},
		{Name: "Y", User: "admin", Auth: "sms", Traffic: TrafficHome},
	} {
		if _, err := AddClient(bad, users); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
	if _, err := EditClient(good.ID, func(c *Client) error { c.Traffic = "x"; return nil }, users); err == nil {
		t.Fatal("an edit to an unknown traffic mode accepted")
	}
	st, _ := Load()
	if len(st.Clients) != 1 || st.Clients[0].Traffic != TrafficHome {
		t.Fatalf("the refused changes were kept: %+v", st.Clients)
	}
	if _, err := Revoke(good.ID); err != nil {
		t.Fatal("revocation blocked:", err)
	}
	if _, err := os.Stat(filepath.Join(baseDir, "server", "ccd", good.ID)); !os.IsNotExist(err) {
		t.Fatal("the revoked client's file stays")
	}
}

func TestThePlaceholderImageIsNotInstalled(t *testing.T) {
	prev := Image
	t.Cleanup(func() { Image = prev })
	Image = imageRef
	if strings.HasSuffix(imageRef, strings.Repeat("0", 64)) && ImagePublished() {
		t.Fatal("the placeholder counts as published")
	}
	Image = "ghcr.io/cristiancasapu/cosmos-openvpn@sha256:" + strings.Repeat("ab", 32)
	if !ImagePublished() {
		t.Fatal("a real digest does not count")
	}
}
