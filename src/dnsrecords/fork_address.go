package dnsrecords

// Fork addition (plan 55, plan 47 E4): the address Cosmos publishes for its
// names, said and followed.
//
// Where it comes from, when HTTPConfig.AdvertisedAddress is empty (the
// default): the router's own outside address over UPnP first (plan 47 Q8: no
// third party is asked while the router answers with a public address); when
// the router does not answer, or answers with an address that is not public
// (a carrier's shared address, or a second router), the outside services of
// DetectPublicIP. An interface or a fixed address is used as before.
//
// What is said: the administrators are told when the address changed (the
// names Cosmos manages are rewritten by the next pass), when no address could
// be found for ten minutes (the last known one stays published) and when it
// is found again, and once per address when the router's own address is a
// carrier's shared one (the internet cannot reach the server through it over
// IPv4). A lookup that fails is logged once per failure period, not at every
// pass. The state is served to the Domains page (AddressNow).

import (
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/azukaar/cosmos-server/src/upnp"
	"github.com/azukaar/cosmos-server/src/utils"
)

const (
	// lostAfter is how long no address may be found before the administrators are told
	lostAfter = 10 * time.Minute
	// the panel's page of the domains
	domainsLink = "/cosmos-ui/config-general/https"
	lostThread  = "dns.address.lost"
)

// Sources of the address.
const (
	SourceRouter    = "router"
	SourceOutside   = "outside"
	SourceInterface = "interface"
	SourceFixed     = "fixed"
)

// AddressState is what the Domains page shows of the published address.
type AddressState struct {
	Address string `json:"address"`
	Source  string `json:"source"`
	// Previous and ChangedAt: the last change seen since Cosmos started
	Previous  string    `json:"previous,omitempty"`
	ChangedAt time.Time `json:"changedAt,omitempty"`
	// LastWrite: the last pass that changed records at a provider
	LastWrite time.Time `json:"lastWrite,omitempty"`
	// FailingSince and Error: no address can be found now (the last known one stays)
	FailingSince time.Time `json:"failingSince,omitempty"`
	Error        string    `json:"error,omitempty"`
	// RouterAddress is the router's own outside address when it said it;
	// Shared: that address is not a public one
	RouterAddress string `json:"routerAddress,omitempty"`
	Shared        bool   `json:"shared"`
	// Managed: some domain has Cosmos manage its records (else nothing is looked up)
	Managed bool `json:"managed"`
}

// Variables for the tests.
var (
	routerAddress  = upnp.RouterAddress
	outsideAddress = DetectPublicIP
	addressClock   = time.Now
	// refreshRouter asks the router module to look now after a change (its
	// view of the outside address would otherwise wait for its next pass)
	refreshRouter = func() { go upnp.CheckNow() }
)

var (
	addressMu    sync.Mutex
	address      AddressState
	lostTold     bool
	looked       bool                // a look was made since the start (what is known is in memory only)
	sharedTold   = map[string]bool{} // the addresses the shared-address notice was given for (review: not again on a switch back)
	disagreeTold string              // "router/outside" pair already logged (review: once, not every 30 s)
	detectState  struct {
		router string
		shared bool
	}
)

// The Telegram notifier asks whether the address is lost now, once it was
// looked for (as fail2ban/notify.go does for its outage).
func init() {
	utils.RegisterThreadLevel(lostThread, func(thread string) (bool, bool) {
		addressMu.Lock()
		defer addressMu.Unlock()
		switch {
		case thread != lostThread || !looked:
			return false, false
		case lostTold:
			return true, true
		case !address.FailingSince.IsZero():
			return false, false
		}
		return false, true
	})
	utils.RegisterOpenThreads(lostThread, func() ([]string, bool) {
		addressMu.Lock()
		defer addressMu.Unlock()
		if !looked {
			return nil, false
		}
		if lostTold {
			return []string{lostThread}, true
		}
		return nil, true
	})
}

// AddressNow is the state of the published address.
func AddressNow() AddressState {
	addressMu.Lock()
	defer addressMu.Unlock()
	st := address
	st.Managed = anyManagedZone()
	return st
}

// verifyEvery is how long an outside service's confirmation of the router's
// address holds: the router's word is published only while it agrees with
// what the internet sees, checked at every change and at least this often.
// Review: 3 minutes, so that a router that keeps reporting its old address
// after a failover or a reconnect is not followed for long.
const verifyEvery = 3 * time.Minute

var verified struct {
	address string
	at      time.Time
}

// detectedAddress is the address to publish when none is set: the router's
// public outside address while an outside service confirms it (plan 47 Q8),
// else the outside services' answer. The router is only the default
// gateway (src/upnp, discover), but its word alone never moves the records:
// a router that says another address than the internet sees is not followed.
func detectedAddress() (string, string, error) {
	ip, public, err := routerAddress()
	now := addressClock()
	// review: a router that answers 0.0.0.0 (its WAN reconnecting) or no
	// IPv4 address gave no address; it is not a carrier's shared one
	if err == nil {
		if parsed := net.ParseIP(ip); parsed == nil || parsed.To4() == nil || parsed.IsUnspecified() {
			err = errNoRouterAddress
		}
	}
	addressMu.Lock()
	detectState.router, detectState.shared = "", false
	if err == nil {
		detectState.router, detectState.shared = ip, !public
	}
	confirmed := err == nil && public && verified.address == ip && now.Sub(verified.at) < verifyEvery
	addressMu.Unlock()
	if confirmed {
		return ip, SourceRouter, nil
	}
	out, outErr := outsideAddress()
	if outErr != nil {
		return "", "", outErr
	}
	addressMu.Lock()
	verified.address, verified.at = out, now
	addressMu.Unlock()
	if err == nil && public {
		if out == ip {
			return ip, SourceRouter, nil
		}
		pair := ip + "/" + out
		addressMu.Lock()
		tell := disagreeTold != pair
		disagreeTold = pair
		addressMu.Unlock()
		if tell {
			utils.Warn("[DynDNS] the router says its address is " + ip + ", the internet sees " + out + ": " + out + " is published (said once while this lasts)")
		}
	}
	return out, SourceOutside, nil
}

// sourceOf names where an AdvertisedAddress setting takes the address from.
func sourceOf(setting string) string {
	setting = strings.TrimSpace(setting)
	switch {
	case setting == "":
		return ""
	case strings.HasPrefix(setting, interfacePrefix):
		return SourceInterface
	case net.ParseIP(setting) != nil:
		return SourceFixed
	}
	return ""
}

// addressSeen is told the outcome of every look (refreshAddress).
func addressSeen(setting string, found string, source string, err error) {
	now := addressClock()
	addressMu.Lock()
	defer addressMu.Unlock()
	first := !looked
	looked = true
	if s := sourceOf(setting); s != "" {
		source = s
		detectState.router, detectState.shared = "", false
	}
	address.RouterAddress, address.Shared = detectState.router, detectState.shared
	if err != nil {
		if address.FailingSince.IsZero() {
			address.FailingSince = now
			utils.Warn("[DynDNS] cannot find the address to advertise (the last known one stays published; said again only when it changes): " + err.Error())
		}
		address.Error = err.Error()
		if !lostTold && now.Sub(address.FailingSince) >= lostAfter {
			lostTold = true
			notifyAddressLost(address.Address, address.FailingSince, err.Error())
		}
		return
	}
	if !address.FailingSince.IsZero() {
		utils.Log("[DynDNS] the address to advertise is found again: " + found)
	}
	if lostTold || first {
		// after a restart a loss told before is ended too (notifyAddressFound
		// says nothing when no notification of it is open)
		since := address.FailingSince
		if since.IsZero() {
			since = now
		}
		notifyAddressFound(found, since, now)
	}
	address.FailingSince, address.Error, lostTold = time.Time{}, "", false
	address.Address, address.Source = found, source
	if address.Shared && !sharedTold[address.RouterAddress] {
		sharedTold[address.RouterAddress] = true
		notifyAddressShared(address.RouterAddress, found)
	}
}

var errNoRouterAddress = errors.New("the router gave no address")

// addressNotWatched is told by pass() that no domain has its records managed
// (review): a loss told before is closed quietly, since nothing looks any
// more and nothing would ever end it.
func addressNotWatched() {
	addressMu.Lock()
	open := lostTold || !address.FailingSince.IsZero()
	lostTold, address.FailingSince, address.Error = false, time.Time{}, ""
	addressMu.Unlock()
	if open {
		utils.ResolveThread(lostThread)
	}
}

// addressChanged is told a change of the published address (not the first one).
func addressChanged(previous string, now string) {
	addressMu.Lock()
	address.Previous, address.ChangedAt = previous, addressClock()
	source := address.Source
	addressMu.Unlock()
	notifyAddressChanged(previous, now, source)
	refreshRouter()
}

// recordsWritten is told that a pass changed records at a provider.
func recordsWritten() {
	addressMu.Lock()
	address.LastWrite = addressClock()
	addressMu.Unlock()
}

// sourceWords says a source in words (a fact's value is plain text).
var sourceWords = map[string]string{
	SourceRouter:    "the router's own address (UPnP)",
	SourceOutside:   "an outside service (the router gave no public address, or one the internet does not see)",
	SourceInterface: "a network interface of this server",
	SourceFixed:     "the fixed address in the settings",
}

// What tells. Variables for the tests.
var (
	notifyAddressChanged = func(previous string, now string, source string) {
		utils.WriteNotification(utils.Notification{Recipient: "admin", Level: "info", Fork: &utils.NotificationInfo{
			Kind:    "dns.address.changed",
			Subject: &utils.NotificationSubject{Type: "address", Name: now, Link: domainsLink},
			What:    utils.NText("notif.dns.address.changed.what", "previous", previous, "now", now),
			Means:   utils.NText("notif.dns.address.changed.means"),
			Facts:   []utils.NotificationFact{{Key: "notif.fact.dns.source", Value: sourceWords[source]}},
			Steps:   []utils.NotificationStep{{NotificationText: *utils.NText("notif.step.dns.domains"), Link: domainsLink}},
		}})
	}
	notifyAddressLost = func(last string, since time.Time, why string) {
		utils.WriteNotification(utils.Notification{Recipient: "admin", Level: "warning", Fork: &utils.NotificationInfo{
			Kind: "dns.address.lost", Thread: lostThread, Raw: why,
			Subject: &utils.NotificationSubject{Type: "address", Name: firstNonEmpty(last, "-"), Link: domainsLink},
			What:    utils.NText("notif.dns.address.lost.what", "since", since.Local().Format("15:04")),
			Means:   utils.NText("notif.dns.address.lost.means", "last", firstNonEmpty(last, "-")),
			Doing:   utils.NText("notif.dns.address.lost.doing"),
			Steps:   []utils.NotificationStep{{NotificationText: *utils.NText("notif.step.dns.internet")}, {NotificationText: *utils.NText("notif.step.dns.domains"), Link: domainsLink}},
		}})
	}
	notifyAddressFound = func(found string, since time.Time, now time.Time) {
		if _, open := utils.ResolveThread(lostThread); !open {
			return
		}
		utils.WriteNotification(utils.Notification{Recipient: "admin", Level: "success", Fork: &utils.NotificationInfo{
			Kind: "dns.address.found", Thread: lostThread, Resolves: lostThread,
			Subject: &utils.NotificationSubject{Type: "address", Name: found, Link: domainsLink},
			What:    utils.NText("notif.dns.address.found.what", "address", found, "at", now.Local().Format("15:04")),
			Means:   utils.NText("notif.dns.address.found.means", "duration", utils.NotificationDuration(now.Sub(since))),
		}})
	}
	notifyAddressShared = func(router string, published string) {
		utils.WriteNotification(utils.Notification{Recipient: "admin", Level: "warning", Fork: &utils.NotificationInfo{
			Kind:    "dns.address.shared",
			Subject: &utils.NotificationSubject{Type: "address", Name: router, Link: domainsLink},
			What:    utils.NText("notif.dns.address.shared.what", "router", router, "published", published),
			Means:   utils.NText("notif.dns.address.shared.means"),
			Steps:   []utils.NotificationStep{{NotificationText: *utils.NText("notif.step.dns.shared")}, {NotificationText: *utils.NText("notif.step.dns.domains"), Link: domainsLink}},
		}})
	}
)

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
