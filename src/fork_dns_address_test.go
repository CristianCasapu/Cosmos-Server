package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/azukaar/cosmos-server/src/utils"
)

func TestDNSAddressRouteNeedsConfigurationRead(t *testing.T) {
	call := func(method string, auth *utils.AuthContext) (int, map[string]interface{}) {
		req := httptest.NewRequest(method, "/cosmos/api/dns-address", nil)
		if auth != nil {
			req = req.WithContext(context.WithValue(req.Context(), utils.AuthCtxKey, auth))
		}
		w := httptest.NewRecorder()
		DNSAddressRoute(w, req)
		var body struct{ Data map[string]interface{} }
		json.NewDecoder(w.Body).Decode(&body)
		return w.Code, body.Data
	}
	reader := &utils.AuthContext{Nickname: "alice", Role: utils.ADMIN, Permissions: []utils.Permission{utils.PERM_LOGIN, utils.PERM_CONFIGURATION_READ}}
	user := &utils.AuthContext{Nickname: "bob", Permissions: []utils.Permission{utils.PERM_LOGIN}}
	if code, data := call("GET", reader); code != 200 || data == nil {
		t.Errorf("a reader of the configuration: %d %v", code, data)
	} else if _, ok := data["shared"]; !ok {
		t.Errorf("the state lacks its fields: %v", data)
	}
	if code, _ := call("GET", user); code == 200 {
		t.Errorf("a user without the permission: %d", code)
	}
	if code, _ := call("GET", nil); code == 200 {
		t.Errorf("nobody: %d", code)
	}
	if code, _ := call("POST", reader); code != 405 {
		t.Errorf("a POST: %d", code)
	}
}
