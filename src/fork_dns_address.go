package main

// Fork addition (plan 55, plan 47 E4): the address Cosmos publishes for the
// names it manages, for the Domains page: the address, where it comes from,
// when it last changed and when the records were last written, a lookup that
// fails, a carrier's shared address (src/dnsrecords/fork_address.go).

import (
	"encoding/json"
	"net/http"

	"github.com/gorilla/mux"

	"github.com/azukaar/cosmos-server/src/dnsrecords"
	"github.com/azukaar/cosmos-server/src/utils"
)

// DNSAddressRoute godoc
// @Summary The address published for the managed names (fork)
// @Description The public address Cosmos writes into the DNS records it manages, its source (router, outside, interface, fixed), the last change and write, a failing lookup and whether the router's own address is a carrier's shared one.
// @Tags zones
// @Produce json
// @Success 200 {object} utils.APIResponse
// @Failure 403 {object} utils.HTTPErrorResult
// @Failure 405 {object} utils.HTTPErrorResult
// @Router /api/dns-address [get]
func DNSAddressRoute(w http.ResponseWriter, req *http.Request) {
	if utils.CheckPermissions(w, req, utils.PERM_CONFIGURATION_READ) != nil {
		return
	}
	if req.Method != http.MethodGet {
		utils.HTTPError(w, "Method not allowed", http.StatusMethodNotAllowed, "HTTP001")
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"status": "OK", "data": dnsrecords.AddressNow()})
}

func registerDNSAddressRoute(admin *mux.Router) {
	admin.HandleFunc("/api/dns-address", DNSAddressRoute)
}
