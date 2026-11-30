package openvpn

// Setting the server up and managing its clients (plan 56). Each change goes
// through Update: state.json first, then the files the container reads.
// OpenVPN reads the CRL and the ccd files at every new connection, so a
// revocation or a disabled client needs no restart; the connection already
// open is ended through the management interface by the caller.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

var now = time.Now

// GenServerTC2 and GenClientTC2 make tls-crypt-v2 keys with OpenVPN itself
// (a one-shot container of the image: its format is OpenVPN's own). Tests
// replace them.
var (
	GenServerTC2 func() (string, error)
	GenClientTC2 func(serverKey string) (string, error)
	genMu        sync.RWMutex
)

func generators() (func() (string, error), func(string) (string, error)) {
	genMu.RLock()
	defer genMu.RUnlock()
	return GenServerTC2, GenClientTC2
}

func checkTC2(key, kind string) error {
	if !strings.HasPrefix(key, "-----BEGIN OpenVPN tls-crypt-v2 "+kind+" key-----") ||
		!strings.Contains(key, "-----END OpenVPN tls-crypt-v2 "+kind+" key-----") || strings.Contains(key, "</") {
		return errors.New("OpenVPN did not give a tls-crypt-v2 " + kind + " key")
	}
	return nil
}

// Configure sets the settings; the first time it also makes the keys.
func Configure(set Settings) (State, error) {
	if err := set.Validate(); err != nil {
		return State{}, err
	}
	var tc2 string
	if s, err := Load(); errors.Is(err, errNoState) || (err == nil && s.Keys.TC2Server == "") {
		genServer, _ := generators()
		if genServer == nil {
			return State{}, errors.New("cannot make the server's tls-crypt-v2 key")
		}
		k, err := genServer()
		if err != nil {
			return State{}, err
		}
		if err := checkTC2(k, "server"); err != nil {
			return State{}, err
		}
		tc2 = k
	} else if err != nil {
		return State{}, err
	}
	return Update(func(s *State) error {
		if s.Keys.CA.Cert == "" {
			ca, err := NewCA(set.Hostname, now())
			if err != nil {
				return err
			}
			srv, _, err := Issue(ca, serverCN, true, now())
			if err != nil {
				return err
			}
			s.Keys.CA, s.Keys.Server = ca, srv
		}
		if s.Keys.TC2Server == "" {
			s.Keys.TC2Server = tc2
		}
		// the tunnel's network cannot move under existing clients
		if s.Settings.Subnet != "" && s.Settings.Subnet != set.Subnet && len(s.Clients) > 0 {
			return errors.New("the tunnel's network cannot change while there are clients")
		}
		s.Settings = set
		return nil
	})
}

func newClientID(name string) string {
	slug := []byte{}
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			slug = append(slug, byte(r))
		case len(slug) > 0 && slug[len(slug)-1] != '-':
			slug = append(slug, '-')
		}
		if len(slug) >= 24 {
			break
		}
	}
	s := strings.Trim(string(slug), "-")
	if s == "" {
		s = "client"
	}
	b := make([]byte, 4)
	rand.Read(b)
	return s + "-" + hex.EncodeToString(b)
}

// NewClient is what the panel asks for a new client.
type NewClient struct {
	Name    string
	User    string
	Auth    string
	Traffic string
}

// AddClient makes a client: its certificate, its tls-crypt-v2 key, its
// fixed address.
func AddClient(req NewClient, userExists func(string) bool) (Client, error) {
	if !ValidName(req.Name) {
		return Client{}, errors.New("the name may have letters, digits, spaces and . _ ( ) ' - (up to 60)")
	}
	if req.Auth != AuthCert {
		if req.User == "" || userExists == nil || !userExists(req.User) {
			return Client{}, errors.New("choose the Cosmos user whose password this device uses")
		}
	} else {
		req.User = ""
	}
	cur, err := Load()
	if err != nil {
		return Client{}, err
	}
	_, genClient := generators()
	if genClient == nil {
		return Client{}, errors.New("cannot make the client's tls-crypt-v2 key")
	}
	tc2, err := genClient(cur.Keys.TC2Server)
	if err != nil {
		return Client{}, err
	}
	if err := checkTC2(tc2, "client"); err != nil {
		return Client{}, err
	}
	var made Client
	_, err = Update(func(s *State) error {
		for _, c := range s.Clients {
			if c.Revoked == 0 && strings.EqualFold(c.Name, req.Name) {
				return errors.New("a client with this name exists")
			}
		}
		addr, err := NextAddress(s.Settings.Subnet, s.Clients)
		if err != nil {
			return err
		}
		c := Client{ID: newClientID(req.Name), Name: req.Name, User: req.User, Auth: req.Auth,
			Traffic: req.Traffic, Address: addr, Created: now().Unix()}
		if err := c.validate(netip.MustParsePrefix(s.Settings.Subnet)); err != nil {
			return err
		}
		kp, serial, err := Issue(s.Keys.CA, c.ID, false, now())
		if err != nil {
			return err
		}
		c.Serial = serial
		if s.Keys.ClientCert == nil {
			s.Keys.ClientCert = map[string]KeyPair{}
		}
		if s.Keys.ClientTC2 == nil {
			s.Keys.ClientTC2 = map[string]string{}
		}
		s.Keys.ClientCert[c.ID] = kp
		s.Keys.ClientTC2[c.ID] = tc2
		s.Clients = append(s.Clients, c)
		made = c
		return nil
	})
	return made, err
}

// EditClient changes what may change without a new profile: name, user,
// authentication mode, traffic mode, disabled.
func EditClient(id string, change func(*Client) error, userExists func(string) bool) (Client, error) {
	var out Client
	_, err := Update(func(s *State) error {
		for i := range s.Clients {
			c := &s.Clients[i]
			if c.ID != id {
				continue
			}
			if c.Revoked != 0 {
				return errors.New("this client is revoked")
			}
			next := *c
			if err := change(&next); err != nil {
				return err
			}
			if !ValidName(next.Name) {
				return errors.New("invalid name")
			}
			if next.Auth == AuthCert {
				next.User = ""
			} else if next.User == "" || userExists == nil || !userExists(next.User) {
				return errors.New("choose the Cosmos user whose password this device uses")
			}
			next.ID, next.Address, next.Serial, next.Created = c.ID, c.Address, c.Serial, c.Created
			if err := next.validate(netip.MustParsePrefix(s.Settings.Subnet)); err != nil {
				return err
			}
			*c = next
			out = next
			return nil
		}
		return errors.New("no such client")
	})
	return out, err
}

// Revoke ends a client for good: its serial goes into the CRL, its keys
// are forgotten, its row stays for the history.
func Revoke(id string) (Client, error) {
	var out Client
	_, err := Update(func(s *State) error {
		for i := range s.Clients {
			c := &s.Clients[i]
			if c.ID == id {
				if c.Revoked == 0 {
					c.Revoked = now().Unix()
				}
				delete(s.Keys.ClientCert, id)
				delete(s.Keys.ClientTC2, id)
				out = *c
				return nil
			}
		}
		return errors.New("no such client")
	})
	return out, err
}

// ProfileFor is the .ovpn of a client that is not revoked.
func ProfileFor(id string) (string, Client, error) {
	s, err := Load()
	if err != nil {
		return "", Client{}, err
	}
	c, ok := s.ClientByID(id)
	if !ok || c.Revoked != 0 {
		return "", Client{}, errors.New("no such client")
	}
	kp, ok1 := s.Keys.ClientCert[id]
	tc2, ok2 := s.Keys.ClientTC2[id]
	if !ok1 || !ok2 {
		return "", Client{}, errors.New("the client's keys are missing")
	}
	p, err := Profile(s.Settings, c, ProfileKeys{CA: s.Keys.CA.Cert, Cert: kp.Cert, Key: kp.Key, TLSCryptV2: tc2})
	return p, c, err
}

// Forget deletes the VPN's folder (keys, clients, files) under the state's
// lock, not beside a change in progress.
func Forget() error {
	stMu.Lock()
	defer stMu.Unlock()
	if baseDir == "" {
		return errors.New("the VPN's folder is not set")
	}
	return os.RemoveAll(baseDir)
}
