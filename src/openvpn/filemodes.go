package openvpn

// Fork addition (plan 61): Cosmos's start runs `chmod -R 600` and
// `chmod -R +X` over its whole configuration folder (src/index.go), after the
// VPN was started. That leaves server/ccd*/<id> and crl.pem unreadable for
// OpenVPN, which reads them at every connection after it dropped to nobody:
// every client is then refused with AUTH_FAILED. RepairFileModes, called
// right after that chmod, writes server/ again from state.json (as every
// change does) with the modes listed at the top of state.go.

import (
	"errors"
	"os"
)

// RepairFileModes puts back the VPN folder's modes. Nothing happens when the
// VPN was never set up.
func RepairFileModes() error {
	stMu.Lock()
	defer stMu.Unlock()
	s, err := loadLocked()
	if errors.Is(err, errNoState) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range []string{baseDir, mgmtDir()} {
		if err := os.Chmod(d, 0o700); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Chmod(stateFile(), 0o600); err != nil {
		return err
	}
	files, err := renderServerFiles(s)
	if err != nil {
		return err
	}
	return writeServerFilesLocked(files)
}
