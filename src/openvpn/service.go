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

// Service is the running VPN side of Cosmos.
type Service struct {
	locks *lockout
	codes usedCodes

	mu       sync.Mutex
	mgmt     *Mgmt
	open     map[string]*Session // by OpenVPN's client id (CID)
	history  []Session
	lastSeen time.Time // last time the management connection was up
}

// NewService makes a service; Run keeps it connected.
func NewService() *Service {
	return &Service{locks: newLockout(), open: map[string]*Session{}}
}

// Run keeps the management connection while stop is open: it dials the
// socket every few seconds while the server is configured.
func (s *Service) Run(stop <-chan struct{}) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		s.connectOnce()
		select {
		case <-stop:
			s.mu.Lock()
			if s.mgmt != nil {
				s.mgmt.Close()
			}
			s.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

func (s *Service) connectOnce() {
	s.mu.Lock()
	has := s.mgmt != nil
	s.mu.Unlock()
	if has {
		return
	}
	if _, err := os.Stat(HostMgmtSocket()); err != nil {
		return
	}
	m, err := Dial(HostMgmtSocket(), s, 10)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.mgmt = m
	s.open = map[string]*Session{} // the server restarted or we did: read again
	s.mu.Unlock()
	logf("info", "VPN: connected to the OpenVPN server's management interface")
	if conns, err := m.Status(); err == nil {
		s.mu.Lock()
		for _, c := range conns {
			s.open[c.CID] = &Session{ClientID: c.CommonName, RealAddress: c.RealAddress, VirtualIP: c.VirtualIP,
				Since: c.Since, BytesIn: c.BytesIn, BytesOut: c.BytesOut, cid: c.CID}
		}
		s.mu.Unlock()
	}
	go func() {
		<-m.Closed()
		s.mu.Lock()
		if s.mgmt == m {
			s.mgmt = nil
			s.lastSeen = time.Now()
			for _, ses := range s.open {
				ses.Ended = time.Now().Unix()
				s.addHistoryLocked(*ses)
			}
			s.open = map[string]*Session{}
		}
		s.mu.Unlock()
	}()
}

// Connected tells whether the management connection is up.
func (s *Service) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mgmt != nil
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

// ClientEvent implements Handler.
func (s *Service) ClientEvent(m *Mgmt, ev ClientEvent) {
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
		s.open[ev.CID] = ses
		s.mu.Unlock()
		logf("info", "VPN: "+ses.ClientID+" connected from "+ses.RealAddress)
		notify("vpn.connected", map[string]string{"client": ses.Name, "ip": hostOf(ses.RealAddress), "address": ses.VirtualIP})
	case "DISCONNECT":
		s.mu.Lock()
		ses, ok := s.open[ev.CID]
		if ok {
			delete(s.open, ev.CID)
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

// ByteCount implements Handler.
func (s *Service) ByteCount(cid string, in, out int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ses, ok := s.open[cid]; ok {
		s.pushDeltaLocked(ses, in, out)
	}
}

// Sessions gives the open connections and the history, newest first.
func (s *Service) Sessions() (open []Session, ended []Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ses := range s.open {
		open = append(open, *ses)
	}
	sort.Slice(open, func(i, j int) bool { return open[i].Since > open[j].Since })
	for i := len(s.history) - 1; i >= 0; i-- {
		ended = append(ended, s.history[i])
	}
	return open, ended
}

// Disconnect ends every open connection of a client (after a revocation,
// a disable, a change of how it signs in, or the panel's button).
func (s *Service) Disconnect(clientID string) error {
	s.mu.Lock()
	m := s.mgmt
	s.mu.Unlock()
	if m == nil {
		return errors.New("the VPN server is not reachable: its connections end when it starts again")
	}
	return m.KillName(clientID)
}

// Locks lists what is locked now ("ip:<address>" or "client:<id>" → until).
func (s *Service) Locks() map[string]int64 { return s.locks.locks(now()) }

// Unlock lifts every lock.
func (s *Service) Unlock() { s.locks.unlockAll() }
