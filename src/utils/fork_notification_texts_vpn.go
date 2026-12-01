package utils

// Fork addition (plan 58): the notifications of the VPN server's updates.
// Added to the catalogue when the package loads; the same keys are in
// translation.json (TestNotificationTextsAreInThePanel covers them).

var vpnNotificationKinds = map[string]notificationKind{
	"vpn.update.available": {"updates", "notif.vpn.update.available.title"},
	"vpn.update.applied":   {"updates", "notif.vpn.update.applied.title"},
	"vpn.update.failed":    {"updates", "notif.vpn.update.failed.title"},
}

var vpnNotificationTexts = map[string]string{
	"notif.vpn.update.available.title": "VPN update: {{to}}",
	"notif.vpn.update.available.what":  "A new image of the VPN server is ready: {{from}} → {{to}} ({{packages}} packages changed). It is applied by itself tonight at {{hour}}:00, or now from the VPN page, where its changes are listed.",
	"notif.vpn.update.applied.title":   "VPN updated to {{to}}",
	"notif.vpn.update.applied.what":    "The VPN server was updated from {{from}} to {{to}} and answers. Devices connected before: {{before}}; connected two minutes after: {{after}}.",
	"notif.vpn.update.failed.title":    "VPN update to {{to}} failed",
	"notif.vpn.update.failed.what":     "The VPN server could not be updated from {{from}} to {{to}}: {{reason}}.",
	"notif.vpn.update.failed.back":     "It runs {{from}} again, as before. The update is not tried again by itself: the VPN page can try it.",
	"notif.vpn.update.failed.notBack":  "It could not be brought back to {{from}} either: open the VPN page, restart the server and read its log.",
}

func init() {
	for kind, k := range vpnNotificationKinds {
		notificationKinds[kind] = k
	}
	for key, text := range vpnNotificationTexts {
		notificationTexts[key] = text
	}
}
