package main

// The VPN's routes (plan 56): registered, behind the right permission,
// strict about their input. The VPN itself is tested in src/openvpn (unit
// and end-to-end).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/mux"

	"github.com/azukaar/cosmos-server/src/openvpn"
	"github.com/azukaar/cosmos-server/src/utils"
)

func TestOpenVPNRoutesAreRegisteredAndProtected(t *testing.T) {
	openvpn.SetBaseDir(filepath.Join(t.TempDir(), "openvpn"))
	prevImage := openvpn.Image
	openvpn.Image = "ghcr.io/cristiancasapu/cosmos-openvpn@sha256:" + strings.Repeat("ab", 32)
	t.Cleanup(func() { openvpn.Image = prevImage })
	router := mux.NewRouter()
	api := router.PathPrefix("/cosmos").Subrouter()
	registerOpenVPNRoutes(api)

	serve := func(method string, path string, body string, auth *utils.AuthContext) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://cosmos.example"+path, strings.NewReader(body))
		if auth != nil {
			req = req.WithContext(context.WithValue(req.Context(), utils.AuthCtxKey, auth))
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	routes := map[string]string{
		"/cosmos/api/vpn":                    "GET",
		"/cosmos/api/vpn/logs":               "GET",
		"/cosmos/api/vpn/install":            "POST",
		"/cosmos/api/vpn/settings":           "POST",
		"/cosmos/api/vpn/uninstall":          "POST",
		"/cosmos/api/vpn/restart":            "POST",
		"/cosmos/api/vpn/unlock":             "POST",
		"/cosmos/api/vpn/clients":            "POST",
		"/cosmos/api/vpn/clients/edit":       "POST",
		"/cosmos/api/vpn/clients/revoke":     "POST",
		"/cosmos/api/vpn/clients/disconnect": "POST",
		"/cosmos/api/vpn/clients/profile":    "POST",
	}
	reader := &utils.AuthContext{Nickname: "alice", Permissions: []utils.Permission{utils.PERM_LOGIN, utils.PERM_ADMIN_READ}}
	admin := &utils.AuthContext{Nickname: "root", IsSudoed: true, Permissions: []utils.Permission{utils.PERM_LOGIN, utils.PERM_ADMIN_READ, utils.PERM_ADMIN}}
	for path, method := range routes {
		for _, any := range []string{"GET", "POST", "PUT", "DELETE"} {
			if code := serve(any, path, "{}", nil).Code; code != http.StatusUnauthorized {
				t.Errorf("%s %s without a session: %d, want 401", any, path, code)
			}
		}
		code := serve(method, path, "{}", reader).Code
		if method == "POST" && code != http.StatusUnauthorized {
			t.Errorf("%s %s as a reader: %d, want 401", method, path, code)
		}
		if method == "GET" && code == http.StatusUnauthorized {
			t.Errorf("%s %s as a reader: refused", method, path)
		}
		other := "POST"
		if method == "POST" {
			other = "GET"
		}
		if code := serve(other, path, "{}", admin).Code; code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: %d, want 405", other, path, code)
		}
	}
	// strict input: unknown fields, junk, too large
	for _, body := range []string{`{"Port":40000,"Script":"x"}`, `not json`, `{"Port":"` + strings.Repeat("9", 9000) + `"}`} {
		if code := serve("POST", "/cosmos/api/vpn/install", body, admin).Code; code != http.StatusBadRequest && code != http.StatusRequestEntityTooLarge {
			t.Errorf("install with %.30q: %d", body, code)
		}
	}
	// settings refused before anything runs
	for _, body := range []string{
		`{"Port":1194,"Hostname":"vpn.example.org","Subnet":"10.8.0.0/24"}`,
		`{"Port":40000,"Hostname":"vpn.example.org\nscript-security 3","Subnet":"10.8.0.0/24"}`,
		`{"Port":40000,"Hostname":"vpn.example.org","Subnet":"8.8.8.0/24"}`,
	} {
		w := serve("POST", "/cosmos/api/vpn/install", body, admin)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "VPN003") {
			t.Errorf("install %q: %d %s", body, w.Code, w.Body.String())
		}
	}
	// no profile of an unknown client
	if w := serve("POST", "/cosmos/api/vpn/clients/profile", `{"ID":"ghost-00000000"}`, admin); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "BEGIN") {
		t.Errorf("profile of nobody: %d", w.Code)
	}
	if code := serve("POST", "/cosmos/api/vpn/uninstall", `{"Forget":"yes"}`, admin).Code; code != http.StatusBadRequest {
		t.Errorf("uninstall with a wrong confirmation: %d", code)
	}
	for _, path := range []string{"/cosmos/api/vpn/", "/cosmos/api/vpn/clients/ghost/profile", "/cosmos/api/vpn/exec"} {
		if code := serve("POST", path, "{}", admin).Code; code != http.StatusNotFound {
			t.Errorf("POST %s: %d, want 404", path, code)
		}
	}
}
