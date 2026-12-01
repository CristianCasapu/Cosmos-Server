package openvpn

// Updates of the server's image (plan 58). A new Cosmos brings a new image
// (src/openvpn/image.go, moved weekly by the dependency update); the running
// container keeps the one it was made from until it is made again. This file
// sees the difference, reads what the new image brings (its about.json and
// the OpenVPN ChangeLog it carries: nothing is fetched from elsewhere), tells
// it once, and applies it: at the owner's hour by itself, or at once from the
// panel. An application that does not bring the server(s) back within 90
// seconds goes back to the image that ran before.

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// About is what an image says of itself (fork/openvpn/about.sh).
type About struct {
	OpenVPN  string            `json:"openvpn"`
	Alpine   string            `json:"alpine"`
	Built    string            `json:"built"`
	Packages map[string]string `json:"packages"`
}

// PackageChange is a package whose version differs between two images.
type PackageChange struct {
	Name string
	From string `json:",omitempty"` // "" when added
	To   string `json:",omitempty"` // "" when removed
}

// PendingUpdate is a newer image waiting to be applied.
type PendingUpdate struct {
	From, To   string // image references
	FromAbout  About
	ToAbout    About
	Packages   []PackageChange
	Changes    string // the OpenVPN ChangeLog sections newer than the running version
	Since      int64
	FailedOnce bool `json:",omitempty"` // an application failed: not tried again by itself
}

// UpdateResult is how an application went.
type UpdateResult struct {
	At           int64
	OK           bool
	Manual       bool
	FromVersion  string
	ToVersion    string
	Reason       string `json:",omitempty"`
	BackOnBefore bool   `json:",omitempty"` // the failure put the image before back
}

var versionRule = regexp.MustCompile(`^\d+(\.\d+){1,3}$`)
var hostileText = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]`)

// ParseAbout reads --about's output; anything odd is refused.
func ParseAbout(text string) (About, error) {
	var a About
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &a); err != nil {
		return About{}, errors.New("the image does not say what it holds")
	}
	if !versionRule.MatchString(a.OpenVPN) || (a.Alpine != "" && !versionRule.MatchString(a.Alpine)) || len(a.Packages) > 500 {
		return About{}, errors.New("the image says odd things about what it holds")
	}
	for n, v := range a.Packages {
		if len(n) > 100 || len(v) > 100 || hostileText.MatchString(n+v) {
			return About{}, errors.New("the image says odd things about what it holds")
		}
	}
	return a, nil
}

// compareVersions compares dotted numbers.
func compareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

var sectionHead = regexp.MustCompile(`(?m)^\d{4}\.\d{2}\.\d{2} -- Version (\S+)\s*$`)

// ChangesSince keeps the ChangeLog sections of versions newer than from
// (all of them when from is unknown), at most 64 KiB, without control
// characters.
func ChangesSince(log, from string) string {
	heads := sectionHead.FindAllStringSubmatchIndex(log, -1)
	b := &strings.Builder{}
	for i, h := range heads {
		v := log[h[2]:h[3]]
		if from != "" && versionRule.MatchString(v) && compareVersions(v, from) <= 0 {
			continue
		}
		end := len(log)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		b.WriteString(strings.TrimRight(log[h[0]:end], "\n") + "\n\n")
		if b.Len() > 64<<10 {
			break
		}
	}
	out := hostileText.ReplaceAllString(b.String(), "")
	if len(out) > 64<<10 {
		out = out[:64<<10]
	}
	return strings.TrimRight(out, "\n")
}

// PackagesChanged lists what differs, by name.
func PackagesChanged(from, to map[string]string) []PackageChange {
	out := []PackageChange{}
	for n, v := range to {
		if from[n] != v {
			out = append(out, PackageChange{Name: n, From: from[n], To: v})
		}
	}
	for n, v := range from {
		if _, ok := to[n]; !ok {
			out = append(out, PackageChange{Name: n, From: v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Updater checks and applies the server's updates.
type Updater struct {
	svc *Service
	// Wait is how long a new server has to answer (a variable for the tests).
	Wait time.Duration
	// Settle is how long after an application the devices are counted.
	Settle time.Duration

	mu       sync.Mutex // one check or application at a time
	lastAuto string     // the day ("2006-01-02") of the last automatic application
}

// NewUpdater makes the updater of a service.
func NewUpdater(svc *Service) *Updater {
	return &Updater{svc: svc, Wait: 90 * time.Second, Settle: 2 * time.Minute}
}

func readAbout(ctx context.Context, d Docker, image string) (About, error) {
	out, err := runOnce(ctx, d, image, "--about", "")
	if err != nil {
		return About{}, err
	}
	return ParseAbout(out)
}

// Check compares the running image with the one this Cosmos names and
// records a pending update (told once per new image). No container, or the
// same image: nothing pending.
func (u *Updater) Check(ctx context.Context, d Docker) (*PendingUpdate, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.checkLocked(ctx, d)
}

func (u *Updater) checkLocked(ctx context.Context, d Docker) (*PendingUpdate, error) {
	st, err := Load()
	if err != nil || !st.Installed {
		return nil, nil
	}
	running, err := RunningImage(ctx, d)
	if err != nil {
		return nil, err
	}
	if running == "" || running == Image || !ImagePublished() {
		if st.Update != nil {
			_, err := Update(func(s *State) error { s.Update = nil; return nil })
			return nil, err
		}
		return nil, nil
	}
	if st.Update != nil && st.Update.From == running && st.Update.To == Image {
		p := *st.Update
		return &p, nil
	}
	from, err := readAbout(ctx, d, running)
	if err != nil {
		// an image from before plan 58 does not say: compare with nothing
		from = About{}
	}
	to, err := readAbout(ctx, d, Image)
	if err != nil {
		return nil, err
	}
	log, _ := runOnce(ctx, d, Image, "--changes", "")
	p := PendingUpdate{From: running, To: Image, FromAbout: from, ToAbout: to,
		Packages: PackagesChanged(from.Packages, to.Packages), Changes: ChangesSince(log, from.OpenVPN), Since: now().Unix()}
	if _, err := Update(func(s *State) error { s.Update = &p; return nil }); err != nil {
		return nil, err
	}
	notify("vpn.update.available", map[string]string{"from": versionText(from), "to": versionText(to),
		"packages": strconv.Itoa(len(p.Packages)), "hour": strconv.Itoa(st.Settings.Hour())})
	return &p, nil
}

func versionText(a About) string {
	if a.OpenVPN == "" {
		return "the version before"
	}
	return "OpenVPN " + a.OpenVPN
}

// Apply applies the pending update (checking first). It returns when the
// new server answers, or when the image before is back.
func (u *Updater) Apply(ctx context.Context, d Docker, manual bool) (UpdateResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	p, err := u.checkLocked(ctx, d)
	if err != nil {
		return UpdateResult{}, err
	}
	if p == nil {
		return UpdateResult{}, errors.New("the VPN server already runs the newest image")
	}
	st, _ := Load()
	compat := CompatActive(st.Settings, st.Clients)
	before := u.svc.OpenCount()
	res := UpdateResult{At: now().Unix(), Manual: manual, FromVersion: p.FromAbout.OpenVPN, ToVersion: p.ToAbout.OpenVPN}
	start := time.Now()
	err = RecreateWith(ctx, d, p.To)
	if err == nil && !u.waitUp(ctx, start, compat) {
		err = errors.New("the new server did not answer within " + u.Wait.String())
	}
	if err != nil {
		res.Reason = err.Error()
		back := time.Now()
		if berr := RecreateWith(ctx, d, p.From); berr != nil {
			res.Reason += "; going back failed too: " + berr.Error()
		} else if u.waitUp(ctx, back, compat) {
			res.BackOnBefore = true
		} else {
			res.Reason += "; the server before did not answer either"
		}
		Update(func(s *State) error {
			if s.Update != nil {
				s.Update.FailedOnce = true
			}
			r := res
			s.LastUpdate = &r
			return nil
		})
		fields := map[string]string{"from": versionText(p.FromAbout), "to": versionText(p.ToAbout), "reason": res.Reason, "back": strconv.FormatBool(res.BackOnBefore)}
		notify("vpn.update.failed", fields)
		logf("error", "VPN: the update to "+versionText(p.ToAbout)+" failed: "+res.Reason)
		return res, errors.New(res.Reason)
	}
	res.OK = true
	Update(func(s *State) error { s.Update = nil; r := res; s.LastUpdate = &r; return nil })
	logf("info", "VPN: updated from "+versionText(p.FromAbout)+" to "+versionText(p.ToAbout))
	// the devices come back by themselves; they are counted after a while
	go func(from, to About, before int) {
		time.Sleep(u.Settle)
		notify("vpn.update.applied", map[string]string{"from": versionText(from), "to": versionText(to),
			"before": strconv.Itoa(before), "after": strconv.Itoa(u.svc.OpenCount()), "manual": strconv.FormatBool(manual)})
	}(p.FromAbout, p.ToAbout, before)
	return res, nil
}

func (u *Updater) waitUp(ctx context.Context, after time.Time, compat bool) bool {
	end := time.Now().Add(u.Wait)
	for time.Now().Before(end) {
		if u.svc.UpSince(after, compat) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return false
}

// Run checks after start and every 30 minutes, and applies a pending
// update by itself once a day at the owner's hour (not again by itself an
// update that failed once: the panel's button can).
func (u *Updater) Run(stop <-chan struct{}, docker func() (Docker, error)) {
	check := time.NewTicker(30 * time.Minute)
	minute := time.NewTicker(time.Minute)
	defer check.Stop()
	defer minute.Stop()
	first := time.After(time.Minute)
	for {
		select {
		case <-stop:
			return
		case <-first:
			u.tick(docker, false)
		case <-check.C:
			u.tick(docker, false)
		case <-minute.C:
			u.tick(docker, true)
		}
	}
}

func (u *Updater) tick(docker func() (Docker, error), maybeApply bool) {
	st, err := Load()
	if err != nil || !st.Installed {
		return
	}
	d, err := docker()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if !maybeApply {
		if _, err := u.Check(ctx, d); err != nil {
			logf("warn", "VPN: the update check failed: "+err.Error())
		}
		return
	}
	t := now()
	day := t.Format("2006-01-02")
	if t.Hour() != st.Settings.Hour() || st.Update == nil || st.Update.FailedOnce || u.lastAuto == day {
		return
	}
	u.lastAuto = day
	u.Apply(ctx, d, false)
}
