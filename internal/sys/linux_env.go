package sys

import (
	"os"
	"strings"
)

// LinuxDesktop classifies the active Linux desktop environment for system proxy integration.
type LinuxDesktop string

const (
	LinuxDesktopGNOME LinuxDesktop = "gnome"
	LinuxDesktopKDE   LinuxDesktop = "kde"
	LinuxDesktopOther LinuxDesktop = "other"
)

// LinuxDisplayServer identifies whether the Linux session is running X11 or Wayland.
type LinuxDisplayServer string

const (
	DisplayX11     LinuxDisplayServer = "x11"
	DisplayWayland LinuxDisplayServer = "wayland"
	DisplayUnknown LinuxDisplayServer = "unknown"
)

// LinuxEnvironment captures the runtime desktop + display-server matrix cell.
type LinuxEnvironment struct {
	Desktop       LinuxDesktop
	DisplayServer LinuxDisplayServer
	RawDesktop    string
}

// GlobalShortcutsSupported reports Viva's documented global shortcut support on this Linux session:
// X11 supports system-wide grabs; Wayland returns app.ErrUnsupported (focused shortcuts still work).
func (e LinuxEnvironment) GlobalShortcutsSupported() bool {
	return e.DisplayServer == DisplayX11
}

// DetectLinuxEnvironment inspects standard XDG / display environment variables.
func DetectLinuxEnvironment(getenv func(string) string) LinuxEnvironment {
	if getenv == nil {
		getenv = os.Getenv
	}
	rawDesktop := strings.TrimSpace(getenv("XDG_CURRENT_DESKTOP"))
	if rawDesktop == "" {
		rawDesktop = strings.TrimSpace(getenv("DESKTOP_SESSION"))
	}
	lower := strings.ToLower(rawDesktop)

	desktop := LinuxDesktopOther
	switch {
	case strings.Contains(lower, "kde") || strings.Contains(lower, "plasma"):
		desktop = LinuxDesktopKDE
	case strings.Contains(lower, "gnome") || strings.Contains(lower, "ubuntu") ||
		strings.Contains(lower, "cinnamon") || strings.Contains(lower, "budgie") ||
		strings.Contains(lower, "pantheon") || strings.Contains(lower, "unity") ||
		strings.Contains(lower, "mate"):
		desktop = LinuxDesktopGNOME
	}

	sessionType := strings.ToLower(strings.TrimSpace(getenv("XDG_SESSION_TYPE")))
	display := DisplayUnknown
	switch {
	case sessionType == "wayland" || strings.TrimSpace(getenv("WAYLAND_DISPLAY")) != "":
		display = DisplayWayland
	case sessionType == "x11" || strings.TrimSpace(getenv("DISPLAY")) != "":
		display = DisplayX11
	}

	return LinuxEnvironment{
		Desktop:       desktop,
		DisplayServer: display,
		RawDesktop:    rawDesktop,
	}
}
