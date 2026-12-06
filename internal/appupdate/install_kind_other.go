//go:build !windows

package appupdate

import (
	"os"
	"path/filepath"
)

func detectInstallKindOS(exePath, _ string) InstallKind {
	dir := filepath.Dir(exePath)
	if info, err := os.Stat(filepath.Join(dir, "Uninstall.exe")); err == nil && info.Mode().IsRegular() {
		return InstallKindInstalled
	}
	return InstallKindPortable
}
