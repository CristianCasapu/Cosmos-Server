package dnsrecords

import (
	"errors"
	"testing"
	"time"

	"github.com/azukaar/cosmos-server/src/utils"
)

type addressWorld struct {
	now                          time.Time
	router                       string
	routerPublic                 bool
	routerErr                    error
	outside                      string
	outsideErr                   error
	outsideCalls                 int
	changed, lost, found, shared []string
	refreshed                    int
}

func newAddressWorld(t *testing.T) *addressWorld {
	t.Helper()
	w := &addressWorld{now: time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)}
	realRouter, realOutside, realClock, realRefresh := routerAddress, outsideAddress, addressClock, refreshRouter
	realChanged, realLost, realFound, realShared := notifyAddressChanged, notifyAddressLost, notifyAddressFound, notifyAddressShared
	routerAddress = func() (string, bool, error) { return w.router, w.routerPublic, w.routerErr }
	outsideAddress = func() (string, error) { w.outsideCalls++; return w.outside, w.outsideErr }
	addressClock = func() time.Time { return w.now }
	refreshRouter = func() { w.refreshed++ }
	notifyAddressChanged = func(previous, now, source string) { w.changed = append(w.changed, previous+">"+now+" "+source) }
	notifyAddressLost = func(last string, since time.Time, why string) { w.lost = append(w.lost, last+" "+why) }
	notifyAddressFound = func(found string, since, now time.Time) { w.found = append(w.found, found) }
	notifyAddressShared = func(router, published string) { w.shared = append(w.shared, router+" "+published) }
	reset := func() {
		addressMu.Lock()
		address, lostTold, sharedTold, looked, disagreeTold = AddressState{}, false, map[string]bool{}, false, ""
		verified.address, verified.at = "", time.Time{}
		addressMu.Unlock()
		currentAddress.Store("")
	}
	reset()
	prev := utils.GetBaseMainConfig()
	cfg := prev
	cfg.HTTPConfig.AdvertisedAddress = ""
	utils.LoadBaseMainConfig(cfg)
	t.Cleanup(func() {
		routerAddress, outsideAddress, addressClock, refreshRouter = realRouter, realOutside, realClock, realRefresh
		notifyAddressChanged, notifyAddressLost, notifyAddressFound, notifyAddressShared = realChanged, realLost, realFound, realShared
		reset()
		utils.LoadBaseMainConfig(prev)
	})
	return w
}

// look is one pass's look at the address, 30 s after the last.
func (w *addressWorld) look() {
	refreshAddress()
	w.now = w.now.Add(addressCheckInterval)
}

// The router's word is published while an outside service confirms it:
// asked at the first look and every 3 minutes, not every 30 seconds.
func TestTheRoutersPublicAddressIsConfirmedEveryFewMinutes(t *testing.T) {
	w := newAddressWorld(t)
	w.router, w.routerPublic = "203.0.113.7", true
	w.outside = "203.0.113.7"
	for i := 0; i < 40; i++ { // 20 minutes
		w.look()
	}
	if CurrentAddress() != "203.0.113.7" || w.outsideCalls != 7 {
		t.Fatalf("address %q, outside asked %d times in 20 minutes", CurrentAddress(), w.outsideCalls)
	}
	st := AddressNow()
	if st.Source != SourceRouter || st.Shared || st.RouterAddress != "203.0.113.7" {
		t.Errorf("state %+v", st)
	}
	if len(w.changed) != 0 {
		t.Errorf("the first address is not a change: %v", w.changed)
	}
}

func TestAChangeIsToldOnceAndTheRouterLooksAgain(t *testing.T) {
	w := newAddressWorld(t)
	w.router, w.routerPublic = "203.0.113.7", true
	w.outside = "203.0.113.7"
	w.look()
	w.router, w.outside = "198.51.100.23", "198.51.100.23"
	calls := w.outsideCalls
	w.look()
	if w.outsideCalls != calls+1 {
		t.Errorf("a new address of the router was not confirmed outside")
	}
	w.look()
	if CurrentAddress() != "198.51.100.23" {
		t.Fatalf("address %q", CurrentAddress())
	}
	if len(w.changed) != 1 || w.changed[0] != "203.0.113.7>198.51.100.23 router" || w.refreshed != 1 {
		t.Errorf("told %v, router module asked %d times", w.changed, w.refreshed)
	}
	if st := AddressNow(); st.Previous != "203.0.113.7" || st.ChangedAt.IsZero() {
		t.Errorf("state %+v", st)
	}
}

func TestWithoutTheRouterTheOutsideServiceIsAsked(t *testing.T) {
	w := newAddressWorld(t)
	w.routerErr = errors.New("no router answered")
	w.outside = "203.0.113.9"
	w.look()
	if CurrentAddress() != "203.0.113.9" || AddressNow().Source != SourceOutside || AddressNow().Shared {
		t.Fatalf("%q %+v", CurrentAddress(), AddressNow())
	}
}

func TestACarriersSharedAddressIsSaidOncePerAddress(t *testing.T) {
	w := newAddressWorld(t)
	w.router, w.routerPublic = "100.64.12.7", false
	w.outside = "203.0.113.9"
	for i := 0; i < 4; i++ {
		w.look()
	}
	if CurrentAddress() != "203.0.113.9" || !AddressNow().Shared || AddressNow().Source != SourceOutside {
		t.Fatalf("%q %+v", CurrentAddress(), AddressNow())
	}
	if len(w.shared) != 1 || w.shared[0] != "100.64.12.7 203.0.113.9" {
		t.Errorf("told %v", w.shared)
	}
	w.router = "100.64.12.8"
	w.look()
	if len(w.shared) != 2 {
		t.Errorf("a new shared address not told: %v", w.shared)
	}
	// review: a switch back to an address told before is not told again
	w.router = "100.64.12.7"
	w.look()
	if len(w.shared) != 2 {
		t.Errorf("told again on a switch back: %v", w.shared)
	}
}

// review: a router answering 0.0.0.0 (its WAN reconnecting) gave no address:
// no "shared address" notice, the outside service decides
func TestARouterWithoutAnAddressIsNotASharedOne(t *testing.T) {
	w := newAddressWorld(t)
	w.router, w.routerPublic = "0.0.0.0", false
	w.outside = "203.0.113.9"
	for i := 0; i < 3; i++ {
		w.look()
	}
	st := AddressNow()
	if CurrentAddress() != "203.0.113.9" || st.Shared || st.RouterAddress != "" || len(w.shared) != 0 {
		t.Fatalf("%q %+v told %v", CurrentAddress(), st, w.shared)
	}
}

// review: with no managed domain left, a loss told before is closed (nothing
// would ever end it) and the Telegram notifier is told it is no longer open
func TestALossIsClosedWhenNothingIsWatched(t *testing.T) {
	w := newAddressWorld(t)
	w.outsideErr = errors.New("no answer")
	for i := 0; i < 25; i++ { // more than 10 minutes
		w.look()
	}
	if len(w.lost) != 1 {
		t.Fatalf("lost told %v", w.lost)
	}
	addressNotWatched()
	if open, known := utils.SourceThreadLevel(lostThread, lostThread); !known || open {
		t.Fatalf("the loss still open (%v, %v)", open, known)
	}
}

func TestALostAddressIsToldAfterTenMinutesAndItsReturn(t *testing.T) {
	w := newAddressWorld(t)
	w.router, w.routerPublic = "203.0.113.7", true
	w.outside = "203.0.113.7"
	w.look()
	w.routerErr, w.outsideErr = errors.New("no router answered"), errors.New("no answer from api.ipify.org")
	for i := 0; i < 19; i++ { // 9.5 minutes
		w.look()
	}
	if len(w.lost) != 0 {
		t.Fatalf("told before ten minutes: %v", w.lost)
	}
	if CurrentAddress() != "203.0.113.7" {
		t.Errorf("the last known address is not kept: %q", CurrentAddress())
	}
	for i := 0; i < 10; i++ {
		w.look()
	}
	if len(w.lost) != 1 || w.lost[0] != "203.0.113.7 no answer from api.ipify.org" {
		t.Fatalf("told %v", w.lost)
	}
	if st := AddressNow(); st.FailingSince.IsZero() || st.Error == "" {
		t.Errorf("state %+v", st)
	}
	w.routerErr, w.outsideErr = nil, nil
	w.look()
	// (the first look of a start asks too: a loss told before a restart is ended)
	if len(w.found) != 2 || w.found[1] != "203.0.113.7" {
		t.Errorf("found again told %v", w.found)
	}
	if st := AddressNow(); !st.FailingSince.IsZero() || st.Error != "" {
		t.Errorf("state %+v", st)
	}
	// a short failure is neither told nor its end
	w.routerErr, w.outsideErr = errors.New("no router answered"), errors.New("no answer")
	w.look()
	w.routerErr, w.outsideErr = nil, nil
	w.look()
	if len(w.lost) != 1 || len(w.found) != 2 {
		t.Errorf("a short failure was told: %v %v", w.lost, w.found)
	}
}

func TestAFixedAddressIsUsedAsBefore(t *testing.T) {
	w := newAddressWorld(t)
	cfg := utils.GetBaseMainConfig()
	cfg.HTTPConfig.AdvertisedAddress = "198.51.100.5"
	utils.LoadBaseMainConfig(cfg)
	w.router, w.routerPublic = "203.0.113.7", true
	w.look()
	if CurrentAddress() != "198.51.100.5" || AddressNow().Source != SourceFixed || AddressNow().RouterAddress != "" {
		t.Fatalf("%q %+v", CurrentAddress(), AddressNow())
	}
}

func TestRecordsWrittenIsKept(t *testing.T) {
	w := newAddressWorld(t)
	recordsWritten()
	if !AddressNow().LastWrite.Equal(w.now) {
		t.Errorf("%+v", AddressNow())
	}
}

// A router that says another address than the internet sees is not followed.
func TestARouterThatDisagreesWithTheInternetIsNotFollowed(t *testing.T) {
	w := newAddressWorld(t)
	w.router, w.routerPublic = "198.51.100.66", true
	w.outside = "203.0.113.7"
	for i := 0; i < 4; i++ {
		w.look()
	}
	if CurrentAddress() != "203.0.113.7" || AddressNow().Source != SourceOutside {
		t.Fatalf("%q %+v", CurrentAddress(), AddressNow())
	}
	if w.outsideCalls != 4 {
		t.Errorf("the router's word was trusted without the outside service: %d calls", w.outsideCalls)
	}
	// the router's word alone never publishes: without the outside service, nothing new
	w.outsideErr = errors.New("no answer")
	w.router = "198.51.100.77"
	w.look()
	if CurrentAddress() != "203.0.113.7" {
		t.Errorf("an unconfirmed address of the router was published: %q", CurrentAddress())
	}
}
