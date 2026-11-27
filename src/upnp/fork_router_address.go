package upnp

// Fork addition (plan 55, plan 47 Q8): the router's own outside address, the
// first source of the address Cosmos publishes for its names
// (src/dnsrecords/fork_address.go). Read only: GetExternalIPAddress, nothing
// is mapped. The router found is kept for a while, so that a look every 30
// seconds is one request to the router, not a discovery on the network.

import (
	"errors"
	"sync"
	"time"
)

const routerKeep = 10 * time.Minute

var (
	routerMu    sync.Mutex
	routerFound *gateway
	routerAt    time.Time
	// a discovery that found no router is not repeated for routerKeep
	// either (a server without one would wait for it at every look)
	routerMissing   error
	routerMissingAt time.Time
	routerClock     = time.Now
)

// RouterAddress returns the router's outside IPv4 address and whether it is a
// public one (false: a carrier's shared address or a second router). An
// error when no router answers UPnP or it does not say its address.
func RouterAddress() (string, bool, error) {
	routerMu.Lock()
	defer routerMu.Unlock()
	now := routerClock()
	if routerFound == nil || now.Sub(routerAt) > routerKeep {
		if routerMissing != nil && now.Sub(routerMissingAt) <= routerKeep {
			return "", false, routerMissing
		}
		g, err := probeDiscover()
		if err != nil {
			routerFound, routerMissing, routerMissingAt = nil, err, now
			return "", false, err
		}
		routerMissing = nil
		if g == nil {
			return "", false, errors.New("no router")
		}
		routerFound, routerAt = g, now
	}
	ip, err := routerFound.externalIP()
	if err != nil {
		// discovered again next time: the router may have changed
		routerFound = nil
		return "", false, err
	}
	return ip, IsPublicIPv4(ip), nil
}
