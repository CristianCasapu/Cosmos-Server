package openvpn

// Who may connect (plan 56). OpenVPN has already checked the tls-crypt-v2
// wrapper, the certificate, the CRL and the ccd file when it asks; Cosmos
// adds the client's mode (password, 2FA), the user, and a lockout: 5 wrong
// tries in 15 minutes, per address and per client, lock that address or
// client for 30 minutes. Only someone holding a valid profile can even get
// here, so a lockout is also worth telling the owner about.

import (
	"encoding/base64"
	"strings"
	"sync"
	"time"
)

const (
	lockTries  = 5
	lockWindow = 15 * time.Minute
	lockFor    = 30 * time.Minute
)

// Checks against Cosmos's users; set by Init, replaced by the tests.
var (
	CheckPassword func(user, password string) bool
	CheckTOTP     func(user, code string) bool
)

type lockEntry struct {
	fails []time.Time
	until time.Time
}

type lockout struct {
	mu sync.Mutex
	m  map[string]*lockEntry
}

func newLockout() *lockout { return &lockout{m: map[string]*lockEntry{}} }

func (l *lockout) locked(key string, t time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.m[key]
	return e != nil && t.Before(e.until)
}

// fail records a failure; true when it locks the key now.
func (l *lockout) fail(key string, t time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.m[key]
	if e == nil {
		e = &lockEntry{}
		l.m[key] = e
	}
	kept := e.fails[:0]
	for _, f := range e.fails {
		if t.Sub(f) < lockWindow {
			kept = append(kept, f)
		}
	}
	e.fails = append(kept, t)
	if len(e.fails) >= lockTries && !t.Before(e.until) {
		e.until = t.Add(lockFor)
		e.fails = nil
		return true
	}
	return false
}

func (l *lockout) succeed(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}

// Unlock lifts every lock (the panel's button).
func (l *lockout) unlockAll() {
	l.mu.Lock()
	l.m = map[string]*lockEntry{}
	l.mu.Unlock()
}

// Locks lists the keys locked now.
func (l *lockout) locks(t time.Time) map[string]int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]int64{}
	for k, e := range l.m {
		if t.Before(e.until) {
			out[k] = e.until.Unix()
		}
	}
	return out
}

// usedCodes keeps the last TOTP code each user gave, so one code opens one
// connection only.
type usedCodes struct {
	mu sync.Mutex
	m  map[string]string
	at map[string]time.Time
}

func (u *usedCodes) take(user, code string, t time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.m == nil {
		u.m, u.at = map[string]string{}, map[string]time.Time{}
	}
	if u.m[user] == code && t.Sub(u.at[user]) < 2*time.Minute {
		return false
	}
	u.m[user], u.at[user] = code, t
	return true
}

// splitChallenge reads static-challenge's "SCRV1:<b64 password>:<b64 answer>".
func splitChallenge(p string) (password, code string, ok bool) {
	if !strings.HasPrefix(p, "SCRV1:") {
		return p, "", false
	}
	f := strings.SplitN(strings.TrimPrefix(p, "SCRV1:"), ":", 2)
	if len(f) != 2 {
		return "", "", false
	}
	a, e1 := base64.StdEncoding.DecodeString(f[0])
	b, e2 := base64.StdEncoding.DecodeString(f[1])
	if e1 != nil || e2 != nil {
		return "", "", false
	}
	return string(a), strings.TrimSpace(string(b)), true
}

// Decision is what Cosmos answers to a connection.
type Decision struct {
	Allow  bool
	Reason string // for the log and the notification, never the client
	Locked string // the key locked by this failure, if any
}

// decide judges a CONNECT or REAUTH. st is the state at that moment.
func (s *Service) decide(ev ClientEvent, st State, t time.Time) Decision {
	cn := ev.Env["common_name"]
	ip := ev.Env["untrusted_ip"]
	c, ok := st.ClientByID(cn)
	if !ok || c.Revoked != 0 {
		return Decision{Reason: "unknown or revoked certificate"}
	}
	if c.Disabled {
		return Decision{Reason: "the client is disabled"}
	}
	if s.locks.locked("ip:"+ip, t) {
		return Decision{Reason: "address locked after wrong tries"}
	}
	if s.locks.locked("client:"+cn, t) {
		// tries at a locked client still count against the address
		d := Decision{Reason: "client locked after wrong tries"}
		if s.locks.fail("ip:"+ip, t) {
			d.Locked = "address " + ip
		}
		return d
	}
	if c.Auth == AuthCert {
		return Decision{Allow: true}
	}
	user := ev.Env["username"]
	// a session token OpenVPN made and checked itself (auth-gen-token):
	// a reconnection or a renegotiation inside the token's life
	switch ev.Env["session_state"] {
	case "Authenticated", "AuthenticatedEmptyUser":
		if user == c.User {
			return Decision{Allow: true}
		}
	case "Expired":
		// the device's own token ran out: it asks again, not a wrong try (review 3)
		return Decision{Reason: "session token expired: the device signs in again"}
	}
	fail := func(reason string) Decision {
		d := Decision{Reason: reason}
		if s.locks.fail("ip:"+ip, t) {
			d.Locked = "address " + ip
		}
		if s.locks.fail("client:"+cn, t) {
			d.Locked = "client " + c.Name
		}
		return d
	}
	if user != c.User {
		return fail("wrong user name")
	}
	password, code, challenged := splitChallenge(ev.Env["password"])
	if c.Auth == AuthPassword2FA && !challenged {
		return fail("no 2FA code (the profile is not the one for this client)")
	}
	if CheckPassword == nil || password == "" || !CheckPassword(c.User, password) {
		return fail("wrong password")
	}
	if c.Auth == AuthPassword2FA {
		if CheckTOTP == nil || len(code) != 6 || !CheckTOTP(c.User, code) {
			return fail("wrong 2FA code")
		}
		if !s.codes.take(c.User, code, t) {
			return fail("2FA code used already")
		}
	}
	s.locks.succeed("ip:" + ip)
	s.locks.succeed("client:" + cn)
	return Decision{Allow: true}
}
