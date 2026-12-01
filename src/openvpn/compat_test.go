package openvpn

// The compatibility server (plan 57): devices with OpenVPN 2.3/2.4.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestTLSAuthKeyFormat(t *testing.T) {
	k, err := NewTLSAuthKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkTLSAuth(k); err != nil {
		t.Fatal(err)
	}
	lines := regexp.MustCompile(`(?m)^[0-9a-f]{32}$`).FindAllString(k, -1)
	if len(lines) != 16 {
		t.Fatalf("%d key lines, want 16 (2048 bits)", len(lines))
	}
	k2, _ := NewTLSAuthKey()
	if k == k2 {
		t.Fatal("two keys are the same")
	}
}

func TestCompatSettingsValidation(t *testing.T) {
	ok := testSettings()
	ok.CompatPort, ok.CompatSubnet = 45678, "10.9.0.0/24"
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Settings){
		"same port":           func(s *Settings) { s.CompatPort = s.Port },
		"1194":                func(s *Settings) { s.CompatPort = 1194 },
		"low port":            func(s *Settings) { s.CompatPort = 80 },
		"no subnet":           func(s *Settings) { s.CompatSubnet = "" },
		"overlaps tunnel":     func(s *Settings) { s.CompatSubnet = "10.8.0.0/24" },
		"overlaps home":       func(s *Settings) { s.CompatSubnet = "192.168.50.0/24" },
		"public":              func(s *Settings) { s.CompatSubnet = "8.8.8.0/24" },
		"subnet, no port":     func(s *Settings) { s.CompatPort = 0 },
		"injection in subnet": func(s *Settings) { s.CompatSubnet = "10.9.0.0/24\npush x" },
	} {
		s := ok
		change(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func compatState(t *testing.T) (State, Client, Client) {
	t.Helper()
	fakeTC2(t)
	SetBaseDir(t.TempDir())
	if _, err := Configure(testSettings()); err != nil {
		t.Fatal(err)
	}
	modern, err := AddClient(NewClient{Name: "Phone", Auth: AuthCert, Traffic: TrafficHome}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddClient(NewClient{Name: "Archer", Auth: AuthCert, Traffic: TrafficHome, Compat: true}, nil); err == nil {
		t.Fatal("a compatible device was made before the compatibility server was set up")
	}
	if _, err := EnsureCompat(45678, "10.9.0.0/24"); err != nil {
		t.Fatal(err)
	}
	old, err := AddClient(NewClient{Name: "Archer", Auth: AuthCert, Traffic: TrafficAll, Compat: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := Load()
	return st, modern, old
}

func TestCompatClientAndFiles(t *testing.T) {
	st, modern, old := compatState(t)
	if old.Address != "10.9.0.10" || modern.Address != "10.8.0.10" {
		t.Fatalf("addresses %s / %s", modern.Address, old.Address)
	}
	if _, has := st.Keys.ClientTC2[old.ID]; has {
		t.Fatal("a compatible device got a tls-crypt-v2 key")
	}
	// set up once: a second call changes nothing
	if s2, err := EnsureCompat(50000, "10.10.0.0/24"); err != nil || s2.Settings.CompatPort != 45678 || s2.Keys.TLSAuth != st.Keys.TLSAuth {
		t.Fatalf("EnsureCompat moved the compatibility server: %v %d", err, s2.Settings.CompatPort)
	}
	dir := serverDir()
	conf, err := os.ReadFile(filepath.Join(dir, "server-compat.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"port 45678\n", "dev tun1\n", "server 10.9.0.0 255.255.255.0 nopool\n", "tls-auth /etc/openvpn/cosmos/ta.key 0\n",
		"ccd-exclusive\n", "client-config-dir /etc/openvpn/cosmos/ccd-compat\n", "management /run/openvpn-mgmt/mgmt-compat.sock unix\n",
		"management-client-auth\n", "crl-verify", "data-ciphers-fallback AES-256-CBC\n", "auth SHA256\n", "reneg-sec 0\n", "user nobody\n", "connect-freq"} {
		if !strings.Contains(string(conf), want) {
			t.Errorf("server-compat.conf lacks %q", want)
		}
	}
	for _, not := range []string{"auth-gen-token", "tls-crypt"} {
		if strings.Contains(string(conf), not) {
			t.Errorf("server-compat.conf has %q", not)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, "ta.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("ta.key: %v %v", err, fi)
	}
	// each server sees only its own devices (ccd-exclusive refuses the others)
	if _, err := os.Stat(filepath.Join(dir, "ccd-compat", old.ID)); err != nil {
		t.Fatal("no ccd-compat file for the compatible device")
	}
	if _, err := os.Stat(filepath.Join(dir, "ccd", old.ID)); err == nil {
		t.Fatal("the compatible device is in the modern server's ccd")
	}
	if _, err := os.Stat(filepath.Join(dir, "ccd-compat", modern.ID)); err == nil {
		t.Fatal("the modern device is in the compatibility server's ccd")
	}
	rules, _ := os.ReadFile(filepath.Join(dir, "firewall.rules"))
	for _, want := range []string{"-A POSTROUTING -s 10.9.0.0/24 ! -o tun1 -j MASQUERADE", "-A INPUT -i tun1 -j DROP",
		"-A FORWARD -i tun1 -s 10.9.0.10/32 ! -d 10.9.0.0/24 -j ACCEPT", "-A FORWARD -i tun0 -s 10.8.0.10/32 -d 192.168.50.0/24 -j ACCEPT"} {
		if !strings.Contains(string(rules), want) {
			t.Errorf("firewall.rules lacks %q", want)
		}
	}

	// the last compatible device revoked: the compatibility server stops
	// listening (its files go), its settings and key stay
	if _, err := Revoke(old.ID); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"server-compat.conf", "ta.key", "ccd-compat/" + old.ID} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s still there with no compatible device", f)
		}
	}
	rules, _ = os.ReadFile(filepath.Join(dir, "firewall.rules"))
	if strings.Contains(string(rules), "tun1") {
		t.Error("firewall rules for tun1 with no compatible device")
	}
	st2, _ := Load()
	if st2.Settings.CompatPort != 45678 || st2.Keys.TLSAuth == "" || CompatActive(st2.Settings, st2.Clients) {
		t.Fatal("the compatibility settings were lost or it is still active")
	}
}

func TestCompatProfileUsesOnlyWhatOpenVPN23Knows(t *testing.T) {
	_, modern, old := compatState(t)
	p, _, err := ProfileFor(old.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"remote vpn.example.org 45678\n", "cipher AES-256-CBC\n", "auth SHA256\n", "key-direction 1\n",
		"<tls-auth>\n#\n# 2048 bit OpenVPN static key", "remote-cert-tls server\n", "verify-x509-name server name\n"} {
		if !strings.Contains(p, want) {
			t.Errorf("compatible profile lacks %q", want)
		}
	}
	// options OpenVPN 2.3 refuses as unknown
	for _, not := range []string{"data-ciphers", "tls-crypt", "pull-filter", "tls-cert-profile", "auth-gen-token"} {
		if strings.Contains(p, not) {
			t.Errorf("compatible profile has %q", not)
		}
	}
	mp, _, _ := ProfileFor(modern.ID)
	if strings.Contains(mp, "tls-auth") || !strings.Contains(mp, "<tls-crypt-v2>") || !strings.Contains(mp, "remote vpn.example.org 34567\n") {
		t.Error("the modern profile changed")
	}
	// 2FA on an old device: no renegotiation that would ask a new code
	users := func(string) bool { return true }
	two, err := AddClient(NewClient{Name: "Old laptop", User: "admin", Auth: AuthPassword2FA, Traffic: TrafficHome, Compat: true}, users)
	if err != nil {
		t.Fatal(err)
	}
	p2, _, _ := ProfileFor(two.ID)
	for _, want := range []string{"reneg-sec 0\n", "auth-user-pass\n", "static-challenge"} {
		if !strings.Contains(p2, want) {
			t.Errorf("compatible 2FA profile lacks %q", want)
		}
	}
	// a device keeps its kind through an edit
	ed, err := EditClient(two.ID, func(c *Client) error { c.Compat = false; c.Traffic = TrafficAll; return nil }, users)
	if err != nil || !ed.Compat || ed.Address != two.Address {
		t.Fatalf("edit changed the device's kind or address: %v %+v", err, ed)
	}
}
