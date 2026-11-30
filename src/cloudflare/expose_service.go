package cloudflare

// Fork addition (plan 56): "expose" for the fork's own services. The VPN
// opens its UDP port on the router and gives it a DNS-only name through the
// very path the panel's Expose dialog takes (applyExpose / applyWithdraw):
// the same checks (the name under a managed Cloudflare domain, never the
// apex, the panel's name, a URL's or another app's, a record of someone
// else's; the port published by the container; the router's table), the
// same configuration (UPnP.AppPorts with its Hostname) and the same
// follow-ups (router, DNS pass).

import (
	"errors"
	"strings"

	"github.com/azukaar/cosmos-server/src/utils"
)

// ExposePort opens a container's port on the router, with a DNS-only name
// when hostname is not empty. It replaces an earlier choice of the same
// port.
func ExposePort(container string, port int, protocol string, hostname string) error {
	containers, err := listContainers()
	if err != nil {
		return errors.New("Docker did not answer: the container's port could not be checked")
	}
	request := exposeRequest{Action: "expose", Container: container, Confirm: container,
		Ports: []exposePort{{Port: port, Protocol: protocol, Hostname: hostname, ExternalPort: port}}}
	var outcome *exposeOutcome
	err = updateConfig(func(config *utils.Config) error {
		var err error
		outcome, err = applyExpose(config, request, containers, knownAddress())
		return err
	})
	if err != nil {
		return err
	}
	utils.Log("Expose: the fork's service " + container + " exposed " + strings.Join(outcome.Ports, ", "))
	afterExpose(outcome)
	return nil
}

// WithdrawPort closes it again and drops its name.
func WithdrawPort(container string, port int, protocol string) error {
	request := exposeRequest{Action: "withdraw", Container: container, Ports: []exposePort{{Port: port, Protocol: protocol}}}
	var outcome *exposeOutcome
	err := updateConfig(func(config *utils.Config) error {
		var err error
		outcome, err = applyWithdraw(config, request)
		return err
	})
	if err != nil {
		return err
	}
	utils.Log("Expose: the fork's service " + container + " withdrew " + strings.Join(outcome.Ports, ", "))
	afterExpose(outcome)
	return nil
}

func afterExpose(outcome *exposeOutcome) {
	forgetSync()
	triggerReconcile()
	AfterChange()
	if len(outcome.keys) > 0 {
		routerChanged(outcome.keys)
	}
	if outcome.Reloaded {
		reloadRoutes()
	}
}

// PortNameProblem says why a name cannot carry a port of container ("" when
// it can), for the forms' proposals.
func PortNameProblem(host string, container string) string {
	host, ok := domainName(host)
	if !ok {
		return "the name is not valid, for example vpn.example.org"
	}
	_, text := nameProblem(utils.GetMainConfig(), host, container, "port")
	return text
}

// PortNameDomains lists the domains under which a port can get a name
// (Cloudflare domains whose records Cosmos manages, with a token).
func PortNameDomains() []string {
	out := []string{}
	for _, zone := range utils.GetMainConfig().HTTPConfig.DNSZones {
		if isCloudflareZone(zone) && zone.ManageRecords && storedToken(zone) != "" {
			out = append(out, strings.ToLower(strings.TrimSuffix(zone.Zone, ".")))
		}
	}
	return out
}
