package main

// Fork addition (plan 56): where the server meets the VPN (package
// openvpn): the checks of Cosmos's users, the security record, the
// traffic in the monitoring, the router and the DNS name (through
// cloudflare.ExposePort, the Expose dialog's own path), and the routes of
// the panel's VPN page. Every route is on the admin router; reading takes
// PERM_ADMIN_READ, every change and the profile download PERM_ADMIN.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
	"github.com/gorilla/mux"
	"github.com/pquerna/otp/totp"

	"github.com/azukaar/cosmos-server/src/cloudflare"
	"github.com/azukaar/cosmos-server/src/dnsrecords"
	"github.com/azukaar/cosmos-server/src/docker"
	"github.com/azukaar/cosmos-server/src/metrics"
	"github.com/azukaar/cosmos-server/src/openvpn"
	"github.com/azukaar/cosmos-server/src/upnp"
	"github.com/azukaar/cosmos-server/src/utils"
)

var vpnService = openvpn.NewService()

// vpnUpdater checks and applies the server's image updates (plan 58).
var vpnUpdater = openvpn.NewUpdater(vpnService)

const vpnMaxBody = 8 << 10

func registerOpenVPNRoutes(admin *mux.Router) {
	admin.HandleFunc("/api/vpn", vpnStatusRoute)
	admin.HandleFunc("/api/vpn/install", vpnInstallRoute)
	admin.HandleFunc("/api/vpn/settings", vpnSettingsRoute)
	admin.HandleFunc("/api/vpn/uninstall", vpnUninstallRoute)
	admin.HandleFunc("/api/vpn/restart", vpnRestartRoute)
	admin.HandleFunc("/api/vpn/unlock", vpnUnlockRoute)
	admin.HandleFunc("/api/vpn/logs", vpnLogsRoute)
	admin.HandleFunc("/api/vpn/update", vpnUpdateRoute)
	admin.HandleFunc("/api/vpn/clients", vpnClientAddRoute)
	admin.HandleFunc("/api/vpn/clients/edit", vpnClientEditRoute)
	admin.HandleFunc("/api/vpn/clients/revoke", vpnClientRevokeRoute)
	admin.HandleFunc("/api/vpn/clients/disconnect", vpnClientDisconnectRoute)
	admin.HandleFunc("/api/vpn/clients/profile", vpnClientProfileRoute)
}

// startOpenVPN sets the hooks and keeps the management connection.
func startOpenVPN() {
	openvpn.SetBaseDir(utils.CONFIGFOLDER + "openvpn")
	openvpn.CheckPassword = func(user, password string) bool { return utils.CheckPassword(user, password) == nil }
	openvpn.CheckTOTP = func(user, code string) bool {
		u, err := utils.GetUser(user)
		return err == nil && u.MFAKey != "" && u.Was2FAVerified && totp.Validate(code, u.MFAKey)
	}
	push := func(id string, in, out int64) {
		def := func(label string) metrics.DataDef {
			return metrics.DataDef{Period: time.Minute, Label: label, AggloType: "sum", SetOperation: "sum", Unit: "B", Object: "vpn@" + id}
		}
		metrics.PushSetMetric("vpn.rx."+id, int(in), def("VPN received from "+id))
		metrics.PushSetMetric("vpn.tx."+id, int(out), def("VPN sent to "+id))
		metrics.PushSetMetric("vpn.rx.all", int(in), def("VPN received, all clients"))
		metrics.PushSetMetric("vpn.tx.all", int(out), def("VPN sent, all clients"))
	}
	kinds := map[string]string{"vpn.connected": utils.SecVPNConnected, "vpn.refused": utils.SecVPNRefused, "vpn.locked": utils.SecVPNLocked}
	notify := func(kind string, f map[string]string) {
		if strings.HasPrefix(kind, "vpn.update.") {
			vpnUpdateNotice(kind, f)
			return
		}
		known, ok := kinds[kind]
		if !ok {
			return
		}
		ev := utils.SecurityEvent{Kind: known, IP: f["ip"], Target: f["client"], Details: map[string]string{}}
		for k, v := range f {
			if k != "ip" && k != "client" {
				ev.Details[k] = v
			}
		}
		utils.RecordSecurityEvent(ev)
	}
	logf := func(level, msg string) {
		switch level {
		case "warn":
			utils.Warn(msg)
		case "error":
			utils.Error(msg, nil)
		default:
			utils.Log(msg)
		}
	}
	openvpn.SetHooks(push, notify, logf)
	go vpnService.Run(make(chan struct{}))
	go vpnUpdater.Run(make(chan struct{}), vpnDocker)
}

// repairOpenVPNFileModes runs right after the start's `chmod -R 600` of the
// configuration folder, which leaves OpenVPN (running as nobody) unable to
// read its client files and CRL: every client was refused (plan 61).
func repairOpenVPNFileModes() {
	if err := openvpn.RepairFileModes(); err != nil {
		utils.Error("VPN: could not put back the modes of its files; clients may be refused until the next change", err)
	}
}

// vpnUpdateNotice tells an update of the VPN server (plan 58): in the
// notifications and, through them, on Telegram, with the VPN page's Update
// card as the place to go.
func vpnUpdateNotice(kind string, f map[string]string) {
	defer func() { recover() }()
	vars := []string{}
	for _, k := range []string{"from", "to", "packages", "before", "after", "reason"} {
		if v, ok := f[k]; ok {
			vars = append(vars, k, v)
		}
	}
	if h, err := strconv.Atoi(f["hour"]); err == nil {
		vars = append(vars, "hour", fmt.Sprintf("%02d", h))
	}
	level := "info"
	info := &utils.NotificationInfo{Kind: kind, Source: "updates",
		Title:   utils.NText("notif."+kind+".title", vars...),
		What:    utils.NText("notif."+kind+".what", vars...),
		Subject: &utils.NotificationSubject{Type: "release", Name: f["to"], Link: "/cosmos-ui/vpn/update"}}
	if kind == "vpn.update.failed" {
		level = "error"
		if f["back"] == "true" {
			info.Means = utils.NText("notif.vpn.update.failed.back", vars...)
		} else {
			info.Means = utils.NText("notif.vpn.update.failed.notBack", vars...)
		}
	}
	utils.WriteNotification(utils.Notification{Recipient: "admin", Level: level, Fork: info})
}

var (
	vpnDockerMu   sync.Mutex
	vpnDockerUsed *client.Client
)

func vpnDocker() (openvpn.Docker, error) {
	if err := docker.Connect(); err != nil || docker.DockerClient == nil {
		return nil, errors.New("Docker does not answer")
	}
	d := docker.DockerClient
	vpnDockerMu.Lock()
	if vpnDockerUsed != d {
		openvpn.UseDocker(d)
		vpnDockerUsed = d
	}
	vpnDockerMu.Unlock()
	return d, nil
}

func vpnAnswer(w http.ResponseWriter, data any) {
	json.NewEncoder(w).Encode(utils.APIResponse{Status: "OK", Data: data})
}

func vpnRead(w http.ResponseWriter, req *http.Request, perm utils.Permission, into any) bool {
	if utils.CheckPermissions(w, req, perm) != nil {
		return false
	}
	if req.Method != "POST" {
		utils.HTTPError(w, "Method not allowed", http.StatusMethodNotAllowed, "HTTP001")
		return false
	}
	if into == nil {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, vpnMaxBody+1))
	if err != nil || len(raw) > vpnMaxBody {
		utils.HTTPError(w, "Request too large", http.StatusRequestEntityTooLarge, "VPN001")
		return false
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		utils.HTTPError(w, "Invalid request", http.StatusBadRequest, "VPN002")
		return false
	}
	return true
}

func vpnRefuse(w http.ResponseWriter, err error) {
	utils.HTTPError(w, err.Error(), http.StatusBadRequest, "VPN003")
}

// ---- proposals ----

// vpnUsedNetworks: the host's own networks and Docker's, which the tunnel
// must not overlap.
func vpnUsedNetworks() []netip.Prefix {
	out := []netip.Prefix{}
	ifaces, _ := net.Interfaces()
	for _, i := range ifaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
				out = append(out, p.Masked())
			}
		}
	}
	if docker.Connect() == nil && docker.DockerClient != nil {
		nets, err := docker.DockerClient.NetworkList(context.Background(), types.NetworkListOptions{})
		if err == nil {
			for _, n := range nets {
				for _, c := range n.IPAM.Config {
					if p, err := netip.ParsePrefix(c.Subnet); err == nil {
						out = append(out, p.Masked())
					}
				}
			}
		}
	}
	return out
}

// vpnPortFree: nothing listens on the UDP port of the host, no app port
// of the router uses it, and it is not on the list of dangerous ports.
func vpnPortFree(port int, own int) bool {
	if port == own {
		return true
	}
	if port < 1024 || port > 65535 || port == 1194 || cloudflare.IsRiskyPort(port) {
		return false
	}
	cfg := utils.GetMainConfig().HTTPConfig
	if upnp.IsReserved(cfg, port) {
		return false
	}
	for _, c := range cfg.UPnP.AppPorts {
		if c.Port == port || c.ExternalPort == port || c.AssignedPort == port {
			return false
		}
	}
	if p, _ := strconv.Atoi(cfg.HTTPSPort); p == port {
		return false
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

type vpnProposal struct {
	Settings openvpn.Settings
	Sources  map[string]string // where each proposal came from
	Domains  []string          // where a name can be given
	Users    []vpnUser
	UPnPOn   bool   // the router is asked for ports at all
	PublicIP string `json:",omitempty"`
}

type vpnUser struct {
	Nickname string
	Has2FA   bool
}

func vpnPropose(current *openvpn.State) vpnProposal {
	p := vpnProposal{Sources: map[string]string{}, Domains: cloudflare.PortNameDomains(), Users: []vpnUser{}}
	p.UPnPOn = utils.GetMainConfig().HTTPConfig.UPnP.Enabled
	p.PublicIP = dnsrecords.CurrentAddress()
	if current != nil && current.Settings.Port != 0 {
		p.Settings = current.Settings
	} else {
		for i := 0; i < 50; i++ {
			port := 20000 + rand.Intn(41000)
			if vpnPortFree(port, 0) {
				p.Settings.Port = port
				p.Sources["Port"] = "random, free on this server and on the router's list"
				break
			}
		}
		p.Settings.Subnet = openvpn.ProposeSubnet(vpnUsedNetworks())
		p.Sources["Subnet"] = "the first 10.N.0.0/24 that no network of this server uses"
		n := localNetwork()
		if n.LAN != "" {
			p.Settings.Home = []string{n.LAN}
			p.Sources["Home"] = "the network of " + n.DefaultInterface
		}
		if n.Gateway != "" {
			p.Settings.DNS = []string{n.Gateway}
			p.Sources["DNS"] = "the router (the default gateway)"
		}
		p.Settings.UPnP = p.UPnPOn
		for _, d := range p.Domains {
			for _, label := range []string{"vpn", "vpn2", "openvpn"} {
				if cloudflare.PortNameProblem(label+"."+d, openvpn.ContainerName) == "" {
					p.Settings.Hostname = label + "." + d
					p.Sources["Hostname"] = "a DNS-only name under " + d + ", kept on the public address by Cosmos"
					break
				}
			}
			if p.Settings.Hostname != "" {
				break
			}
		}
		if p.Settings.Hostname == "" && p.PublicIP != "" {
			p.Settings.Hostname = p.PublicIP
			p.Sources["Hostname"] = "the public address (no domain where Cosmos can write a name): profiles must be downloaded again if it changes"
		}
	}
	users, err := utils.ListUsers("")
	if err == nil {
		for _, u := range users {
			if u.Password == "" {
				continue // invited, not registered: no password to check
			}
			p.Users = append(p.Users, vpnUser{Nickname: u.Nickname, Has2FA: u.MFAKey != "" && u.Was2FAVerified})
		}
	}
	sort.Slice(p.Users, func(i, j int) bool { return p.Users[i].Nickname < p.Users[j].Nickname })
	return p
}

func vpnUserExists(name string) bool {
	_, err := utils.GetUser(name)
	return err == nil
}

// ---- status ----

type vpnClientView struct {
	openvpn.Client
	Connected bool
	BytesIn   int64
	BytesOut  int64
}

type vpnStatus struct {
	Installed bool
	Settings  openvpn.Settings
	Container openvpn.ContainerState
	Managed   bool // the management connection is up
	Clients   []vpnClientView
	Open      []openvpn.Session
	Recent    []openvpn.Session
	Locks     map[string]int64
	Exposed   *utils.UPnPAppPort `json:",omitempty"`
	// the compatibility server (plan 57): listening (a compatible device
	// exists), its management connection, its router port
	CompatActive  bool
	CompatManaged bool
	// the server's image updates (plan 58): one waiting, the last result
	Update        *openvpn.PendingUpdate `json:",omitempty"`
	LastUpdate    *openvpn.UpdateResult  `json:",omitempty"`
	ExposedCompat *utils.UPnPAppPort     `json:",omitempty"`
	// ImageReady: this build names a published image (false: install refused)
	ImageReady bool
	Proposal   vpnProposal
}

// vpnStatusRoute godoc
// @Summary VPN: state, clients and connections
// @Description The OpenVPN server Cosmos runs (plan 56): installed or not, its settings, its container, its clients (never their keys), the open connections and the last ones, what is locked after wrong tries, its router port, and the proposals of the install form.
// @Tags vpn
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.APIResponse
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn [get]
func vpnStatusRoute(w http.ResponseWriter, req *http.Request) {
	if utils.CheckPermissions(w, req, utils.PERM_ADMIN_READ) != nil {
		return
	}
	if req.Method != "GET" {
		utils.HTTPError(w, "Method not allowed", http.StatusMethodNotAllowed, "HTTP001")
		return
	}
	st, err := openvpn.Load()
	out := vpnStatus{Clients: []vpnClientView{}, Locks: vpnService.Locks(), ImageReady: openvpn.ImagePublished()}
	if err == nil {
		out.Installed, out.Settings = st.Installed, st.Settings
		out.Update, out.LastUpdate = st.Update, st.LastUpdate
		out.Proposal = vpnPropose(&st)
	} else {
		out.Proposal = vpnPropose(nil)
	}
	if d, err := vpnDocker(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		out.Container = openvpn.Inspect(ctx, d)
		cancel()
	}
	out.Managed = vpnService.Connected()
	out.CompatActive = err == nil && openvpn.CompatActive(st.Settings, st.Clients)
	out.CompatManaged = vpnService.CompatConnected()
	out.Open, out.Recent = vpnService.Sessions()
	if len(out.Recent) > 50 {
		out.Recent = out.Recent[:50]
	}
	live := map[string]openvpn.Session{}
	for _, s := range out.Open {
		live[s.ClientID] = s
	}
	for _, c := range st.Clients {
		v := vpnClientView{Client: c}
		if s, ok := live[c.ID]; ok {
			v.Connected, v.BytesIn, v.BytesOut = true, s.BytesIn, s.BytesOut
		}
		out.Clients = append(out.Clients, v)
	}
	for _, c := range utils.GetMainConfig().HTTPConfig.UPnP.AppPorts {
		if c.Container != openvpn.ContainerName {
			continue
		}
		c := c
		if out.Settings.CompatPort != 0 && c.Port == out.Settings.CompatPort {
			out.ExposedCompat = &c
		} else {
			out.Exposed = &c
		}
	}
	vpnAnswer(w, out)
}

// ---- install, settings, uninstall ----

// vpnApply makes the server what the settings say: configuration, container,
// router port and name. It returns warnings (the router or the name) that do
// not undo the rest.
func vpnApply(set openvpn.Settings, previous *openvpn.State) ([]string, error) {
	warnings := []string{}
	own := 0
	if previous != nil {
		own = previous.Settings.Port
	}
	if !vpnPortFree(set.Port, own) {
		return nil, errors.New("port " + strconv.Itoa(set.Port) + " is used on this server, kept for the router, or dangerous to open: choose another")
	}
	name := ""
	if _, err := netip.ParseAddr(set.Hostname); err != nil {
		name = set.Hostname
		if problem := cloudflare.PortNameProblem(name, openvpn.ContainerName); problem != "" && set.UPnP {
			return nil, errors.New(problem)
		}
	}
	d, err := vpnDocker()
	if err != nil {
		return nil, err
	}
	if _, err := openvpn.Configure(set); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	needsRecreate := previous == nil || !previous.Installed || previous.Settings.Port != set.Port || previous.Settings.Subnet != set.Subnet
	if needsRecreate {
		if previous != nil && previous.Settings.Port != 0 && previous.Settings.Port != set.Port {
			cloudflare.WithdrawPort(openvpn.ContainerName, previous.Settings.Port, "udp")
		}
		if err := openvpn.Recreate(ctx, d); err != nil {
			return nil, err
		}
	} else if err := openvpn.ApplyFirewall(ctx, d); err != nil {
		warnings = append(warnings, err.Error())
	}
	if set.UPnP {
		if err := cloudflare.ExposePort(openvpn.ContainerName, set.Port, "udp", name); err != nil {
			warnings = append(warnings, "the router or the name: "+err.Error())
		}
	} else if previous != nil && previous.Settings.UPnP {
		cloudflare.WithdrawPort(openvpn.ContainerName, previous.Settings.Port, "udp")
	}
	if st, err := openvpn.Load(); err == nil {
		warnings = append(warnings, vpnCompatRouter(st, previous != nil && previous.Settings.UPnP)...)
	}
	return warnings, nil
}

// vpnCompatRouter asks the router for the compatibility server's port
// while it listens and UPnP is on, and gives it back otherwise (plan 57).
// No name: the main name already points home.
func vpnCompatRouter(st openvpn.State, wasAsked bool) []string {
	if st.Settings.CompatPort == 0 {
		return nil
	}
	if st.Settings.UPnP && openvpn.CompatActive(st.Settings, st.Clients) {
		if err := cloudflare.ExposePort(openvpn.ContainerName, st.Settings.CompatPort, "udp", ""); err != nil {
			return []string{"the router, for the compatibility port: " + err.Error()}
		}
		return nil
	}
	for _, c := range utils.GetMainConfig().HTTPConfig.UPnP.AppPorts {
		if c.Container == openvpn.ContainerName && c.Port == st.Settings.CompatPort {
			cloudflare.WithdrawPort(openvpn.ContainerName, st.Settings.CompatPort, "udp")
		}
	}
	return nil
}

// vpnCompatChanged follows a change of the devices: when the compatibility
// server starts or stops listening the container is made again (its ports
// and its second server), else the firewall is loaded again.
func vpnCompatChanged(wasActive bool) []string {
	st, err := openvpn.Load()
	if err != nil {
		return []string{err.Error()}
	}
	if openvpn.CompatActive(st.Settings, st.Clients) == wasActive {
		return vpnFirewall()
	}
	d, err := vpnDocker()
	if err != nil {
		return []string{err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	warnings := []string{}
	if err := openvpn.Recreate(ctx, d); err != nil {
		warnings = append(warnings, err.Error())
	}
	return append(warnings, vpnCompatRouter(st, true)...)
}

// vpnCompatSetup gives the compatibility server its port and network the
// first time a compatible device is added (plan 57).
func vpnCompatSetup() error {
	st, err := openvpn.Load()
	if err != nil {
		return err
	}
	if st.Settings.CompatPort != 0 {
		_, err := openvpn.EnsureCompat(0, "")
		return err
	}
	port := 0
	for i := 0; i < 50 && port == 0; i++ {
		p := 20000 + rand.Intn(41000)
		if p != st.Settings.Port && vpnPortFree(p, 0) {
			port = p
		}
	}
	if port == 0 {
		return errors.New("no free port was found for the compatibility server")
	}
	used := vpnUsedNetworks()
	used = append(used, netip.MustParsePrefix(st.Settings.Subnet))
	for _, h := range st.Settings.Home {
		if p, err := netip.ParsePrefix(h); err == nil {
			used = append(used, p)
		}
	}
	subnet := openvpn.ProposeSubnet(used)
	if subnet == "" {
		return errors.New("no free network was found for the compatibility server")
	}
	_, err = openvpn.EnsureCompat(port, subnet)
	return err
}

type vpnSettingsRequest struct {
	Port     int
	Hostname string
	Subnet   string
	Home     []string
	DNS      []string
	UPnP     bool
	// UpdateHour: the hour of the automatic update (plan 58); absent keeps it
	UpdateHour *int `json:",omitempty"`
}

func (r vpnSettingsRequest) settings() openvpn.Settings {
	clean := func(l []string) []string {
		out := []string{}
		for _, s := range l {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return openvpn.Settings{Port: r.Port, Hostname: strings.ToLower(strings.TrimSpace(r.Hostname)), Subnet: strings.TrimSpace(r.Subnet),
		Home: clean(r.Home), DNS: clean(r.DNS), UPnP: r.UPnP, UpdateHour: r.UpdateHour}
}

// vpnInstallRoute godoc
// @Summary VPN: install the OpenVPN server
// @Description Makes the keys, writes the configuration, creates and starts the container, and asks the router for the port with its DNS-only name when UPnP is on.
// @Tags vpn
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body vpnSettingsRequest true "Port, address, tunnel network, home networks, DNS, UPnP"
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Failure 409 {object} utils.HTTPErrorResult
// @Router /api/vpn/install [post]
func vpnInstallRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnSettingsRequest
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	if st, err := openvpn.Load(); err == nil && st.Installed {
		utils.HTTPError(w, "The VPN is installed already", http.StatusConflict, "VPN004")
		return
	}
	if !openvpn.ImagePublished() {
		utils.HTTPError(w, "The VPN's image is not published yet: this build of Cosmos cannot install the VPN", http.StatusConflict, "VPN005")
		return
	}
	set := r.settings()
	if err := set.Validate(); err != nil {
		vpnRefuse(w, err)
		return
	}
	warnings, err := vpnApply(set, nil)
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, "", "action", "install", "port", strconv.Itoa(set.Port))
	vpnAnswer(w, map[string]any{"warnings": warnings})
}

// vpnSettingsRoute godoc
// @Summary VPN: change the settings
// @Description Changes the port, the address, the home networks, the DNS servers or UPnP. A new port recreates the container and moves the router port; profiles must then be downloaded again (as for a new address). The tunnel network cannot change while there are clients.
// @Tags vpn
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body vpnSettingsRequest true "The settings"
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/settings [post]
func vpnSettingsRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnSettingsRequest
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	st, err := openvpn.Load()
	if err != nil || !st.Installed {
		vpnRefuse(w, errors.New("the VPN is not installed"))
		return
	}
	set := r.settings()
	if err := set.Validate(); err != nil {
		vpnRefuse(w, err)
		return
	}
	warnings, err := vpnApply(set, &st)
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, "", "action", "settings", "port", strconv.Itoa(set.Port))
	vpnAnswer(w, map[string]any{"warnings": warnings})
}

type vpnUninstallRequest struct {
	// Forget deletes the keys and the clients too (typed "forget" to confirm)
	Forget string
}

// vpnUninstallRoute godoc
// @Summary VPN: uninstall
// @Description Removes the container and its network, and closes its router port with its name. The keys and the clients stay for a later install unless Forget is "forget": then every profile stops working for good.
// @Tags vpn
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body vpnUninstallRequest true "Forget: forget, or empty"
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/uninstall [post]
func vpnUninstallRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnUninstallRequest
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	if r.Forget != "" && r.Forget != "forget" {
		vpnRefuse(w, errors.New("to forget the keys, type forget"))
		return
	}
	st, err := openvpn.Load()
	if err != nil {
		vpnRefuse(w, errors.New("the VPN is not installed"))
		return
	}
	d, err := vpnDocker()
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	if st.Settings.Port != 0 {
		cloudflare.WithdrawPort(openvpn.ContainerName, st.Settings.Port, "udp")
	}
	if st.Settings.CompatPort != 0 {
		cloudflare.WithdrawPort(openvpn.ContainerName, st.Settings.CompatPort, "udp")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := openvpn.Remove(ctx, d, true); err != nil {
		vpnRefuse(w, err)
		return
	}
	if r.Forget == "forget" {
		if err := openvpn.Forget(); err != nil {
			vpnRefuse(w, err)
			return
		}
	} else {
		openvpn.Update(func(s *openvpn.State) error { s.Installed = false; return nil })
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, "", "action", "uninstall", "forget", strconv.FormatBool(r.Forget == "forget"))
	vpnAnswer(w, nil)
}

// vpnRestartRoute godoc
// @Summary VPN: restart the server
// @Description Restarts the container: the open connections reconnect by themselves.
// @Tags vpn
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/restart [post]
func vpnRestartRoute(w http.ResponseWriter, req *http.Request) {
	if !vpnRead(w, req, utils.PERM_ADMIN, nil) {
		return
	}
	d, err := vpnDocker()
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := openvpn.Reload(ctx, d); err != nil {
		vpnRefuse(w, err)
		return
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, "", "action", "restart")
	vpnAnswer(w, nil)
}

// vpnUpdateRoute godoc
// @Summary VPN: update the server now
// @Description Applies the newer image of the VPN server that this Cosmos brings (plan 58): the server is made again from it, and when it does not answer within 90 seconds the image before is put back. Devices reconnect by themselves. The result is also told in the notifications.
// @Tags vpn
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/update [post]
func vpnUpdateRoute(w http.ResponseWriter, req *http.Request) {
	if !vpnRead(w, req, utils.PERM_ADMIN, nil) {
		return
	}
	d, err := vpnDocker()
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	res, err := vpnUpdater.Apply(ctx, d, true)
	utils.AuditSecurity(req, utils.SecVPNChanged, "", "action", "update", "from", res.FromVersion, "to", res.ToVersion, "ok", strconv.FormatBool(err == nil))
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	vpnAnswer(w, res)
}

// vpnUnlockRoute godoc
// @Summary VPN: lift the locks
// @Description Lifts every lock the wrong tries made (addresses and clients).
// @Tags vpn
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.APIResponse
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/unlock [post]
func vpnUnlockRoute(w http.ResponseWriter, req *http.Request) {
	if !vpnRead(w, req, utils.PERM_ADMIN, nil) {
		return
	}
	vpnService.Unlock()
	utils.AuditSecurity(req, utils.SecVPNChanged, "", "action", "unlock")
	vpnAnswer(w, nil)
}

// vpnLogsRoute godoc
// @Summary VPN: the server's log
// @Description The last 300 lines of the OpenVPN container's log.
// @Tags vpn
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/logs [get]
func vpnLogsRoute(w http.ResponseWriter, req *http.Request) {
	if utils.CheckPermissions(w, req, utils.PERM_ADMIN_READ) != nil {
		return
	}
	if req.Method != "GET" {
		utils.HTTPError(w, "Method not allowed", http.StatusMethodNotAllowed, "HTTP001")
		return
	}
	d, err := vpnDocker()
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	text, err := openvpn.Logs(ctx, d, 300)
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	vpnAnswer(w, text)
}

// ---- clients ----

type vpnClientRequest struct {
	ID       string `json:",omitempty"`
	Name     string
	User     string
	Auth     string
	Traffic  string
	Disabled bool `json:",omitempty"`
	// Compat: an older device (OpenVPN 2.3/2.4), only when adding (plan 57)
	Compat bool `json:",omitempty"`
}

// vpnFirewall loads the rules again after a change of the clients; a
// failure is a warning (the next start applies them).
func vpnFirewall() []string {
	d, err := vpnDocker()
	if err != nil {
		return []string{err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := openvpn.ApplyFirewall(ctx, d); err != nil {
		return []string{err.Error()}
	}
	return []string{}
}

// vpnClientAddRoute godoc
// @Summary VPN: add a client
// @Description Makes a device's certificate and keys. Auth is cert (the certificate only, for routers), password (and the Cosmos user's password) or password-2fa (and the user's 2FA code); Traffic is home (the home networks only) or all. Compat makes a device for the compatibility server (OpenVPN 2.3/2.4, such as routers' stock firmware): the first one sets that server up on a port of its own and restarts the VPN.
// @Tags vpn
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body vpnClientRequest true "Name, user, authentication and traffic"
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/clients [post]
func vpnClientAddRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnClientRequest
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	if _, err := vpnDocker(); err != nil {
		vpnRefuse(w, err)
		return
	}
	if r.Auth == openvpn.AuthPassword2FA {
		if u, err := utils.GetUser(r.User); err == nil && (u.MFAKey == "" || !u.Was2FAVerified) {
			vpnRefuse(w, errors.New(r.User+" has no 2FA set up: set it up in the user's settings first, or choose the password only"))
			return
		}
	}
	before, err := openvpn.Load()
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	wasActive := openvpn.CompatActive(before.Settings, before.Clients)
	if r.Compat {
		if err := vpnCompatSetup(); err != nil {
			vpnRefuse(w, err)
			return
		}
	}
	c, err := openvpn.AddClient(openvpn.NewClient{Name: strings.TrimSpace(r.Name), User: r.User, Auth: r.Auth, Traffic: r.Traffic, Compat: r.Compat}, vpnUserExists)
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, c.Name, "action", "client.add", "auth", c.Auth, "traffic", c.Traffic, "compat", strconv.FormatBool(c.Compat))
	vpnAnswer(w, map[string]any{"client": c, "warnings": vpnCompatChanged(wasActive)})
}

// vpnClientEditRoute godoc
// @Summary VPN: change a client
// @Description Changes a client's name, user, authentication, traffic, or disables it (refused at the next connection; the open one is ended). The profile stays valid, except that a change of authentication needs the new profile.
// @Tags vpn
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body vpnClientRequest true "The client's id and what it becomes"
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/clients/edit [post]
func vpnClientEditRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnClientRequest
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	if r.Auth == openvpn.AuthPassword2FA {
		if u, err := utils.GetUser(r.User); err == nil && (u.MFAKey == "" || !u.Was2FAVerified) {
			vpnRefuse(w, errors.New(r.User+" has no 2FA set up"))
			return
		}
	}
	signInChanged := false
	c, err := openvpn.EditClient(r.ID, func(c *openvpn.Client) error {
		signInChanged = c.Auth != r.Auth || c.User != r.User
		c.Name, c.User, c.Auth, c.Traffic, c.Disabled = strings.TrimSpace(r.Name), r.User, r.Auth, r.Traffic, r.Disabled
		return nil
	}, vpnUserExists)
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	warnings := vpnFirewall()
	if signInChanged {
		// review 3: the session tokens OpenVPN gave under the old way of
		// signing in would let a device back in for hours without it. A
		// restart gives the server a new token secret: every token of every
		// device ends, and each signs in again (the others with their
		// password and code, as usual after a restart).
		if d, err := vpnDocker(); err != nil {
			warnings = append(warnings, err.Error())
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			if err := openvpn.Reload(ctx, d); err != nil {
				warnings = append(warnings, err.Error())
			}
			cancel()
		}
	} else if c.Disabled {
		if err := vpnService.Disconnect(c.ID); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, c.Name, "action", "client.edit", "auth", c.Auth, "traffic", c.Traffic, "disabled", strconv.FormatBool(c.Disabled))
	vpnAnswer(w, map[string]any{"client": c, "warnings": warnings})
}

type vpnClientRef struct {
	ID string
}

// vpnClientRevokeRoute godoc
// @Summary VPN: revoke a client
// @Description Revokes the client's certificate for good (the CRL), forgets its keys and ends its connection. It stays listed for its history.
// @Tags vpn
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body vpnClientRef true "The client's id"
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/clients/revoke [post]
func vpnClientRevokeRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnClientRef
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	before, err := openvpn.Load()
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	wasActive := openvpn.CompatActive(before.Settings, before.Clients)
	c, err := openvpn.Revoke(r.ID)
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	warnings := vpnCompatChanged(wasActive)
	if err := vpnService.Disconnect(c.ID); err != nil {
		warnings = append(warnings, err.Error())
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, c.Name, "action", "client.revoke")
	vpnAnswer(w, map[string]any{"client": c, "warnings": warnings})
}

// vpnClientDisconnectRoute godoc
// @Summary VPN: end a client's connection
// @Description Ends the open connections of a client; it may connect again (disable or revoke it to keep it out).
// @Tags vpn
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body vpnClientRef true "The client's id"
// @Success 200 {object} utils.APIResponse
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/clients/disconnect [post]
func vpnClientDisconnectRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnClientRef
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	if err := vpnService.Disconnect(r.ID); err != nil {
		vpnRefuse(w, err)
		return
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, r.ID, "action", "client.disconnect")
	vpnAnswer(w, nil)
}

// vpnClientProfileRoute godoc
// @Summary VPN: download a client's profile
// @Description The client's .ovpn file, with its certificate and keys inline: whoever holds it can connect (with the password and 2FA code when the client asks for them). Recorded in the security record.
// @Tags vpn
// @Accept json
// @Produce application/x-openvpn-profile
// @Security BearerAuth
// @Param request body vpnClientRef true "The client's id"
// @Success 200 {string} string "The profile"
// @Failure 400 {object} utils.HTTPErrorResult
// @Failure 401 {object} utils.HTTPErrorResult
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/vpn/clients/profile [post]
func vpnClientProfileRoute(w http.ResponseWriter, req *http.Request) {
	var r vpnClientRef
	if !vpnRead(w, req, utils.PERM_ADMIN, &r) {
		return
	}
	profile, c, err := openvpn.ProfileFor(r.ID)
	if err != nil {
		vpnRefuse(w, err)
		return
	}
	utils.AuditSecurity(req, utils.SecVPNChanged, c.Name, "action", "profile")
	w.Header().Set("Content-Type", "application/x-openvpn-profile")
	w.Header().Set("Content-Disposition", `attachment; filename="`+c.ID+`.ovpn"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(profile))
}
