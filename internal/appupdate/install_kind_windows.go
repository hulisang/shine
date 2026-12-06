//go:build windows

package appupdate

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func detectInstallKindOS(exePath, appID string) InstallKind {
	dir := filepath.Dir(exePath)
	if dir == "" {
		return InstallKindPortable
	}
	// NSIS installs Uninstall.exe beside shine.exe.
	if info, err := os.Stat(filepath.Join(dir, "Uninstall.exe")); err == nil && info.Mode().IsRegular() {
		return InstallKindInstalled
	}
	if appID != "" {
		subkey := `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + appID
		for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
			k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			loc, _, err := k.GetStringValue("InstallLocation")
			_ = k.Close()
			if err == nil && sameCleanPath(loc, dir) {
				return InstallKindInstalled
			}
		}
	}
	return InstallKindPortable
}

func sameCleanPath(a, b string) bool {
	ca := strings.TrimRight(filepath.Clean(strings.TrimSpace(a)), `\/`)
	cb := strings.TrimRight(filepath.Clean(strings.TrimSpace(b)), `\/`)
	return ca != "" && strings.EqualFold(ca, cb)
}
