package upnp

import (
	"errors"
	"testing"
	"time"
)

func resetRouterAddress(t *testing.T, now *time.Time) {
	t.Helper()
	routerMu.Lock()
	routerFound, routerAt, routerMissing = nil, time.Time{}, nil
	routerMu.Unlock()
	real := routerClock
	routerClock = func() time.Time { return *now }
	t.Cleanup(func() {
		routerClock = real
		routerMu.Lock()
		routerFound, routerMissing = nil, nil
		routerMu.Unlock()
	})
}

// The router's outside address: one discovery kept for 10 minutes, then the
// router is only asked GetExternalIPAddress; nothing is mapped.
func TestRouterAddressAsksTheRouterOnly(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	resetRouterAddress(t, &now)
	r := newFakeRouter(t)
	discoveries := 0
	withProbeDiscover(t, func() (*gateway, error) { discoveries++; return r.gateway(t), nil })

	for i := 0; i < 3; i++ {
		ip, public, err := RouterAddress()
		if err != nil || ip != "203.0.113.7" || !public {
			t.Fatalf("look %d: %q %v %v", i, ip, public, err)
		}
		now = now.Add(30 * time.Second)
	}
	if discoveries != 1 {
		t.Errorf("%d discoveries for three looks within 10 minutes", discoveries)
	}
	r.mu.Lock()
	r.externalIP = "100.64.3.4"
	r.mu.Unlock()
	if ip, public, err := RouterAddress(); err != nil || ip != "100.64.3.4" || public {
		t.Errorf("a carrier's shared address: %q %v %v", ip, public, err)
	}
	now = now.Add(11 * time.Minute)
	RouterAddress()
	if discoveries != 2 {
		t.Errorf("not discovered again after 10 minutes: %d", discoveries)
	}
	for _, call := range r.calls {
		if call[:len("GetExternalIPAddress")] != "GetExternalIPAddress" {
			t.Errorf("the router was asked %q", call)
		}
	}
	if len(r.table) != 0 {
		t.Errorf("mappings left: %v", r.keys())
	}
}

// Without a router the discovery (3 s of waiting) is not repeated at every
// look: once per 10 minutes.
func TestRouterAddressWithoutARouter(t *testing.T) {
	now := time.Now()
	resetRouterAddress(t, &now)
	discoveries := 0
	withProbeDiscover(t, func() (*gateway, error) { discoveries++; return nil, errors.New("no router answered") })
	for i := 0; i < 20; i++ {
		if ip, _, err := RouterAddress(); err == nil || ip != "" {
			t.Fatalf("%q %v", ip, err)
		}
		now = now.Add(30 * time.Second)
	}
	if discoveries != 1 {
		t.Errorf("%d discoveries in 10 minutes", discoveries)
	}
	now = now.Add(time.Minute)
	RouterAddress()
	if discoveries != 2 {
		t.Errorf("not looked for again after 10 minutes: %d", discoveries)
	}
}
