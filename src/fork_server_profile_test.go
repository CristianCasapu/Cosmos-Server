package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/azukaar/cosmos-server/src/utils"
)

// what install.sh writes (fork/install/install.sh, "The answers, for the panel")
const sampleServerProfile = `{
  "schema": 1,
  "writtenAt": "2026-11-27T10:00:00Z",
  "installer": "0.24.0-fork.43",
  "answers": {
    "placement": "home",
    "reachable": "internet",
    "upnp": "yes",
    "router": "FRITZ!Box 7590",
    "address": "changing",
    "protection": "yes",
    "unattendedUpgrades": "yes"
  },
  "asked": ["placement","reachable","upnp","address","protection","unattended-upgrades"],
  "detected": {
    "lanAddress": "192.168.1.10",
    "lan": "192.168.1.0/24",
    "gateway": "192.168.1.1",
    "routerAnswers": true,
    "routerName": "FRITZ!Box 7590",
    "publicIP": "203.0.113.7",
    "publicIPSource": "router",
    "sharedAddress": false,
    "publicIPv4OnInterface": false,
    "ipv6Global": true
  },
  "ports": { "http": 80, "https": 443 }
}
`

func writeProfile(t *testing.T, dir, text string, mode os.FileMode) string {
	t.Helper()
	file := filepath.Join(dir, serverProfileFile)
	os.Remove(file)
	if err := os.WriteFile(file, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(file, mode)
	return file
}

func TestServerProfileAsInstallShWritesIt(t *testing.T) {
	file := writeProfile(t, t.TempDir(), sampleServerProfile, 0o600)
	p, err := readServerProfile(file)
	if err != nil {
		t.Fatal(err)
	}
	// "FRITZ!Box" holds a sign install.sh's own check of a typed router refuses:
	// typed, it is left out; read from the router, it is kept
	if p.Answers.Router != "" || p.Detected.RouterName != "FRITZ!Box 7590" {
		t.Errorf("router: %q, router name %q", p.Answers.Router, p.Detected.RouterName)
	}
	if p.Answers.Placement != "home" || p.Answers.Reachable != "internet" || p.Answers.UPnP != "yes" || p.Answers.Address != "changing" ||
		p.Answers.Protection != "yes" || p.Answers.UnattendedUpgrades != "yes" {
		t.Errorf("answers: %+v", p.Answers)
	}
	if p.Detected.LANAddress != "192.168.1.10" || p.Detected.LAN != "192.168.1.0/24" || p.Detected.Gateway != "192.168.1.1" ||
		!p.Detected.RouterAnswers || p.Detected.PublicIP != "203.0.113.7" || p.Detected.PublicIPSource != "router" ||
		p.Detected.SharedAddress == nil || *p.Detected.SharedAddress || !p.Detected.IPv6Global {
		t.Errorf("detected: %+v", p.Detected)
	}
	if p.Ports.HTTP != 80 || p.Ports.HTTPS != 443 || p.Installer != "0.24.0-fork.43" || len(p.Asked) != 6 {
		t.Errorf("rest: %+v", p)
	}
}

func TestServerProfileValuesAreCheckedAgain(t *testing.T) {
	text := strings.NewReplacer(
		`"upnp": "yes"`, `"upnp": "<script>"`,
		`"address": "changing"`, `"address": null`,
		`"router": "FRITZ!Box 7590"`, `"router": "Box 7590 (white)"`,
		`"lanAddress": "192.168.1.10"`, `"lanAddress": "192.168.1.10; rm -rf /"`,
		`"lan": "192.168.1.0/24"`, `"lan": "2001:db8::/64"`,
		`"publicIP": "203.0.113.7"`, `"publicIP": "2001:db8::7"`,
		`"publicIPSource": "router"`, `"publicIPSource": "elsewhere"`,
		`"routerName": "FRITZ!Box 7590"`, `"routerName": "a\u0007bell"`,
		`"sharedAddress": false`, `"sharedAddress": null`,
		`"https": 443`, `"https": 70000`,
		`"installer": "0.24.0-fork.43"`, `"installer": "0.24.0-fork.43 extra"`,
		`"asked": [`, `"asked": ["hostname", `,
	).Replace(sampleServerProfile)
	p, err := readServerProfile(writeProfile(t, t.TempDir(), text, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if p.Answers.UPnP != "" || p.Answers.Address != "" || p.Answers.Router != "Box 7590 (white)" {
		t.Errorf("answers: %+v", p.Answers)
	}
	if p.Detected.LANAddress != "" || p.Detected.LAN != "" || p.Detected.PublicIP != "" || p.Detected.PublicIPSource != "" ||
		p.Detected.RouterName != "" || p.Detected.SharedAddress != nil {
		t.Errorf("detected: %+v", p.Detected)
	}
	if p.Ports.HTTPS != 0 || p.Installer != "" || len(p.Asked) != 6 {
		t.Errorf("rest: %+v", p)
	}
}

func TestAServerProfileNotTrustedIsNone(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]func() string{
		"group-writable": func() string { return writeProfile(t, dir, sampleServerProfile, 0o620) },
		"a link": func() string {
			real := writeProfile(t, t.TempDir(), sampleServerProfile, 0o600)
			file := filepath.Join(dir, serverProfileFile)
			os.Remove(file)
			os.Symlink(real, file)
			return file
		},
		"a second name": func() string {
			file := writeProfile(t, dir, sampleServerProfile, 0o600)
			os.Link(file, filepath.Join(t.TempDir(), "second"))
			return file
		},
		"too large": func() string {
			return writeProfile(t, dir, sampleServerProfile+strings.Repeat(" ", serverProfileMaxSize), 0o600)
		},
		"another schema": func() string {
			return writeProfile(t, dir, strings.Replace(sampleServerProfile, `"schema": 1`, `"schema": 2`, 1), 0o600)
		},
		"not JSON": func() string { return writeProfile(t, dir, "placement=home\n", 0o600) },
		"no placement": func() string {
			return writeProfile(t, dir, strings.Replace(sampleServerProfile, `"placement": "home"`, `"placement": "garden"`, 1), 0o600)
		},
		"no reachable": func() string {
			return writeProfile(t, dir, strings.Replace(sampleServerProfile, `"reachable": "internet",`, ``, 1), 0o600)
		},
		"a pipe": func() string {
			f := filepath.Join(dir, serverProfileFile)
			os.Remove(f)
			syscall.Mkfifo(f, 0o600)
			return f
		},
		"a folder": func() string { f := filepath.Join(dir, serverProfileFile); os.Remove(f); os.Mkdir(f, 0o700); return f },
	}
	for name, make := range cases {
		file := make()
		if p, err := readServerProfile(file); err == nil || p != nil {
			t.Errorf("%s: trusted (%+v)", name, p)
		}
		os.RemoveAll(file)
	}
	if _, err := readServerProfile(filepath.Join(dir, "none")); !os.IsNotExist(err) {
		t.Errorf("no file: %v", err)
	}
}

func TestTheWizardKeepsTheServerProfile(t *testing.T) {
	if !keptByCleanInstall(serverProfileFile) {
		t.Error("the clean install removes the server profile")
	}
	if !setupPathGuarded("/cosmos/api/fork/server-profile") || !setupPathGuarded("/COSMOS/api//fork/server-profile") {
		t.Error("the profile route is not behind the setup code")
	}
}

// Through the server's own router: behind the setup code while the
// installation is new, the clean install keeps it, step 3 takes the router's
// forward, and once set up only an administrator reads it.
func TestTheServerProfileThroughTheRealRouter(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the router")
	}
	dir := t.TempDir()
	prevFolder := utils.CONFIGFOLDER
	utils.CONFIGFOLDER = filepath.Join(dir, "config") + "/"
	os.MkdirAll(utils.CONFIGFOLDER, 0o700)
	prevConfig := utils.GetBaseMainConfig()
	t.Cleanup(func() {
		utils.CloseStore()
		utils.CONFIGFOLDER = prevFolder
		utils.LoadBaseMainConfig(prevConfig)
	})
	work := filepath.Join(dir, "work")
	os.MkdirAll(filepath.Join(work, "static"), 0o755)
	os.WriteFile(filepath.Join(work, "static", "index.html"), []byte("<html></html>"), 0o644)
	here, _ := os.Getwd()
	os.Chdir(work)
	t.Cleanup(func() { os.Chdir(here) })

	config := utils.DefaultConfig
	config.NewInstall = true
	utils.LoadBaseMainConfig(config)
	if err := utils.InitStore(); err != nil {
		t.Fatal(err)
	}
	setupCodeOut = &bytes.Buffer{}
	t.Cleanup(func() { setupCodeOut = os.Stderr })
	forkSetupCodeAtStart()
	code, err := readSetupCode(setupCodePath())
	if err != nil {
		t.Fatal(err)
	}
	writeProfile(t, utils.CONFIGFOLDER, sampleServerProfile, 0o600)

	server := httptest.NewServer(InitServer())
	defer server.Close()
	call := func(method, path, code, body string) (int, string, map[string]interface{}) {
		req, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if code != "" {
			req.Header.Set(setupCodeHeader, code)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var answer struct {
			Code string
			Data map[string]interface{}
		}
		json.NewDecoder(resp.Body).Decode(&answer)
		return resp.StatusCode, answer.Code, answer.Data
	}

	if status, answer, _ := call("GET", "/cosmos/api/fork/server-profile", "", ""); status != 403 || answer != "SC001" {
		t.Errorf("without the code: %d %s", status, answer)
	}
	status, _, data := call("GET", "/cosmos/api/fork/server-profile", code, "")
	if status != 200 || data["answers"].(map[string]interface{})["reachable"] != "internet" {
		t.Fatalf("with the code: %d %v", status, data)
	}
	if status, _, _ := call("POST", "/cosmos/api/fork/server-profile", code, "{}"); status == 200 {
		t.Errorf("a POST answered 200")
	}
	if status, answer, _ := call("POST", "/cosmos/api/newInstall", code, `{"step":"-1"}`); status != 200 {
		t.Fatalf("step -1: %d %s", status, answer)
	}
	if status, _, _ := call("GET", "/cosmos/api/fork/server-profile", code, ""); status != 200 {
		t.Errorf("after the clean install: %d", status)
	}
	if status, answer, _ := call("POST", "/cosmos/api/newInstall", code, `{"step":"3","httpsCertificateMode":"DISABLED","hostname":"server.local","forkUPnP":true}`); status != 200 {
		t.Fatalf("step 3: %d %s", status, answer)
	}
	if !utils.GetBaseMainConfig().HTTPConfig.UPnP.Enabled {
		t.Error("step 3 with forkUPnP did not switch the router's forward on")
	}
	if status, answer, _ := call("POST", "/cosmos/api/newInstall", code, `{"step":"3","httpsCertificateMode":"DISABLED","hostname":"server.local"}`); status != 200 {
		t.Fatalf("step 3 again: %d %s", status, answer)
	}
	if !utils.GetBaseMainConfig().HTTPConfig.UPnP.Enabled {
		t.Error("step 3 without forkUPnP changed the router's forward")
	}
	// set up: the code is no longer the key, a session is
	set := utils.GetBaseMainConfig()
	set.NewInstall = false
	set.HTTPConfig.Hostname = "0.0.0.0" // (the hostname check is not what is tested here)
	utils.LoadBaseMainConfig(set)
	if status, _, _ := call("GET", "/cosmos/api/fork/server-profile", code, ""); status != 401 {
		t.Errorf("set up, without a session: %d", status)
	}
}

func TestTheServerProfileRouteForAnAdministrator(t *testing.T) {
	dir := t.TempDir()
	prevFolder := utils.CONFIGFOLDER
	utils.CONFIGFOLDER = dir + "/"
	prevConfig := utils.GetBaseMainConfig()
	t.Cleanup(func() { utils.CONFIGFOLDER = prevFolder; utils.LoadBaseMainConfig(prevConfig) })
	config := utils.DefaultConfig
	config.NewInstall = false
	utils.LoadBaseMainConfig(config)

	get := func(auth *utils.AuthContext) int {
		req := httptest.NewRequest("GET", "/cosmos/api/fork/server-profile", nil)
		if auth != nil {
			req = req.WithContext(context.WithValue(req.Context(), utils.AuthCtxKey, auth))
		}
		w := httptest.NewRecorder()
		ServerProfileRoute(w, req)
		return w.Code
	}
	reader := &utils.AuthContext{Nickname: "alice", Role: utils.ADMIN, Permissions: []utils.Permission{utils.PERM_LOGIN, utils.PERM_ADMIN_READ}}
	user := &utils.AuthContext{Nickname: "bob", Permissions: []utils.Permission{utils.PERM_LOGIN}}
	if code := get(reader); code != 404 {
		t.Errorf("no file: %d", code)
	}
	writeProfile(t, dir, sampleServerProfile, 0o600)
	if code := get(reader); code != 200 {
		t.Errorf("an administrator: %d", code)
	}
	if code := get(user); code != 401 {
		t.Errorf("a user: %d", code)
	}
	if code := get(nil); code != 401 {
		t.Errorf("nobody: %d", code)
	}
}
