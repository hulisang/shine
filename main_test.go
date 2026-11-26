package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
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

func TestProfileSelectionAndAppliedStatus(t *testing.T) {
	revision := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		status  mihomo.CoreState
		applied state.ProfileApplySnapshot
		want    []string
		notWant []string
	}{
		{"offline", mihomo.StateStopped, state.ProfileApplySnapshot{Name: "Stale"}, []string{"Selected", "No managed profile applied", "Core offline"}, []string{"Applied: Stale"}},
		{"external", mihomo.StateExternal, state.ProfileApplySnapshot{}, []string{"Selected", "No managed profile applied", "External core"}, nil},
		{"applied", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "one", Name: "First", UpdatedAt: revision}, []string{"Selected", "Applied: First"}, []string{"previous revision"}},
		{"pending revision", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "one", Name: "First", UpdatedAt: revision.Add(-time.Hour), Pending: true}, []string{"Selected", "Applied: First (previous revision)", "Applying selected profile"}, nil},
		{"rejected revision", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "one", Name: "First", UpdatedAt: revision.Add(-time.Hour), LastError: "error"}, []string{"previous revision", "Apply failed"}, []string{"Apply state uncertain"}},
		{"uncertain", mihomo.StateRunning, state.ProfileApplySnapshot{Uncertain: true, LastError: "error"}, []string{"No managed profile applied", "Apply state uncertain", "Apply failed"}, []string{"Applied:"}},
		{"deleted applied, fallback rejected", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "deleted", Name: "Old profile", LastError: "error"}, []string{"Selected", "Applied: Old profile · Apply failed"}, []string{"Applied: First", "Apply state uncertain"}},
		{"default applied", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, Name: "Default"}, []string{"Selected", "Applied: Default"}, []string{"previous revision"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver, m, _ := newTestDriver(t)
			m.App.Cfg.Profiles = []config.ProfileMeta{{ID: "one", Name: "First", Type: "local", UpdatedAt: revision}}
			m.App.Cfg.ActiveProfile = "one"
			m.App.CoreStatus.State = tt.status
			m.App.ProfileApply = tt.applied
			clickControl(t, driver, "Profiles")
			for _, text := range tt.want {
				if !screenContains(driver, text) {
					t.Errorf("missing %q", text)
				}
			}
			for _, text := range tt.notWant {
				if screenContains(driver, text) {
					t.Errorf("unexpected %q", text)
				}
			}
		})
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

func TestProfileCardActionsFitWithLongName(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	local := config.ProfileMeta{ID: "local", Name: "Local fixture", Type: "local", UpdatedAt: time.Now()}
	remote := config.ProfileMeta{
		ID: "remote", Name: "Synthetic remote profile with an intentionally very long display name to exercise truncation and the layout of every action button",
		Type: "remote", URL: "http://127.0.0.1:1/fixture-unused", UpdatedAt: local.UpdatedAt,
		Download: 6 << 30, Total: 10 << 30, Expire: 1893456000,
	}
	const remoteYAML = "proxies: []\n"
	if err := os.WriteFile(m.App.Store.ProfilePath(remote.ID), []byte(remoteYAML), 0600); err != nil {
		t.Fatal(err)
	}
	m.App.Cfg.Profiles = []config.ProfileMeta{local, remote}
	m.App.Cfg.ActiveProfile = local.ID
	clickControl(t, driver, "Profiles")

	findHit := func(snapshot app.Snapshot, label string) gfx.Hit {
		for _, hit := range snapshot.Hits {
			if hit.Label == label && hit.Role == gfx.RoleButton && !hit.IsLabel {
				return hit
			}
		}
		return gfx.Hit{}
	}
	contains := func(outer, inner gfx.Rect) bool {
		return inner.X >= outer.X && inner.Y >= outer.Y &&
			inner.X+inner.Width <= outer.X+outer.Width && inner.Y+inner.Height <= outer.Y+outer.Height
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		width, height := size[0], size[1]
		if err := driver.Resize(width, height); err != nil {
			t.Fatal(err)
		}
		snapshot := driver.Snapshot()
		activate := findHit(snapshot, "Activate "+remote.Name).Bounds
		// Use the inactive card's painted background, not just the viewport edge.
		var card gfx.Rect
		for _, p := range snapshot.Primitives {
			if p.Color == m.Theme.Card && activate.Width > 0 &&
				contains(p.Bounds, gfx.Rect{X: activate.X, Y: activate.Y}) {
				card = p.Bounds
				break
			}
		}
		if card.Width == 0 {
			t.Errorf("width %d: missing remote card action row", width)
			continue
		}
		window := gfx.Rect{Width: float32(width), Height: float32(height)}
		right := card.X
		for _, verb := range []string{"Activate", "Update", "Edit", "Delete"} {
			hit := findHit(snapshot, verb+" "+remote.Name)
			b := hit.Bounds
			if hit.ID.IsZero() || hit.Disabled || b.Width <= 0 || b.Height <= 0 ||
				!contains(card, b) || !contains(window, b) || b.X < right {
				t.Errorf("width %d: %s is missing, clipped or overlapping: hit %+v, card %+v", width, verb, hit, card)
				continue
			}
			right = b.X + b.Width
			if verb != "Delete" && !slices.ContainsFunc(snapshot.Labels, func(label app.Label) bool {
				return label.Value == verb && contains(b, label.Bounds)
			}) {
				t.Errorf("width %d: %s caption not visible inside its button", width, verb)
			}
		}
		for _, verb := range []string{"Activate", "Update"} {
			if !findHit(snapshot, verb+" "+local.Name).ID.IsZero() {
				t.Errorf("width %d: unexpected %s on selected local card", width, verb)
			}
		}
		if !slices.ContainsFunc(snapshot.Labels, func(label app.Label) bool {
			return label.Value == remote.Type && contains(card, label.Bounds)
		}) {
			t.Errorf("width %d: remote badge not visible inside its card", width)
		}
		if problems := headless.CheckLayout(snapshot); len(problems) != 0 {
			t.Errorf("width %d: profile layout: %+v", width, problems)
		}

		clickControl(t, driver, "Edit "+remote.Name)
		if !m.EditModalOpen || m.EditProfileID != remote.ID || m.EditYAML != remoteYAML {
			t.Fatal("remote Edit did not open the correct profile")
		}
		snapshot = driver.Snapshot()
		closeButton := findHit(snapshot, "Close dialog")
		titleFits := false
		for i, text := range snapshot.Texts {
			if text.Value == "Edit Profile YAML" && text.Layer == closeButton.Layer {
				titleFits = text.Bounds.X+snapshot.TextWidths[i] <= closeButton.Bounds.X
				break
			}
		}
		if !titleFits {
			t.Errorf("width %d: editor title is missing or encroaches on Close", width)
		}
		if !slices.ContainsFunc(snapshot.Labels, func(label app.Label) bool {
			return label.Layer == closeButton.Layer && strings.HasPrefix(label.Value, "Synthetic remote profile") &&
				strings.HasSuffix(label.Value, "\u2026")
		}) {
			t.Errorf("width %d: editor did not show an ellipsized profile name", width)
		}
		if problems := headless.CheckLayout(snapshot); len(problems) != 0 {
			t.Errorf("width %d: editor layout: %+v", width, problems)
		}
		clickControl(t, driver, "Close dialog")
		if m.EditModalOpen {
			t.Fatal("Close did not dismiss the editor")
		}
	}

	m.App.BusyProfileID = remote.ID
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if hit := findHit(driver.Snapshot(), "Update "+remote.Name); hit.ID.IsZero() || !hit.Disabled {
		t.Fatal("Update should stay visible but be disabled while this profile is busy")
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
