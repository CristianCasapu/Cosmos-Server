package openvpn

// What Cosmos writes for the container (plan 56): server.conf, a file per
// client in ccd/ (its address and what it may reach), the firewall rules, and
// the profile a client imports. Every value that goes into these texts is
// checked here, whatever the routes checked before: a line break in a name
// would be a new configuration directive.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Folder inside the container where Cosmos's files are mounted (read-only).
const confDir = "/etc/openvpn/cosmos"

// The management sockets, inside the container: the modern server's and the
// compatibility server's (plan 57).
const (
	mgmtSocket       = "/run/openvpn-mgmt/mgmt.sock"
	mgmtSocketCompat = "/run/openvpn-mgmt/mgmt-compat.sock"
)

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
	// The compatibility server (plan 57), for devices whose OpenVPN is
	// older than 2.5 (routers' stock firmware): its own UDP port and /24,
	// chosen by Cosmos when the first such device is added and kept then.
	// It listens only while such a device exists (CompatActive).
	CompatPort   int    `json:",omitempty"`
	CompatSubnet string `json:",omitempty"`
	// UpdateHour: the local hour (0-23) at which a new image of the server
	// is applied by itself (plan 58); nil is 4 (04:00).
	UpdateHour *int `json:",omitempty"`
}

// DefaultUpdateHour is the hour of the automatic update when none is set.
const DefaultUpdateHour = 4

// Hour is the automatic update's hour.
func (s Settings) Hour() int {
	if s.UpdateHour == nil {
		return DefaultUpdateHour
	}
	return *s.UpdateHour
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
	// Compat: an older device (OpenVPN 2.3/2.4), served by the
	// compatibility server; set when the device is made (plan 57).
	Compat bool `json:",omitempty"`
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
	if s.CompatPort != 0 || s.CompatSubnet != "" {
		if s.CompatPort < 1024 || s.CompatPort > 65535 || s.CompatPort == 1194 || s.CompatPort == s.Port {
			return errors.New("the compatibility port must be between 1024 and 65535, not 1194 and not the main port")
		}
		cs, err := netip.ParsePrefix(s.CompatSubnet)
		if err != nil || !cs.Addr().Is4() || cs.Bits() != 24 || cs.Masked() != cs || !cs.Addr().IsPrivate() {
			return errors.New("the compatibility tunnel's network must be a private /24")
		}
		if cs.Overlaps(sub) {
			return errors.New("the compatibility tunnel's network overlaps the tunnel's network")
		}
		for _, h := range s.Home {
			if netip.MustParsePrefix(h).Overlaps(cs) {
				return fmt.Errorf("the home network %s overlaps the compatibility tunnel's network", h)
			}
		}
	}
	if s.UpdateHour != nil && (*s.UpdateHour < 0 || *s.UpdateHour > 23) {
		return errors.New("the update hour must be between 0 and 23")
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

// subnetOf is the tunnel network a client's address is in.
func (s Settings) subnetOf(c Client) (netip.Prefix, error) {
	if c.Compat {
		if s.CompatPort == 0 {
			return netip.Prefix{}, errors.New("the compatibility server is not set up")
		}
		return netip.ParsePrefix(s.CompatSubnet)
	}
	return netip.ParsePrefix(s.Subnet)
}

// CompatActive: a compatible device exists that is not revoked, so the
// compatibility server listens.
func CompatActive(s Settings, clients []Client) bool {
	if s.CompatPort == 0 {
		return false
	}
	for _, c := range clients {
		if c.Compat && c.Revoked == 0 {
			return true
		}
	}
	return false
}

func (c Client) validate(s Settings) error {
	sub, err := s.subnetOf(c)
	if err != nil {
		return err
	}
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

// serverCommon is what both servers share: the certificates, the CRL, the
// per-client files, Cosmos deciding every connection, the limits.
func serverCommon(w func(string, ...any), ccd, socket string) {
	w("ca %s/ca.crt", confDir)
	w("cert %s/server.crt", confDir)
	w("key %s/server.key", confDir)
	w("dh none")
	w("crl-verify %s/crl.pem", confDir)
	w("tls-version-min 1.2")
	w("remote-cert-tls client")
	w("client-config-dir %s/%s", confDir, ccd)
	// a certificate without its ccd file (deleted, disabled, or a device of
	// the other server) is refused
	w("ccd-exclusive")
	// Cosmos decides every connection (password, 2FA, lockout)
	w("management %s unix", socket)
	w("management-client-auth")
	w("auth-user-pass-optional")
}

func serverTail(w func(string, ...any)) {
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
}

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
	serverCommon(w, "ccd", mgmtSocket)
	// anything without this wrapping is dropped unanswered: scans see nothing
	w("tls-crypt-v2 %s/tc2-server.key", confDir)
	w("tls-cert-profile preferred")
	w("data-ciphers AES-256-GCM:CHACHA20-POLY1305")
	w("auth-gen-token 43200 3600 external-auth")
	serverTail(w)
	return b.String(), nil
}

// ServerCompatConf is the compatibility server's configuration (plan 57):
// for OpenVPN 2.3/2.4 clients (routers' stock firmware), which know neither
// tls-crypt-v2 nor data-ciphers. tls-auth signs every packet with a key
// the devices share: without it nothing is answered, so scans still see
// nothing. The data channel is AES-256-GCM for 2.4, AES-256-CBC with
// HMAC-SHA256 for 2.3.
func ServerCompatConf(s Settings) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	if s.CompatPort == 0 {
		return "", errors.New("the compatibility server is not set up")
	}
	sub := netip.MustParsePrefix(s.CompatSubnet)
	b := &strings.Builder{}
	w := func(f string, a ...any) { fmt.Fprintf(b, f+"\n", a...) }
	w("# Written by Cosmos (plan 57: devices with OpenVPN 2.3/2.4). Changes here are overwritten.")
	w("port %d", s.CompatPort)
	w("proto udp4")
	w("dev tun1")
	w("topology subnet")
	w("server %s %s nopool", sub.Addr(), mask24())
	serverCommon(w, "ccd-compat", mgmtSocketCompat)
	w("tls-auth %s/ta.key 0", confDir)
	w("data-ciphers AES-256-GCM:AES-256-CBC")
	w("data-ciphers-fallback AES-256-CBC")
	w("auth SHA256")
	// no auth-gen-token (2.3 does not know a pushed auth-token) and no
	// renegotiation started here: a 2FA code cannot be asked again
	w("reneg-sec 0")
	serverTail(w)
	return b.String(), nil
}

// CCD is a client's file in ccd/ (ccd-compat/ for a compatible device).
func CCD(s Settings, c Client) (string, error) {
	if err := c.validate(s); err != nil {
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
// tunnels, and in FORWARD only what each client may reach (a "home" client
// that adds routes of its own still reaches only the home networks). A
// client's rules name its own tunnel (tun0, or tun1 for a compatible one).
func FirewallRules(s Settings, clients []Client) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	type tunnel struct {
		dev string
		sub netip.Prefix
	}
	tunnels := []tunnel{{"tun0", netip.MustParsePrefix(s.Subnet)}}
	if CompatActive(s, clients) {
		tunnels = append(tunnels, tunnel{"tun1", netip.MustParsePrefix(s.CompatSubnet)})
	}
	active := []Client{}
	for _, c := range clients {
		if c.Revoked != 0 || c.Disabled {
			continue
		}
		if err := c.validate(s); err != nil {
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
	for _, t := range tunnels {
		w("-A POSTROUTING -s %s ! -o %s -j MASQUERADE", t.sub, t.dev)
	}
	w("COMMIT")
	w("*filter")
	w(":INPUT ACCEPT [0:0]")
	w(":FORWARD DROP [0:0]")
	w(":OUTPUT ACCEPT [0:0]")
	// the container itself from the tunnels: only the server's address answers pings
	for _, t := range tunnels {
		w("-A INPUT -i %s -p icmp -j ACCEPT", t.dev)
		w("-A INPUT -i %s -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT", t.dev)
		w("-A INPUT -i %s -j DROP", t.dev)
	}
	w("-A FORWARD -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT")
	w("-A FORWARD -m conntrack --ctstate INVALID -j DROP")
	for _, c := range active {
		dev, sub := "tun0", netip.MustParsePrefix(s.Subnet)
		if c.Compat {
			dev, sub = "tun1", netip.MustParsePrefix(s.CompatSubnet)
		}
		if c.Traffic == TrafficAll {
			// everywhere but the other clients of its tunnel
			w("-A FORWARD -i %s -s %s/32 ! -d %s -j ACCEPT", dev, c.Address, sub)
			continue
		}
		for _, h := range s.Home {
			w("-A FORWARD -i %s -s %s/32 -d %s -j ACCEPT", dev, c.Address, h)
		}
	}
	w("COMMIT")
	return b.String(), nil
}

// Profile is the .ovpn file a client imports: everything inline.
type ProfileKeys struct {
	CA, Cert, Key string
	TLSCryptV2    string // a modern device's own key
	TLSAuth       string // the compatibility server's shared key (plan 57)
}

func Profile(s Settings, c Client, k ProfileKeys) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	if err := c.validate(s); err != nil {
		return "", err
	}
	parts := []string{k.CA, k.Cert, k.Key}
	if c.Compat {
		if err := checkTLSAuth(k.TLSAuth); err != nil {
			return "", err
		}
	} else {
		parts = append(parts, k.TLSCryptV2)
	}
	for _, part := range parts {
		if !strings.HasPrefix(part, "-----BEGIN ") || strings.Contains(part, "</") {
			return "", errors.New("a key of the profile is not readable")
		}
	}
	b := &strings.Builder{}
	w := func(f string, a ...any) { fmt.Fprintf(b, f+"\n", a...) }
	w("# Cosmos VPN profile for %s", c.ID)
	if c.Compat {
		w("# For devices with OpenVPN 2.3/2.4 (routers' stock firmware)")
	}
	w("client")
	w("dev tun")
	w("proto udp")
	port := s.Port
	if c.Compat {
		port = s.CompatPort
	}
	w("remote %s %d", s.Hostname, port)
	w("resolv-retry infinite")
	w("nobind")
	w("persist-key")
	w("persist-tun")
	w("remote-cert-tls server")
	w("verify-x509-name %s name", serverCN)
	// tell the server when leaving: the connection ends at once in the panel
	w("explicit-exit-notify 2")
	w("tls-version-min 1.2")
	if c.Compat {
		// only what OpenVPN 2.3 knows
		w("cipher AES-256-CBC")
		w("auth SHA256")
		w("key-direction 1")
		if c.Auth == AuthPassword2FA {
			// a renegotiation would ask a new code nobody types
			w("reneg-sec 0")
		}
	} else {
		w("data-ciphers AES-256-GCM:CHACHA20-POLY1305")
	}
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
	if c.Compat {
		w("<tls-auth>\n%s</tls-auth>", ensureNL(k.TLSAuth))
	} else {
		w("<tls-crypt-v2>\n%s</tls-crypt-v2>", ensureNL(k.TLSCryptV2))
	}
	return b.String(), nil
}

// NewTLSAuthKey makes an OpenVPN static key (V1, 2048 bits), the format of
// "openvpn --genkey secret", for the compatibility server's tls-auth.
func NewTLSAuthKey() (string, error) {
	raw := make([]byte, 256)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	b := &strings.Builder{}
	b.WriteString("#\n# 2048 bit OpenVPN static key\n#\n-----BEGIN OpenVPN Static key V1-----\n")
	for i := 0; i < 256; i += 16 {
		b.WriteString(hex.EncodeToString(raw[i:i+16]) + "\n")
	}
	b.WriteString("-----END OpenVPN Static key V1-----\n")
	return b.String(), nil
}

func checkTLSAuth(k string) error {
	if !strings.Contains(k, "-----BEGIN OpenVPN Static key V1-----\n") || !strings.HasSuffix(k, "-----END OpenVPN Static key V1-----\n") || strings.Contains(k, "</") {
		return errors.New("the compatibility key is not readable")
	}
	return nil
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
