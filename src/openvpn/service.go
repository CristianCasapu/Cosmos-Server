package openvpn

// The running side (plan 56): keeps the management connection, answers the
// connections, follows the sessions and counts the traffic. What it tells
// the rest of Cosmos (metrics, notifications, logs) goes through the hooks
// below, set by src/fork_openvpn.go, so this package stays small and
// testable.

import (
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Hooks, set once by SetHooks (src/fork_openvpn.go; the tests). Nil hooks do nothing.
//
//	push:   the bytes of the last interval of a client (in = from the client, out = to it)
//	notify: tells the security record (kind is one of the vpn.* kinds)
//	log:    a line, level "info", "warn" or "error"
var (
	hookMu     sync.RWMutex
	pushHook   func(clientID string, in, out int64)
	notifyHook func(kind string, fields map[string]string)
	logHook    func(level, msg string)
)

// SetHooks sets the three hooks.
func SetHooks(push func(string, int64, int64), notify func(string, map[string]string), log func(string, string)) {
	hookMu.Lock()
	pushHook, notifyHook, logHook = push, notify, log
	hookMu.Unlock()
}

func logf(level, msg string) {
	hookMu.RLock()
	h := logHook
	hookMu.RUnlock()
	if h != nil {
		h(level, msg)
	}
}

func notify(kind string, fields map[string]string) {
	hookMu.RLock()
	h := notifyHook
	hookMu.RUnlock()
	if h != nil {
		h(kind, fields)
	}
}

func pushTraffic(id string, in, out int64) {
	hookMu.RLock()
	h := pushHook
	hookMu.RUnlock()
	if h != nil {
		h(id, in, out)
	}
}

// Session is a connection, open or ended.
type Session struct {
	ClientID    string
	Name        string
	RealAddress string
	VirtualIP   string
	Since       int64
	Ended       int64 `json:",omitempty"`
	BytesIn     int64
	BytesOut    int64
	cid         string
}

const historySize = 500

// link is the management connection to one of the two servers: the modern
// one and the compatibility one (plan 57). Each has its own client ids.
type link struct {
	name   string
	socket func() string
	mgmt   *Mgmt
	since  time.Time           // when mgmt connected
	open   map[string]*Session // by OpenVPN's client id (CID) on this server
}

// linkHandler gives a link's events to the service.
type linkHandler struct {
	s *Service
	l *link
}

func (h linkHandler) ClientEvent(m *Mgmt, ev ClientEvent) { h.s.clientEvent(h.l, m, ev) }
func (h linkHandler) ByteCount(cid string, in, out int64) { h.s.byteCount(h.l, cid, in, out) }

// Service is the running VPN side of Cosmos.
type Service struct {
	locks *lockout
	codes usedCodes

	mu       sync.Mutex
	links    []*link // [0] the modern server, [1] the compatibility server
	history  []Session
	lastSeen time.Time // last time the main management connection was up
}

// NewService makes a service; Run keeps it connected.
func NewService() *Service {
	return &Service{locks: newLockout(), links: []*link{
		{name: "main", socket: HostMgmtSocket, open: map[string]*Session{}},
		{name: "compat", socket: HostMgmtSocketCompat, open: map[string]*Session{}},
	}}
}

// Run keeps the management connection while stop is open: it dials the
// socket every few seconds while the server is configured.
func (s *Service) Run(stop <-chan struct{}) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		for _, l := range s.links {
			s.connectOnce(l)
		}
		select {
		case <-stop:
			s.mu.Lock()
			for _, l := range s.links {
				if l.mgmt != nil {
					l.mgmt.Close()
				}
			}
			s.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

func (s *Service) connectOnce(l *link) {
	s.mu.Lock()
	has := l.mgmt != nil
	s.mu.Unlock()
	if has {
		return
	}
	if _, err := os.Stat(l.socket()); err != nil {
		return
	}
	m, err := Dial(l.socket(), linkHandler{s, l}, 10)
	if err != nil {
		return
	}
	s.mu.Lock()
	l.mgmt = m
	l.since = time.Now()
	l.open = map[string]*Session{} // the server restarted or we did: read again
	s.mu.Unlock()
	what := "the OpenVPN server's"
	if l.name == "compat" {
		what = "the compatibility OpenVPN server's"
	}
	logf("info", "VPN: connected to "+what+" management interface")
	if conns, err := m.Status(); err == nil {
		st, _ := Load()
		s.mu.Lock()
		for _, c := range conns {
			l.open[c.CID] = &Session{ClientID: c.CommonName, Name: clientName(st, c.CommonName), RealAddress: c.RealAddress, VirtualIP: c.VirtualIP,
				Since: c.Since, BytesIn: c.BytesIn, BytesOut: c.BytesOut, cid: c.CID}
		}
		s.mu.Unlock()
	}
	go func() {
		<-m.Closed()
		s.mu.Lock()
		if l.mgmt == m {
			l.mgmt = nil
			if l.name == "main" {
				s.lastSeen = time.Now()
			}
			for _, ses := range l.open {
				ses.Ended = time.Now().Unix()
				s.addHistoryLocked(*ses)
			}
			l.open = map[string]*Session{}
		}
		s.mu.Unlock()
	}()
}

// Connected tells whether the management connection is up.
func (s *Service) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.links[0].mgmt != nil
}

// UpSince: the management connection of the modern server (and of the
// compatibility server, with compat) was made after t: a server started
// after t answers (plan 58: an update proves itself so).
func (s *Service) UpSince(t time.Time, compat bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	up := func(l *link) bool { return l.mgmt != nil && l.since.After(t) }
	return up(s.links[0]) && (!compat || up(s.links[1]))
}

// OpenCount is the number of open connections.
func (s *Service) OpenCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, l := range s.links {
		n += len(l.open)
	}
	return n
}

// CompatConnected tells whether the compatibility server's is (plan 57).
func (s *Service) CompatConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.links[1].mgmt != nil
}

func (s *Service) addHistoryLocked(ses Session) {
	s.history = append(s.history, ses)
	if len(s.history) > historySize {
		s.history = s.history[len(s.history)-historySize:]
	}
}

// hostOf drops the port of "address:port".
func hostOf(a string) string {
	if i := strings.LastIndexByte(a, ':'); i > 0 && !strings.Contains(a[:i], ":") {
		return a[:i]
	}
	return a
}

func clientName(st State, id string) string {
	if c, ok := st.ClientByID(id); ok {
		return c.Name
	}
	return id
}

// clientEvent answers and follows the connections of one server.
func (s *Service) clientEvent(l *link, m *Mgmt, ev ClientEvent) {
	switch ev.Kind {
	case "CONNECT", "REAUTH":
		st, err := Load()
		var d Decision
		if err != nil {
			d = Decision{Reason: "the VPN's state cannot be read"}
		} else {
			d = s.decide(ev, st, now())
		}
		cn, ip := ev.Env["common_name"], ev.Env["untrusted_ip"]
		if d.Allow {
			if err := m.Allow(ev.CID, ev.KID); err != nil {
				logf("error", "VPN: cannot let "+cn+" in: "+err.Error())
			}
			return
		}
		if err := m.Deny(ev.CID, ev.KID, d.Reason); err != nil {
			logf("error", "VPN: cannot refuse "+cn+": "+err.Error())
		}
		logf("warn", "VPN: refused "+cn+" from "+ip+": "+d.Reason)
		notify("vpn.refused", map[string]string{"client": clientName(st, cn), "ip": ip, "reason": d.Reason})
		if d.Locked != "" {
			notify("vpn.locked", map[string]string{"client": clientName(st, cn), "ip": ip, "locked": d.Locked, "reason": d.Reason})
		}
	case "ESTABLISHED":
		st, _ := Load()
		ses := &Session{ClientID: ev.Env["common_name"], RealAddress: ev.Env["untrusted_ip"], VirtualIP: ev.Env["ifconfig_pool_remote_ip"],
			Since: now().Unix(), cid: ev.CID}
		ses.Name = clientName(st, ses.ClientID)
		s.mu.Lock()
		l.open[ev.CID] = ses
		s.mu.Unlock()
		logf("info", "VPN: "+ses.ClientID+" connected from "+ses.RealAddress)
		notify("vpn.connected", map[string]string{"client": ses.Name, "ip": hostOf(ses.RealAddress), "address": ses.VirtualIP})
	case "DISCONNECT":
		s.mu.Lock()
		ses, ok := l.open[ev.CID]
		if ok {
			delete(l.open, ev.CID)
			ses.Ended = now().Unix()
			in, e1 := strconv.ParseInt(ev.Env["bytes_received"], 10, 64)
			out, e2 := strconv.ParseInt(ev.Env["bytes_sent"], 10, 64)
			if e1 == nil && e2 == nil {
				s.pushDeltaLocked(ses, in, out)
			}
			s.addHistoryLocked(*ses)
		}
		s.mu.Unlock()
		if ok {
			logf("info", "VPN: "+ses.ClientID+" disconnected")
		}
	}
}

// pushDeltaLocked counts what grew since the last count.
func (s *Service) pushDeltaLocked(ses *Session, in, out int64) {
	din, dout := in-ses.BytesIn, out-ses.BytesOut
	if din < 0 {
		din = 0
	}
	if dout < 0 {
		dout = 0
	}
	ses.BytesIn, ses.BytesOut = in, out
	if din > 0 || dout > 0 {
		pushTraffic(ses.ClientID, din, dout)
	}
}

func (s *Service) byteCount(l *link, cid string, in, out int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ses, ok := l.open[cid]; ok {
		s.pushDeltaLocked(ses, in, out)
	}
}

// Sessions gives the open connections and the history, newest first.
func (s *Service) Sessions() (open []Session, ended []Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.links {
		for _, ses := range l.open {
			open = append(open, *ses)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].Since > open[j].Since })
	for i := len(s.history) - 1; i >= 0; i-- {
		ended = append(ended, s.history[i])
	}
	return open, ended
}

// Disconnect ends every open connection of a client (after a revocation,
// a disable, a change of how it signs in, or the panel's button).
// A device is served by one of the two servers; both are asked.
func (s *Service) Disconnect(clientID string) error {
	s.mu.Lock()
	ms := []*Mgmt{}
	for _, l := range s.links {
		if l.mgmt != nil {
			ms = append(ms, l.mgmt)
		}
	}
	s.mu.Unlock()
	if len(ms) == 0 {
		return errors.New("the VPN server is not reachable: its connections end when it starts again")
	}
	var first error
	for _, m := range ms {
		if err := m.KillName(clientID); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Locks lists what is locked now ("ip:<address>" or "client:<id>" → until).
func (s *Service) Locks() map[string]int64 { return s.locks.locks(now()) }

// Unlock lifts every lock.
func (s *Service) Unlock() { s.locks.unlockAll() }
