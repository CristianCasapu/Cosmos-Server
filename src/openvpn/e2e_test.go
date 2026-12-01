//go:build openvpne2e

package openvpn

// End-to-end test with the real image and real OpenVPN clients (plan 56).
// Needs Docker and root; run through scripts/fork-openvpn-e2e.sh, which
// builds the image and runs this in a golang container with the Docker
// socket and the work folder at the same path as on the host.
//
//   COSMOS_OVPN_E2E_DIR   the work folder (must exist, is emptied)
//   COSMOS_OVPN_E2E_IMAGE the image to test (a local tag)
//
// Everything it makes is named ovpne2e-* and removed at the end.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
)

type e2e struct {
	t    *testing.T
	ctx  context.Context
	d    *client.Client
	dir  string
	made []string
	nets []string
}

func (e *e2e) net(name, subnet string) {
	e.t.Helper()
	_, err := e.d.NetworkCreate(e.ctx, name, types.NetworkCreate{Driver: "bridge",
		IPAM: &network.IPAM{Config: []network.IPAMConfig{{Subnet: subnet}}}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.nets = append(e.nets, name)
}

// box starts a container of the image with a command of its own.
func (e *e2e) box(name, netName, ip string, tun bool, hosts []string, cmd ...string) {
	e.t.Helper()
	e.boxOf(Image, name, netName, ip, tun, hosts, cmd...)
}

// boxOf starts a container of another image (the older clients, plan 57).
func (e *e2e) boxOf(image, name, netName, ip string, tun bool, hosts []string, cmd ...string) {
	e.t.Helper()
	hc := &container.HostConfig{ExtraHosts: hosts, Binds: []string{e.dir + "/clients:/p:ro"}}
	if tun {
		hc.CapAdd = []string{"NET_ADMIN"}
		hc.Resources.Devices = []container.DeviceMapping{{PathOnHost: "/dev/net/tun", PathInContainer: "/dev/net/tun", CgroupPermissions: "rwm"}}
	}
	ep := &network.EndpointSettings{}
	if ip != "" {
		ep.IPAMConfig = &network.EndpointIPAMConfig{IPv4Address: ip}
	}
	_, err := e.d.ContainerCreate(e.ctx, &container.Config{Image: image, Entrypoint: []string{cmd[0]}, Cmd: cmd[1:]}, hc,
		&network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{netName: ep}}, nil, name)
	if err != nil {
		e.t.Fatal(err)
	}
	e.made = append(e.made, name)
	if err := e.d.ContainerStart(e.ctx, name, container.StartOptions{}); err != nil {
		e.t.Fatal(err)
	}
}

// exec runs a command in a container: its exit code and output.
func (e *e2e) exec(name string, cmd ...string) (int, string) {
	e.t.Helper()
	id, err := e.d.ContainerExecCreate(e.ctx, name, types.ExecConfig{Cmd: cmd, AttachStdout: true, AttachStderr: true})
	if err != nil {
		return -1, err.Error()
	}
	att, err := e.d.ContainerExecAttach(e.ctx, id.ID, types.ExecStartCheck{})
	if err != nil {
		return -1, err.Error()
	}
	var out bytes.Buffer
	stdcopy.StdCopy(&out, &out, att.Reader)
	att.Close()
	ins, err := e.d.ContainerExecInspect(e.ctx, id.ID)
	if err != nil {
		return -1, err.Error()
	}
	return ins.ExitCode, out.String()
}

func (e *e2e) logs(name string) string {
	rc, err := e.d.ContainerLogs(e.ctx, name, container.LogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return err.Error()
	}
	defer rc.Close()
	var out bytes.Buffer
	stdcopy.StdCopy(&out, &out, io.LimitReader(rc, 1<<20))
	return out.String()
}

func (e *e2e) waitTun(name string, want bool, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		code, _ := e.exec(name, "ip", "-4", "addr", "show", "tun0")
		if (code == 0) == want {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

func (e *e2e) ping(name, ip string) bool {
	code, _ := e.exec(name, "ping", "-c", "1", "-W", "2", ip)
	return code == 0
}

func (e *e2e) cleanup() {
	for _, n := range e.made {
		e.d.ContainerRemove(context.Background(), n, container.RemoveOptions{Force: true})
	}
	Remove(context.Background(), e.d, true)
	for _, n := range e.nets {
		e.d.NetworkRemove(context.Background(), n)
	}
}

func TestEndToEnd(t *testing.T) {
	dir := os.Getenv("COSMOS_OVPN_E2E_DIR")
	img := os.Getenv("COSMOS_OVPN_E2E_IMAGE")
	if dir == "" || img == "" {
		t.Skip("COSMOS_OVPN_E2E_DIR and COSMOS_OVPN_E2E_IMAGE not set")
	}
	next, broken := os.Getenv("COSMOS_OVPN_E2E_NEXT"), os.Getenv("COSMOS_OVPN_E2E_BROKEN")
	if next == "" || broken == "" {
		t.Fatal("COSMOS_OVPN_E2E_NEXT and COSMOS_OVPN_E2E_BROKEN (the update test's images) not set")
	}
	olds := strings.Fields(os.Getenv("COSMOS_OVPN_E2E_OLD"))
	if len(olds) == 0 {
		t.Fatal("COSMOS_OVPN_E2E_OLD (the older clients' images) not set")
	}
	d, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	Image, ContainerName, NetworkName = img, "ovpne2e-server", "ovpne2e-wan"
	e := &e2e{t: t, ctx: ctx, d: d, dir: dir}
	defer e.cleanup()
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("server log:\n" + e.logs(ContainerName))
		}
	})
	SetBaseDir(filepath.Join(dir, "openvpn"))
	UseDocker(d)
	os.MkdirAll(filepath.Join(dir, "clients"), 0o755)

	e.net("ovpne2e-home", "192.168.77.0/24")
	e.net("ovpne2e-out", "192.168.78.0/24")
	e.box("ovpne2e-hometarget", "ovpne2e-home", "192.168.77.10", false, nil, "sleep", "600")
	e.box("ovpne2e-outtarget", "ovpne2e-out", "192.168.78.10", false, nil, "sleep", "600")

	port := 40000 + rand.Intn(20000)
	set := Settings{Port: port, Hostname: "vpn.e2e.test", Subnet: "10.88.0.0/24", Home: []string{"192.168.77.0/24"}, DNS: []string{}}
	if _, err := Configure(set); err != nil {
		t.Fatal(err)
	}
	users := func(u string) bool { return u == "admin" }
	CheckPassword = func(u, p string) bool { return u == "admin" && p == "right" }
	CheckTOTP = func(u, c string) bool { return u == "admin" && c == "123456" }
	router, err := AddClient(NewClient{Name: "Router", Auth: AuthCert, Traffic: TrafficAll}, users)
	if err != nil {
		t.Fatal(err)
	}
	laptop, _ := AddClient(NewClient{Name: "Laptop", User: "admin", Auth: AuthPassword, Traffic: TrafficHome}, users)
	phone, _ := AddClient(NewClient{Name: "Phone", User: "admin", Auth: AuthPassword2FA, Traffic: TrafficHome}, users)
	// the compatibility server (plan 57) and two older devices
	port2 := port + 1
	if _, err := EnsureCompat(port2, "10.89.0.0/24"); err != nil {
		t.Fatal(err)
	}
	oldRouter, err := AddClient(NewClient{Name: "Old router", Auth: AuthCert, Traffic: TrafficHome, Compat: true}, users)
	if err != nil {
		t.Fatal(err)
	}
	oldLaptop, err := AddClient(NewClient{Name: "Old laptop", User: "admin", Auth: AuthPassword, Traffic: TrafficHome, Compat: true}, users)
	if err != nil {
		t.Fatal(err)
	}

	var tmu sync.Mutex
	traffic := map[string]int64{}
	var nmu sync.Mutex
	notes := []string{}
	SetHooks(func(id string, in, out int64) { tmu.Lock(); traffic[id] += in + out; tmu.Unlock() },
		func(kind string, f map[string]string) { nmu.Lock(); notes = append(notes, kind); nmu.Unlock() }, nil)

	if err := Recreate(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"ovpne2e-home", "ovpne2e-out"} {
		if err := d.NetworkConnect(ctx, n, ContainerName, nil); err != nil {
			t.Fatal(err)
		}
	}
	info, err := d.ContainerInspect(ctx, ContainerName)
	if err != nil {
		t.Fatal(err)
	}
	serverIP := info.NetworkSettings.Networks[NetworkName].IPAddress
	hosts := []string{"vpn.e2e.test:" + serverIP}

	svc := NewService()
	stop := make(chan struct{})
	defer close(stop)
	go svc.Run(stop)
	waitFor2(t, 30*time.Second, "management connection", svc.Connected)
	waitFor2(t, 30*time.Second, "the compatibility server's management connection", svc.CompatConnected)

	write := func(name, text string) {
		os.WriteFile(filepath.Join(dir, "clients", name), []byte(text), 0o644)
	}
	profile := func(c Client) {
		p, _, err := ProfileFor(c.ID)
		if err != nil {
			t.Fatal(err)
		}
		p = strings.Replace(p, "static-challenge \"2FA code\" 1\n", "", 1) // no console: the answer goes in the file
		write(c.ID+".ovpn", p)
	}
	profile(router)
	profile(laptop)
	profile(phone)
	profile(oldRouter)
	profile(oldLaptop)
	write("laptop.auth", "admin\nright\n")
	write("laptop-bad.auth", "admin\nwrong\n")
	write("phone.auth", "admin\n"+scrv("right", "123456")+"\n")

	client := func(name string, c Client, auth string) {
		cmd := []string{"openvpn", "--config", "/p/" + c.ID + ".ovpn", "--connect-retry-max", "3"}
		if auth != "" {
			cmd = append(cmd, "--auth-user-pass", "/p/"+auth, "--auth-retry", "none")
		}
		e.box(name, NetworkName, "", true, hosts, cmd...)
	}

	t.Run("certificate only, all traffic", func(t *testing.T) {
		client("ovpne2e-router", router, "")
		if !e.waitTun("ovpne2e-router", true, 40*time.Second) {
			t.Fatal("no tunnel:\n" + e.logs("ovpne2e-router"))
		}
		if !e.ping("ovpne2e-router", "10.88.0.1") || !e.ping("ovpne2e-router", "192.168.77.10") || !e.ping("ovpne2e-router", "192.168.78.10") {
			t.Fatal("an all-traffic client must reach the server, home and elsewhere")
		}
	})
	t.Run("password, home only, enforced", func(t *testing.T) {
		client("ovpne2e-laptop", laptop, "laptop.auth")
		if !e.waitTun("ovpne2e-laptop", true, 40*time.Second) {
			t.Fatal("no tunnel:\n" + e.logs("ovpne2e-laptop"))
		}
		if !e.ping("ovpne2e-laptop", "192.168.77.10") {
			t.Fatal("a home client cannot reach home")
		}
		e.exec("ovpne2e-laptop", "ip", "route", "add", "192.168.78.0/24", "dev", "tun0")
		if e.ping("ovpne2e-laptop", "192.168.78.10") {
			t.Fatal("a home client reached another network through a route of its own")
		}
	})
	t.Run("password + 2FA", func(t *testing.T) {
		client("ovpne2e-phone", phone, "phone.auth")
		if !e.waitTun("ovpne2e-phone", true, 40*time.Second) {
			t.Fatal("no tunnel:\n" + e.logs("ovpne2e-phone"))
		}
	})
	t.Run("a client added while running reaches home at once", func(t *testing.T) {
		tablet, err := AddClient(NewClient{Name: "Tablet", Auth: AuthCert, Traffic: TrafficHome}, users)
		if err != nil {
			t.Fatal(err)
		}
		if err := ApplyFirewall(ctx, d); err != nil {
			t.Fatal(err)
		}
		profile(tablet)
		client("ovpne2e-tablet", tablet, "")
		if !e.waitTun("ovpne2e-tablet", true, 40*time.Second) {
			t.Fatal("no tunnel:\n" + e.logs("ovpne2e-tablet"))
		}
		if !e.ping("ovpne2e-tablet", "192.168.77.10") {
			t.Fatal("the new client cannot reach home: the firewall was not reloaded")
		}
		open, _ := svc.Sessions()
		if len(open) != 4 {
			t.Fatalf("%d open sessions, want 4", len(open))
		}
		// a clean stop: the client tells the server it leaves (explicit-exit-notify);
		// a device that just vanishes is noticed after the keepalive (120 s)
		stopAfter := 10
		e.d.ContainerStop(ctx, "ovpne2e-tablet", container.StopOptions{Timeout: &stopAfter})
		waitFor2(t, 20*time.Second, "the tablet's session to end", func() bool { o, _ := svc.Sessions(); return len(o) == 3 })
	})
	t.Run("wrong password refused", func(t *testing.T) {
		client("ovpne2e-bad", laptop, "laptop-bad.auth")
		time.Sleep(12 * time.Second)
		if e.waitTun("ovpne2e-bad", true, 3*time.Second) {
			t.Fatal("a wrong password got a tunnel")
		}
		if !strings.Contains(e.logs("ovpne2e-bad"), "AUTH_FAILED") {
			t.Fatal("no AUTH_FAILED:\n" + e.logs("ovpne2e-bad"))
		}
	})
	t.Run("status and traffic", func(t *testing.T) {
		open, _ := svc.Sessions()
		names := []string{}
		for _, s := range open {
			names = append(names, s.Name)
		}
		if len(open) != 3 {
			t.Fatalf("open sessions %v", names)
		}
		e.exec("ovpne2e-router", "ping", "-c", "20", "-i", "0.2", "-s", "1000", "192.168.77.10")
		waitFor2(t, 30*time.Second, "traffic counted", func() bool { tmu.Lock(); defer tmu.Unlock(); return traffic[router.ID] > 20000 })
	})
	t.Run("revoke ends the connection and keeps it out", func(t *testing.T) {
		if _, err := Revoke(laptop.ID); err != nil {
			t.Fatal(err)
		}
		if err := svc.Disconnect(laptop.ID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		open, _ := svc.Sessions()
		for _, s := range open {
			if s.ClientID == laptop.ID {
				t.Fatal("the revoked client is connected again")
			}
		}
		if e.ping("ovpne2e-laptop", "192.168.77.10") {
			t.Fatal("the revoked client still reaches home")
		}
	})
	t.Run("scan sees nothing", func(t *testing.T) {
		e.box("ovpne2e-scan", NetworkName, "", false, nil, "sleep", "120")
		code, out := e.exec("ovpne2e-scan", "sh", "-c",
			fmt.Sprintf("printf '\\070\\001\\000\\000\\000\\000\\000\\000\\000' | nc -u -w 3 %s %d | wc -c", serverIP, port))
		if code != 0 || strings.TrimSpace(out) != "0" {
			t.Fatalf("the server answered a probe without the key: %q", out)
		}
	})
	t.Run("lockout", func(t *testing.T) {
		write("phone-bad.auth", "admin\n"+scrv("wrong", "000000")+"\n")
		for i := 0; i < lockTries; i++ {
			name := fmt.Sprintf("ovpne2e-try%d", i)
			client(name, phone, "phone-bad.auth")
			time.Sleep(4 * time.Second)
		}
		waitFor2(t, 30*time.Second, "lockout notification", func() bool {
			nmu.Lock()
			defer nmu.Unlock()
			for _, n := range notes {
				if n == "vpn.locked" {
					return true
				}
			}
			return false
		})
		if len(svc.Locks()) == 0 {
			t.Fatal("nothing locked")
		}
		// the tries' containers have ended: Docker gives their addresses to
		// the next containers, which must not find them locked
		svc.Unlock()
	})
	oldClient := func(image, name string, c Client, file, auth string) {
		cmd := []string{"openvpn", "--config", "/p/" + file, "--connect-retry-max", "3"}
		if auth != "" {
			cmd = append(cmd, "--auth-user-pass", "/p/"+auth, "--auth-retry", "none")
		}
		e.boxOf(image, name, NetworkName, "", true, hosts, cmd...)
	}
	serverTail := func() string {
		lines := strings.Split(e.logs(ContainerName), "\n")
		if len(lines) > 80 {
			lines = lines[len(lines)-80:]
		}
		return "\nserver log:\n" + strings.Join(lines, "\n")
	}
	stopBox := func(name string) {
		after := 10
		e.d.ContainerStop(ctx, name, container.StopOptions{Timeout: &after})
	}
	for i, old := range olds {
		label := strings.SplitN(strings.TrimPrefix(old, "ovpne2e-"), ":", 2)[0]
		t.Run("compatibility "+label+": certificate, home only", func(t *testing.T) {
			name := fmt.Sprintf("ovpne2e-%s-router", label)
			oldClient(old, name, oldRouter, oldRouter.ID+".ovpn", "")
			if !e.waitTun(name, true, 40*time.Second) {
				t.Fatal("no tunnel:\n" + e.logs(name) + serverTail())
			}
			if !e.ping(name, "10.89.0.1") || !e.ping(name, "192.168.77.10") {
				t.Fatal("an older device cannot reach the server or home")
			}
			e.exec(name, "ip", "route", "add", "192.168.78.0/24", "dev", "tun0")
			if e.ping(name, "192.168.78.10") {
				t.Fatal("an older home-only device reached another network")
			}
			open, _ := svc.Sessions()
			seen := false
			for _, s := range open {
				seen = seen || (s.ClientID == oldRouter.ID && s.VirtualIP == "10.89.0.10")
			}
			if !seen {
				t.Fatalf("the older device's session is not listed: %+v", open)
			}
			tmu.Lock()
			before := traffic[oldRouter.ID]
			tmu.Unlock()
			// the older BusyBox's ping takes whole seconds only
			if code, out := e.exec(name, "ping", "-c", "10", "-s", "1400", "192.168.77.10"); code != 0 {
				t.Fatalf("ping through the older device's tunnel: %s", out)
			}
			end := time.Now().Add(30 * time.Second)
			for {
				tmu.Lock()
				got := traffic[oldRouter.ID]
				tmu.Unlock()
				if got > before+20000 {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("the older device's traffic was not counted (%d then %d)%s", before, got, serverTail())
				}
				time.Sleep(500 * time.Millisecond)
			}
			stopBox(name)
			waitFor2(t, 20*time.Second, "the older device's session to end", func() bool {
				o, _ := svc.Sessions()
				for _, s := range o {
					if s.ClientID == oldRouter.ID {
						return false
					}
				}
				return true
			})
		})
		t.Run("compatibility "+label+": password", func(t *testing.T) {
			name := fmt.Sprintf("ovpne2e-%s-laptop", label)
			oldClient(old, name, oldLaptop, oldLaptop.ID+".ovpn", "laptop.auth")
			if !e.waitTun(name, true, 40*time.Second) {
				t.Fatal("no tunnel:\n" + e.logs(name) + serverTail())
			}
			if !e.ping(name, "192.168.77.10") {
				t.Fatal("an older device with a password cannot reach home")
			}
			stopBox(name)
		})
		if i == 0 {
			t.Run("compatibility: wrong password refused", func(t *testing.T) {
				name := "ovpne2e-oldbad"
				oldClient(old, name, oldLaptop, oldLaptop.ID+".ovpn", "laptop-bad.auth")
				time.Sleep(12 * time.Second)
				if e.waitTun(name, true, 3*time.Second) {
					t.Fatal("a wrong password got a tunnel")
				}
				if !strings.Contains(e.logs(name), "AUTH_FAILED") {
					t.Fatal("no AUTH_FAILED:\n" + e.logs(name))
				}
			})
		}
	}
	t.Run("compatibility port: a modern device's certificate is refused", func(t *testing.T) {
		st, _ := Load()
		kp := st.Keys.ClientCert[router.ID]
		p, _, _ := ProfileFor(oldRouter.ID)
		a, b := strings.Index(p, "<cert>"), strings.Index(p, "</key>")+len("</key>")
		p = p[:a] + "<cert>\n" + kp.Cert + "</cert>\n<key>\n" + kp.Key + "</key>" + p[b:]
		write("crossed.ovpn", p)
		name := "ovpne2e-crossed"
		oldClient(olds[len(olds)-1], name, router, "crossed.ovpn", "")
		if e.waitTun(name, true, 20*time.Second) {
			t.Fatal("the compatibility server let a modern device's certificate in")
		}
	})
	t.Run("compatibility port: scan sees nothing", func(t *testing.T) {
		e.box("ovpne2e-scan2", NetworkName, "", false, nil, "sleep", "120")
		code, out := e.exec("ovpne2e-scan2", "sh", "-c",
			fmt.Sprintf("printf '\\070\\001\\000\\000\\000\\000\\000\\000\\000' | nc -u -w 3 %s %d | wc -c", serverIP, port2))
		if code != 0 || strings.TrimSpace(out) != "0" {
			t.Fatalf("the compatibility server answered a probe without the key: %q", out)
		}
	})
	// plan 58: a newer image is seen, told, applied; a broken one is put back
	t.Run("update: a newer image is applied, a broken one is undone", func(t *testing.T) {
		upd := NewUpdater(svc)
		upd.Wait, upd.Settle = 60*time.Second, time.Second
		first := Image
		seen := func(kind string) bool {
			nmu.Lock()
			defer nmu.Unlock()
			for _, n := range notes {
				if n == kind {
					return true
				}
			}
			return false
		}
		if p, err := upd.Check(ctx, d); err != nil || p != nil {
			t.Fatalf("an update is pending with the same image: %v %+v", err, p)
		}
		Image = next
		p, err := upd.Check(ctx, d)
		if err != nil || p == nil {
			t.Fatalf("the newer image was not seen: %v", err)
		}
		if p.ToAbout.OpenVPN != "2.6.99" || p.FromAbout.OpenVPN == "" || !strings.Contains(p.Changes, "Version 2.6.99") || strings.Contains(p.Changes, "Version "+p.FromAbout.OpenVPN+"\n") {
			t.Fatalf("what it brings: %+v\n%s", p.ToAbout, p.Changes)
		}
		extra := false
		for _, c := range p.Packages {
			extra = extra || (c.Name == "e2e-extra" && c.From == "" && c.To == "1.0-r0")
		}
		if !extra || !seen("vpn.update.available") {
			t.Fatalf("packages %+v, available told %v", p.Packages, seen("vpn.update.available"))
		}
		res, err := upd.Apply(ctx, d, true)
		if err != nil || !res.OK {
			t.Fatalf("the update failed: %v %+v%s", err, res, serverTail())
		}
		if running, _ := RunningImage(ctx, d); running != next {
			t.Fatalf("running %s after the update", running)
		}
		if st, _ := Load(); st.Update != nil || st.LastUpdate == nil || !st.LastUpdate.OK || st.LastUpdate.ToVersion != "2.6.99" {
			t.Fatalf("state after the update: %+v %+v", st.Update, st.LastUpdate)
		}
		waitFor2(t, 20*time.Second, "the applied update to be told", func() bool { return seen("vpn.update.applied") })

		Image = broken
		if p, err := upd.Check(ctx, d); err != nil || p == nil {
			t.Fatalf("the broken image was not seen: %v", err)
		}
		res, err = upd.Apply(ctx, d, false)
		if err == nil || res.OK || !res.BackOnBefore {
			t.Fatalf("a broken image was kept: %v %+v", err, res)
		}
		if running, _ := RunningImage(ctx, d); running != next {
			t.Fatalf("running %s after the failed update, want the one before", running)
		}
		if !svc.UpSince(time.Now().Add(-2*time.Minute), true) {
			t.Fatal("the servers before do not answer after going back")
		}
		if st, _ := Load(); st.Update == nil || !st.Update.FailedOnce || st.LastUpdate == nil || st.LastUpdate.OK {
			t.Fatalf("state after the failure: %+v %+v", st.Update, st.LastUpdate)
		}
		if !seen("vpn.update.failed") {
			t.Fatal("the failure was not told")
		}
		Image = first
	})
	t.Run("container hardening", func(t *testing.T) {
		info, _ := d.ContainerInspect(ctx, ContainerName)
		if info.HostConfig.Privileged || !info.HostConfig.ReadonlyRootfs || len(info.HostConfig.CapAdd) != 3 {
			t.Fatalf("container: privileged %v, read-only %v, caps %v", info.HostConfig.Privileged, info.HostConfig.ReadonlyRootfs, info.HostConfig.CapAdd)
		}
		_, out := e.exec(ContainerName, "ps", "-o", "user,args")
		if !strings.Contains(out, "nobody") || strings.Contains(out, "root     openvpn") {
			t.Fatalf("openvpn does not run as nobody:\n%s", out)
		}
	})
}

func waitFor2(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if cond() {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("timed out waiting for: " + what)
}
