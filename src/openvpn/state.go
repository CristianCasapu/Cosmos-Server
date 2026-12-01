package openvpn

// Where the VPN keeps what it knows (plan 56): one folder in Cosmos's own
// configuration folder, root only.
//
//   <CONFIGFOLDER>openvpn/          0700
//     state.json                   0600  settings, clients, keys (CA key included)
//     server/                      0755  mounted read-only into the container
//       server.conf ca.crt server.crt crl.pem firewall.rules ccd/<id>    0644
//       server.key tc2-server.key                                         0600
//       server-compat.conf ccd-compat/<id> 0644, ta.key 0600: only while a
//       compatible device exists (plan 57)
//     mgmt/                        0700  mounted into the container: the management socket
//
// state.json is the truth; server/ is written from it at every change.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Keys are the secrets, kept in state.json only.
type Keys struct {
	CA         KeyPair
	Server     KeyPair
	TC2Server  string             // tls-crypt-v2 server key
	ClientCert map[string]KeyPair `json:",omitempty"` // by client id
	ClientTC2  map[string]string  `json:",omitempty"` // tls-crypt-v2 client keys
	TLSAuth    string             `json:",omitempty"` // the compatibility server's tls-auth key (plan 57)
}

// State is state.json.
type State struct {
	Version  int
	Settings Settings
	Clients  []Client
	Keys     Keys
	// Installed: the container was created at least once (the panel shows
	// the server, not the install card).
	Installed bool
	// Update: a newer image of the server waits to be applied; LastUpdate:
	// how the last application went (plan 58).
	Update     *PendingUpdate `json:",omitempty"`
	LastUpdate *UpdateResult  `json:",omitempty"`
}

const stateVersion = 1

var (
	baseDir string // set by Init
	stMu    sync.Mutex
)

// SetBaseDir is for Init and the tests.
func SetBaseDir(dir string) { stMu.Lock(); baseDir = dir; stMu.Unlock() }

func stateFile() string      { return filepath.Join(baseDir, "state.json") }
func serverDir() string      { return filepath.Join(baseDir, "server") }
func mgmtDir() string        { return filepath.Join(baseDir, "mgmt") }
func HostMgmtSocket() string { return filepath.Join(mgmtDir(), "mgmt.sock") }

// HostMgmtSocketCompat is the compatibility server's (plan 57).
func HostMgmtSocketCompat() string { return filepath.Join(mgmtDir(), "mgmt-compat.sock") }

// errNoState: the VPN was never configured.
var errNoState = errors.New("the VPN is not configured")

func loadLocked() (State, error) {
	if baseDir == "" {
		return State{}, errors.New("the VPN's folder is not set")
	}
	b, err := os.ReadFile(stateFile())
	if errors.Is(err, os.ErrNotExist) {
		return State{}, errNoState
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, err
	}
	if s.Version != stateVersion {
		return State{}, errors.New("the VPN's state file has an unknown version")
	}
	return s, nil
}

func saveLocked(s State) error {
	s.Version = stateVersion
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(baseDir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(stateFile(), b, 0o600)
}

// writeAtomic writes through a temporary name in the same folder.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Load reads the state (a copy).
func Load() (State, error) {
	stMu.Lock()
	defer stMu.Unlock()
	return loadLocked()
}

// Update changes the state under the lock, saves it and writes server/.
func Update(change func(*State) error) (State, error) {
	stMu.Lock()
	defer stMu.Unlock()
	s, err := loadLocked()
	if errors.Is(err, errNoState) {
		s = State{}
	} else if err != nil {
		return State{}, err
	}
	if err := change(&s); err != nil {
		return State{}, err
	}
	// the files are made (and every value in them checked) before anything
	// is saved: a change that cannot be written is not kept (review 1)
	files, err := renderServerFiles(s)
	if err != nil {
		return State{}, err
	}
	if err := saveLocked(s); err != nil {
		return State{}, err
	}
	if err := writeServerFilesLocked(files); err != nil {
		return State{}, err
	}
	return s, nil
}

func revokedSerials(s State) []string {
	out := []string{}
	for _, c := range s.Clients {
		if c.Revoked != 0 && c.Serial != "" {
			out = append(out, c.Serial)
		}
	}
	sort.Strings(out)
	return out
}

type serverFile struct {
	name string
	data string
	mode os.FileMode
}

// serverFiles is what server/ must hold; nil before the keys exist.
type serverFiles struct {
	files     []serverFile
	ccd       map[string]string
	ccdCompat map[string]string
	// compat: the compatibility server's files are written; otherwise
	// they are removed, and the container starts the modern server only
	compat bool
}

// renderServerFiles makes server/'s content from the state, checking every
// value that goes into it.
func renderServerFiles(s State) (*serverFiles, error) {
	if s.Keys.CA.Cert == "" {
		return nil, nil // not set up yet
	}
	conf, err := ServerConf(s.Settings)
	if err != nil {
		return nil, err
	}
	rules, err := FirewallRules(s.Settings, s.Clients)
	if err != nil {
		return nil, err
	}
	crl, err := CRL(s.Keys.CA, revokedSerials(s), now())
	if err != nil {
		return nil, err
	}
	out := &serverFiles{ccd: map[string]string{}, ccdCompat: map[string]string{}, files: []serverFile{
		{"server.conf", conf, 0o644},
		{"ca.crt", s.Keys.CA.Cert, 0o644},
		{"server.crt", s.Keys.Server.Cert, 0o644},
		{"server.key", s.Keys.Server.Key, 0o600},
		{"tc2-server.key", s.Keys.TC2Server, 0o600},
		{"crl.pem", crl, 0o644},
		{"firewall.rules", rules, 0o644},
	}}
	if CompatActive(s.Settings, s.Clients) {
		conf, err := ServerCompatConf(s.Settings)
		if err != nil {
			return nil, err
		}
		if err := checkTLSAuth(s.Keys.TLSAuth); err != nil {
			return nil, err
		}
		out.compat = true
		out.files = append(out.files, serverFile{"server-compat.conf", conf, 0o644}, serverFile{"ta.key", s.Keys.TLSAuth, 0o600})
	}
	for _, c := range s.Clients {
		if c.Revoked != 0 || c.Disabled {
			continue
		}
		text, err := CCD(s.Settings, c)
		if err != nil {
			return nil, err
		}
		if c.Compat {
			out.ccdCompat[c.ID] = text
		} else {
			out.ccd[c.ID] = text
		}
	}
	return out, nil
}

// writeServerFilesLocked writes server/. Client files of clients that are
// gone, revoked or disabled are removed (ccd-exclusive then refuses them
// even before the CRL is read).
func writeServerFilesLocked(sf *serverFiles) error {
	if sf == nil {
		return nil
	}
	dir := serverDir()
	for _, d := range []string{dir, filepath.Join(dir, "ccd"), filepath.Join(dir, "ccd-compat")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(mgmtDir(), 0o700); err != nil {
		return err
	}
	for _, f := range sf.files {
		if err := writeAtomic(filepath.Join(dir, f.name), []byte(f.data), f.mode); err != nil {
			return err
		}
	}
	if !sf.compat {
		for _, name := range []string{"server-compat.conf", "ta.key"} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if err := syncCCD(filepath.Join(dir, "ccd"), sf.ccd); err != nil {
		return err
	}
	return syncCCD(filepath.Join(dir, "ccd-compat"), sf.ccdCompat)
}

// syncCCD writes the wanted client files and removes the others.
func syncCCD(ccd string, want map[string]string) error {
	for id, text := range want {
		if err := writeAtomic(filepath.Join(ccd, id), []byte(text), 0o644); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(ccd)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if _, ok := want[e.Name()]; !ok {
			if err := os.Remove(filepath.Join(ccd, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// ClientByID finds a client.
func (s State) ClientByID(id string) (Client, bool) {
	for _, c := range s.Clients {
		if c.ID == id {
			return c, true
		}
	}
	return Client{}, false
}
