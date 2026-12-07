package sys

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeDarwinRunner simulates macOS networksetup state in memory.
type fakeDarwinRunner struct {
	services map[string]*darwinServiceProxy
	order    []string
}

func newFakeDarwinRunner() *fakeDarwinRunner {
	return &fakeDarwinRunner{
		order: []string{"Wi-Fi", "USB 10/100/1000 LAN"},
		services: map[string]*darwinServiceProxy{
			"Wi-Fi":               {Bypass: []string{"*.local", "169.254/16"}},
			"USB 10/100/1000 LAN": {},
		},
	}
}

func (f *fakeDarwinRunner) run(_ context.Context, name string, args ...string) (string, error) {
	if name != "networksetup" || len(args) == 0 {
		return "", fmt.Errorf("unexpected cmd %s %v", name, args)
	}
	switch args[0] {
	case "-listallnetworkservices":
		var b strings.Builder
		b.WriteString("An asterisk (*) denotes that a network service is disabled.\n")
		b.WriteString("*Bluetooth PAN\n")
		for _, s := range f.order {
			b.WriteString(s + "\n")
		}
		return b.String(), nil
	case "-getwebproxy":
		st := f.services[args[1]]
		return formatDarwinEndpoint(st.Web), nil
	case "-getsecurewebproxy":
		st := f.services[args[1]]
		return formatDarwinEndpoint(st.Secure), nil
	case "-getsocksfirewallproxy":
		st := f.services[args[1]]
		return formatDarwinEndpoint(st.Socks), nil
	case "-getautoproxyurl":
		st := f.services[args[1]]
		en := "No"
		if st.PAC.Enabled {
			en = "Yes"
		}
		u := st.PAC.URL
		if u == "" {
			u = "(null)"
		}
		return fmt.Sprintf("URL: %s\nEnabled: %s\n", u, en), nil
	case "-getproxybypassdomains":
		st := f.services[args[1]]
		if len(st.Bypass) == 0 {
			return "There aren't any bypass domains set on " + args[1] + ".\n", nil
		}
		return strings.Join(st.Bypass, "\n") + "\n", nil
	case "-setwebproxy":
		st := f.services[args[1]]
		p, _ := strconv.Atoi(args[3])
		st.Web.Host, st.Web.Port = args[2], p
		return "", nil
	case "-setwebproxystate":
		st := f.services[args[1]]
		st.Web.Enabled = args[2] == "on"
		if !st.Web.Enabled {
			st.Web.Host, st.Web.Port = "", 0
		}
		return "", nil
	case "-setsecurewebproxy":
		st := f.services[args[1]]
		p, _ := strconv.Atoi(args[3])
		st.Secure.Host, st.Secure.Port = args[2], p
		return "", nil
	case "-setsecurewebproxystate":
		st := f.services[args[1]]
		st.Secure.Enabled = args[2] == "on"
		if !st.Secure.Enabled {
			st.Secure.Host, st.Secure.Port = "", 0
		}
		return "", nil
	case "-setsocksfirewallproxy":
		st := f.services[args[1]]
		p, _ := strconv.Atoi(args[3])
		st.Socks.Host, st.Socks.Port = args[2], p
		return "", nil
	case "-setsocksfirewallproxystate":
		st := f.services[args[1]]
		st.Socks.Enabled = args[2] == "on"
		if !st.Socks.Enabled {
			st.Socks.Host, st.Socks.Port = "", 0
		}
		return "", nil
	case "-setautoproxyurl":
		st := f.services[args[1]]
		st.PAC.URL = args[2]
		return "", nil
	case "-setautoproxystate":
		st := f.services[args[1]]
		st.PAC.Enabled = args[2] == "on"
		if !st.PAC.Enabled {
			st.PAC.URL = ""
		}
		return "", nil
	case "-setproxybypassdomains":
		st := f.services[args[1]]
		if len(args) == 3 && args[2] == "Empty" {
			st.Bypass = nil
		} else {
			st.Bypass = append([]string(nil), args[2:]...)
		}
		return "", nil
	default:
		return "", fmt.Errorf("unknown networksetup subcommand %q", args[0])
	}
}

func formatDarwinEndpoint(ep darwinEndpointState) string {
	en := "No"
	if ep.Enabled {
		en = "Yes"
	}
	return fmt.Sprintf("Enabled: %s\nServer: %s\nPort: %d\nAuthenticated Proxy Enabled: 0\n", en, ep.Host, ep.Port)
}

func TestDarwinSysProxyManualPACRecoveryAndConflict(t *testing.T) {
	runner := newFakeDarwinRunner()
	store := &fileProxyStore{path: filepath.Join(t.TempDir(), "darwin_journal.json")}
	ctrl := newDarwinSysProxyController(runner, store)

	// 1. Apply manual proxy across active services (disabled *Bluetooth PAN skipped).
	if err := ctrl.Apply(SysProxySpec{
		Enabled: true,
		Mode:    SysProxyManual,
		Host:    "127.0.0.1",
		Port:    7890,
		Bypass:  []string{"localhost", "127.0.0.1", "<local>"},
	}); err != nil {
		t.Fatalf("Apply manual failed: %v", err)
	}
	if !runner.services["Wi-Fi"].Web.Enabled || runner.services["Wi-Fi"].Web.Port != 7890 || !runner.services["Wi-Fi"].Socks.Enabled {
		t.Fatalf("Wi-Fi manual proxy not applied: %+v", runner.services["Wi-Fi"])
	}

	// 2. Switch live to PAC mode.
	if err := ctrl.Apply(SysProxySpec{
		Enabled: true,
		Mode:    SysProxyPAC,
		PACURL:  "http://127.0.0.1:17890/proxy.pac",
	}); err != nil {
		t.Fatalf("Apply PAC failed: %v", err)
	}
	if runner.services["Wi-Fi"].Web.Enabled || !runner.services["Wi-Fi"].PAC.Enabled || runner.services["Wi-Fi"].PAC.URL != "http://127.0.0.1:17890/proxy.pac" {
		t.Fatalf("Wi-Fi PAC proxy not applied cleanly: %+v", runner.services["Wi-Fi"])
	}

	// 3. Simulate crash recovery using a brand-new controller reading the same journal file.
	ctrlAfterCrash := newDarwinSysProxyController(runner, store)
	if err := ctrlAfterCrash.Recover(); err != nil {
		t.Fatalf("Recover after crash failed: %v", err)
	}
	if runner.services["Wi-Fi"].PAC.Enabled || runner.services["Wi-Fi"].Web.Enabled {
		t.Fatalf("Wi-Fi not restored to off: %+v", runner.services["Wi-Fi"])
	}
	if got := runner.services["Wi-Fi"].Bypass; len(got) != 2 || got[0] != "*.local" {
		t.Fatalf("Wi-Fi original bypass not restored: %v", got)
	}

	// 4. External modification conflict: external app alters Wi-Fi while Shine owns it;
	// Restore reports ErrSysProxyChanged, leaves Wi-Fi alone, and still restores USB LAN.
	if err := ctrlAfterCrash.Apply(SysProxySpec{Enabled: true, Mode: SysProxyManual, Host: "127.0.0.1", Port: 7890}); err != nil {
		t.Fatal(err)
	}
	runner.services["Wi-Fi"].Web = darwinEndpointState{Enabled: true, Host: "10.0.0.1", Port: 8080}
	err := ctrlAfterCrash.Apply(SysProxySpec{Enabled: false})
	if !errors.Is(err, ErrSysProxyChanged) {
		t.Fatalf("expected ErrSysProxyChanged on external conflict, got %v", err)
	}
	if runner.services["Wi-Fi"].Web.Host != "10.0.0.1" {
		t.Fatalf("external Wi-Fi proxy should not be clobbered: %+v", runner.services["Wi-Fi"])
	}
	if runner.services["USB 10/100/1000 LAN"].Web.Enabled {
		t.Fatalf("untouched USB LAN service should still have been restored: %+v", runner.services["USB 10/100/1000 LAN"])
	}
}

func TestDarwinLaunchAgent(t *testing.T) {
	dir := t.TempDir()
	agent := darwinLaunchAgent{
		agentsDir: dir,
		exePath:   func() (string, error) { return filepath.Join(dir, "Shine & Co.app", "Contents", "MacOS", "shine"), nil },
	}
	if on, err := agent.Get(); err != nil || on {
		t.Fatalf("initial Get = (%v, %v), want false", on, err)
	}
	if err := agent.Set(true); err != nil {
		t.Fatal(err)
	}
	if on, err := agent.Get(); err != nil || !on {
		t.Fatalf("after Set(true) Get = (%v, %v), want true", on, err)
	}
	raw, err := os.ReadFile(agent.plistPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "Shine &amp; Co.app") || !strings.Contains(string(raw), "<key>RunAtLoad</key>") {
		t.Fatalf("unexpected LaunchAgent plist:\n%s", string(raw))
	}
	if err := agent.Set(false); err != nil {
		t.Fatal(err)
	}
	if on, err := agent.Get(); err != nil || on {
		t.Fatalf("after Set(false) Get = (%v, %v), want false", on, err)
	}
}

func TestLinuxEnvironmentMatrix(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		desktop   LinuxDesktop
		display   LinuxDisplayServer
		shortcuts bool
	}{
		{"GNOME X11", map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME", "XDG_SESSION_TYPE": "x11", "DISPLAY": ":0"}, LinuxDesktopGNOME, DisplayX11, true},
		{"GNOME Wayland", map[string]string{"XDG_CURRENT_DESKTOP": "GNOME", "XDG_SESSION_TYPE": "wayland", "WAYLAND_DISPLAY": "wayland-0"}, LinuxDesktopGNOME, DisplayWayland, false},
		{"KDE X11", map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "DISPLAY": ":0"}, LinuxDesktopKDE, DisplayX11, true},
		{"KDE Wayland", map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "WAYLAND_DISPLAY": "wayland-0"}, LinuxDesktopKDE, DisplayWayland, false},
		{"Sway Wayland", map[string]string{"XDG_CURRENT_DESKTOP": "sway", "WAYLAND_DISPLAY": "wayland-1"}, LinuxDesktopOther, DisplayWayland, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectLinuxEnvironment(func(k string) string { return tc.env[k] })
			if got.Desktop != tc.desktop || got.DisplayServer != tc.display || got.GlobalShortcutsSupported() != tc.shortcuts {
				t.Fatalf("DetectLinuxEnvironment = %+v (shortcuts=%v), want (%s, %s, %v)",
					got, got.GlobalShortcutsSupported(), tc.desktop, tc.display, tc.shortcuts)
			}
		})
	}
}

type fakeLinuxRunner struct {
	gnome map[string]string
	kde   map[string]string
	dbus  int
}

func newFakeLinuxRunner() *fakeLinuxRunner {
	return &fakeLinuxRunner{
		gnome: map[string]string{
			"org.gnome.system.proxy/mode":           "'none'",
			"org.gnome.system.proxy/autoconfig-url": "''",
			"org.gnome.system.proxy/ignore-hosts":   "['localhost', '127.0.0.0/8']",
			"org.gnome.system.proxy.http/host":      "''",
			"org.gnome.system.proxy.http/port":      "0",
			"org.gnome.system.proxy.https/host":     "''",
			"org.gnome.system.proxy.https/port":     "0",
			"org.gnome.system.proxy.socks/host":     "''",
			"org.gnome.system.proxy.socks/port":     "0",
		},
		kde: map[string]string{
			"ProxyType":           "0",
			"httpProxy":           "",
			"httpsProxy":          "",
			"socksProxy":          "",
			"Proxy Config Script": "",
			"NoProxyFor":          "localhost,127.0.0.1",
		},
	}
}

func (f *fakeLinuxRunner) run(_ context.Context, name string, args ...string) (string, error) {
	switch name {
	case "gsettings":
		key := args[1] + "/" + args[2]
		if args[0] == "get" {
			return f.gnome[key] + "\n", nil
		}
		if args[0] == "set" {
			f.gnome[key] = args[3]
			return "", nil
		}
	case "kreadconfig6", "kreadconfig5":
		// --file kioslaverc --group "Proxy Settings" --key <K>
		return f.kde[args[5]] + "\n", nil
	case "kwriteconfig6", "kwriteconfig5":
		// --file kioslaverc --group "Proxy Settings" --key <K> <V>
		f.kde[args[5]] = args[6]
		return "", nil
	case "dbus-send":
		f.dbus++
		return "", nil
	}
	return "", fmt.Errorf("unexpected cmd %s %v", name, args)
}

func TestLinuxSysProxyGNOMEKDERecoveryAndOtherDE(t *testing.T) {
	// 1. GNOME (gsettings): Manual -> PAC -> Crash Recovery -> External Conflict.
	gnomeRunner := newFakeLinuxRunner()
	gnomeStore := &fileProxyStore{path: filepath.Join(t.TempDir(), "gnome.json")}
	gnomeCtrl := newLinuxSysProxyController(
		gnomeRunner,
		gnomeStore,
		func(k string) string {
			if k == "XDG_CURRENT_DESKTOP" {
				return "ubuntu:GNOME"
			}
			return ""
		},
		func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
	)
	if err := gnomeCtrl.Apply(SysProxySpec{Enabled: true, Mode: SysProxyManual, Host: "127.0.0.1", Port: 7890, Bypass: []string{"localhost", "10.0.0.0/8"}}); err != nil {
		t.Fatalf("GNOME manual failed: %v", err)
	}
	if gnomeRunner.gnome["org.gnome.system.proxy/mode"] != "'manual'" || gnomeRunner.gnome["org.gnome.system.proxy.http/port"] != "7890" {
		t.Fatalf("GNOME manual state wrong: %+v", gnomeRunner.gnome)
	}
	if err := gnomeCtrl.Apply(SysProxySpec{Enabled: true, Mode: SysProxyPAC, PACURL: "http://127.0.0.1:17890/proxy.pac"}); err != nil {
		t.Fatalf("GNOME PAC failed: %v", err)
	}
	if gnomeRunner.gnome["org.gnome.system.proxy/mode"] != "'auto'" || gnomeRunner.gnome["org.gnome.system.proxy/autoconfig-url"] != "'http://127.0.0.1:17890/proxy.pac'" {
		t.Fatalf("GNOME PAC state wrong: %+v", gnomeRunner.gnome)
	}
	if err := gnomeCtrl.Recover(); err != nil {
		t.Fatalf("GNOME Recover failed: %v", err)
	}
	if gnomeRunner.gnome["org.gnome.system.proxy/mode"] != "'none'" || gnomeRunner.gnome["org.gnome.system.proxy/ignore-hosts"] != "['localhost', '127.0.0.0/8']" {
		t.Fatalf("GNOME original state not restored: %+v", gnomeRunner.gnome)
	}

	// 2. KDE Plasma 6 (kwriteconfig6 + D-Bus notify) + external conflict protection.
	kdeRunner := newFakeLinuxRunner()
	kdeStore := &fileProxyStore{path: filepath.Join(t.TempDir(), "kde.json")}
	kdeCtrl := newLinuxSysProxyController(
		kdeRunner,
		kdeStore,
		func(k string) string {
			if k == "XDG_CURRENT_DESKTOP" {
				return "KDE"
			}
			return ""
		},
		func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
	)
	if err := kdeCtrl.Apply(SysProxySpec{Enabled: true, Mode: SysProxyManual, Host: "127.0.0.1", Port: 7890, Bypass: []string{"localhost"}}); err != nil {
		t.Fatalf("KDE manual failed: %v", err)
	}
	if kdeRunner.kde["ProxyType"] != "1" || kdeRunner.kde["httpProxy"] != "http://127.0.0.1 7890" || kdeRunner.dbus == 0 {
		t.Fatalf("KDE manual state wrong: %+v dbus=%d", kdeRunner.kde, kdeRunner.dbus)
	}
	// External modification must trigger ErrSysProxyChanged instead of clobbering.
	kdeRunner.kde["httpProxy"] = "http://10.9.9.9 3128"
	if err := kdeCtrl.Apply(SysProxySpec{Enabled: false}); !errors.Is(err, ErrSysProxyChanged) {
		t.Fatalf("expected ErrSysProxyChanged on KDE conflict, got %v", err)
	}
	if kdeRunner.kde["httpProxy"] != "http://10.9.9.9 3128" {
		t.Fatalf("external KDE proxy was clobbered: %+v", kdeRunner.kde)
	}

	// 3. Unsupported DE (Sway/Wayland) returns clear guidance error.
	swayCtrl := newLinuxSysProxyController(
		newFakeLinuxRunner(),
		&memProxyStore{},
		func(k string) string {
			if k == "XDG_CURRENT_DESKTOP" {
				return "sway"
			}
			if k == "WAYLAND_DISPLAY" {
				return "wayland-0"
			}
			return ""
		},
		nil,
	)
	if err := swayCtrl.Apply(SysProxySpec{Enabled: true, Mode: SysProxyManual, Host: "127.0.0.1", Port: 7890}); err == nil || !strings.Contains(err.Error(), "HTTP_PROXY") {
		t.Fatalf("expected HTTP_PROXY guidance error on Sway, got %v", err)
	}
}

func TestLinuxXDGAutostart(t *testing.T) {
	dir := t.TempDir()
	xdg := linuxXDGAutostart{
		autostartDir: dir,
		exePath:      func() (string, error) { return filepath.Join(dir, "My Apps", "shine"), nil },
	}
	if on, err := xdg.Get(); err != nil || on {
		t.Fatalf("initial Get = (%v, %v), want false", on, err)
	}
	if err := xdg.Set(true); err != nil {
		t.Fatal(err)
	}
	if on, err := xdg.Get(); err != nil || !on {
		t.Fatalf("after Set(true) Get = (%v, %v), want true", on, err)
	}
	raw, err := os.ReadFile(xdg.desktopPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `Exec="`) || !strings.Contains(string(raw), "X-GNOME-Autostart-enabled=true") {
		t.Fatalf("unexpected desktop entry:\n%s", string(raw))
	}
	if err := xdg.Set(false); err != nil {
		t.Fatal(err)
	}
	if on, err := xdg.Get(); err != nil || on {
		t.Fatalf("after Set(false) Get = (%v, %v), want false", on, err)
	}
}
