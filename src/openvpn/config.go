package openvpn

// What Cosmos writes for the container (plan 56): server.conf, a file per
// client in ccd/ (its address and what it may reach), the firewall rules, and
// the profile a client imports. Every value that goes into these texts is
// checked here, whatever the routes checked before: a line break in a name
// would be a new configuration directive.

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Folder inside the container where Cosmos's files are mounted (read-only).
const confDir = "/etc/openvpn/cosmos"

// The management socket, inside the container.
const mgmtSocket = "/run/openvpn-mgmt/mgmt.sock"

// The server certificate's name, checked by the clients (verify-x509-name).
const serverCN = "server"

// Authentication modes of a client.
const (
	AuthCert        = "cert"         // the certificate only (routers)
	AuthPassword    = "password"     // certificate + the Cosmos user's password
	AuthPassword2FA = "password-2fa" // certificate + password + the user's TOTP code
)

// Traffic modes of a client.
const (
	TrafficHome = "home" // the home network only (split tunnel)
	TrafficAll  = "all"  // everything goes through home
)

// Settings of the server, as the panel set them.
type Settings struct {
	Port     int    // UDP, the same on the host, in the container and outside (UPnP)
	Hostname string // what the profiles connect to: vpn.<zone> or an address
	Subnet   string // the tunnel's network, a /24 (e.g. 10.8.0.0/24)
	// Home are the networks a "home" client reaches (the LAN), DNS the
	// resolvers pushed to every client.
	Home []string
	DNS  []string
	// UPnP: ask the router for the port (on by default).
	UPnP bool
}

// Client is one device (a certificate).
type Client struct {
	ID       string // the certificate's common name
	Name     string // shown in the panel
	User     string `json:",omitempty"` // the Cosmos user whose password/2FA it uses
	Auth     string
	Traffic  string
	Address  string // its fixed address in the tunnel
	Serial   string
	Created  int64
	Revoked  int64 `json:",omitempty"` // when; a revoked client stays listed for its history
	Disabled bool  `json:",omitempty"` // refused at connection, not revoked
}

var hostnameRule = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// ValidHostname: a DNS name in lower case, or an IPv4 address.
func ValidHostname(s string) bool {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Is4()
	}
	return len(s) <= 253 && hostnameRule.MatchString(s)
}

var nameRule = regexp.MustCompile(`^[\p{L}\p{N} ._()'-]{1,60}$`)

// ValidName: a client's display name (it never goes into OpenVPN's files).
func ValidName(s string) bool { return nameRule.MatchString(s) && strings.TrimSpace(s) == s }

// Validate checks the settings as a whole.
func (s Settings) Validate() error {
	if s.Port < 1024 || s.Port > 65535 {
		return errors.New("the port must be between 1024 and 65535")
	}
	if s.Port == 1194 {
		return errors.New("1194 is OpenVPN's well-known port, which scanners try first: choose another")
	}
	if !ValidHostname(s.Hostname) {
		return errors.New("the address of the server is not a valid name or IPv4 address")
	}
	sub, err := netip.ParsePrefix(s.Subnet)
	if err != nil || !sub.Addr().Is4() || sub.Bits() != 24 || sub.Masked() != sub || !sub.Addr().IsPrivate() {
		return errors.New("the tunnel's network must be a private /24, such as 10.8.0.0/24")
	}
	for _, h := range s.Home {
		p, err := netip.ParsePrefix(h)
		if err != nil || !p.Addr().Is4() || p.Masked() != p {
			return fmt.Errorf("%q is not an IPv4 network", h)
		}
		if p.Overlaps(sub) {
			return fmt.Errorf("the home network %s overlaps the tunnel's network", h)
		}
	}
	if len(s.DNS) > 3 {
		return errors.New("at most three DNS servers")
	}
	for _, d := range s.DNS {
		if a, err := netip.ParseAddr(d); err != nil || !a.Is4() {
			return fmt.Errorf("%q is not an IPv4 address", d)
		}
	}
	return nil
}

func (c Client) validate(sub netip.Prefix) error {
	if !validCommonName(c.ID) {
		return errors.New("invalid client id")
	}
	switch c.Auth {
	case AuthCert, AuthPassword, AuthPassword2FA:
	default:
		return errors.New("unknown authentication mode")
	}
	if c.Auth != AuthCert && c.User == "" {
		return errors.New("a client with a password needs a Cosmos user")
	}
	switch c.Traffic {
	case TrafficHome, TrafficAll:
	default:
		return errors.New("unknown traffic mode")
	}
	a, err := netip.ParseAddr(c.Address)
	if err != nil || !sub.Contains(a) {
		return errors.New("the client's address is not in the tunnel's network")
	}
	return nil
}

func mask24() string { return "255.255.255.0" }

// ServerConf is the server's configuration.
func ServerConf(s Settings) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	sub := netip.MustParsePrefix(s.Subnet)
	b := &strings.Builder{}
	w := func(f string, a ...any) { fmt.Fprintf(b, f+"\n", a...) }
	w("# Written by Cosmos (plan 56). Changes here are overwritten.")
	w("port %d", s.Port)
	w("proto udp4")
	w("dev tun0")
	w("topology subnet")
	// nopool: every client has its fixed address in its ccd file
	w("server %s %s nopool", sub.Addr(), mask24())
	w("ca %s/ca.crt", confDir)
	w("cert %s/server.crt", confDir)
	w("key %s/server.key", confDir)
	w("dh none")
	w("crl-verify %s/crl.pem", confDir)
	// anything without this wrapping is dropped unanswered: scans see nothing
	w("tls-crypt-v2 %s/tc2-server.key", confDir)
	w("tls-version-min 1.2")
	w("tls-cert-profile preferred")
	w("data-ciphers AES-256-GCM:CHACHA20-POLY1305")
	w("remote-cert-tls client")
	w("client-config-dir %s/ccd", confDir)
	// a certificate without its ccd file (deleted, disabled) is refused
	w("ccd-exclusive")
	// Cosmos decides every connection (password, 2FA, lockout)
	w("management %s unix", mgmtSocket)
	w("management-client-auth")
	w("auth-user-pass-optional")
	w("auth-gen-token 43200 3600 external-auth")
	// limits on new sessions (scans that have the key, floods, reflection)
	w("connect-freq 10 60")
	w("max-clients 128")
	w("keepalive 10 60")
	w("persist-key")
	w("persist-tun")
	w("user nobody")
	w("group nobody")
	w("explicit-exit-notify 1")
	w("verb 3")
	w("mute 20")
	return b.String(), nil
}

// CCD is a client's file in ccd/.
func CCD(s Settings, c Client) (string, error) {
	sub, err := netip.ParsePrefix(s.Subnet)
	if err != nil {
		return "", err
	}
	if err := c.validate(sub); err != nil {
		return "", err
	}
	b := &strings.Builder{}
	fmt.Fprintf(b, "ifconfig-push %s %s\n", c.Address, mask24())
	if c.Traffic == TrafficAll {
		b.WriteString("push \"redirect-gateway def1 bypass-dhcp\"\n")
	} else {
		for _, h := range s.Home {
			p := netip.MustParsePrefix(h)
			fmt.Fprintf(b, "push \"route %s %s\"\n", p.Addr(), prefixMask(p))
		}
	}
	for _, d := range s.DNS {
		fmt.Fprintf(b, "push \"dhcp-option DNS %s\"\n", d)
	}
	return b.String(), nil
}

func prefixMask(p netip.Prefix) string {
	m := uint32(0xffffffff) << (32 - p.Bits())
	if p.Bits() == 0 {
		m = 0
	}
	return fmt.Sprintf("%d.%d.%d.%d", m>>24, m>>16&0xff, m>>8&0xff, m&0xff)
}

// FirewallRules is the container's iptables-restore input: NAT out of the
// tunnel, and in FORWARD only what each client may reach (a "home" client
// that adds routes of its own still reaches only the home networks).
func FirewallRules(s Settings, clients []Client) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	sub := netip.MustParsePrefix(s.Subnet)
	active := []Client{}
	for _, c := range clients {
		if c.Revoked != 0 || c.Disabled {
			continue
		}
		if err := c.validate(sub); err != nil {
			return "", err
		}
		active = append(active, c)
	}
	sort.Slice(active, func(i, j int) bool { return active[i].Address < active[j].Address })
	b := &strings.Builder{}
	w := func(f string, a ...any) { fmt.Fprintf(b, f+"\n", a...) }
	// the nat table is replaced whole, Docker's embedded-DNS rules with it:
	// nothing in the container resolves names (OpenVPN listens, never looks up)
	w("*nat")
	w(":PREROUTING ACCEPT [0:0]")
	w(":INPUT ACCEPT [0:0]")
	w(":OUTPUT ACCEPT [0:0]")
	w(":POSTROUTING ACCEPT [0:0]")
	w("-A POSTROUTING -s %s ! -o tun0 -j MASQUERADE", sub)
	w("COMMIT")
	w("*filter")
	w(":INPUT ACCEPT [0:0]")
	w(":FORWARD DROP [0:0]")
	w(":OUTPUT ACCEPT [0:0]")
	// the container itself (management, DNS of the container) from the tunnel: only the server's address answers pings
	w("-A INPUT -i tun0 -p icmp -j ACCEPT")
	w("-A INPUT -i tun0 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT")
	w("-A INPUT -i tun0 -j DROP")
	w("-A FORWARD -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT")
	w("-A FORWARD -m conntrack --ctstate INVALID -j DROP")
	for _, c := range active {
		if c.Traffic == TrafficAll {
			w("-A FORWARD -i tun0 -s %s/32 ! -d %s -j ACCEPT", c.Address, sub)
			continue
		}
		for _, h := range s.Home {
			w("-A FORWARD -i tun0 -s %s/32 -d %s -j ACCEPT", c.Address, h)
		}
	}
	w("COMMIT")
	return b.String(), nil
}

// Profile is the .ovpn file a client imports: everything inline.
type ProfileKeys struct {
	CA, Cert, Key, TLSCryptV2 string
}

func Profile(s Settings, c Client, k ProfileKeys) (string, error) {
	sub, err := netip.ParsePrefix(s.Subnet)
	if err != nil {
		return "", err
	}
	if err := s.Validate(); err != nil {
		return "", err
	}
	if err := c.validate(sub); err != nil {
		return "", err
	}
	for _, part := range []string{k.CA, k.Cert, k.Key, k.TLSCryptV2} {
		if !strings.HasPrefix(part, "-----BEGIN ") || strings.Contains(part, "</") {
			return "", errors.New("a key of the profile is not readable")
		}
	}
	b := &strings.Builder{}
	w := func(f string, a ...any) { fmt.Fprintf(b, f+"\n", a...) }
	w("# Cosmos VPN profile for %s", c.ID)
	w("client")
	w("dev tun")
	w("proto udp")
	w("remote %s %d", s.Hostname, s.Port)
	w("resolv-retry infinite")
	w("nobind")
	w("persist-key")
	w("persist-tun")
	w("remote-cert-tls server")
	w("verify-x509-name %s name", serverCN)
	// tell the server when leaving: the connection ends at once in the panel
	w("explicit-exit-notify 2")
	w("tls-version-min 1.2")
	w("data-ciphers AES-256-GCM:CHACHA20-POLY1305")
	w("verb 3")
	if c.Auth != AuthCert {
		w("auth-user-pass")
		w("auth-nocache")
	}
	if c.Auth == AuthPassword2FA {
		w("static-challenge \"2FA code\" 1")
	}
	w("<ca>\n%s</ca>", ensureNL(k.CA))
	w("<cert>\n%s</cert>", ensureNL(k.Cert))
	w("<key>\n%s</key>", ensureNL(k.Key))
	w("<tls-crypt-v2>\n%s</tls-crypt-v2>", ensureNL(k.TLSCryptV2))
	return b.String(), nil
}

func ensureNL(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// ProposeSubnet gives the first 10.N.0.0/24 (N from 8) that overlaps none
// of the networks in use (the host's interfaces, Docker's networks, the LAN).
func ProposeSubnet(used []netip.Prefix) string {
	for n := 8; n < 255; n++ {
		p := netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(n), 0, 0}), 24)
		free := true
		for _, u := range used {
			if u.Overlaps(p) {
				free = false
				break
			}
		}
		if free {
			return p.String()
		}
	}
	return ""
}

// NextAddress is the lowest free client address (from .10; .1 is the
// server, .2 to .9 kept free).
func NextAddress(subnet string, clients []Client) (string, error) {
	sub, err := netip.ParsePrefix(subnet)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, c := range clients {
		taken[c.Address] = true // revoked ones too: their history names the address
	}
	a := sub.Addr()
	for i := 0; i < 10; i++ {
		a = a.Next()
	}
	for ; sub.Contains(a); a = a.Next() {
		if a.As4()[3] == 255 {
			break
		}
		if !taken[a.String()] {
			return a.String(), nil
		}
	}
	return "", errors.New("the tunnel's network has no free address left")
}
