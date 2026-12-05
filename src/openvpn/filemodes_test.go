package openvpn

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Plan 61: Cosmos's start runs `chmod -R 600` and `chmod -R +X` over its whole
// configuration folder after the VPN was started. OpenVPN, running as nobody,
// then cannot read ccd/<id> nor crl.pem and refuses every client.
func TestRepairFileModesAfterCosmosStart(t *testing.T) {
	_, modern, old := compatState(t)
	base := baseDir

	// what those two commands leave (seen on the server): files 0600,
	// folders 0711. Made directly: as a user other than root, `chmod -R 600`
	// cannot go into a folder it just made unsearchable.
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0o711)
		}
		return os.Chmod(path, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(base, "server", "crl.pem")); st.Mode().Perm() != 0o600 {
		t.Fatal("the start's modes were not applied")
	}
	if err := RepairFileModes(); err != nil {
		t.Fatal(err)
	}

	want := map[string]os.FileMode{
		".":                           0o700,
		"state.json":                  0o600,
		"mgmt":                        0o700,
		"server":                      0o755,
		"server/ccd":                  0o755,
		"server/ccd-compat":           0o755,
		"server/server.conf":          0o644,
		"server/server-compat.conf":   0o644,
		"server/ca.crt":               0o644,
		"server/server.crt":           0o644,
		"server/crl.pem":              0o644,
		"server/firewall.rules":       0o644,
		"server/server.key":           0o600,
		"server/tc2-server.key":       0o600,
		"server/ta.key":               0o600,
		"server/ccd/" + modern.ID:     0o644,
		"server/ccd-compat/" + old.ID: 0o644,
	}
	for rel, mode := range want {
		st, err := os.Stat(filepath.Join(base, rel))
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%s: mode %o, want %o", rel, st.Mode().Perm(), mode)
		}
	}
}

func TestRepairFileModesWithoutVPN(t *testing.T) {
	base := filepath.Join(t.TempDir(), "openvpn")
	SetBaseDir(base)
	if err := RepairFileModes(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatal("a folder was made for a VPN that was never set up")
	}
}
