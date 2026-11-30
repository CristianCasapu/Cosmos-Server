// Package security is the fork's security record: one table of
// security-relevant events (who, from where, what, with which outcome), a
// log file for Fail2ban, a hook for subscribers and the queries and read API
// the dashboard and the audit panel are built on.
//
// Fork addition: nothing here exists upstream. The rest of the server records
// through utils.RecordSecurity and utils.AuditSecurity (utils/fork_security.go);
// this package is started once, by security.Start.
package security

import (
	"sort"
	"strings"

	"github.com/azukaar/cosmos-server/src/utils"
)

// Event is one entry of the record.
type Event = utils.SecurityEvent

// The two classes of events.
const (
	// ClassIncident: hostile or suspicious, usually from someone who is not
	// logged in. Incidents with a client address go to the Fail2ban file.
	ClassIncident = "incident"
	// ClassAudit: an action of an authenticated user.
	ClassAudit = "audit"
)

// Severity orders the events. It is stored as a number so that "at least
// medium" is a comparison.
type Severity int

const (
	SeverityInfo   Severity = 1
	SeverityLow    Severity = 2
	SeverityMedium Severity = 3
	SeverityHigh   Severity = 4
)

var severityNames = map[Severity]string{
	SeverityInfo:   "info",
	SeverityLow:    "low",
	SeverityMedium: "medium",
	SeverityHigh:   "high",
}

func (s Severity) String() string {
	if name, ok := severityNames[s]; ok {
		return name
	}
	return "info"
}

// ParseSeverity reads "info", "low", "medium" or "high".
func ParseSeverity(name string) (Severity, bool) {
	for severity, known := range severityNames {
		if known == name {
			return severity, true
		}
	}
	return 0, false
}

// The outcomes of an event.
const (
	OutcomeOK      = "ok"
	OutcomeFailed  = "failed"
	OutcomeDenied  = "denied"
	OutcomeBlocked = "blocked"
)

var outcomes = map[string]bool{OutcomeOK: true, OutcomeFailed: true, OutcomeDenied: true, OutcomeBlocked: true}

// Kind describes one kind of event.
type Kind struct {
	Kind     string `json:"kind"`
	Class    string `json:"class"`
	Severity string `json:"severity"`
	// Outcome is the outcome an event of this kind has when the caller gives
	// none.
	Outcome string `json:"outcome"`
	// Label is a short English name, Description one sentence for an
	// administrator.
	Label       string `json:"label"`
	Description string `json:"description"`

	severity Severity
}

func incident(kind string, severity Severity, outcome string, label string, description string) Kind {
	return Kind{Kind: kind, Class: ClassIncident, Severity: severity.String(), Outcome: outcome, Label: label, Description: description, severity: severity}
}

func audit(kind string, severity Severity, label string, description string) Kind {
	return Kind{Kind: kind, Class: ClassAudit, Severity: severity.String(), Outcome: OutcomeOK, Label: label, Description: description, severity: severity}
}

// catalogue is every kind there is. Severity "high" is only given to kinds
// that someone who is not logged in cannot produce at will: this is what
// keeps a flood from pushing the important rows out (see limiter.go and the
// per-kind caps in store.go).
var catalogue = func() map[string]Kind {
	kinds := []Kind{
		audit(utils.SecLoginSuccess, SeverityInfo, "Login", "A user logged in with the right password. Details: mfa says whether a two-factor code is still to come."),
		incident(utils.SecLoginFailed, SeverityMedium, OutcomeFailed, "Failed login", "A login was refused. Target: the name that was tried. Details: reason is unknown_user, wrong_password, not_registered or bad_request."),
		audit(utils.SecLogout, SeverityInfo, "Logout", "A user logged out."),
		audit(utils.SecMFASuccess, SeverityInfo, "Two-factor code accepted", "A user gave the right two-factor code."),
		incident(utils.SecMFAFailed, SeverityMedium, OutcomeFailed, "Wrong two-factor code", "A logged-in session gave a wrong two-factor code, or tried while the account's code check was closed (reason locked)."),
		incident(utils.SecMFALocked, SeverityHigh, OutcomeBlocked, "Two-factor check locked", "Too many wrong two-factor codes: the code check of the account is closed for a while. Whoever tried has the account's password."),
		audit(utils.SecMFASetup, SeverityLow, "Two-factor secret issued", "A new two-factor secret was issued to a user who had none in use."),
		audit(utils.SecSudoSuccess, SeverityLow, "Password confirmed", "A user confirmed the password to make changes (sudo)."),
		incident(utils.SecSudoFailed, SeverityMedium, OutcomeFailed, "Wrong password at the confirmation prompt", "A logged-in session gave a wrong password when asked to confirm it (sudo)."),
		incident(utils.SecSessionForged, SeverityMedium, OutcomeDenied, "Forged session", "A session cookie that this server did not sign, or that was altered, was presented."),
		incident(utils.SecSessionRejected, SeverityLow, OutcomeDenied, "Stale session", "A session cookie that is no longer valid was presented. Details: reason is expired, password_changed, unknown_user, wrong_domain, no_role or other. Usually harmless."),
		incident(utils.SecResetRequested, SeverityLow, OutcomeOK, "Password reset asked for", "The \"forgot password\" form was sent with the name and email of an account: a reset link is mailed (at most one a minute). Target: the account. The form is open to anyone, hence an incident: harmless when the user did it."),
		incident(utils.SecResetRejected, SeverityLow, OutcomeFailed, "Password reset for an unknown account", "The \"forgot password\" form was sent with a name and email that match no account. Target: the name that was tried."),
		audit(utils.SecPasswordChanged, SeverityMedium, "Password changed", "A user set a new password through a reset link."),
		incident(utils.SecTurnstileMissing, SeverityLow, OutcomeDenied, "Sign-in check missing", "A public form (sign-in, forgot password, invitation or reset link) was sent from the internet without Cloudflare's Turnstile check: a program that does not run the page, or a browser that blocked the check. Nothing of the form was looked at. Details: form."),
		incident(utils.SecTurnstileFailed, SeverityMedium, OutcomeDenied, "Sign-in check refused", "Cloudflare's Turnstile check of a public form was refused: a token that is invalid, expired, used before, made for another address or form, or too many checks from one visitor. Nothing of the form was looked at. Details: form, reason."),
		incident(utils.SecTurnstileUnavailable, SeverityLow, OutcomeFailed, "Sign-in check unavailable", "Cloudflare's Turnstile check could not be made: Cloudflare could not be reached or answered with an error, or it refused the secret key. Visitors from the internet could not use the public forms meanwhile; the local network is never asked. Details: reason."),
		incident(utils.SecRegisterFailed, SeverityMedium, OutcomeFailed, "Bad invitation or reset link", "The registration form was sent with a key that is wrong or expired. Target: the name that was tried."),

		audit(utils.SecUserCreated, SeverityMedium, "User created", "An administrator created an account. Target: the new account. Details: role."),
		audit(utils.SecUserDeleted, SeverityMedium, "User deleted", "An account was deleted. Target: the account. Details: self is yes when the user deleted the own account."),
		audit(utils.SecUserEdited, SeverityLow, "User edited", "The email of an account was changed. Target: the account."),
		audit(utils.SecUserRoleChanged, SeverityHigh, "Role changed", "The role of an account was changed. Target: the account. Details: role is the new one."),
		audit(utils.SecUserInviteCreated, SeverityLow, "Invitation link made", "An administrator made a new invitation link for an account. Target: the account."),
		audit(utils.SecUserInviteUsed, SeverityLow, "Invitation used", "An invited user set a password: the account is in use from now on."),
		audit(utils.SecUserResetCreated, SeverityMedium, "Password reset link made", "An administrator made a password reset link for an account. Target: the account."),
		audit(utils.SecUserMFAReset, SeverityMedium, "Two-factor reset", "An administrator removed the two-factor secret of an account. Target: the account."),

		audit(utils.SecTokenCreated, SeverityMedium, "API token created", "An API token was created. Target: its name."),
		audit(utils.SecTokenUpdated, SeverityMedium, "API token changed", "An API token was changed. Target: its name."),
		audit(utils.SecTokenDeleted, SeverityMedium, "API token deleted", "An API token was deleted. Target: its name."),
		incident(utils.SecTokenInvalid, SeverityMedium, OutcomeDenied, "Invalid API token", "A request carried an API token that does not exist."),
		incident(utils.SecTokenExpired, SeverityLow, OutcomeDenied, "Expired API token", "A request carried an API token that has expired. Target: its name."),
		incident(utils.SecTokenIPDenied, SeverityMedium, OutcomeDenied, "API token from a wrong address", "A valid API token was used from an address it is not allowed from. Target: its name."),

		incident(utils.SecAccessDenied, SeverityMedium, OutcomeDenied, "Permission refused", "A logged-in user or an API token asked for something it has no permission for. Details: permission."),
		incident(utils.SecAccessGrantDenied, SeverityHigh, OutcomeDenied, "Refused to grant a permission", "Someone who may manage users, roles or tokens tried to hand out a permission they do not hold themselves."),
		incident(utils.SecAccessIPDenied, SeverityMedium, OutcomeDenied, "Address not allowed", "A request was refused by an address restriction (the admin whitelist or a URL's own)."),
		incident(utils.SecAccessLocalDenied, SeverityLow, OutcomeDenied, "Local address asked from outside", "An address that is served on the local network only was requested from outside it."),
		incident(utils.SecAccessOriginDenied, SeverityLow, OutcomeDenied, "Not through Cloudflare's proxy", "An address that is served through Cloudflare's proxy was requested another way: from an address that is neither Cloudflare's nor on the local network, or from Cloudflare's addresses without the certificate that shows its proxy made the request. Details: reason."),
		incident(utils.SecAccessForeignDenied, SeverityLow, OutcomeDenied, "Request the panel did not start", "A request to the panel's API was refused because it did not come from the panel's own pages: another website, another application of the same domain, an address opened by hand, or the port of an application. Details: reason."),

		incident(utils.SecShieldBlocked, SeverityMedium, OutcomeBlocked, "Blocked by SmartShield", "A request was refused because its sender is over a SmartShield budget or banned. Details: route."),
		incident(utils.SecShieldStrike, SeverityMedium, OutcomeBlocked, "SmartShield strike", "A client went over a SmartShield budget and is blocked for an hour. Details: limit, route."),
		incident(utils.SecShieldBanTemp, SeverityHigh, OutcomeBlocked, "Temporary ban", "SmartShield banned a client temporarily (three strikes). Details: route."),
		incident(utils.SecShieldBanPerm, SeverityHigh, OutcomeBlocked, "Permanent ban", "SmartShield banned a client until it is unbanned (three temporary bans in a week)."),
		audit(utils.SecShieldUnban, SeverityMedium, "Unbanned", "An administrator removed the strikes and bans of a client. Target: the client."),
		incident(utils.SecShieldGeo, SeverityLow, OutcomeBlocked, "Blocked by country", "A request was refused by the country filter. Details: country."),
		incident(utils.SecShieldBot, SeverityLow, OutcomeBlocked, "Bot blocked", "A request was refused by a URL's bot filter (no or a listed User-Agent)."),
		incident(utils.SecShieldHostname, SeverityLow, OutcomeBlocked, "Unknown hostname", "A request named a hostname this server does not serve: typically a scan of the IP address."),
		incident(utils.SecShieldRateLimited, SeverityLow, OutcomeBlocked, "Too many requests", "An address sent more than 500 requests a minute to the API and was slowed down."),
		incident(utils.SecScanProbe, SeverityMedium, OutcomeBlocked, "Probe for a vulnerable path", "A path that scanners ask for (/.env, /wp-login.php, /.git/config and the like) was requested and does not exist here. Details: probe is the family."),

		audit(utils.SecConfigSaved, SeverityMedium, "Settings saved", "The settings were saved. Details: sections lists the parts that changed, never their values."),
		audit(utils.SecRouteCreated, SeverityMedium, "URL created", "A URL (route) was created. Target: its name."),
		audit(utils.SecRouteUpdated, SeverityMedium, "URL changed", "A URL (route) was changed. Target: its name."),
		audit(utils.SecRouteDeleted, SeverityMedium, "URL deleted", "A URL (route) was deleted. Target: its name."),
		audit(utils.SecContainerAction, SeverityLow, "Container action", "A container was started, stopped, restarted, killed, paused, recreated or updated, or one left behind by an interrupted change was put back (action restore_leftover; the target is the leftover's name). Target: the container. Details: action."),
		audit(utils.SecContainerDeleted, SeverityMedium, "Container deleted", "A container was deleted. Target: the container."),
		audit(utils.SecContainerCreated, SeverityMedium, "Containers created", "Containers, networks or volumes were created from a compose description."),
		audit(utils.SecContainerEdited, SeverityLow, "Container edited", "The settings of a container were changed. Target: the container."),
		audit(utils.SecContainerTerminal, SeverityMedium, "Container terminal opened", "A terminal was opened in a container. Target: the container. Details: mode is new (a shell), attach (the container's own input and output) or attach_readonly."),
		audit(utils.SecCredentialsRevealed, SeverityMedium, "App password shown", "A password of an app (or its connection string with the password) was shown or copied on the app's Sign-in details. Target: the container. Details: secret names which one (password.N or connection.N), purpose is show or copy. The value is never recorded."),
		audit(utils.SecHostTerminal, SeverityHigh, "Host terminal opened", "A terminal was opened on the server itself, as root."),
		audit(utils.SecServerUpdate, SeverityMedium, "Server update started", "An administrator asked for the server to be updated now."),
		incident(utils.SecServerUpdateRejected, SeverityHigh, OutcomeBlocked, "Server update refused", "A release was not installed because it could not be verified: no signature of the fork's release key, a file that does not match the signed checksum, a download from somewhere else than GitHub, or an older release. The server keeps running its version. Target: the release. Details: reason; by is server (before the download was placed) or launcher (before unpacking)."),
		audit(utils.SecServerRestart, SeverityMedium, "Restart asked for", "An administrator restarted Cosmos or the machine. Details: scope is cosmos or host."),
		audit(utils.SecSnapshotRestore, SeverityHigh, "Snapshot restore started", "A folder is being replaced by one of its snapshots. Details: snapshot."),
		audit(utils.SecDatabaseUnchecked, SeverityMedium, "Monitoring database saved unchecked", "An administrator saved monitoring database settings with \"Save anyway\" although the database did not answer the check: monitoring records into the local file until it answers. Target: the database server. Details: reason of the failed check. Never the password."),
		audit(utils.SecAPIChange, SeverityLow, "Change through the API", "A logged-in user sent a request that changes something and that has no kind of its own. Path and method say which."),

		incident(utils.SecFail2banBan, SeverityMedium, OutcomeBlocked, "Banned by Fail2ban", "Fail2ban banned an address at the firewall: nothing from it reaches the server until the ban ends or is lifted. Details: jail is the jail that banned it."),
		audit(utils.SecFail2banUnban, SeverityMedium, "Fail2ban ban lifted", "An administrator lifted the ban of an address in Fail2ban. Target: the address. Details: jail, or all for every jail of the fork."),
		audit(utils.SecFail2banSettings, SeverityMedium, "Fail2ban settings saved", "An administrator changed the thresholds of the Fail2ban jails or the addresses that are never banned."),

		audit(utils.SecUPnPPortOpened, SeverityHigh, "Port opened on the router", "An administrator asked the router (UPnP) to forward a port a container publishes: the port is reachable from the internet directly, without Cosmos' login or SmartShield. Target: the container. Details: port is the container's port and protocol."),
		audit(utils.SecUPnPPortClosed, SeverityMedium, "Port closed on the router", "An administrator withdrew a port from the router: a container's port, or one of Cosmos' own (Cosmos HTTPS, Cosmos HTTP). Target: the container. Details: port."),
		audit(utils.SecUPnPMappingCreated, SeverityMedium, "Router forwards a port", "Cosmos created a port mapping on the router. No user: it follows an administrator's choice. Target: the container, or Cosmos HTTPS / Cosmos HTTP. Details: external and internal port, protocol, wanted when the external port asked for was taken."),
		audit(utils.SecUPnPMappingRemoved, SeverityLow, "Router no longer forwards a port", "Cosmos removed one of its port mappings from the router. Details: external, protocol, reason: off (no longer asked for), stopped, gone or notPublished (the container), changed (its host port), moved (to another external port), lost (the router gave the port to something else), leftover (from an earlier run)."),

		audit(utils.SecExposeOpened, SeverityHigh, "App exposed to the internet", "An administrator made an app reachable from the internet: its web interface under a domain (web lists each name and whether it goes through Cloudflare or directly) and/or ports the router forwards (ports, each with the DNS-only name it is reached at). A port opened this way reaches the app directly, without Cosmos' login or SmartShield. Target: the container."),
		audit(utils.SecExposeClosed, SeverityMedium, "App withdrawn from the internet", "An administrator withdrew internet addresses of an app: web lists the names whose URL was deleted, ports the router ports closed (their names go with them). Target: the container."),

		incident(utils.SecEdgeBlocked, SeverityHigh, OutcomeBlocked, "Blocked at Cloudflare", "Cosmos asked Cloudflare to block or challenge an address that came through Cloudflare's proxy and kept offending: Cloudflare stops it before it reaches the server, until the time is up or an administrator lifts it. Target: the address or IPv6 network. Details: reason (auth, probe, scan, abuse, repeat), mode (block or managed_challenge), until, zone."),
		audit(utils.SecEdgeBlockAdded, SeverityMedium, "Blocked at Cloudflare by hand", "An administrator asked Cloudflare to block or challenge an address. Target: the address or IPv6 network. Details: mode, until."),
		audit(utils.SecEdgeUnblocked, SeverityMedium, "Block at Cloudflare lifted", "A block Cosmos made at Cloudflare was removed. Target: the address or IPv6 network. Details: reason is admin (lifted by an administrator), all (everything lifted), off (the feature was switched off), expired (its time was up), removed_at_cloudflare (somebody deleted it in Cloudflare's dashboard) or admin_seen (an administrator signed in from it)."),

		audit(utils.SecVPNChanged, SeverityHigh, "VPN changed", "An administrator changed the VPN (OpenVPN, plan 56). Details: action is install, settings, uninstall, client.add, client.edit, client.revoke, client.disconnect, profile (a client's profile, with its keys, was downloaded), unlock or restart; client names the client."),
		audit(utils.SecVPNConnected, SeverityLow, "VPN connection", "A device connected to the VPN. Target: the client. Details: address is the tunnel address. IP: where it connected from."),
		incident(utils.SecVPNRefused, SeverityLow, OutcomeDenied, "VPN connection refused", "The VPN refused a device that had a valid profile: wrong password or 2FA code, a disabled client, or a lock. Target: the client. Details: reason. IP: where it came from."),
		incident(utils.SecVPNLocked, SeverityHigh, OutcomeBlocked, "VPN locked after wrong tries", "Five wrong tries in 15 minutes locked an address or a client of the VPN for 30 minutes. Only a holder of a valid profile can try at all: a lost or stolen device is likely. Target: the client. Details: locked (what was locked), reason. IP: where the tries came from."),

		audit(utils.SecMonitoringCopy, SeverityMedium, "Monitoring history copy", "An administrator started or cancelled the copy of the monitoring history (metrics, events, notifications, this record) between the local file and PostgreSQL. Details: action is start or cancel, direction is to-postgres or to-local; action catchup: Cosmos itself caught up the rows a fallback wrote into the local file (no user; details copied, missing, from, to). Nothing is deleted by it."), // Fork addition (plan 51)

		incident(utils.SecRecorderDropped, SeverityMedium, OutcomeFailed, "Events lost", "The record could not keep up (the database did not answer): Count events were not stored."),
		incident(utils.SecTelegramThreadDropped, SeverityMedium, OutcomeFailed, "Telegram problem dropped", "The Telegram notifier failed three times on the message of an open problem and stopped sending it; it is looked at again within 10 minutes. Details: kind (the kind of the problem)."),
		incident(utils.SecTelegramWarningLost, SeverityMedium, OutcomeFailed, "Telegram warning not delivered", "The Telegram chat that lost (part of) the notifications could not be told for 30 minutes. Details: what (what was changed), by (who changed it, from where)."),
	}
	byKind := make(map[string]Kind, len(kinds))
	for _, kind := range kinds {
		byKind[kind.Kind] = kind
	}
	return byKind
}()

// Kinds lists the catalogue, sorted by identifier.
func Kinds() []Kind {
	kinds := make([]Kind, 0, len(catalogue))
	for _, kind := range catalogue {
		kinds = append(kinds, kind)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i].Kind < kinds[j].Kind })
	return kinds
}

// KindOf looks a kind up.
func KindOf(kind string) (Kind, bool) {
	found, ok := catalogue[kind]
	return found, ok
}

// kindsMatching expands a filter entry: a kind, or a prefix ending in ".*"
// ("auth.*"). Unknown entries match nothing.
func kindsMatching(pattern string) []string {
	if prefix, isPrefix := strings.CutSuffix(pattern, "*"); isPrefix {
		if prefix == "" || !strings.HasSuffix(prefix, ".") {
			return nil
		}
		var matching []string
		for kind := range catalogue {
			if strings.HasPrefix(kind, prefix) {
				matching = append(matching, kind)
			}
		}
		sort.Strings(matching)
		return matching
	}
	if _, ok := catalogue[pattern]; ok {
		return []string{pattern}
	}
	return nil
}
