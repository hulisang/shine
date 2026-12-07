package sys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const linuxDesktopFileName = "dev.shine.mihomo.desktop"

// linuxXDGAutostart manages $XDG_CONFIG_HOME/autostart/dev.shine.mihomo.desktop.
type linuxXDGAutostart struct {
	autostartDir string
	exePath      func() (string, error)
}

func (a linuxXDGAutostart) desktopPath() string {
	return filepath.Join(a.autostartDir, linuxDesktopFileName)
}

func (a linuxXDGAutostart) Set(enabled bool) error {
	p := a.desktopPath()
	if !enabled {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove XDG autostart entry: %w", err)
		}
		return nil
	}
	if a.exePath == nil {
		return errors.New("executable path resolver is nil")
	}
	exe, err := a.exePath()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	content := renderXDGAutostartDesktop(exe)
	if err := os.MkdirAll(a.autostartDir, 0o755); err != nil {
		return fmt.Errorf("create XDG autostart dir: %w", err)
	}
	return writeFileStaged(p, []byte(content), 0o644)
}

func (a linuxXDGAutostart) Get() (bool, error) {
	raw, err := os.ReadFile(a.desktopPath())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	text := string(raw)
	if strings.Contains(text, "Hidden=true") || strings.Contains(text, "X-GNOME-Autostart-enabled=false") {
		return false, nil
	}
	return strings.Contains(text, "Exec="), nil
}

func renderXDGAutostartDesktop(exePath string) string {
	execVal := exePath
	if strings.ContainsAny(exePath, " \t\"'\\$`") {
		escaped := strings.ReplaceAll(exePath, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		execVal = `"` + escaped + `"`
	}
	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=Shine
Comment=Mihomo Desktop Proxy Client
Exec=%s
Icon=dev.shine.mihomo
Terminal=false
Categories=Network;Utility;
X-GNOME-Autostart-enabled=true
`, execVal)
}
