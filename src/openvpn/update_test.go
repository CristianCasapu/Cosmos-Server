package openvpn

// Updates of the server's image (plan 58): what is read from an image and
// what is shown of it.

import (
	"strings"
	"testing"
)

func TestParseAbout(t *testing.T) {
	a, err := ParseAbout(`{"openvpn":"2.6.23","alpine":"3.23.8","built":"2026-12-01T08:49:10Z","packages":{"openvpn":"2.6.23-r0","libssl3":"3.5.9-r1"}}` + "\n")
	if err != nil || a.OpenVPN != "2.6.23" || a.Packages["libssl3"] != "3.5.9-r1" {
		t.Fatalf("%v %+v", err, a)
	}
	for name, bad := range map[string]string{
		"not json":     "OpenVPN 2.6.23",
		"no version":   `{"openvpn":"","packages":{}}`,
		"odd version":  `{"openvpn":"2.6.23; rm -rf /","packages":{}}`,
		"control char": `{"openvpn":"2.6.23","packages":{"a\u001b[31m":"1"}}`,
		"long name":    `{"openvpn":"2.6.23","packages":{"` + strings.Repeat("a", 101) + `":"1"}}`,
		"odd alpine":   `{"openvpn":"2.6.23","alpine":"edge<script>","packages":{}}`,
	} {
		if _, err := ParseAbout(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

const sampleLog = `OpenVPN ChangeLog
Copyright (C) 2002-2025 OpenVPN Inc <sales@openvpn.net>

2026.09.23 -- Version 2.6.23

Arne Schwabe (3):
      Avoid unbounded reliable TLS timeout


2026.08.05 -- Version 2.6.22

Frank Lichtenheld (2):
      ssl: Ignore hard reset packets with a non-zero packet id


2026.07.01 -- Version 2.6.21

Someone (1):
      something older
`

func TestChangesSince(t *testing.T) {
	got := ChangesSince(sampleLog, "2.6.21")
	if !strings.Contains(got, "Version 2.6.23") || !strings.Contains(got, "Version 2.6.22") || strings.Contains(got, "2.6.21") || strings.Contains(got, "Copyright") {
		t.Fatalf("since 2.6.21:\n%s", got)
	}
	if got := ChangesSince(sampleLog, "2.6.23"); got != "" {
		t.Fatalf("nothing is newer than 2.6.23, got:\n%s", got)
	}
	if got := ChangesSince(sampleLog, ""); !strings.Contains(got, "2.6.21") {
		t.Fatal("an unknown running version shows every section")
	}
	if got := ChangesSince("2026.09.23 -- Version 2.6.23\n\x1b[31mred\x07\n", "2.6.22"); strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("control characters kept: %q", got)
	}
	if got := ChangesSince("The OpenVPN changes are not known for this build.\n", "2.6.22"); got != "" {
		t.Fatalf("no section: %q", got)
	}
	big := "2026.09.23 -- Version 2.6.23\n" + strings.Repeat("x\n", 80<<10)
	if got := ChangesSince(big, "2.6.22"); len(got) > 64<<10 {
		t.Fatalf("%d bytes kept", len(got))
	}
}

func TestPackagesChangedAndVersions(t *testing.T) {
	ch := PackagesChanged(map[string]string{"openvpn": "2.6.22-r0", "libssl3": "3.5.9-r1", "gone": "1-r0"},
		map[string]string{"openvpn": "2.6.23-r0", "libssl3": "3.5.9-r1", "new": "2-r0"})
	want := []PackageChange{{Name: "gone", From: "1-r0"}, {Name: "new", To: "2-r0"}, {Name: "openvpn", From: "2.6.22-r0", To: "2.6.23-r0"}}
	if len(ch) != len(want) {
		t.Fatalf("%+v", ch)
	}
	for i := range want {
		if ch[i] != want[i] {
			t.Fatalf("%+v", ch)
		}
	}
	for _, c := range []struct {
		a, b string
		want int
	}{{"2.6.23", "2.6.22", 1}, {"2.6.9", "2.6.10", -1}, {"2.7.0", "2.6.99", 1}, {"2.6", "2.6.0", 0}} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s: %d", c.a, c.b, got)
		}
	}
}

func TestUpdateHour(t *testing.T) {
	s := testSettings()
	if s.Hour() != DefaultUpdateHour {
		t.Fatal("no hour set is 04:00")
	}
	for _, h := range []int{-1, 24} {
		h := h
		s.UpdateHour = &h
		if s.Validate() == nil {
			t.Errorf("hour %d accepted", h)
		}
	}
	fakeTC2(t)
	SetBaseDir(t.TempDir())
	zero := 0
	set := testSettings()
	set.UpdateHour = &zero
	if _, err := Configure(set); err != nil {
		t.Fatal(err)
	}
	// a settings form without the hour keeps it (midnight is an hour, not "unset")
	set.UpdateHour = nil
	if st, err := Configure(set); err != nil || st.Settings.Hour() != 0 {
		t.Fatalf("hour lost: %v %d", err, st.Settings.Hour())
	}
}
