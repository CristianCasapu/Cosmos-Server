package openvpn

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer plays OpenVPN's side of the management socket.
type fakeServer struct {
	t     *testing.T
	conn  net.Conn
	r     *bufio.Reader
	mu    sync.Mutex
	got   []string
	gotCh chan string
}

func startFake(t *testing.T, h Handler) (*Mgmt, *fakeServer) {
	t.Helper()
	a, b := net.Pipe()
	f := &fakeServer{t: t, conn: b, r: bufio.NewReader(b), gotCh: make(chan string, 50)}
	go func() {
		f.send(">INFO:OpenVPN Management Interface Version 5 -- type 'help' for more info")
		for {
			line, err := f.r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			f.gotCh <- line
			switch {
			case line == "status 3":
				f.send("TITLE\tOpenVPN 2.6.23")
				f.send("HEADER\tCLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tVirtual IPv6 Address\tBytes Received\tBytes Sent\tConnected Since\tConnected Since (time_t)\tUsername\tClient ID\tPeer ID\tData Channel Cipher")
				f.send("CLIENT_LIST\tphone-00000001\t203.0.113.5:51000\t10.8.0.10\t\t1200\t3400\t2026-11-30 10:00:00\t1795000000\tadmin\t7\t0\tAES-256-GCM")
				f.send("END")
			case strings.HasPrefix(line, "nonsense"):
				f.send("ERROR: unknown command, enter 'help' for more options")
			default:
				f.send("SUCCESS: " + line)
			}
		}
	}()
	m, err := newMgmt(a, h, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(); b.Close() })
	if l := f.next(); l != "bytecount 10" {
		t.Fatalf("first command %q", l)
	}
	return m, f
}

func (f *fakeServer) send(l string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.conn.Write([]byte(l + "\r\n"))
}

func (f *fakeServer) next() string {
	select {
	case l := <-f.gotCh:
		return l
	case <-time.After(5 * time.Second):
		f.t.Fatal("no command came")
		return ""
	}
}

func (f *fakeServer) event(kind, cid, kid string, env map[string]string) {
	head := ">CLIENT:" + kind + "," + cid
	if kid != "" {
		head += "," + kid
	}
	f.send(head)
	for k, v := range env {
		f.send(">CLIENT:ENV," + k + "=" + v)
	}
	f.send(">CLIENT:ENV,END")
}

type nopHandler struct{}

func (nopHandler) ClientEvent(*Mgmt, ClientEvent) {}
func (nopHandler) ByteCount(string, int64, int64) {}

func TestMgmtCommandsAndStatus(t *testing.T) {
	m, f := startFake(t, nopHandler{})
	conns, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	f.next()
	if len(conns) != 1 || conns[0].CommonName != "phone-00000001" || conns[0].BytesOut != 3400 || conns[0].CID != "7" || conns[0].Cipher != "AES-256-GCM" {
		t.Fatalf("%+v", conns)
	}
	if err := m.Deny("3", "1", "bad \"x\"\nclient-kill 1"); err != nil {
		t.Fatal(err)
	}
	if l := f.next(); l != `client-deny 3 1 "bad  x  client-kill 1"` {
		t.Fatalf("deny sent %q", l)
	}
	if err := m.Allow("3; x", "1"); err == nil {
		t.Fatal("a non-numeric id sent")
	}
	if _, err := m.command("nonsense", false); err == nil {
		t.Fatal("ERROR not reported")
	}
	f.next()
	if _, err := m.command("a\nb", false); err == nil {
		t.Fatal("a line break sent")
	}
}

func setupService(t *testing.T) (*Service, Client, Client, Client) {
	t.Helper()
	SetBaseDir(filepath.Join(t.TempDir(), "openvpn"))
	fakeTC2(t)
	if _, err := Configure(testSettings()); err != nil {
		t.Fatal(err)
	}
	users := func(u string) bool { return u == "admin" }
	cert, _ := AddClient(NewClient{Name: "Router", Auth: AuthCert, Traffic: TrafficAll}, users)
	pw, _ := AddClient(NewClient{Name: "Laptop", User: "admin", Auth: AuthPassword, Traffic: TrafficHome}, users)
	tfa, _ := AddClient(NewClient{Name: "Phone", User: "admin", Auth: AuthPassword2FA, Traffic: TrafficHome}, users)
	pc, pt := CheckPassword, CheckTOTP
	CheckPassword = func(u, p string) bool { return u == "admin" && p == "right" }
	CheckTOTP = func(u, c string) bool { return u == "admin" && (c == "123456" || c == "654321") }
	t.Cleanup(func() { CheckPassword, CheckTOTP = pc, pt })
	return NewService(), cert, pw, tfa
}

func scrv(pw, code string) string {
	return "SCRV1:" + base64.StdEncoding.EncodeToString([]byte(pw)) + ":" + base64.StdEncoding.EncodeToString([]byte(code))
}

func TestDecisions(t *testing.T) {
	s, cert, pw, tfa := setupService(t)
	st, _ := Load()
	at := time.Now()
	ev := func(cn, user, pass, ip string) ClientEvent {
		return ClientEvent{Kind: "CONNECT", Env: map[string]string{"common_name": cn, "username": user, "password": pass, "untrusted_ip": ip}}
	}
	cases := []struct {
		name string
		ev   ClientEvent
		ok   bool
	}{
		{"cert only", ev(cert.ID, "", "", "198.51.100.1"), true},
		{"unknown cn", ev("ghost-00000000", "", "", "198.51.100.1"), false},
		{"password right", ev(pw.ID, "admin", "right", "198.51.100.2"), true},
		{"password wrong", ev(pw.ID, "admin", "wrong", "198.51.100.3"), false},
		{"other user", ev(pw.ID, "eve", "right", "198.51.100.3"), false},
		{"2fa without code", ev(tfa.ID, "admin", "right", "198.51.100.4"), false},
		{"2fa right", ev(tfa.ID, "admin", scrv("right", "123456"), "198.51.100.4"), true},
		{"2fa code replayed", ev(tfa.ID, "admin", scrv("right", "123456"), "198.51.100.4"), false},
		{"2fa wrong code", ev(tfa.ID, "admin", scrv("right", "000000"), "198.51.100.5"), false},
		{"2fa wrong password", ev(tfa.ID, "admin", scrv("wrong", "654321"), "198.51.100.5"), false},
	}
	for _, c := range cases {
		if d := s.decide(c.ev, st, at); d.Allow != c.ok {
			t.Errorf("%s: allow=%v (%s)", c.name, d.Allow, d.Reason)
		}
	}
	tok := ev(tfa.ID, "admin", "token", "198.51.100.6")
	tok.Env["session_state"] = "Authenticated"
	if !s.decide(tok, st, at).Allow {
		t.Error("a valid session token refused")
	}
	tok.Env["session_state"] = "Expired"
	for i := 0; i < lockTries+1; i++ {
		if s.decide(tok, st, at).Allow {
			t.Error("an expired session token let in")
		}
	}
	if s.locks.locked("ip:198.51.100.6", at) {
		t.Error("expired tokens counted as wrong tries")
	}
	// lockout per address: 5 failures lock it, even the right password then
	ip := "203.0.113.9"
	var locked string
	for i := 0; i < lockTries; i++ {
		if l := s.decide(ev(pw.ID, "admin", "nope", ip), st, at).Locked; l != "" {
			locked = l
		}
	}
	if locked == "" {
		t.Fatal("five failures did not lock")
	}
	if s.decide(ev(pw.ID, "admin", "right", ip), st, at).Allow {
		t.Fatal("a locked address let in")
	}
	if s.decide(ev(cert.ID, "", "", ip), st, at).Allow {
		t.Fatal("a locked address let in with a certificate")
	}
	if !s.decide(ev(cert.ID, "", "", ip), st, at.Add(lockFor+time.Second)).Allow {
		t.Fatal("the lock did not end")
	}
	if len(s.Locks()) == 0 {
		t.Fatal("no lock listed")
	}
	s.Unlock()
	if len(s.Locks()) != 0 {
		t.Fatal("unlock left locks")
	}
	// disabled and revoked
	EditClient(cert.ID, func(c *Client) error { c.Disabled = true; return nil }, nil)
	st, _ = Load()
	if s.decide(ev(cert.ID, "", "", "198.51.100.1"), st, at).Allow {
		t.Fatal("a disabled client let in")
	}
	Revoke(pw.ID)
	st, _ = Load()
	if s.decide(ev(pw.ID, "admin", "right", "198.51.100.1"), st, at).Allow {
		t.Fatal("a revoked client let in")
	}
}

func TestServiceOverManagement(t *testing.T) {
	s, cert, pw, _ := setupService(t)
	pushed := map[string][2]int64{}
	var pmu sync.Mutex
	notes := make(chan string, 10)
	SetHooks(func(id string, in, out int64) {
		pmu.Lock()
		p := pushed[id]
		pushed[id] = [2]int64{p[0] + in, p[1] + out}
		pmu.Unlock()
	}, func(kind string, f map[string]string) {
		if kind == "vpn.locked" {
			notes <- kind
		}
	}, nil)
	t.Cleanup(func() { SetHooks(nil, nil, nil) })
	m, f := startFake(t, linkHandler{s, s.links[0]})
	s.mu.Lock()
	s.links[0].mgmt = m
	s.mu.Unlock()

	f.event("CONNECT", "1", "0", map[string]string{"common_name": cert.ID, "untrusted_ip": "198.51.100.1"})
	if l := f.next(); l != "client-auth-nt 1 0" {
		t.Fatalf("got %q", l)
	}
	f.event("CONNECT", "2", "0", map[string]string{"common_name": pw.ID, "username": "admin", "password": "bad", "untrusted_ip": "198.51.100.2"})
	if l := f.next(); !strings.HasPrefix(l, "client-deny 2 0 ") {
		t.Fatalf("got %q", l)
	}
	f.event("ESTABLISHED", "1", "", map[string]string{"common_name": cert.ID, "untrusted_ip": "198.51.100.1", "ifconfig_pool_remote_ip": cert.Address})
	waitFor(t, func() bool { o, _ := s.Sessions(); return len(o) == 1 })
	f.send(">BYTECOUNT_CLI:1,1000,5000")
	f.send(">BYTECOUNT_CLI:1,1500,9000")
	f.send(">BYTECOUNT_CLI:99,1,1") // unknown cid: ignored
	waitFor(t, func() bool { pmu.Lock(); defer pmu.Unlock(); return pushed[cert.ID] == [2]int64{1500, 9000} })
	if err := s.Disconnect(cert.ID); err != nil {
		t.Fatal(err)
	}
	if l := f.next(); l != "kill "+cert.ID {
		t.Fatalf("got %q", l)
	}
	f.event("DISCONNECT", "1", "", map[string]string{"common_name": cert.ID, "bytes_received": "2000", "bytes_sent": "9500"})
	waitFor(t, func() bool { o, e := s.Sessions(); return len(o) == 0 && len(e) == 1 })
	pmu.Lock()
	if pushed[cert.ID] != [2]int64{2000, 9500} {
		t.Fatalf("traffic %v", pushed[cert.ID])
	}
	pmu.Unlock()
	_, ended := s.Sessions()
	if ended[0].Name != "Router" || ended[0].Ended == 0 || ended[0].VirtualIP != cert.Address {
		t.Fatalf("%+v", ended[0])
	}
	// five bad tries: a lockout notification
	for i := 0; i < lockTries; i++ {
		f.event("CONNECT", fmt.Sprint(10+i), "0", map[string]string{"common_name": pw.ID, "username": "admin", "password": "bad", "untrusted_ip": "198.51.100.7"})
		f.next()
	}
	// the earlier bad try from .2 makes the client's fifth failure come at
	// the fourth try (the client locks), the fifth locks the address
	for i := 0; i < 2; i++ {
		select {
		case k := <-notes:
			if k != "vpn.locked" {
				t.Fatalf("notification %s", k)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("lockout notification %d missing", i+1)
		}
	}
	m.Close()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

// The two servers (plan 57): a device on the compatibility server is
// answered, counted and listed like one on the modern server; the same
// client id on both servers stays two sessions; a disconnection asks both.
func TestServiceOverTwoServers(t *testing.T) {
	s, cert, _, _ := setupService(t)
	pushed := map[string]int64{}
	var pmu sync.Mutex
	SetHooks(func(id string, in, out int64) { pmu.Lock(); pushed[id] += in + out; pmu.Unlock() }, nil, nil)
	t.Cleanup(func() { SetHooks(nil, nil, nil) })
	m0, f0 := startFake(t, linkHandler{s, s.links[0]})
	m1, f1 := startFake(t, linkHandler{s, s.links[1]})
	s.mu.Lock()
	s.links[0].mgmt, s.links[1].mgmt = m0, m1
	s.mu.Unlock()
	if !s.Connected() || !s.CompatConnected() {
		t.Fatal("not connected")
	}
	f1.event("CONNECT", "1", "0", map[string]string{"common_name": cert.ID, "untrusted_ip": "198.51.100.9"})
	if l := f1.next(); l != "client-auth-nt 1 0" {
		t.Fatalf("compat server got %q", l)
	}
	f0.event("ESTABLISHED", "1", "", map[string]string{"common_name": "other", "untrusted_ip": "198.51.100.1", "ifconfig_pool_remote_ip": "10.8.0.11"})
	f1.event("ESTABLISHED", "1", "", map[string]string{"common_name": cert.ID, "untrusted_ip": "198.51.100.9", "ifconfig_pool_remote_ip": "10.9.0.10"})
	waitFor(t, func() bool { o, _ := s.Sessions(); return len(o) == 2 })
	f1.send(">BYTECOUNT_CLI:1,100,200")
	waitFor(t, func() bool { pmu.Lock(); defer pmu.Unlock(); return pushed[cert.ID] == 300 })
	pmu.Lock()
	if pushed["other"] != 0 {
		t.Fatal("the compat server's counts went to the modern server's session of the same CID")
	}
	pmu.Unlock()
	if err := s.Disconnect(cert.ID); err != nil {
		t.Fatal(err)
	}
	if l := f0.next(); l != "kill "+cert.ID {
		t.Fatalf("modern server got %q", l)
	}
	if l := f1.next(); l != "kill "+cert.ID {
		t.Fatalf("compat server got %q", l)
	}
}
