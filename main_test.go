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
func (f *fakePlatform) IsElevated() bool                                           { return false }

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

func controlHit(t *testing.T, driver *app.Driver, name string) gfx.Hit {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == name && !hit.IsLabel {
			return hit
		}
	}
	t.Fatalf("no control named %q", name)
	return gfx.Hit{}
}

func clickControl(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	b := controlHit(t, driver, name).Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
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
		{"rejected revision", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "one", Name: "First", UpdatedAt: revision.Add(-time.Hour), LastError: "error"}, []string{"previous revision", "Apply failed"}, nil},
		{"deleted applied, fallback rejected", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "deleted", Name: "Old profile", LastError: "error"}, []string{"Selected", "Applied: Old profile · Apply failed"}, []string{"Applied: First"}},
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
	var right float32
	for _, title := range []string{"Profile saved", "Subscription applied", "Reload rejected"} {
		b := controlHit(t, driver, title).Bounds
		if b.X < right || b.Y+b.Height > 560 || b.X+b.Width > 860 {
			t.Errorf("toast %q overlaps its neighbor or exceeds the viewport: %+v", title, b)
		}
		right = b.X + b.Width
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("immediate toast layout: %+v", problems)
	}
	clickControl(t, driver, "Close toast")
	if screenContains(driver, "Profile saved") || !screenContains(driver, "Subscription applied") {
		t.Fatal("dismissing the first toast did not leave the other notices intact")
	}
	if err := driver.Move(300, 100); err != nil {
		t.Fatal(err)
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
	titles := []string{"Oldest notification", "Second notification", "Third notification", "Newest notification"}
	for _, title := range titles {
		m.App.PushToast(title, strings.Repeat("Long configuration diagnostic. ", 30), ui.ToastError)
	}
	m.OnWake()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if screenContains(driver, titles[0]) {
		t.Fatal("oldest notification was not evicted")
	}
	for _, title := range titles[1:] {
		if !screenContains(driver, title) {
			t.Errorf("missing retained notification %q", title)
		}
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("overflowing toast stack was not kept in bounds: %+v", problems)
	}
}

func TestToastsLeaveProfileMenuAndSaveUsable(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	if err := driver.Resize(1080, 560); err != nil {
		t.Fatal(err)
	}
	var profile config.ProfileMeta
	for _, name := range []string{"First", "Second", "Third", "Menu target"} {
		var err error
		profile, err = m.App.CreateLocalProfile(name)
		if err != nil {
			t.Fatal(err)
		}
	}
	clickControl(t, driver, "Profiles")
	for _, title := range []string{"First notice", "Second notice", "Latest notice"} {
		m.Toaster.Show(title, "A notice that must leave controls usable.", ui.ToastInfo)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	card := controlHit(t, driver, "Profile "+profile.Name).Bounds
	if err := driver.ClickButton(card.X+card.Width-20, card.Y+20, gfx.PointerButtonSecondary); err != nil {
		t.Fatal(err)
	}
	if controlHit(t, driver, "Edit YAML").Layer <= controlHit(t, driver, "Latest notice").Layer {
		t.Fatal("the notification layer can obscure the profile context menu")
	}
	clickControl(t, driver, "Edit YAML")
	if !m.EditModalOpen {
		t.Fatal("the Edit YAML menu action did not open the editor")
	}
	toast := controlHit(t, driver, "Latest notice")
	for _, label := range []string{"Cancel", "Save YAML"} {
		button := controlHit(t, driver, label)
		if toast.Layer != button.Layer || toast.Bounds.X+toast.Bounds.Width > button.Bounds.X {
			t.Errorf("toast does not fit beside %s: toast=%+v button=%+v", label, toast.Bounds, button.Bounds)
		}
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("editor layout with a toast: %+v", problems)
	}
	clickControl(t, driver, "Save YAML")
	if m.EditModalOpen || !screenContains(driver, "Saved") {
		t.Fatal("Save YAML did not close the editor and report success")
	}
}

func TestScheduleValidationNoticeLeavesSaveUsable(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	if err := driver.Resize(860, 560); err != nil {
		t.Fatal(err)
	}
	profile, err := m.App.CreateLocalProfile("Schedule target")
	if err != nil {
		t.Fatal(err)
	}
	m.ScheduleProfileID, m.ScheduleName = profile.ID, profile.Name
	m.ScheduleMinutesStr, m.ScheduleModalOpen = "-1", true
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "Save Schedule")
	if !m.ScheduleModalOpen {
		t.Fatal("an invalid interval closed the schedule form")
	}
	feedback := controlHit(t, driver, "Invalid Interval").Bounds
	if !screenContains(driver, "Invalid Interval") {
		t.Errorf("validation notice does not show its title: %+v", feedback)
	}
	save := controlHit(t, driver, "Save Schedule").Bounds
	if feedback.X+feedback.Width > save.X {
		t.Errorf("validation notice overlaps Save Schedule: notice=%+v button=%+v", feedback, save)
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("schedule layout with a toast: %+v", problems)
	}
	clickControl(t, driver, "6h")
	clickControl(t, driver, "Save Schedule")
	if m.ScheduleModalOpen || m.App.Store.Config().Profiles[0].UpdateMinutes != 360 {
		t.Fatal("Save Schedule did not persist the corrected interval")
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

func TestPhase2PagesRenderCleanLayout(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		width, height := size[0], size[1]
		if err := driver.Resize(width, height); err != nil {
			t.Fatal(err)
		}
		for _, page := range []config.PageID{
			config.PageTUN,
			config.PageDNS,
			config.PageSniffer,
			config.PageSettings,
			config.PageProxies,
			config.PageProfiles,
		} {
			m.Page = page
			if err := driver.Paint(); err != nil {
				t.Fatalf("width %d page %s: %v", width, page, err)
			}
			if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
				t.Errorf("width %d page %s: layout problems: %+v", width, page, problems)
			}
		}
	}
}

func TestSidebarDragReorderAndVisibility(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	initial := append([]config.PageID(nil), m.App.Cfg.SiderOrder...)
	if len(initial) < 3 {
		t.Fatalf("unexpected sider order: %v", initial)
	}

	// Drag second visible card onto first visible card.
	hitNamed := func(name string) gfx.Hit {
		for _, h := range driver.Snapshot().Hits {
			if h.Label == name && !h.ID.IsZero() {
				return h
			}
		}
		return gfx.Hit{}
	}
	firstHit := hitNamed("SysProxy")
	secondHit := hitNamed("TUN")
	if firstHit.ID.IsZero() || secondHit.ID.IsZero() {
		t.Fatalf("missing sidebar hits: first=%+v second=%+v", firstHit, secondHit)
	}
	sx, sy := secondHit.Bounds.X+secondHit.Bounds.Width/2, secondHit.Bounds.Y+secondHit.Bounds.Height/2
	tx, ty := firstHit.Bounds.X+firstHit.Bounds.Width/2, firstHit.Bounds.Y+firstHit.Bounds.Height/2
	if err := driver.Press(sx, sy, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(tx, ty); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(tx, ty, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if got := m.App.Store.Config().SiderOrder; got[0] != config.PageTUN || got[1] != config.PageSysProxy {
		t.Fatalf("drag reorder did not persist: %v", got)
	}

	// Hide TUN card via Settings switch; SiderOrder remains unchanged.
	orderBeforeHide := append([]config.PageID(nil), m.App.Cfg.SiderOrder...)
	m.Page = config.PageSettings
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "Show TUN")
	if !m.App.Store.Config().IsSiderCardHidden(config.PageTUN) {
		t.Fatal("TUN card should be hidden after toggling switch")
	}
	if !slices.Equal(m.App.Store.Config().SiderOrder, orderBeforeHide) {
		t.Fatalf("hiding TUN altered SiderOrder: got %v, want %v", m.App.Store.Config().SiderOrder, orderBeforeHide)
	}

	// Reset Sidebar restores default order and unhides all cards.
	clickControl(t, driver, "Reset Sidebar")
	if !slices.Equal(m.App.Store.Config().SiderOrder, config.DefaultSiderCards()) || len(m.App.Store.Config().HiddenSiderCards) != 0 {
		t.Fatalf("Reset Sidebar failed: order=%v hidden=%v", m.App.Store.Config().SiderOrder, m.App.Store.Config().HiddenSiderCards)
	}
}

func TestProxiesHideUnavailableExpandCollapseAndLocate(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	m.App.Proxies["DeadNode"] = mihomo.Proxy{
		Name:    "DeadNode",
		Type:    "Trojan",
		Alive:   false,
		History: []mihomo.DelayHistory{{Time: time.Now(), Delay: 0}},
	}
	m.App.ProxyGroups[0].Members = append(m.App.ProxyGroups[0].Members, m.App.Proxies["DeadNode"])
	m.Page = config.PageProxies
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "DeadNode") {
		t.Fatal("DeadNode should be visible before Hide Unavailable is enabled")
	}

	// Toggle Hide Unavailable -> DeadNode disappears while healthy nodes remain.
	clickControl(t, driver, "Hide Unavailable")
	if screenContains(driver, "DeadNode") {
		t.Fatal("DeadNode should be hidden when Hide Unavailable is enabled")
	}

	// Collapse All / Expand All.
	clickControl(t, driver, "Collapse All")
	if !m.CollapsedGroups[m.App.ProxyGroups[0].Name] {
		t.Fatal("Collapse All did not collapse group")
	}
	// Locate expands the collapsed group and highlights the selected node.
	clickControl(t, driver, "Locate "+m.App.ProxyGroups[0].Name)
	if m.CollapsedGroups[m.App.ProxyGroups[0].Name] || m.ProxyLocateNode != m.App.ProxyGroups[0].Now {
		t.Fatalf("Locate failed: collapsed=%v located=%q want=%q", m.CollapsedGroups[m.App.ProxyGroups[0].Name], m.ProxyLocateNode, m.App.ProxyGroups[0].Now)
	}
	clickControl(t, driver, "Collapse All")
	clickControl(t, driver, "Expand All")
	if m.CollapsedGroups[m.App.ProxyGroups[0].Name] {
		t.Fatal("Expand All did not expand group")
	}
}

func TestProfileCodeEditorFindReplaceAndFileDrop(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	meta, err := m.App.CreateLocalProfile("EditorTarget")
	if err != nil {
		t.Fatal(err)
	}
	m.Page = config.PageProfiles
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}

	// Open codeeditor modal, open Find & Replace bar, replace DIRECT -> REJECT, save.
	clickControl(t, driver, "Edit "+meta.Name)
	if !m.EditModalOpen {
		t.Fatal("Edit modal did not open")
	}
	clickControl(t, driver, "Replace")
	if !m.EditFindOpen || !m.EditFind.Snapshot.Replacing {
		t.Fatal("Find & Replace bar did not open")
	}
	m.EditFindSession.Query.Insert("DIRECT")
	m.EditFindSession.Replacement.Insert("REJECT")
	m.EditFindSession.Update(m.EditDoc.String())
	if replaced := m.EditFindSession.ReplaceAll(m.EditDoc); replaced == 0 {
		t.Fatal("ReplaceAll replaced 0 matches")
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Fatalf("codeeditor modal with FindBar layout problems: %+v", problems)
	}
	clickControl(t, driver, "Save YAML")
	if m.EditModalOpen {
		t.Fatal("Save YAML did not close modal")
	}
	saved, err := m.App.Store.ReadProfileYAML(meta.ID)
	if err != nil || !strings.Contains(saved, "REJECT") {
		t.Fatalf("saved YAML did not contain replacement: %q (err=%v)", saved, err)
	}

	// Test OnFileDrop importing a local .yaml file.
	dropPath := filepath.Join(t.TempDir(), "dropped-sub.yaml")
	if err := os.WriteFile(dropPath, []byte("rules:\n  - MATCH,DIRECT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := m.OnFileDrop(gfx.FileDropEvent{
		Phase: gfx.FileDropDrop,
		Paths: []string{dropPath},
	})
	if !res.Handled {
		t.Fatal("OnFileDrop did not handle .yaml drop")
	}
	found := false
	for _, p := range m.App.Store.Config().Profiles {
		if p.Name == "dropped-sub" && p.Type == "local" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("dropped profile not found in store: %+v", m.App.Store.Config().Profiles)
	}
}

func TestInheritedLiveCoreModeAllowsSwitchingBackToRule(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	m.App.CoreConfig = mihomo.CoreConfig{
		Mode:     "global",
		AllowLAN: true,
		IPv6:     true,
		LogLevel: "warning",
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "Mode: Global") {
		t.Fatal("Proxies header did not reflect inherited Global mode")
	}
	clickControl(t, driver, "Rule")
	if m.App.Cfg.Core.Explicit.Mode == nil || *m.App.Cfg.Core.Explicit.Mode != "rule" {
		t.Fatalf("clicking Rule from inherited Global mode did not set explicit mode: %+v", m.App.Cfg.Core.Explicit.Mode)
	}
}

func TestDNSEnhancedModeLockedWhenUncontrolled(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	m.Page = config.PageDNS
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "redir-host" {
			t.Fatal("redir-host choice should not be interactive while DNS override is off")
		}
	}
	clickControl(t, driver, "Override profile DNS")
	clickControl(t, driver, "redir-host")
	if m.DNSEnhancedMode != "redir-host" {
		t.Fatalf("DNSEnhancedMode = %q, want redir-host", m.DNSEnhancedMode)
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Fatalf("DNS page layout problems: %+v", problems)
	}
}

func TestSysProxyDraftPreservedOnSaveFailure(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	m.Page = config.PageSysProxy
	m.SysProxyHost = "127.0.0.2"
	m.SysProxyBypass = "custom.local"
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(m.App.Store.DataDir(), "config.json")
	if err := os.Remove(cfgFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cfgFile, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cfgFile) })

	clickControl(t, driver, "Save & Apply")
	if m.SysProxyHost != "127.0.0.2" || m.SysProxyBypass != "custom.local" {
		t.Fatalf("failed save overwrote user draft: host=%q bypass=%q", m.SysProxyHost, m.SysProxyBypass)
	}
}
