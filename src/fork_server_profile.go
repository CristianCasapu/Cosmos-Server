package main

// Fork addition (plan 47 E1/E2, plan 54): the server profile, the answers
// install.sh was given at installation (where the server stands, reachable
// from the internet, the router, its address, the protection) with what it
// found of the network. install.sh writes <config folder>/fork-server-profile.json
// (root's, 0600) before the first start of a new installation; the panel's
// first-run wizard reads it through GET /cosmos/api/fork/server-profile and
// proposes from it (the forms standard: proposals, each changeable).
//
// The file is trusted only as a plain file of this process's user or root,
// with one name, at most 16 KiB; every value is checked again here (an enum,
// an address, a port), and what does not pass is left out, never passed on.
// Without a file, or with one that is not trusted, there is no profile and
// the wizard is as before. Read-only: nothing here writes the file. The
// wizard's clean install keeps it (newInstall.go).
//
// The route: while the installation is new, behind the setup code like the
// wizard's other routes (fork_setup_code.go); once set up, administrators
// only (PERM_ADMIN_READ).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/mux"

	"github.com/azukaar/cosmos-server/src/utils"
)

const (
	serverProfileFile    = "fork-server-profile.json"
	serverProfileMaxSize = 16 << 10
)

func serverProfilePath() string { return path.Join(utils.CONFIGFOLDER, serverProfileFile) }

// ServerProfile is what the route returns: only values that passed the checks.
type ServerProfile struct {
	Schema    int                   `json:"schema"`
	WrittenAt string                `json:"writtenAt,omitempty"`
	Installer string                `json:"installer,omitempty"`
	Answers   ServerProfileAnswers  `json:"answers"`
	Asked     []string              `json:"asked"`
	Detected  ServerProfileDetected `json:"detected"`
	Ports     ServerProfilePorts    `json:"ports"`
}

type ServerProfileAnswers struct {
	Placement          string `json:"placement"`          // home, exposed-host, cloud, unknown
	Reachable          string `json:"reachable"`          // internet, home
	UPnP               string `json:"upnp,omitempty"`     // yes, no, unknown ("" not asked)
	Router             string `json:"router,omitempty"`   // make and model as typed or read
	Address            string `json:"address,omitempty"`  // fixed, changing, unknown
	Protection         string `json:"protection"`         // yes, no
	UnattendedUpgrades string `json:"unattendedUpgrades"` // yes, no
}

type ServerProfileDetected struct {
	LANAddress            string `json:"lanAddress,omitempty"`
	LAN                   string `json:"lan,omitempty"`
	Gateway               string `json:"gateway,omitempty"`
	RouterAnswers         bool   `json:"routerAnswers"`
	RouterName            string `json:"routerName,omitempty"`
	PublicIP              string `json:"publicIP,omitempty"`
	PublicIPSource        string `json:"publicIPSource,omitempty"`
	SharedAddress         *bool  `json:"sharedAddress"`
	PublicIPv4OnInterface bool   `json:"publicIPv4OnInterface"`
	IPv6Global            bool   `json:"ipv6Global"`
}

type ServerProfilePorts struct {
	HTTP  int `json:"http"`
	HTTPS int `json:"https"`
}

// what the file may hold: every field optional and of a loose type, checked below
type rawServerProfile struct {
	Schema    int    `json:"schema"`
	WrittenAt string `json:"writtenAt"`
	Installer string `json:"installer"`
	Answers   struct {
		Placement          string  `json:"placement"`
		Reachable          string  `json:"reachable"`
		UPnP               *string `json:"upnp"`
		Router             *string `json:"router"`
		Address            *string `json:"address"`
		Protection         string  `json:"protection"`
		UnattendedUpgrades string  `json:"unattendedUpgrades"`
	} `json:"answers"`
	Asked    []string `json:"asked"`
	Detected struct {
		LANAddress            *string `json:"lanAddress"`
		LAN                   *string `json:"lan"`
		Gateway               *string `json:"gateway"`
		RouterAnswers         bool    `json:"routerAnswers"`
		RouterName            *string `json:"routerName"`
		PublicIP              *string `json:"publicIP"`
		PublicIPSource        *string `json:"publicIPSource"`
		SharedAddress         *bool   `json:"sharedAddress"`
		PublicIPv4OnInterface bool    `json:"publicIPv4OnInterface"`
		IPv6Global            bool    `json:"ipv6Global"`
	} `json:"detected"`
	Ports struct {
		HTTP  int `json:"http"`
		HTTPS int `json:"https"`
	} `json:"ports"`
}

var (
	profileRouterText  = regexp.MustCompile(`^[A-Za-z0-9 ._()/+-]{1,64}$`)
	profileVersionText = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}-fork\.[0-9]{1,9}$`)
	profileTimeText    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
	profileAskedKeys   = map[string]bool{"placement": true, "reachable": true, "upnp": true, "router": true, "address": true, "protection": true, "unattended-upgrades": true}
)

func oneOf(v string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return ""
}

func optional(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func profileIPv4(p *string) string {
	ip := net.ParseIP(optional(p))
	if ip == nil || ip.To4() == nil {
		return ""
	}
	return ip.To4().String()
}

func profilePort(n int) int {
	if n < 1 || n > 65535 {
		return 0
	}
	return n
}

// trustedProfileFile: a plain file (not a link), of this user or root, not
// writable by anyone else, with one name. Checked on the open file itself, so
// nothing can be swapped in between the check and the read.
func trustedProfileFile(file string, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New(file + " is not a plain file")
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s may be written by others (mode %o)", file, info.Mode().Perm())
	}
	if info.Size() > serverProfileMaxSize {
		return fmt.Errorf("%s is larger than %d bytes", file, serverProfileMaxSize)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Geteuid() && st.Uid != 0 {
			return fmt.Errorf("%s belongs to another user (%d)", file, st.Uid)
		}
		if st.Nlink != 1 {
			return errors.New(file + " has more than one name (a hard link)")
		}
	}
	return nil
}

// readServerProfile reads and checks the file; os.ErrNotExist when there is none.
func readServerProfile(file string) (*ServerProfile, error) {
	// never through a link (O_NOFOLLOW), never waiting on a pipe (O_NONBLOCK)
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, errors.New(file + " is a link")
		}
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := trustedProfileFile(file, info); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, serverProfileMaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > serverProfileMaxSize {
		return nil, errors.New(file + " is too large")
	}
	var raw rawServerProfile
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s is not a profile: %w", file, err)
	}
	if raw.Schema != 1 {
		return nil, fmt.Errorf("%s has the schema %d, not 1", file, raw.Schema)
	}
	p := &ServerProfile{Schema: 1, Asked: []string{}}
	if profileTimeText.MatchString(raw.WrittenAt) {
		p.WrittenAt = raw.WrittenAt
	}
	if profileVersionText.MatchString(raw.Installer) {
		p.Installer = raw.Installer
	}
	a := raw.Answers
	p.Answers.Placement = oneOf(a.Placement, "home", "exposed-host", "cloud", "unknown")
	p.Answers.Reachable = oneOf(a.Reachable, "internet", "home")
	p.Answers.UPnP = oneOf(optional(a.UPnP), "yes", "no", "unknown")
	if r := optional(a.Router); profileRouterText.MatchString(r) {
		p.Answers.Router = r
	}
	p.Answers.Address = oneOf(optional(a.Address), "fixed", "changing", "unknown")
	p.Answers.Protection = oneOf(a.Protection, "yes", "no")
	p.Answers.UnattendedUpgrades = oneOf(a.UnattendedUpgrades, "yes", "no")
	if p.Answers.Placement == "" || p.Answers.Reachable == "" {
		return nil, errors.New(file + " does not say where the server stands and whether it is reachable")
	}
	for _, k := range raw.Asked {
		if profileAskedKeys[k] && len(p.Asked) < len(profileAskedKeys) {
			p.Asked = append(p.Asked, k)
		}
	}
	d := raw.Detected
	p.Detected.LANAddress = profileIPv4(d.LANAddress)
	if _, n, err := net.ParseCIDR(optional(d.LAN)); err == nil && n.IP.To4() != nil {
		p.Detected.LAN = n.String()
	}
	p.Detected.Gateway = profileIPv4(d.Gateway)
	p.Detected.RouterAnswers = d.RouterAnswers
	// the router's own description: printable, at most 64 characters, as install.sh kept it
	if r := optional(d.RouterName); r != "" && len(r) <= 64 && profilePrintable(r) {
		p.Detected.RouterName = r
	}
	p.Detected.PublicIP = profileIPv4(d.PublicIP)
	p.Detected.PublicIPSource = oneOf(optional(d.PublicIPSource), "router", "outside")
	p.Detected.SharedAddress = d.SharedAddress
	p.Detected.PublicIPv4OnInterface = d.PublicIPv4OnInterface
	p.Detected.IPv6Global = d.IPv6Global
	p.Ports.HTTP = profilePort(raw.Ports.HTTP)
	p.Ports.HTTPS = profilePort(raw.Ports.HTTPS)
	return p, nil
}

func profilePrintable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// the reason a profile was not used, logged once per reason
var (
	serverProfileSaidMu sync.Mutex
	serverProfileSaid   = map[string]bool{}
)

func loadServerProfile() *ServerProfile {
	p, err := readServerProfile(serverProfilePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		serverProfileSaidMu.Lock()
		said := serverProfileSaid[err.Error()]
		serverProfileSaid[err.Error()] = true
		serverProfileSaidMu.Unlock()
		if !said {
			utils.Warn("Server profile: not used: " + err.Error())
		}
		return nil
	}
	return p
}

// ServerProfileRoute godoc
// @Summary The answers given at installation (fork)
// @Description What install.sh was told and found (where the server stands, reachable from the internet, the router, its address, the protection), for the first-run wizard's proposals. While the installation is new it takes the setup code; afterwards an administrator. 404 when the installation left no profile.
// @Tags system
// @Produce json
// @Success 200 {object} utils.APIResponse
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 404 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/fork/server-profile [get]
func ServerProfileRoute(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		utils.HTTPError(w, "Method not allowed", http.StatusMethodNotAllowed, "HTTP001")
		return
	}
	// a new installation: the setup code was checked by forkSetupCodeGuard
	if !utils.GetMainConfig().NewInstall && !utils.HasPermission(req, utils.PERM_ADMIN_READ) {
		utils.HTTPError(w, "Unauthorized", http.StatusUnauthorized, "HTTP004")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p := loadServerProfile()
	if p == nil {
		utils.HTTPError(w, "This installation has no server profile (it was not installed by install.sh, or the file is not usable).", http.StatusNotFound, "SP001")
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"status": "OK", "data": p})
}

// registerServerProfileRoute adds the route to the admin router.
func registerServerProfileRoute(admin *mux.Router) {
	admin.HandleFunc("/api/fork/server-profile", ServerProfileRoute)
}
