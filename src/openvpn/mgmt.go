package openvpn

// The management interface of the server (plan 56): one connection over the
// unix socket in mgmt/, kept open and opened again when the container
// restarts. Through it Cosmos answers every connection (client-auth-nt or
// client-deny), counts each client's bytes (bytecount), lists the
// connections (status 3) and ends one (client-kill).
//
// Lines that start with '>' are notifications; every other line answers the
// oldest command still waiting. Decisions that take time (bcrypt) run beside
// the reader, never in it.

import (
	"bufio"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ClientEvent is a >CLIENT: notification with its environment.
type ClientEvent struct {
	Kind string // CONNECT, REAUTH, ESTABLISHED, DISCONNECT, ADDRESS, CR_RESPONSE
	CID  string
	KID  string
	Env  map[string]string
}

// Handler receives what the server tells.
type Handler interface {
	ClientEvent(m *Mgmt, ev ClientEvent)
	ByteCount(cid string, in, out int64)
}

type pending struct {
	multi bool // ends at END
	lines []string
	done  chan []string
}

// Mgmt is one connection.
type Mgmt struct {
	conn    net.Conn
	wmu     sync.Mutex
	pmu     sync.Mutex
	queue   []*pending
	handler Handler
	closed  chan struct{}
	once    sync.Once
	// ESTABLISHED and DISCONNECT go to the handler in the order OpenVPN
	// told them (review 4: a fast disconnect overtook its establishment);
	// CONNECT and REAUTH each run beside it (a password check takes a second)
	ordered chan ClientEvent
}

// Dial connects and starts reading. bytecountSeconds 0 leaves it off.
func Dial(socket string, h Handler, bytecountSeconds int) (*Mgmt, error) {
	c, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return nil, err
	}
	return newMgmt(c, h, bytecountSeconds)
}

func newMgmt(c net.Conn, h Handler, bytecountSeconds int) (*Mgmt, error) {
	m := &Mgmt{conn: c, handler: h, closed: make(chan struct{}), ordered: make(chan ClientEvent, 256)}
	go m.read()
	go func() {
		for {
			select {
			case ev := <-m.ordered:
				m.handler.ClientEvent(m, ev)
			case <-m.closed:
				return
			}
		}
	}()
	if bytecountSeconds > 0 {
		if _, err := m.command("bytecount "+strconv.Itoa(bytecountSeconds), false); err != nil {
			m.Close()
			return nil, err
		}
	}
	return m, nil
}

// Closed is closed when the connection ends.
func (m *Mgmt) Closed() <-chan struct{} { return m.closed }

func (m *Mgmt) Close() {
	m.once.Do(func() {
		m.conn.Close()
		close(m.closed)
		m.pmu.Lock()
		for _, p := range m.queue {
			close(p.done)
		}
		m.queue = nil
		m.pmu.Unlock()
	})
}

func (m *Mgmt) read() {
	defer m.Close()
	sc := bufio.NewScanner(m.conn)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var ev *ClientEvent
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, ">") {
			ev = m.notification(line, ev)
			continue
		}
		m.pmu.Lock()
		if len(m.queue) == 0 {
			m.pmu.Unlock()
			continue // the banner, or an answer nobody waits for
		}
		p := m.queue[0]
		finished := false
		if p.multi {
			if line == "END" {
				finished = true
			} else if strings.HasPrefix(line, "ERROR:") && len(p.lines) == 0 {
				p.lines = append(p.lines, line)
				finished = true
			} else {
				p.lines = append(p.lines, line)
			}
		} else if strings.HasPrefix(line, "SUCCESS:") || strings.HasPrefix(line, "ERROR:") {
			p.lines = append(p.lines, line)
			finished = true
		}
		if finished {
			m.queue = m.queue[1:]
			p.done <- p.lines
			close(p.done)
		}
		m.pmu.Unlock()
	}
}

// notification handles one '>' line; a >CLIENT: event is gathered until
// its >CLIENT:ENV,END.
func (m *Mgmt) notification(line string, ev *ClientEvent) *ClientEvent {
	switch {
	case strings.HasPrefix(line, ">CLIENT:ENV,"):
		if ev == nil {
			return nil
		}
		kv := strings.TrimPrefix(line, ">CLIENT:ENV,")
		if kv == "END" {
			done := *ev
			switch done.Kind {
			case "CONNECT", "REAUTH", "CR_RESPONSE":
				go m.handler.ClientEvent(m, done)
			default:
				select {
				case m.ordered <- done:
				case <-m.closed:
				}
			}
			return nil
		}
		if i := strings.IndexByte(kv, '='); i > 0 {
			ev.Env[kv[:i]] = kv[i+1:]
		}
		return ev
	case strings.HasPrefix(line, ">CLIENT:"):
		f := strings.Split(strings.TrimPrefix(line, ">CLIENT:"), ",")
		e := &ClientEvent{Kind: f[0], Env: map[string]string{}}
		if len(f) > 1 {
			e.CID = f[1]
		}
		if len(f) > 2 && (e.Kind == "CONNECT" || e.Kind == "REAUTH" || e.Kind == "CR_RESPONSE") {
			e.KID = f[2]
		}
		if e.Kind == "ADDRESS" {
			return nil // no ENV block follows
		}
		return e
	case strings.HasPrefix(line, ">BYTECOUNT_CLI:"):
		f := strings.Split(strings.TrimPrefix(line, ">BYTECOUNT_CLI:"), ",")
		if len(f) == 3 {
			in, e1 := strconv.ParseInt(f[1], 10, 64)
			out, e2 := strconv.ParseInt(f[2], 10, 64)
			if e1 == nil && e2 == nil {
				m.handler.ByteCount(f[0], in, out)
			}
		}
	}
	return ev
}

var errClosed = errors.New("the VPN's management connection is closed")

func (m *Mgmt) command(cmd string, multi bool) ([]string, error) {
	if strings.ContainsAny(cmd, "\r\n") {
		return nil, errors.New("invalid management command")
	}
	p := &pending{multi: multi, done: make(chan []string, 1)}
	m.wmu.Lock()
	m.pmu.Lock()
	select {
	case <-m.closed:
		m.pmu.Unlock()
		m.wmu.Unlock()
		return nil, errClosed
	default:
	}
	m.queue = append(m.queue, p)
	m.pmu.Unlock()
	m.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := m.conn.Write([]byte(cmd + "\n"))
	m.wmu.Unlock()
	if err != nil {
		m.Close()
		return nil, err
	}
	select {
	case lines, ok := <-p.done:
		if !ok {
			return nil, errClosed
		}
		if len(lines) > 0 && strings.HasPrefix(lines[len(lines)-1], "ERROR:") {
			return lines, errors.New(strings.TrimSpace(strings.TrimPrefix(lines[len(lines)-1], "ERROR:")))
		}
		return lines, nil
	case <-time.After(10 * time.Second):
		m.Close()
		return nil, errors.New("the VPN server did not answer")
	}
}

func numeric(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// quoteArg makes a reason safe as one argument (no quotes, no line breaks).
func quoteArg(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r < 32 {
			return ' '
		}
		return r
	}, s)
	return "\"" + s + "\""
}

// Allow lets a connection in.
func (m *Mgmt) Allow(cid, kid string) error {
	if !numeric(cid) || !numeric(kid) {
		return errors.New("invalid client reference")
	}
	_, err := m.command("client-auth-nt "+cid+" "+kid, false)
	return err
}

// Deny refuses it; reason is logged by OpenVPN, the client sees AUTH_FAILED.
func (m *Mgmt) Deny(cid, kid, reason string) error {
	if !numeric(cid) || !numeric(kid) {
		return errors.New("invalid client reference")
	}
	_, err := m.command("client-deny "+cid+" "+kid+" "+quoteArg(reason), false)
	return err
}

// Kill ends a connection by its id.
func (m *Mgmt) Kill(cid string) error {
	if !numeric(cid) {
		return errors.New("invalid client reference")
	}
	_, err := m.command("client-kill "+cid, false)
	return err
}

// KillName ends every connection of a certificate (review 4: by name, so a
// session Cosmos does not know of is ended too). No connection is no error.
func (m *Mgmt) KillName(commonName string) error {
	if !validCommonName(commonName) {
		return errors.New("invalid client reference")
	}
	_, err := m.command("kill "+commonName, false)
	if err != nil && strings.Contains(err.Error(), "not found") {
		return nil
	}
	return err
}

// Connection is a row of status 3.
type Connection struct {
	CommonName  string
	RealAddress string
	VirtualIP   string
	BytesIn     int64 // received by the server from the client
	BytesOut    int64
	Since       int64
	Username    string
	CID         string
	Cipher      string
}

// Status lists the open connections.
func (m *Mgmt) Status() ([]Connection, error) {
	lines, err := m.command("status 3", true)
	if err != nil {
		return nil, err
	}
	return parseStatus3(lines), nil
}

// parseStatus3 reads OpenVPN's status format 3 (tab separated):
// CLIENT_LIST CN Real Virtual Virtual6 BytesRecv BytesSent Since SinceT Username CID PeerID Cipher
func parseStatus3(lines []string) []Connection {
	out := []Connection{}
	for _, l := range lines {
		f := strings.Split(l, "\t")
		if len(f) < 11 || f[0] != "CLIENT_LIST" {
			continue
		}
		in, _ := strconv.ParseInt(f[5], 10, 64)
		o, _ := strconv.ParseInt(f[6], 10, 64)
		since, _ := strconv.ParseInt(f[8], 10, 64)
		c := Connection{CommonName: f[1], RealAddress: f[2], VirtualIP: f[3], BytesIn: in, BytesOut: o, Since: since, Username: f[9], CID: f[10]}
		if len(f) > 12 {
			c.Cipher = f[12]
		}
		if c.Username == "UNDEF" {
			c.Username = ""
		}
		out = append(out, c)
	}
	return out
}
