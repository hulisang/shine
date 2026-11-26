package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
	"shine/internal/sys"
	shineui "shine/internal/ui"
)

type fakePlatform struct {
	proxySpec sys.SysProxySpec
	autoStart bool
}

func (f *fakePlatform) ApplySysProxy(spec sys.SysProxySpec) error {
	f.proxySpec = spec
	return nil
}
func (f *fakePlatform) RecoverSysProxy() error                                     { return nil }
func (f *fakePlatform) CheckProxyListener(context.Context, int, string, int) error { return nil }
func (f *fakePlatform) SetAutoStart(enabled bool) error                            { f.autoStart = enabled; return nil }
func (f *fakePlatform) GetAutoStart() (bool, error)                                { return f.autoStart, nil }
func (f *fakePlatform) OpenFolder(_ string) error                                  { return nil }
func (f *fakePlatform) DefaultIPCPath() string                                     { return `\\.\pipe\shine-test` }

func newTestDriver(t *testing.T) (*app.Driver, *shineui.Model, *fakePlatform) {
	t.Helper()
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plat := &fakePlatform{}
	appState := state.New(store, plat, &app.Invalidator{})

	// Seed rich in-memory Mihomo telemetry so every page renders realistic content.
	appState.CoreStatus = mihomo.StatusSnapshot{
		State:   mihomo.StateRunning,
		Version: "v1.19.2",
		PID:     4242,
	}
	appState.MemoryInuse = 28 * 1024 * 1024
	appState.TrafficDown = 1450 * 1024
	appState.TrafficUp = 280 * 1024
	appState.TotalDown = 128 * 1024 * 1024
	appState.TotalUp = 32 * 1024 * 1024
	appState.Proxies = map[string]mihomo.Proxy{
		"GLOBAL": {Name: "GLOBAL", Type: "Selector", Now: "PROXY", All: []string{"PROXY", "Auto"}},
		"PROXY":  {Name: "PROXY", Type: "Selector", Now: "HK-01", All: []string{"HK-01", "JP-01", "US-01"}},
		"HK-01":  {Name: "HK-01", Type: "VLESS", UDP: true, Alive: true, History: []mihomo.DelayHistory{{Delay: 48}}},
		"JP-01":  {Name: "JP-01", Type: "Shadowsocks", UDP: true, Alive: true, History: []mihomo.DelayHistory{{Delay: 125}}},
		"US-01":  {Name: "US-01", Type: "Trojan", UDP: false, Alive: true, History: []mihomo.DelayHistory{{Delay: 245}}},
	}
	appState.ProxyGroups = []state.ProxyGroupView{
		{
			Name: "PROXY",
			Type: "Selector",
			Now:  "HK-01",
			Members: []mihomo.Proxy{
				appState.Proxies["HK-01"],
				appState.Proxies["JP-01"],
				appState.Proxies["US-01"],
			},
		},
	}
	appState.Rules = []mihomo.Rule{
		{Type: "DOMAIN-SUFFIX", Payload: "google.com", Proxy: "PROXY"},
		{Type: "GEOIP", Payload: "CN", Proxy: "DIRECT"},
		{Type: "MATCH", Payload: "", Proxy: "PROXY"},
	}
	appState.ActiveConns = []mihomo.Connection{
		{
			ID:       "conn-1",
			Metadata: mihomo.ConnectionMetadata{Network: "tcp", Type: "HTTP", Host: "api.github.com", DestinationPort: "443", SourceIP: "127.0.0.1", SourcePort: "51000"},
			Download: 512000,
			Upload:   48000,
			Start:    time.Now().Add(-30 * time.Second),
			Chains:   []string{"HK-01", "PROXY"},
			Rule:     "DOMAIN-SUFFIX",
		},
	}
	appState.Logs = []mihomo.LogEntry{
		{Time: time.Now(), Type: "info", Payload: "[TCP] 127.0.0.1:51000 --> api.github.com:443 match DomainSuffix using PROXY[HK-01]"},
	}

	m := shineui.NewModel(appState)
	driver, err := app.NewDriver(buildWindowConfig(m), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver, m, plat
}

func clickControl(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == name && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no clickable control named %q", name)
}

func screenContains(driver *app.Driver, want string) bool {
	for _, lbl := range driver.Snapshot().Labels {
		if strings.Contains(lbl.Value, want) {
			return true
		}
	}
	return false
}

func TestNavigationAndCoreInteractions(t *testing.T) {
	driver, m, plat := newTestDriver(t)

	// 1. Proxies page renders seeded nodes and switches active proxy on click.
	if !screenContains(driver, "HK-01") || !screenContains(driver, "48 ms") {
		t.Fatal("Proxies page did not render seeded nodes")
	}
	clickControl(t, driver, "PROXY JP-01")
	if m.App.ProxyGroups[0].Now != "JP-01" {
		t.Fatalf("expected active node JP-01, got %q", m.App.ProxyGroups[0].Now)
	}

	// 2. Seeded UI status is not a verified-managed listener.
	clickControl(t, driver, "Toggle system proxy")
	if !m.App.Store.Config().SysProxy.Enabled || plat.proxySpec.Enabled {
		t.Fatal("quick switch should save the preference without taking over the OS proxy")
	}
	m.OnWake()
	clickControl(t, driver, "SysProxy")
	if !screenContains(driver, "Waiting for core") {
		t.Fatal("pending takeover was not distinguished from an active system proxy")
	}
	clickControl(t, driver, "Enable system proxy")
	if m.App.Store.Config().SysProxy.Enabled || plat.proxySpec.Enabled {
		t.Fatal("system proxy page did not cancel the pending preference")
	}

	// 3. Profiles page creates a blank profile and opens YAML modal.
	clickControl(t, driver, "Profiles")
	if !screenContains(driver, "No Profiles Yet") {
		t.Fatal("Profiles empty state not shown")
	}
	clickControl(t, driver, "New Blank")
	if !screenContains(driver, "Profile 1") {
		t.Fatal("New Blank did not create Profile 1")
	}
	clickControl(t, driver, "Edit Profile 1")
	if !m.EditModalOpen || !screenContains(driver, "Save YAML") {
		t.Fatal("YAML editor modal did not open")
	}
	clickControl(t, driver, "Cancel")
	if m.EditModalOpen {
		t.Fatal("YAML editor modal did not close")
	}

	// 4. Connections, Rules, Logs, SysProxy, Mihomo, Settings pages all render cleanly.
	for _, pageName := range []string{"Connections", "Rules", "Logs", "SysProxy", "Mihomo", "Settings"} {
		clickControl(t, driver, pageName)
		if !screenContains(driver, pageName) {
			t.Fatalf("failed to navigate to %q page", pageName)
		}
	}

	// 5. Settings theme switch toggles Light mode.
	clickControl(t, driver, "Light")
	if m.App.Cfg.Theme != config.ThemeLight {
		t.Fatalf("expected light theme, got %q", m.App.Cfg.Theme)
	}
}

func TestToastStackFitsAndExpires(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	if err := driver.Resize(860, 560); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "Profiles")
	for _, notification := range []state.ToastMsg{
		{Title: "Profile saved", Body: "Updated the local file.", Kind: ui.ToastSuccess},
		{Title: "Subscription applied", Body: "Mihomo is running the selected profile.", Kind: ui.ToastInfo},
		{Title: "Reload rejected", Body: strings.Repeat("Mihomo kept the previous configuration. ", 12), Kind: ui.ToastError},
	} {
		m.App.PushToast(notification.Title, notification.Body, notification.Kind)
		m.OnWake()
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
	}
	for _, title := range []string{"Profile saved", "Subscription applied", "Reload rejected"} {
		if !screenContains(driver, title) {
			t.Errorf("missing stacked toast %q", title)
		}
	}
	snapshot := driver.Snapshot()
	if problems := headless.CheckLayout(snapshot); len(problems) != 0 {
		t.Errorf("immediate toast layout: %+v", problems)
	}
	// The layout checker does not compare text on different overlay layers.
	top := [3]float32{560, 560, 560}
	var bottom [3]float32
	for _, text := range snapshot.Texts {
		if i := int(text.Layer) - ui.ToastLayer; i >= 0 && i < len(top) {
			top[i] = min(top[i], text.Bounds.Y)
			bottom[i] = max(bottom[i], text.Bounds.Y+text.Bounds.Height)
		}
	}
	for i := 1; i < len(top); i++ {
		if bottom[i] > top[i-1] {
			t.Errorf("toast layers %d and %d overlap: top %v, bottom %v", i-1, i, top, bottom)
		}
	}
	if err := driver.Advance(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Profile saved", "Subscription applied", "Reload rejected"} {
		if screenContains(driver, title) {
			t.Errorf("toast still visible after expiry: %q", title)
		}
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("layout after expiry: %+v", problems)
	}
}

func TestToastStackKeepsNewestWhenFull(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	if err := driver.Resize(860, 560); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "Profiles")
	for _, title := range []string{"Oldest notification", "Middle notification", "Newest notification"} {
		m.App.PushToast(title, strings.Repeat("Long configuration diagnostic. ", 30), ui.ToastError)
	}
	m.OnWake()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if screenContains(driver, "Oldest notification") || !screenContains(driver, "Middle notification") || !screenContains(driver, "Newest notification") {
		t.Fatal("stack did not retain the newest notifications that fit")
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("overflowing toast stack was not kept in bounds: %+v", problems)
	}
}

func TestProfilesHeaderWithLongDataDir(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), strings.Repeat("long-data-directory-", 6))
	store, err := config.OpenStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	m := shineui.NewModel(state.New(store, &fakePlatform{}, &app.Invalidator{}))
	driver, err := app.NewDriver(buildWindowConfig(m), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		width, height := size[0], size[1]
		if err := driver.Resize(width, height); err != nil {
			t.Fatal(err)
		}
		clickControl(t, driver, "Profiles")
		for _, text := range []string{"0 saved profiles · Work dir:", "New Blank", "Reload Core"} {
			if !screenContains(driver, text) {
				t.Errorf("width %d: missing %q", width, text)
			}
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("width %d: layout problems: %+v", width, problems)
		}
	}
}
