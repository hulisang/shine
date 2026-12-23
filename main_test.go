package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/update"

	"shine/internal/appupdate"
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
	m.SystemLanguages = func() []string { return []string{"zh-CN"} }
	driver, err := app.NewDriver(buildWindowConfig(m), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		appState.StopGlobalShortcuts()
		driver.Close()
	})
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
	clickControl(t, driver, "切换系统代理")
	if !m.App.Store.Config().SysProxy.Enabled || plat.proxySpec.Enabled {
		t.Fatal("quick switch should save the preference without taking over the OS proxy")
	}
	m.OnWake()
	clickControl(t, driver, "系统代理")
	if !screenContains(driver, "等待内核") {
		t.Fatal("pending takeover was not distinguished from an active system proxy")
	}
	clickControl(t, driver, "开启系统代理")
	if m.App.Store.Config().SysProxy.Enabled || plat.proxySpec.Enabled {
		t.Fatal("system proxy page did not cancel the pending preference")
	}

	// 3. Profiles page creates a blank profile and opens YAML modal.
	clickControl(t, driver, "订阅管理")
	if !screenContains(driver, "暂无订阅配置") {
		t.Fatal("Profiles empty state not shown")
	}
	clickControl(t, driver, "新建空白")
	if !screenContains(driver, "空白订阅 1") {
		t.Fatal("新建空白 did not create 空白订阅 1")
	}
	clickControl(t, driver, "编辑 空白订阅 1")
	if !m.EditModalOpen || !screenContains(driver, "保存 YAML") {
		t.Fatal("YAML editor modal did not open")
	}
	clickControl(t, driver, "取消")
	if m.EditModalOpen {
		t.Fatal("YAML editor modal did not close")
	}

	// 4. Connections, Rules, Logs, SysProxy, Mihomo, Settings pages all render cleanly.
	for _, tc := range []struct {
		card   string
		header string
	}{
		{"连接", "连接"},
		{"分流规则", "分流规则"},
		{"日志", "实时日志"},
		{"系统代理", "系统代理设置"},
		{"内核设置", "内核设置"},
		{"应用设置", "应用设置"},
	} {
		clickControl(t, driver, tc.card)
		if !screenContains(driver, tc.header) {
			t.Fatalf("failed to navigate to %q page (missing %q)", tc.card, tc.header)
		}
	}

	// 5. Settings theme switch toggles Light mode.
	clickControl(t, driver, "浅色")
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
		{"offline", mihomo.StateStopped, state.ProfileApplySnapshot{Name: "Stale"}, []string{"当前使用", "未应用托管配置", "内核未运行"}, []string{"已应用：Stale"}},
		{"external", mihomo.StateExternal, state.ProfileApplySnapshot{}, []string{"当前使用", "未应用托管配置", "外部内核"}, nil},
		{"applied", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "one", Name: "First", UpdatedAt: revision}, []string{"当前使用", "已应用：First"}, []string{"旧版本"}},
		{"pending revision", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "one", Name: "First", UpdatedAt: revision.Add(-time.Hour), Pending: true}, []string{"当前使用", "已应用：First（旧版本）", "正在应用选中配置"}, nil},
		{"rejected revision", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "one", Name: "First", UpdatedAt: revision.Add(-time.Hour), LastError: "error"}, []string{"旧版本", "应用失败"}, nil},
		{"deleted applied, fallback rejected", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, ID: "deleted", Name: "Old profile", LastError: "error"}, []string{"当前使用", "已应用：Old profile · 应用失败"}, []string{"已应用：First"}},
		{"default applied", mihomo.StateRunning, state.ProfileApplySnapshot{Applied: true, Name: "Default"}, []string{"当前使用", "已应用：Default"}, []string{"旧版本"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver, m, _ := newTestDriver(t)
			m.App.Cfg.Profiles = []config.ProfileMeta{{ID: "one", Name: "First", Type: "local", UpdatedAt: revision}}
			m.App.Cfg.ActiveProfile = "one"
			m.App.CoreStatus.State = tt.status
			m.App.ProfileApply = tt.applied
			clickControl(t, driver, "订阅管理")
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
	clickControl(t, driver, "订阅管理")
	for _, notification := range []state.ToastMsg{
		{Title: "配置已保存", Body: "已更新本地配置文件。", Kind: ui.ToastSuccess},
		{Title: "订阅已应用", Body: "Mihomo 正在运行当前选中的订阅。", Kind: ui.ToastInfo},
		{Title: "重载被拒绝", Body: strings.Repeat("Mihomo 保留了上一次的有效配置。", 12), Kind: ui.ToastError},
	} {
		m.App.PushToast(notification.Title, notification.Body, notification.Kind)
		m.OnWake()
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
	}
	var right float32
	for _, title := range []string{"配置已保存", "订阅已应用", "重载被拒绝"} {
		b := controlHit(t, driver, title).Bounds
		if b.X < right || b.Y+b.Height > 560 || b.X+b.Width > 860 {
			t.Errorf("toast %q overlaps its neighbor or exceeds the viewport: %+v", title, b)
		}
		right = b.X + b.Width
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("immediate toast layout: %+v", problems)
	}
	clickControl(t, driver, "关闭通知")
	if screenContains(driver, "配置已保存") || !screenContains(driver, "订阅已应用") {
		t.Fatal("dismissing the first toast did not leave the other notices intact")
	}
	if err := driver.Move(300, 100); err != nil {
		t.Fatal(err)
	}
	if err := driver.Advance(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"配置已保存", "订阅已应用", "重载被拒绝"} {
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
	clickControl(t, driver, "订阅管理")
	titles := []string{"最早的通知", "第二条通知", "第三条通知", "最新的通知"}
	for _, title := range titles {
		m.App.PushToast(title, strings.Repeat("较长的配置诊断说明。", 30), ui.ToastError)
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
	clickControl(t, driver, "订阅管理")
	for _, title := range []string{"第一条通知", "第二条通知", "最新通知"} {
		m.Toaster.Show(title, "通知不应遮挡页面操作控件。", ui.ToastInfo)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	card := controlHit(t, driver, "订阅 "+profile.Name).Bounds
	if err := driver.ClickButton(card.X+card.Width-20, card.Y+20, gfx.PointerButtonSecondary); err != nil {
		t.Fatal(err)
	}
	if controlHit(t, driver, "编辑文件").Layer <= controlHit(t, driver, "最新通知").Layer {
		t.Fatal("the notification layer can obscure the profile context menu")
	}
	clickControl(t, driver, "编辑文件")
	if !m.EditModalOpen {
		t.Fatal("the 编辑文件 menu action did not open the editor")
	}
	toast := controlHit(t, driver, "最新通知")
	for _, label := range []string{"取消", "保存 YAML"} {
		button := controlHit(t, driver, label)
		if toast.Layer != button.Layer || toast.Bounds.X+toast.Bounds.Width > button.Bounds.X {
			t.Errorf("toast does not fit beside %s: toast=%+v button=%+v", label, toast.Bounds, button.Bounds)
		}
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("editor layout with a toast: %+v", problems)
	}
	clickControl(t, driver, "保存 YAML")
	if m.EditModalOpen || !screenContains(driver, "已保存") {
		t.Fatal("保存 YAML did not close the editor and report success")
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
	clickControl(t, driver, "保存设置")
	if !m.ScheduleModalOpen {
		t.Fatal("an invalid interval closed the schedule form")
	}
	feedback := controlHit(t, driver, "无效的更新间隔").Bounds
	if !screenContains(driver, "无效的更新间隔") {
		t.Errorf("validation notice does not show its title: %+v", feedback)
	}
	save := controlHit(t, driver, "保存设置").Bounds
	if feedback.X+feedback.Width > save.X {
		t.Errorf("validation notice overlaps 保存设置: notice=%+v button=%+v", feedback, save)
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("schedule layout with a toast: %+v", problems)
	}
	clickControl(t, driver, "6 小时")
	clickControl(t, driver, "保存设置")
	if m.ScheduleModalOpen || m.App.Store.Config().Profiles[0].UpdateMinutes != 360 {
		t.Fatal("保存设置 did not persist the corrected interval")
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
	clickControl(t, driver, "订阅管理")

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
		activate := findHit(snapshot, "启用 "+remote.Name).Bounds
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
		for _, verb := range []string{"启用", "更新", "编辑", "删除"} {
			hit := findHit(snapshot, verb+" "+remote.Name)
			b := hit.Bounds
			if hit.ID.IsZero() || hit.Disabled || b.Width <= 0 || b.Height <= 0 ||
				!contains(card, b) || !contains(window, b) || b.X < right {
				t.Errorf("width %d: %s is missing, clipped or overlapping: hit %+v, card %+v", width, verb, hit, card)
				continue
			}
			right = b.X + b.Width
			if verb != "删除" && !slices.ContainsFunc(snapshot.Labels, func(label app.Label) bool {
				return label.Value == verb && contains(b, label.Bounds)
			}) {
				t.Errorf("width %d: %s caption not visible inside its button", width, verb)
			}
		}
		for _, verb := range []string{"启用", "更新"} {
			if !findHit(snapshot, verb+" "+local.Name).ID.IsZero() {
				t.Errorf("width %d: unexpected %s on selected local card", width, verb)
			}
		}
		if !slices.ContainsFunc(snapshot.Labels, func(label app.Label) bool {
			return label.Value == "远程" && contains(card, label.Bounds)
		}) {
			t.Errorf("width %d: remote badge not visible inside its card", width)
		}
		if problems := headless.CheckLayout(snapshot); len(problems) != 0 {
			t.Errorf("width %d: profile layout: %+v", width, problems)
		}

		clickControl(t, driver, "编辑 "+remote.Name)
		if !m.EditModalOpen || m.EditProfileID != remote.ID || m.EditYAML != remoteYAML {
			t.Fatal("remote Edit did not open the correct profile")
		}
		snapshot = driver.Snapshot()
		closeButton := findHit(snapshot, "Close dialog")
		titleFits := false
		for i, text := range snapshot.Texts {
			if text.Value == "编辑配置 YAML" && text.Layer == closeButton.Layer {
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
	if hit := findHit(driver.Snapshot(), "更新 "+remote.Name); hit.ID.IsZero() || !hit.Disabled {
		t.Fatal("更新 should stay visible but be disabled while this profile is busy")
	}
}

func TestProfilesHeaderWithLongDataDir(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), strings.Repeat("long-data-directory-", 6))
	store, err := config.OpenStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	m := shineui.NewModel(state.New(store, &fakePlatform{}, &app.Invalidator{}))
	m.SystemLanguages = func() []string { return []string{"zh-CN"} }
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
		clickControl(t, driver, "订阅管理")
		for _, text := range []string{"共 0 个订阅 · 数据目录：", "新建空白", "重载内核"} {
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
			config.PageOverrides,
			config.PageConnections,
			config.PageRules,
			config.PageResources,
			config.PageLogs,
			config.PageSysProxy,
			config.PageMihomo,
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
	firstHit := hitNamed("系统代理")
	secondHit := hitNamed("虚拟网卡")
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
	if err := driver.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 500}); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "显示 虚拟网卡")
	if !m.App.Store.Config().IsSiderCardHidden(config.PageTUN) {
		t.Fatal("TUN card should be hidden after toggling switch")
	}
	if !slices.Equal(m.App.Store.Config().SiderOrder, orderBeforeHide) {
		t.Fatalf("hiding TUN altered SiderOrder: got %v, want %v", m.App.Store.Config().SiderOrder, orderBeforeHide)
	}

	// Reset Sidebar restores default order and unhides all cards.
	clickControl(t, driver, "重置侧边栏")
	if !slices.Equal(m.App.Store.Config().SiderOrder, config.DefaultSiderCards()) || len(m.App.Store.Config().HiddenSiderCards) != 0 {
		t.Fatalf("重置侧边栏 failed: order=%v hidden=%v", m.App.Store.Config().SiderOrder, m.App.Store.Config().HiddenSiderCards)
	}
}

func TestSidebarDragGhostAndGlideAnimation(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	hitNamed := func(name string) gfx.Hit {
		for _, h := range driver.Snapshot().Hits {
			if h.Label == name && !h.ID.IsZero() {
				return h
			}
		}
		return gfx.Hit{}
	}
	countLabel := func(text string) int {
		n := 0
		for _, l := range driver.Snapshot().Labels {
			if l.Value == text {
				n++
			}
		}
		return n
	}

	// Settle any initial frame transitions before measuring drag glide.
	if err := driver.Advance(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	sysBefore := hitNamed("系统代理")
	tunBefore := hitNamed("虚拟网卡")
	coreBefore := hitNamed("内核设置")
	if sysBefore.ID.IsZero() || tunBefore.ID.IsZero() || coreBefore.ID.IsZero() {
		t.Fatalf("missing sidebar card hits: sys=%+v tun=%+v core=%+v", sysBefore, tunBefore, coreBefore)
	}
	if coreBefore.Bounds.Y <= sysBefore.Bounds.Y {
		t.Fatalf("expected 内核设置 on row 1 below 系统代理: core=%+v sys=%+v", coreBefore.Bounds, sysBefore.Bounds)
	}

	// Start dragging 内核设置 (row 1 col 0) over 系统代理 (row 0 col 0).
	cx, cy := coreBefore.Bounds.X+coreBefore.Bounds.Width/2, coreBefore.Bounds.Y+coreBefore.Bounds.Height/2
	tx, ty := sysBefore.Bounds.X+sysBefore.Bounds.Width/2, sysBefore.Bounds.Y+sysBefore.Bounds.Height/2
	if err := driver.Press(cx, cy, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(tx, ty); err != nil {
		t.Fatal(err)
	}
	if !m.SiderDrag.Dragging() {
		t.Fatal("expected sidebar drag to be active after move")
	}
	if got := countLabel("内核设置"); got < 2 {
		t.Fatalf("expected floating drag ghost to paint 内核设置 alongside source placeholder, got %d labels", got)
	}

	// Release to reorder across rows: 内核设置 -> index 0, 系统代理 -> index 1, 虚拟网卡 -> index 2 (row 1 col 0).
	if err := driver.Release(tx, ty, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if got := m.App.Store.Config().SiderOrder; got[0] != config.PageMihomo || got[1] != config.PageSysProxy || got[2] != config.PageTUN {
		t.Fatalf("unexpected order after cross-row drop: %v", got[:3])
	}
	if !driver.Transitioning() {
		t.Fatal("expected cards to animate smoothly with Glide after reorder")
	}

	// Mid-flight: displaced cards should be partway between old and new slots (not jumped in one frame).
	if err := driver.Advance(50 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	sysMid := hitNamed("系统代理")
	tunMid := hitNamed("虚拟网卡")
	if sysMid.Bounds.X <= sysBefore.Bounds.X || sysMid.Bounds.X >= tunBefore.Bounds.X {
		t.Fatalf("expected 系统代理 to glide between col 0 (%v) and col 1 (%v), got %v", sysBefore.Bounds.X, tunBefore.Bounds.X, sysMid.Bounds.X)
	}
	if tunMid.Bounds.Y <= tunBefore.Bounds.Y || tunMid.Bounds.Y >= coreBefore.Bounds.Y {
		t.Fatalf("expected 虚拟网卡 to glide diagonally from row 0 (%v) to row 1 (%v), got %v", tunBefore.Bounds.Y, coreBefore.Bounds.Y, tunMid.Bounds.Y)
	}

	// After settling, cards reach their exact new grid slots and stop requesting frames.
	if err := driver.Advance(800 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if driver.Transitioning() {
		t.Fatal("expected card glide animation to settle")
	}
	sysAfter := hitNamed("系统代理")
	tunAfter := hitNamed("虚拟网卡")
	if sysAfter.Bounds.X != tunBefore.Bounds.X || tunAfter.Bounds.Y != coreBefore.Bounds.Y {
		t.Fatalf("settled slots mismatch: sys=%+v tun=%+v want sysX=%v tunY=%v", sysAfter.Bounds, tunAfter.Bounds, tunBefore.Bounds.X, coreBefore.Bounds.Y)
	}

	// Dragging and cancelling with Escape returns the card smoothly from the ghost position without changing order.
	orderBeforeCancel := append([]config.PageID(nil), m.App.Store.Config().SiderOrder...)
	coreAfter := hitNamed("内核设置")
	sx, sy := coreAfter.Bounds.X+coreAfter.Bounds.Width/2, coreAfter.Bounds.Y+coreAfter.Bounds.Height/2
	if err := driver.Press(sx, sy, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(sx+60, sy+80); err != nil {
		t.Fatal(err)
	}
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(sx+60, sy+80, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.App.Store.Config().SiderOrder, orderBeforeCancel) {
		t.Fatalf("cancelled drag modified order: got %v want %v", m.App.Store.Config().SiderOrder, orderBeforeCancel)
	}
	if !driver.Transitioning() {
		t.Fatal("expected cancelled card to glide back from ghost position")
	}
	if err := driver.Advance(50 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	coreReturnMid := hitNamed("内核设置")
	if coreReturnMid.Bounds.X <= coreAfter.Bounds.X && coreReturnMid.Bounds.Y <= coreAfter.Bounds.Y {
		t.Fatalf("expected cancelled card to return from dragged offset, mid=%+v home=%+v", coreReturnMid.Bounds, coreAfter.Bounds)
	}
	if err := driver.Advance(800 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if driver.Transitioning() {
		t.Fatal("expected cancelled return glide to settle")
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
		t.Fatal("DeadNode should be visible before 隐藏不可用 is enabled")
	}

	// Toggle 隐藏不可用 -> DeadNode disappears while healthy nodes remain.
	clickControl(t, driver, "隐藏不可用")
	if screenContains(driver, "DeadNode") {
		t.Fatal("DeadNode should be hidden when 隐藏不可用 is enabled")
	}

	// Collapse All / Expand All.
	clickControl(t, driver, "全部折叠")
	if !m.CollapsedGroups[m.App.ProxyGroups[0].Name] {
		t.Fatal("全部折叠 did not collapse group")
	}
	// Locate expands the collapsed group and highlights the selected node.
	clickControl(t, driver, "定位 "+m.App.ProxyGroups[0].Name)
	if m.CollapsedGroups[m.App.ProxyGroups[0].Name] || m.ProxyLocateNode != m.App.ProxyGroups[0].Now {
		t.Fatalf("定位 failed: collapsed=%v located=%q want=%q", m.CollapsedGroups[m.App.ProxyGroups[0].Name], m.ProxyLocateNode, m.App.ProxyGroups[0].Now)
	}
	clickControl(t, driver, "全部折叠")
	clickControl(t, driver, "全部展开")
	if m.CollapsedGroups[m.App.ProxyGroups[0].Name] {
		t.Fatal("全部展开 did not expand group")
	}
}

func TestProfileFileDialogImport(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	clickControl(t, driver, "订阅管理")
	path := filepath.Join(t.TempDir(), "dialog-sub.yaml")
	const yaml = "rules:\n  - MATCH,DIRECT\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := driver.QueueOpenFiles([]string{path}, nil); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "导入文件")
	if err := driver.Pump(); err != nil {
		t.Fatal(err)
	}
	profiles := m.App.Store.Config().Profiles
	if len(profiles) != 1 || profiles[0].Name != "dialog-sub" || profiles[0].Type != "local" {
		t.Fatalf("unexpected imported profiles: %+v", profiles)
	}
	got, err := m.App.Store.ReadProfileYAML(profiles[0].ID)
	if err != nil || got != yaml {
		t.Fatalf("imported YAML = %q, err = %v", got, err)
	}
	controlHit(t, driver, "编辑 dialog-sub")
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
	clickControl(t, driver, "编辑 "+meta.Name)
	if !m.EditModalOpen {
		t.Fatal("Edit modal did not open")
	}
	clickControl(t, driver, "替换")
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
	clickControl(t, driver, "保存 YAML")
	if m.EditModalOpen {
		t.Fatal("保存 YAML did not close modal")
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
	if !screenContains(driver, "模式：全局") {
		t.Fatal("Proxies header did not reflect inherited Global mode")
	}
	clickControl(t, driver, "规则")
	if m.App.Cfg.Core.Explicit.Mode == nil || *m.App.Cfg.Core.Explicit.Mode != "rule" {
		t.Fatalf("clicking 规则 from inherited Global mode did not set explicit mode: %+v", m.App.Cfg.Core.Explicit.Mode)
	}
}

func TestDNSEnhancedModeLockedWhenUncontrolled(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	m.Page = config.PageDNS
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "真实 IP" {
			t.Fatal("真实 IP choice should not be interactive while DNS override is off")
		}
	}
	clickControl(t, driver, "接管订阅 DNS")
	clickControl(t, driver, "真实 IP")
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

	clickControl(t, driver, "保存并应用")
	if m.SysProxyHost != "127.0.0.2" || m.SysProxyBypass != "custom.local" {
		t.Fatalf("failed save overwrote user draft: host=%q bypass=%q", m.SysProxyHost, m.SysProxyBypass)
	}
}

func TestOverridesPageWorkflowAndDiffView(t *testing.T) {
	driver, m, _ := newTestDriver(t)

	// Seed a profile containing credentials and a controller secret to verify default masking.
	prof, err := m.App.ImportLocalProfile("ProdSub", []byte(`
mode: rule
proxies:
  - name: HK-01
    type: ss
    server: hk.example.com
    port: 8388
    cipher: aes-256-gcm
    password: secret-node-password
rules:
  - MATCH,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.App.Store.Update(func(c *config.AppConfig) {
		c.Core.Secret = "secret-controller-token"
	}); err != nil {
		t.Fatal(err)
	}
	m.App.Cfg = m.App.Store.Config()
	m.App.ConfigRev++

	clickControl(t, driver, "覆写")
	if !screenContains(driver, "暂无覆写配置") {
		t.Fatal("Overrides empty state not shown")
	}

	// Create two overrides: they must NOT be globally enabled by default.
	clickControl(t, driver, "新建空白")
	clickControl(t, driver, "新建空白")
	if len(m.App.Store.Config().Overrides) != 2 || len(m.App.Store.Config().GlobalOverrides) != 0 {
		t.Fatalf("expected 2 non-global overrides by default, got overrides=%d global=%d", len(m.App.Store.Config().Overrides), len(m.App.Store.Config().GlobalOverrides))
	}
	// Explicitly enable both as global overrides and reorder them.
	clickControl(t, driver, "全局 空白覆写 1")
	clickControl(t, driver, "全局 空白覆写 2")
	if len(m.App.Store.Config().GlobalOverrides) != 2 {
		t.Fatalf("expected 2 global overrides after enabling, got %d", len(m.App.Store.Config().GlobalOverrides))
	}
	firstID := m.App.Store.Config().GlobalOverrides[0]
	secondID := m.App.Store.Config().GlobalOverrides[1]
	clickControl(t, driver, "上移 空白覆写 2")
	if got := m.App.Store.Config().GlobalOverrides; !slices.Equal(got, []string{secondID, firstID}) {
		t.Fatalf("global override reorder failed: got %v, want [%s %s]", got, secondID, firstID)
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("overrides list layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}

	// Edit first override YAML via shared codeeditor modal.
	clickControl(t, driver, "编辑 空白覆写 1")
	if !m.EditModalOpen || m.EditTargetKind != "override" || !screenContains(driver, "编辑覆写 YAML") {
		t.Fatal("override YAML editor modal did not open")
	}
	m.EditDoc.SetSelection(text.Range{Start: 0, End: m.EditDoc.RuneCount()})
	m.EditDoc.Insert("+rules:\n  - DOMAIN,clashparty.example,DIRECT\n")
	clickControl(t, driver, "保存 YAML")
	if m.EditModalOpen {
		t.Fatal("保存 YAML did not close override editor modal")
	}
	saved, err := m.App.Store.ReadOverrideYAML(firstID)
	if err != nil || !strings.Contains(saved, "clashparty.example") {
		t.Fatalf("saved override YAML mismatch: %q (err=%v)", saved, err)
	}

	// Switch to Effective Config & DiffView tab: default masking hides credentials.
	clickControl(t, driver, "生效配置与差异")
	if !m.OverrideMaskSecrets {
		t.Fatal("OverrideMaskSecrets should default to true")
	}
	if !strings.Contains(m.OverridePreview.EffectiveYAML, "clashparty.example") {
		t.Fatalf("effective preview missing override rule: %s", m.OverridePreview.EffectiveYAML)
	}
	if strings.Contains(m.OverridePreview.EffectiveYAML, "secret-node-password") ||
		strings.Contains(m.OverridePreview.EffectiveYAML, "secret-controller-token") {
		t.Fatal("effective preview leaked credentials while masked")
	}

	// Check DiffView layout in both side-by-side and unified modes at 1080x700 and 860x560.
	for _, layoutName := range []string{"并排", "统一"} {
		clickControl(t, driver, layoutName)
		for _, size := range [][2]int{{1080, 700}, {860, 560}} {
			if err := driver.Resize(size[0], size[1]); err != nil {
				t.Fatal(err)
			}
			if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
				t.Errorf("diff layout %s at %dx%d problems: %+v", layoutName, size[0], size[1], problems)
			}
		}
	}
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}

	// Unmask credentials via switch.
	clickControl(t, driver, "遮盖凭据")
	if m.OverrideMaskSecrets {
		t.Fatal("遮盖凭据 switch did not toggle off")
	}
	if !strings.Contains(m.OverridePreview.EffectiveYAML, "secret-node-password") ||
		!strings.Contains(m.OverridePreview.EffectiveYAML, "secret-controller-token") {
		t.Fatal("unmasked preview did not reveal credentials")
	}

	// File drop while on Overrides page imports as an override, not a profile.
	dropPath := filepath.Join(t.TempDir(), "dropped-ov.yaml")
	if err := os.WriteFile(dropPath, []byte("dns!:\n  enable: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	profCountBefore := len(m.App.Store.Config().Profiles)
	res := m.OnFileDrop(gfx.FileDropEvent{Phase: gfx.FileDropDrop, Paths: []string{dropPath}})
	if !res.Handled {
		t.Fatal("OnFileDrop did not handle override .yaml")
	}
	if len(m.App.Store.Config().Profiles) != profCountBefore {
		t.Fatal("OnFileDrop on Overrides page unexpectedly added a profile")
	}
	if len(m.App.Store.Config().Overrides) != 3 {
		t.Fatalf("OnFileDrop did not add override, count=%d", len(m.App.Store.Config().Overrides))
	}
	if len(m.App.Store.Config().GlobalOverrides) != 2 {
		t.Fatalf("dropped override should not be globally enabled by default, global=%v", m.App.Store.Config().GlobalOverrides)
	}

	// Profile right-click -> 覆写绑定... modal binds and checks layout cleanly.
	clickControl(t, driver, "订阅管理")
	card := controlHit(t, driver, "订阅 "+prof.Name).Bounds
	if err := driver.ClickButton(card.X+card.Width-20, card.Y+20, gfx.PointerButtonSecondary); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "覆写绑定...")
	if !m.ProfileOverridesModalOpen {
		t.Fatal("覆写绑定 modal did not open")
	}
	clickControl(t, driver, "空白覆写 1")
	if got := m.App.Store.Config().Profiles[0].Overrides; !slices.Equal(got, []string{firstID}) {
		t.Fatalf("profile override binding failed: got %v, want [%s]", got, firstID)
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("profile override modal layout problems: %+v", problems)
	}
	clickControl(t, driver, "完成")
	if m.ProfileOverridesModalOpen {
		t.Fatal("完成 did not close profile overrides modal")
	}
}

func TestOverrideEditorCaretMultilineAndCommentCopy(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	clickControl(t, driver, "覆写")
	clickControl(t, driver, "新建空白")
	clickControl(t, driver, "编辑 空白覆写 1")
	if !m.EditModalOpen || m.EditTargetKind != "override" {
		t.Fatal("override editor modal did not open")
	}

	// Find the CodeEditor's RoleTextField hit and click inside the text area to focus it.
	snap := driver.Snapshot()
	var editorHit gfx.Hit
	var editorHitIdx = -1
	for i, hit := range snap.Hits {
		if hit.Label == "配置 YAML" && hit.Role == gfx.RoleTextField {
			editorHit = hit
			editorHitIdx = i
			break
		}
	}
	if editorHitIdx < 0 {
		t.Fatal("missing RoleTextField hit for YAML code editor")
	}
	if err := driver.Click(editorHit.Bounds.X+80, editorHit.Bounds.Y+16); err != nil {
		t.Fatal(err)
	}

	snap = driver.Snapshot()
	if snap.Editor == nil {
		t.Fatal("focused YAML editor did not activate native text input")
	}
	if !snap.Editor.Multiline {
		t.Fatal("YAML editor native text input is not multiline (Enter and multiline paste would fail)")
	}
	if !snap.Editor.HideNativeOverlays {
		t.Fatal("YAML editor did not request HideNativeOverlays")
	}
	if snap.Editor.Color.Alpha != 0 {
		t.Fatalf("YAML editor native overlay text color alpha = %v, want 0 (opaque overlay causes double-line rendering)", snap.Editor.Color.Alpha)
	}
	hitText, ok := snap.HitTextAt(editorHitIdx)
	if !ok || hitText.Placement == nil {
		t.Fatal("YAML editor hit is missing self-placement (Windows single-line pointer selection would clobber drags)")
	}
	if !m.EditCode.Snapshot.ShowCaret {
		t.Fatal("YAML editor ShowCaret is false")
	}
	caretRect, caretOK := m.EditCode.Code.CaretBounds()
	if !caretOK || caretRect.Height <= 0 {
		t.Fatalf("YAML editor did not report a visible caret rect: ok=%v rect=%+v", caretOK, caretRect)
	}
	caretPainted := false
	for _, p := range snap.Primitives {
		if p.Bounds.Width > 0 && p.Bounds.Width <= 3 &&
			p.Bounds.X >= caretRect.X-1 && p.Bounds.X <= caretRect.X+1 &&
			p.Bounds.Y >= caretRect.Y && p.Bounds.Y+p.Bounds.Height <= caretRect.Y+caretRect.Height+1 {
			caretPainted = true
			break
		}
	}
	if !caretPainted {
		t.Fatalf("no caret primitive painted at caretRect %+v", caretRect)
	}

	// Triple-click the first comment line and copy it with Ctrl+C.
	if err := driver.ClickCount(editorHit.Bounds.X+90, editorHit.Bounds.Y+16, 3); err != nil {
		t.Fatal(err)
	}
	sel := m.EditDoc.Selection()
	if sel.Start == sel.End {
		t.Fatal("triple-click on existing comment line produced empty selection")
	}
	if handled, err := driver.ShortcutChord(gfx.ModifierControl, 'c'); err != nil || !handled {
		t.Fatalf("Ctrl+C shortcut failed: handled=%v err=%v", handled, err)
	}
	copied := driver.Clipboard()
	if !strings.HasPrefix(copied, "# Shine YAML 覆写") {
		t.Fatalf("Ctrl+C copied %q, want comment line starting with # Shine YAML 覆写", copied)
	}

	// Drag-select part of the first comment line and copy it.
	if err := driver.Press(editorHit.Bounds.X+60, editorHit.Bounds.Y+16, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(editorHit.Bounds.X+160, editorHit.Bounds.Y+16); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(editorHit.Bounds.X+160, editorHit.Bounds.Y+16, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if handled, err := driver.ShortcutChord(gfx.ModifierControl, 'c'); err != nil || !handled {
		t.Fatalf("Ctrl+C after drag failed: handled=%v err=%v", handled, err)
	}
	if got := driver.Clipboard(); got == "" || !strings.Contains(got, "Shine") {
		t.Fatalf("drag-select copy got %q, expected substring of comment", got)
	}

	// Move to end, press Enter, type a new YAML line, and paste multiline YAML.
	end := m.EditDoc.RuneCount()
	m.EditDoc.MoveTo(end, false)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if err := driver.Type("mode: global"); err != nil {
		t.Fatal(err)
	}
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if err := driver.Type("log-level: debug"); err != nil {
		t.Fatal(err)
	}
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	driver.SetClipboard("dns:\n  enable: true\n")
	if handled, err := driver.ShortcutChord(gfx.ModifierControl, 'v'); err != nil || !handled {
		t.Fatalf("Ctrl+V multiline paste failed: handled=%v err=%v", handled, err)
	}
	gotDoc := m.EditDoc.String()
	if !strings.Contains(gotDoc, "mode: global\nlog-level: debug\ndns:\n  enable: true") {
		t.Fatalf("multiline typing/Enter/paste failed; doc = %q", gotDoc)
	}

	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("override editor modal layout problems: %+v", problems)
	}
}

func TestResourcesPageRendersProvidersGeoAndExternalMode(t *testing.T) {
	driver, m, _ := newTestDriver(t)

	// Seed local Geo files in managed WorkDir.
	if err := os.WriteFile(filepath.Join(m.App.Store.WorkDir(), "geoip.dat"), []byte("geoip-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.App.Store.WorkDir(), "country.mmdb"), []byte("geolite-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.App.InspectGeoResources()
	m.App.ProxyProviders = []mihomo.ProxyProvider{
		{
			Name:        "Airport-A",
			VehicleType: "HTTP",
			Proxies:     []mihomo.Proxy{{Name: "HK-1"}, {Name: "JP-1"}, {Name: "SG-1"}},
			UpdatedAt:   time.Now().Add(-10 * time.Minute),
			SubscriptionInfo: mihomo.ProviderSubscriptionInfo{
				Upload:   1 << 30,
				Download: 2 << 30,
				Total:    10 << 30,
				Expire:   1893456000,
			},
		},
	}
	m.App.RuleProviders = []mihomo.RuleProvider{
		{
			Name:        "reject-domains",
			Behavior:    "domain",
			Format:      "mrs",
			RuleCount:   51200,
			VehicleType: "HTTP",
			UpdatedAt:   time.Now().Add(-2 * time.Hour),
		},
	}

	clickControl(t, driver, "外部资源")
	for _, want := range []string{"外部资源", "GeoIP", "GeoSite", "GeoLite", "ASN", "已就绪", "缺失", "Airport-A", "3 个节点"} {
		if !screenContains(driver, want) {
			t.Errorf("Resources page missing %q", want)
		}
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Resources page layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}
	// Scroll down into the Rule Providers section and verify its content and layout.
	if err := driver.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 400}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"reject-domains", "51200 条规则"} {
		if !screenContains(driver, want) {
			t.Errorf("Resources page after scroll missing %q", want)
		}
	}
	if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
		t.Errorf("Resources page scrolled layout problems: %+v", problems)
	}

	// Scroll back up and verify external mode does not present local WorkDir files as remote core Geo status.
	if err := driver.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: -400}); err != nil {
		t.Fatal(err)
	}
	m.App.CoreStatus.State = mihomo.StateExternal
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "外部控制器模式下无法直接读取远端内核的工作目录") || !screenContains(driver, "未知") {
		t.Fatal("External mode did not mark Geo database status as unknown")
	}
	if screenContains(driver, "已就绪") {
		t.Fatal("External mode falsely showed local WorkDir Geo files as ready")
	}
}

func TestMihomoCoreDownloadAndSwitchPage(t *testing.T) {
	driver, m, _ := newTestDriver(t)

	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	activeBin := filepath.Join(m.App.Store.CoresDir(), "mihomo-v1.19.9"+ext)
	alphaBin := filepath.Join(m.App.Store.CoresDir(), "mihomo-alpha-8b7c9d0"+ext)
	for _, p := range []string{activeBin, alphaBin} {
		if err := os.WriteFile(p, []byte("fake-core-binary"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.App.Store.Update(func(c *config.AppConfig) {
		c.Core.BinaryPath = activeBin
	}); err != nil {
		t.Fatal(err)
	}
	m.App.Cfg = m.App.Store.Config()
	m.App.RefreshInstalledCores()
	m.App.CoreReleases[mihomo.ChannelStable] = &mihomo.ReleaseInfo{
		Channel:     mihomo.ChannelStable,
		TagName:     "v1.19.10",
		Version:     "v1.19.10",
		AssetName:   "mihomo-windows-amd64-compatible-v1.19.10.zip",
		DownloadURL: "https://example.invalid/v1.19.10.zip",
		Size:        12 << 20,
		SHA256:      strings.Repeat("ab", 32),
		PublishedAt: time.Now(),
	}
	m.App.Drain(nil)

	checkCleanExcludingLongTextField := func(context string) {
		t.Helper()
		for _, p := range headless.CheckLayout(driver.Snapshot()) {
			// Single-line TextField intentionally scrolls long temp paths horizontally.
			if p.Kind == "clipped" && p.Text == activeBin {
				continue
			}
			t.Errorf("%s layout problem: %+v", context, p)
		}
	}

	clickControl(t, driver, "内核设置")
	if m.CoreChannel != mihomo.ChannelStable {
		t.Fatalf("expected default core channel to be stable, got %q", m.CoreChannel)
	}
	for _, want := range []string{"内核下载与切换", "检查版本", "下载此版本", "v1.19.10", "当前使用", "切换并验证", filepath.Base(activeBin), filepath.Base(alphaBin)} {
		if !screenContains(driver, want) {
			t.Errorf("Mihomo page missing %q", want)
		}
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		checkCleanExcludingLongTextField("Mihomo page")
	}
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}

	// Explicitly switch to Alpha channel and verify warning hint appears.
	clickControl(t, driver, "测试版 (Alpha)")
	if m.CoreChannel != mihomo.ChannelAlpha {
		t.Fatalf("expected channel alpha after click, got %q", m.CoreChannel)
	}
	if !screenContains(driver, "Prerelease-Alpha") {
		t.Fatal("Alpha channel hint did not appear after explicit selection")
	}
	checkCleanExcludingLongTextField("Mihomo Alpha")

	// Verify progress bar layout while downloading.
	m.App.DownloadingCore = true
	m.App.DownloadingChannel = mihomo.ChannelAlpha
	m.App.CoreDownloadProgress = mihomo.DownloadProgress{Downloaded: 4 << 20, Total: 12 << 20}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "取消下载") {
		t.Fatal("missing 取消下载 button during active download")
	}
	checkCleanExcludingLongTextField("Mihomo downloading")
}

func TestMihomoCoreOpsPageFieldsAndLayout(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	clickControl(t, driver, "内核设置")

	// Keep the ports/auth heading and save button in the same viewport.
	if err := driver.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 500}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"端口、监听与认证", "HTTP 端口", "SOCKS 端口", "Redir 端口", "TProxy 端口", "绑定地址", "代理认证凭据（authentication）"} {
		if !screenContains(driver, want) {
			t.Errorf("Mihomo ports/auth card missing %q", want)
		}
	}

	// Configure standalone ports, bind-address, and auth credentials, then save.
	m.CoreHTTPPort = "7891"
	m.CoreSocksPort = "7892"
	m.CoreRedirPort = "7893"
	m.CoreTProxyPort = "7894"
	m.CoreBindAddress = "*"
	m.CoreAuth = "alice:pass123"
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "保存内核设置")

	cfg := m.App.Store.Config().Core
	if cfg.HTTPPort != 7891 || cfg.SocksPort != 7892 || cfg.RedirPort != 7893 || cfg.TProxyPort != 7894 || cfg.BindAddress != "*" {
		t.Fatalf("saved core ports/bind-address mismatch: %+v", cfg)
	}
	if len(cfg.Authentication) != 1 || cfg.Authentication[0] != "alice:pass123" {
		t.Fatalf("saved authentication mismatch: %+v", cfg.Authentication)
	}

	// Scroll further into Core Ops card, toggle AutoRestart, and save GC/retry settings.
	if err := driver.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 500}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"内核运维", "崩溃自动重启", "立即回收内存", "保存运维设置"} {
		if !screenContains(driver, want) {
			t.Errorf("Mihomo ops card missing %q", want)
		}
	}
	clickControl(t, driver, "崩溃自动重启")
	if !m.App.Store.Config().Core.AutoRestart {
		t.Fatal("崩溃自动重启 switch did not persist true")
	}
	m.CoreAutoGCMinutes = "20"
	m.CoreAutoRestartMax = "4"
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "保存运维设置")
	cfg = m.App.Store.Config().Core
	if cfg.AutoGCMinutes != 20 || cfg.AutoRestartMax != 4 {
		t.Fatalf("saved ops settings mismatch: gc=%d max=%d", cfg.AutoGCMinutes, cfg.AutoRestartMax)
	}

	// Verify clean layout at both 1080x700 and 860x560.
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Mihomo ops scrolled layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
}

func TestConnectionsSpeedAndHeaderSorting(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	now := time.Now()

	// Seed two samples 1s apart to produce real per-connection speeds.
	m.App.UpdateConnectionsAt(mihomo.ConnectionsSnapshot{
		Connections: []mihomo.Connection{
			{ID: "a", Metadata: mihomo.ConnectionMetadata{Host: "zeta.example", DestinationPort: "443"}, Download: 1000, Upload: 100, Start: now.Add(-60 * time.Second), Chains: []string{"HK"}, Rule: "MATCH"},
			{ID: "b", Metadata: mihomo.ConnectionMetadata{Host: "alpha.example", DestinationPort: "443"}, Download: 5000, Upload: 900, Start: now.Add(-10 * time.Second), Chains: []string{"JP"}, Rule: "MATCH"},
			{ID: "c", Metadata: mihomo.ConnectionMetadata{Host: "mid.example", DestinationPort: "443"}, Download: 2000, Upload: 3000, Start: now.Add(-30 * time.Second), Chains: []string{"SG"}, Rule: "MATCH"},
		},
	}, now.Add(-1*time.Second))
	m.App.UpdateConnectionsAt(mihomo.ConnectionsSnapshot{
		Connections: []mihomo.Connection{
			{ID: "a", Metadata: mihomo.ConnectionMetadata{Host: "zeta.example", DestinationPort: "443"}, Download: 1000 + 20480, Upload: 100, Start: now.Add(-60 * time.Second), Chains: []string{"HK"}, Rule: "MATCH"},
			{ID: "b", Metadata: mihomo.ConnectionMetadata{Host: "alpha.example", DestinationPort: "443"}, Download: 5000 + 1024, Upload: 900, Start: now.Add(-10 * time.Second), Chains: []string{"JP"}, Rule: "MATCH"},
			{ID: "c", Metadata: mihomo.ConnectionMetadata{Host: "mid.example", DestinationPort: "443"}, Download: 2000 + 4096, Upload: 3000 + 2048, Start: now.Add(-30 * time.Second), Chains: []string{"SG"}, Rule: "MATCH"},
		},
	}, now)

	clickControl(t, driver, "连接")
	if !screenContains(driver, "速率") || !screenContains(driver, "20.0 KB/s") {
		t.Fatal("Connections table did not render per-connection speed column")
	}

	// Sort by 主机 (ascending -> alpha.example first, then click again -> descending zeta.example first).
	clickControl(t, driver, "主机")
	if got := m.ConnRows.Cell(0, 0); got != "alpha.example:443" {
		t.Fatalf("sort by 主机 asc: first row = %q, want alpha.example:443", got)
	}
	clickControl(t, driver, "主机")
	if got := m.ConnRows.Cell(0, 0); got != "zeta.example:443" {
		t.Fatalf("sort by 主机 desc: first row = %q, want zeta.example:443", got)
	}

	// Sort by 速率 (asc -> alpha 1KB/s; desc -> zeta 20KB/s).
	clickControl(t, driver, "速率")
	if got := m.ConnRows.Cell(0, 0); got != "alpha.example:443" {
		t.Fatalf("sort by 速率 asc: first row = %q, want alpha.example:443", got)
	}
	clickControl(t, driver, "速率")
	if got := m.ConnRows.Cell(0, 0); got != "zeta.example:443" {
		t.Fatalf("sort by 速率 desc: first row = %q, want zeta.example:443", got)
	}

	// Sort by 上传 (asc -> zeta 100B; desc -> mid 5048B).
	clickControl(t, driver, "上传")
	if got := m.ConnRows.Cell(0, 0); got != "zeta.example:443" {
		t.Fatalf("sort by 上传 asc: first row = %q, want zeta.example:443", got)
	}
	clickControl(t, driver, "上传")
	if got := m.ConnRows.Cell(0, 0); got != "mid.example:443" {
		t.Fatalf("sort by 上传 desc: first row = %q, want mid.example:443", got)
	}

	// Sort by 时长 (asc -> shortest duration = alpha 10s; desc -> longest = zeta 60s).
	clickControl(t, driver, "时长")
	if got := m.ConnRows.Cell(0, 0); got != "alpha.example:443" {
		t.Fatalf("sort by 时长 asc: first row = %q, want alpha.example:443", got)
	}
	clickControl(t, driver, "时长")
	if got := m.ConnRows.Cell(0, 0); got != "zeta.example:443" {
		t.Fatalf("sort by 时长 desc: first row = %q, want zeta.example:443", got)
	}

	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Connections layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
}

func TestSysProxyPACModeUIAndLayout(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	clickControl(t, driver, "系统代理")
	if m.SysProxyMode != config.SysProxyModeManual {
		t.Fatalf("default SysProxyMode = %q, want manual", m.SysProxyMode)
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("SysProxy manual layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}

	clickControl(t, driver, "PAC 脚本")
	if m.App.Store.Config().SysProxy.Mode != config.SysProxyModePAC {
		t.Fatalf("SysProxy mode did not persist PAC: %q", m.App.Store.Config().SysProxy.Mode)
	}
	for _, want := range []string{"PAC 端口", "自定义 PAC 脚本（可选）"} {
		if !screenContains(driver, want) {
			t.Errorf("SysProxy PAC page missing %q", want)
		}
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("SysProxy PAC layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
}

func TestPhase41ThemeSystemBackdropStartMinimizedAndBilingual(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	stopWatch := app.WatchSystemAppearance(func() {
		m.SyncSystemAppearance()
		_ = driver.Paint()
	})
	defer stopWatch()

	// 1. Default ThemeSystem follows OS appearance transitions and leaves native chrome to the OS.
	driver.SetSystemAppearance(app.AppearanceLight)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.EffectiveDark() {
		t.Fatal("ThemeSystem should resolve to light when system appearance is light")
	}
	if got := driver.NativeAppearance(); got != app.AppearanceUnknown {
		t.Fatalf("ThemeSystem NativeAppearance = %v, want AppearanceUnknown", got)
	}

	driver.SetSystemAppearance(app.AppearanceDark)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !m.EffectiveDark() {
		t.Fatal("ThemeSystem should resolve to dark when system appearance is dark")
	}

	// Explicit theme override pins native appearance; returning to ThemeSystem releases it.
	clickControl(t, driver, "应用设置")
	clickControl(t, driver, "浅色")
	if got := driver.NativeAppearance(); got != app.AppearanceLight {
		t.Fatalf("ThemeLight NativeAppearance = %v, want AppearanceLight", got)
	}
	clickControl(t, driver, "深色")
	if got := driver.NativeAppearance(); got != app.AppearanceDark {
		t.Fatalf("ThemeDark NativeAppearance = %v, want AppearanceDark", got)
	}
	clickControl(t, driver, "跟随系统")
	if got := driver.NativeAppearance(); got != app.AppearanceUnknown {
		t.Fatalf("ThemeSystem NativeAppearance = %v, want AppearanceUnknown", got)
	}

	// 2. Settings page: Windows 11 Backdrop (Mica / Acrylic), translucency callback, and StartMinimized.
	clickControl(t, driver, "Mica")
	if m.App.Store.Config().Backdrop != config.BackdropMica {
		t.Fatalf("Backdrop = %q, want mica", m.App.Store.Config().Backdrop)
	}
	if style := m.WindowBackdropStyle(); style.Kind != app.BackdropMica || !style.Dark {
		t.Fatalf("WindowBackdropStyle = %+v, want Mica+Dark", style)
	}
	m.SetBackdropActive(true)
	if m.Theme.Background.Alpha >= 0.99 {
		t.Fatalf("expected translucent Background when Mica is active, got alpha=%v", m.Theme.Background.Alpha)
	}
	clickControl(t, driver, "Acrylic")
	if m.App.Store.Config().Backdrop != config.BackdropAcrylic {
		t.Fatalf("Backdrop = %q, want acrylic", m.App.Store.Config().Backdrop)
	}
	m.SetBackdropActive(false)
	if m.Theme.Background.Alpha < 0.99 {
		t.Fatalf("expected opaque fallback Background when backdrop is inactive, got alpha=%v", m.Theme.Background.Alpha)
	}

	// Scroll slightly to toggle StartMinimized.
	clickControl(t, driver, "静默启动到托盘")
	if !m.App.Store.Config().StartMinimized {
		t.Fatal("StartMinimized should persist true after clicking switch")
	}

	// 3. Bilingual switching: manual English, manual Chinese, and system-language follow.
	clickControl(t, driver, "English")
	if m.App.Store.Config().Language != config.LangEN {
		t.Fatalf("Language = %q, want en", m.App.Store.Config().Language)
	}
	for _, want := range []string{"Settings", "Appearance & Language", "Global Shortcuts", "Proxies", "System Proxy"} {
		if !screenContains(driver, want) {
			t.Errorf("English UI missing %q", want)
		}
	}
	// Layout must be clean in English at desktop and compact sizes.
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("English Settings layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}

	// Follow system language: switch OS preferred language to en-US vs zh-CN.
	m.SystemLanguages = func() []string { return []string{"en-US"} }
	clickControl(t, driver, "Auto")
	if m.App.Store.Config().Language != config.LangSystem {
		t.Fatalf("Language = %q, want system", m.App.Store.Config().Language)
	}
	if m.Lang() != config.LangEN || !screenContains(driver, "Settings") {
		t.Fatalf("Follow System with en-US should resolve to English, got %q", m.Lang())
	}

	m.SystemLanguages = func() []string { return []string{"zh-CN"} }
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.Lang() != config.LangZH || !screenContains(driver, "应用设置") {
		t.Fatalf("Follow System with zh-CN should resolve to Chinese, got %q", m.Lang())
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Chinese Settings layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
}

func TestPhase41GlobalShortcutsUIAndConflicts(t *testing.T) {
	driver, m, _ := newTestDriver(t)
	var windowToggled int
	m.App.SetWindowToggleHandler(func() {
		windowToggled++
	})

	clickControl(t, driver, "应用设置")
	if err := driver.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 220}); err != nil {
		t.Fatal(err)
	}

	// Fill recommended shortcuts and save.
	clickControl(t, driver, "填入推荐")
	clickControl(t, driver, "保存快捷键")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}

	saved := m.App.Store.Config().Shortcuts
	if saved.ToggleSysProxy != "Ctrl+Alt+P" || saved.CycleMode != "Ctrl+Alt+M" || saved.ToggleWindow != "Ctrl+Alt+S" {
		t.Fatalf("unexpected saved shortcuts: %+v", saved)
	}

	// Fire each global shortcut via Driver.PressGlobalShortcut and verify real app effects.
	handled, err := driver.PressGlobalShortcut(app.GlobalShortcut{Modifiers: gfx.ModifierControl | gfx.ModifierAlt, Key: "p"})
	if err != nil || !handled {
		t.Fatalf("PressGlobalShortcut Ctrl+Alt+P handled=%v err=%v", handled, err)
	}
	m.OnWake()
	if !m.App.Store.Config().SysProxy.Enabled {
		t.Fatal("Ctrl+Alt+P should toggle system proxy preference on")
	}

	handled, err = driver.PressGlobalShortcut(app.GlobalShortcut{Modifiers: gfx.ModifierControl | gfx.ModifierAlt, Key: "m"})
	if err != nil || !handled {
		t.Fatalf("PressGlobalShortcut Ctrl+Alt+M handled=%v err=%v", handled, err)
	}
	m.OnWake()
	if got := m.App.Store.Config().Core.Mode; got != "global" {
		t.Fatalf("Ctrl+Alt+M should cycle mode from rule to global, got %q", got)
	}

	handled, err = driver.PressGlobalShortcut(app.GlobalShortcut{Modifiers: gfx.ModifierControl | gfx.ModifierAlt, Key: "s"})
	if err != nil || !handled {
		t.Fatalf("PressGlobalShortcut Ctrl+Alt+S handled=%v err=%v", handled, err)
	}
	if windowToggled != 1 {
		t.Fatalf("Ctrl+Alt+S should invoke window toggle handler once, got %d", windowToggled)
	}

	// Simulate an internal duplicate conflict and verify conflict badge + clean layout.
	m.ShortcutCycleMode = "Ctrl+Alt+P"
	clickControl(t, driver, "保存快捷键")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "注册冲突") {
		t.Fatal("expected duplicate shortcut conflict badge to be visible in Settings")
	}
	// Clear transient shortcut toasts before verifying the scrollable Settings card layout.
	m.Toaster = ui.Toaster{}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Settings shortcuts conflict layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
}

func TestParseVivaAppMetadata(t *testing.T) {
	ver, id := parseVivaAppMetadata(embeddedVivaTOML)
	if ver == "" || id != "dev.shine.mihomo" {
		t.Fatalf("parseVivaAppMetadata = (%q, %q), want non-empty version and dev.shine.mihomo", ver, id)
	}
	if appupdate.CurrentVersion() != ver || appupdate.AppID() != id {
		t.Fatalf("runtime metadata (%q, %q) != viva.toml (%q, %q)", appupdate.CurrentVersion(), appupdate.AppID(), ver, id)
	}
}

func TestPhase42AppUpdateUIRejectionAndVerifiedInstallFlow(t *testing.T) {
	driver, m, _ := newTestDriver(t)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, roguePriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, err := zw.Create("shine.exe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("MZ-shine-0.2.0-portable"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	goodZip := zipBuf.Bytes()
	corruptZip := append([]byte(nil), goodZip...)
	corruptZip[len(corruptZip)-1] ^= 0xFF
	goodSum := sha256.Sum256(goodZip)

	var feedBytes []byte
	var sigText string
	var serveZip []byte

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write(feedBytes)
		case "/latest.json.sig":
			_, _ = w.Write([]byte(sigText))
		case "/shine-0.2.0-windows-amd64.zip":
			_, _ = w.Write(serveZip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	feed := update.Feed{
		Schema:  update.SchemaVersion,
		App:     "dev.shine.mihomo",
		Channel: "stable",
		Latest: update.Release{
			Version: "0.2.0",
			Date:    time.Now().UTC(),
			Assets: []update.Asset{
				{
					OS:     "windows",
					Arch:   "amd64",
					Format: update.FormatZIP,
					URL:    srv.URL + "/shine-0.2.0-windows-amd64.zip",
					Size:   int64(len(goodZip)),
					SHA256: hex.EncodeToString(goodSum[:]),
				},
			},
		},
	}
	feedBytes, err = json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}

	var installedPayloadOK atomic.Bool
	var quitCalled atomic.Bool
	svc, err := appupdate.NewService(appupdate.Config{
		FeedURL:        srv.URL + "/latest.json",
		PublicKeys:     []ed25519.PublicKey{pub},
		AppID:          "dev.shine.mihomo",
		Channel:        "stable",
		CurrentVersion: "0.1.0",
		InstallKind:    appupdate.InstallKindPortable,
		GOOS:           "windows",
		GOARCH:         "amd64",
		HTTP:           srv.Client(),
		InstallFunc: func(opts update.InstallOptions, quit func()) error {
			if data, err := os.ReadFile(filepath.Join(opts.Payload, "shine.exe")); err == nil && string(data) == "MZ-shine-0.2.0-portable" {
				installedPayloadOK.Store(true)
			}
			quit()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	m.App.SetAppUpdateService(svc, appupdate.InstallKindPortable, "0.1.0", srv.URL+"/latest.json")
	m.App.SetAppQuitHandler(func() { quitCalled.Store(true) })

	waitFor := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			m.OnWake()
			if err := driver.Paint(); err != nil {
				t.Fatal(err)
			}
			if cond() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("timed out waiting for app update state")
	}

	clickControl(t, driver, "应用设置")
	// Scroll until the App Update card is in view.
	for range 12 {
		found := false
		for _, h := range driver.Snapshot().Hits {
			if h.Label == "检查更新" && !h.IsLabel {
				found = true
				break
			}
		}
		if found {
			break
		}
		if err := driver.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 220}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Rogue signature must be rejected and surfaced clearly in UI.
	sigText, _ = update.Sign(feedBytes, roguePriv)
	clickControl(t, driver, "检查更新")
	waitFor(func() bool { return !m.App.AppUpdate.Checking && m.App.AppUpdate.LastError != "" })
	if !screenContains(driver, "Ed25519 签名验证失败") {
		t.Fatalf("expected signature failure message on screen, got LastError=%q", m.App.AppUpdate.LastError)
	}

	// 2. Valid signature discovers v0.2.0, but corrupted archive SHA-256 is rejected and discarded.
	sigText, _ = update.Sign(feedBytes, priv)
	serveZip = corruptZip
	clickControl(t, driver, "检查更新")
	waitFor(func() bool { return !m.App.AppUpdate.Checking && m.App.AppUpdate.Available != nil })
	if !screenContains(driver, "发现新版本 v0.2.0") {
		t.Fatal("expected discovered update v0.2.0 on screen")
	}
	clickControl(t, driver, "下载更新")
	waitFor(func() bool { return !m.App.AppUpdate.Downloading && m.App.AppUpdate.LastError != "" })
	if !screenContains(driver, "SHA-256 校验失败") || m.App.AppUpdate.Available.DownloadPath != "" {
		t.Fatalf("expected SHA-256 failure and no ready download, got err=%q path=%q", m.App.AppUpdate.LastError, m.App.AppUpdate.Available.DownloadPath)
	}

	// 3. Valid archive passes verification and installs via portable Payload flow + quit callback.
	serveZip = goodZip
	clickControl(t, driver, "下载更新")
	waitFor(func() bool { return !m.App.AppUpdate.Downloading && m.App.AppUpdate.Available.DownloadPath != "" })
	m.Toaster = ui.Toaster{}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("App Update card layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}

	clickControl(t, driver, "安装并重启")
	waitFor(func() bool { return quitCalled.Load() && installedPayloadOK.Load() })
}

func TestPhase44WebDAVBackupRestoreAndBadBackupProtection(t *testing.T) {
	// In-memory RFC 4918 WebDAV TLS test server.
	var mu sync.Mutex
	dirs := map[string]bool{"/dav": true}
	files := map[string][]byte{}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("user1:davpass"))

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		clean := strings.TrimRight(r.URL.Path, "/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "MKCOL":
			if dirs[clean] {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			dirs[clean] = true
			w.WriteHeader(http.StatusCreated)
		case "PROPFIND":
			if !dirs[clean] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
			fmt.Fprintf(&b, `<D:response><D:href>%s/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, clean)
			if r.Header.Get("Depth") != "0" {
				for p, data := range files {
					if strings.HasPrefix(p, clean+"/") {
						fmt.Fprintf(&b, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:getcontentlength>%d</D:getcontentlength><D:getlastmodified>%s</D:getlastmodified><D:resourcetype/></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`,
							p, len(data), time.Now().UTC().Format(http.TimeFormat))
					}
				}
			}
			b.WriteString(`</D:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(b.String()))
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			files[clean] = data
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, ok := files[clean]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(files, clean)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	scrollUntil := func(t *testing.T, d *app.Driver, name string) {
		t.Helper()
		for range 16 {
			for _, h := range d.Snapshot().Hits {
				if h.Label == name && !h.IsLabel {
					return
				}
			}
			if err := d.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 220}); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatalf("could not scroll to control %q", name)
	}
	waitUntil := func(t *testing.T, d *app.Driver, m *shineui.Model, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			m.OnWake()
			if err := d.Paint(); err != nil {
				t.Fatal(err)
			}
			if cond() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("timed out waiting for WebDAV operation")
	}

	// 1. Instance A creates a profile + override + custom accent/shortcut and backs up via UI.
	driverA, modelA, _ := newTestDriver(t)
	modelA.App.SetWebDAVHTTPClient(srv.Client())
	if _, err := modelA.App.Store.CreateLocalProfile("OfficeSub", []byte("proxies:\n  - {name: SG-01, type: ss, server: 2.2.2.2, port: 443, cipher: aes-128-gcm, password: p}\nrules:\n  - MATCH,DIRECT\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := modelA.App.Store.CreateOverride("MyOv", []byte("log-level: warning\n"), true); err != nil {
		t.Fatal(err)
	}
	if err := modelA.App.Store.Update(func(c *config.AppConfig) {
		c.AccentHex = 0x10B981
		c.Shortcuts.ToggleWindow = "Ctrl+Alt+S"
		c.Core.Secret = "do-not-leak-by-default"
	}); err != nil {
		t.Fatal(err)
	}
	modelA.App.Cfg = modelA.App.Store.Config()
	modelA.WebDAVURL = srv.URL + "/dav"
	modelA.WebDAVDir = "shine"
	modelA.WebDAVUsername = "user1"
	modelA.WebDAVPassword = "davpass"

	clickControl(t, driverA, "应用设置")
	scrollUntil(t, driverA, "立即备份")
	clickControl(t, driverA, "立即备份")
	waitUntil(t, driverA, modelA, func() bool {
		return !modelA.App.WebDAV.Busy && len(modelA.App.WebDAV.Backups) == 1
	})
	goodBackupName := modelA.App.WebDAV.Backups[0].Name

	// Plant a corrupted backup archive alongside the valid backup on WebDAV.
	mu.Lock()
	files["/dav/shine/shine-backup-corrupt.zip"] = []byte("not-a-valid-zip-archive")
	mu.Unlock()

	// 2. Fresh Instance B has its own local profile & binary path; bad backup must NOT overwrite it.
	driverB, modelB, _ := newTestDriver(t)
	modelB.App.SetWebDAVHTTPClient(srv.Client())
	if _, err := modelB.App.Store.CreateLocalProfile("KeepMe", []byte("rules:\n  - MATCH,DIRECT\n")); err != nil {
		t.Fatal(err)
	}
	if err := modelB.App.Store.Update(func(c *config.AppConfig) {
		c.Core.BinaryPath = `C:\local-b\mihomo.exe`
		c.WebDAV = config.WebDAVConfig{
			URL:      srv.URL + "/dav",
			Dir:      "shine",
			Username: "user1",
			Password: "davpass",
		}
	}); err != nil {
		t.Fatal(err)
	}
	modelB.App.Cfg = modelB.App.Store.Config()
	modelB.WebDAVURL = srv.URL + "/dav"
	modelB.WebDAVDir = "shine"
	modelB.WebDAVUsername = "user1"
	modelB.WebDAVPassword = "davpass"

	clickControl(t, driverB, "应用设置")
	scrollUntil(t, driverB, "测试连接")
	clickControl(t, driverB, "测试连接")
	waitUntil(t, driverB, modelB, func() bool {
		return !modelB.App.WebDAV.Busy && len(modelB.App.WebDAV.Backups) == 2
	})

	// Attempt restoring the corrupted backup via confirmation modal.
	modelB.WebDAVRestoreTarget = "shine-backup-corrupt.zip"
	modelB.WebDAVRestoreModal = true
	if err := driverB.Paint(); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driverB, "确认恢复")
	waitUntil(t, driverB, modelB, func() bool {
		return !modelB.App.WebDAV.Busy && modelB.App.WebDAV.LastError != ""
	})
	if got := modelB.App.Store.Config().Profiles; len(got) != 1 || got[0].Name != "KeepMe" {
		t.Fatalf("corrupted backup altered existing profiles: %+v", got)
	}

	// Now restore the valid backup via confirmation modal and verify live sync + local preservation.
	modelB.WebDAVRestoreTarget = goodBackupName
	modelB.WebDAVRestoreModal = true
	if err := driverB.Paint(); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driverB, "确认恢复")
	waitUntil(t, driverB, modelB, func() bool {
		return !modelB.App.WebDAV.Busy && modelB.App.WebDAV.RestoreSeq == 1
	})
	restored := modelB.App.Store.Config()
	if len(restored.Profiles) != 1 || restored.Profiles[0].Name != "OfficeSub" {
		t.Fatalf("expected restored OfficeSub profile, got %+v", restored.Profiles)
	}
	if len(restored.Overrides) != 1 || restored.Overrides[0].Name != "MyOv" {
		t.Fatalf("expected restored MyOv override, got %+v", restored.Overrides)
	}
	if restored.AccentHex != 0x10B981 || modelB.ShortcutToggleWin != "Ctrl+Alt+S" {
		t.Fatalf("restored UI/shortcut drafts did not sync: accent=%#x shortcut=%q", restored.AccentHex, modelB.ShortcutToggleWin)
	}
	if restored.Core.BinaryPath != `C:\local-b\mihomo.exe` || restored.WebDAV.Password != "davpass" {
		t.Fatalf("machine-local binary_path or webdav password lost on restore: bin=%q pwd=%q", restored.Core.BinaryPath, restored.WebDAV.Password)
	}
	if restored.Core.Secret != "" {
		t.Fatalf("core.secret should have been scrubbed by default when IncludeSecrets=false, got %q", restored.Core.Secret)
	}

	// Verify WebDAV card layout is clean at desktop and compact widths.
	modelB.Toaster = ui.Toaster{}
	if err := driverB.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driverB.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driverB.Snapshot()); len(problems) != 0 {
			t.Errorf("WebDAV card layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
}

func TestRulesAndConnectionsTablesScrollWithManyRows(t *testing.T) {
	driver, m, _ := newTestDriver(t)

	rules := make([]mihomo.Rule, 300)
	for i := range rules {
		rules[i] = mihomo.Rule{
			Type:    "DOMAIN-SUFFIX",
			Payload: fmt.Sprintf("rule-%03d.example.com", i),
			Proxy:   "PROXY",
		}
	}
	m.App.Rules = rules

	clickControl(t, driver, "分流规则")
	if !screenContains(driver, "rule-000.example.com") {
		t.Fatal("first rule not rendered on Rules page")
	}
	if screenContains(driver, "rule-299.example.com") {
		t.Fatal("last rule should not be visible before scrolling")
	}
	if m.RuleTable.Scroll.Viewport <= 0 || m.RuleTable.Scroll.Viewport >= 700 {
		t.Fatalf("rules table viewport = %v, expected bounded height within window", m.RuleTable.Scroll.Viewport)
	}
	if m.RuleTable.Scroll.Max() <= 0 {
		t.Fatalf("rules table Max scroll = %v, want > 0 for 300 rules", m.RuleTable.Scroll.Max())
	}

	// Hovering over the table reveals the draggable vertical scrollbar.
	var firstRowBounds gfx.Rect
	for _, lbl := range driver.Snapshot().Labels {
		if lbl.Value == "rule-000.example.com" {
			firstRowBounds = lbl.Bounds
			break
		}
	}
	if firstRowBounds.Width <= 0 {
		t.Fatal("could not locate first rule row bounds")
	}
	tableX := firstRowBounds.X + firstRowBounds.Width/2
	tableY := firstRowBounds.Y + firstRowBounds.Height/2
	if err := driver.Move(tableX, tableY); err != nil {
		t.Fatal(err)
	}
	bar := controlHit(t, driver, "分流规则滚动条")
	if bar.Bounds.Height <= 0 || bar.Bounds.Width <= 0 {
		t.Fatalf("invalid rules scrollbar bounds: %+v", bar.Bounds)
	}

	// Mouse wheel scrolls down all the way to the last rule.
	if err := driver.Scroll(gfx.ScrollEvent{X: tableX, Y: tableY, DeltaY: 200, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if m.RuleTable.Scroll.Offset <= 0 {
		t.Fatal("mouse wheel did not scroll rules table")
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: tableX, Y: tableY, DeltaY: 50000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "rule-299.example.com") {
		t.Fatalf("scrolling to bottom did not reveal last rule (offset=%v max=%v)", m.RuleTable.Scroll.Offset, m.RuleTable.Scroll.Max())
	}

	// Dragging the scrollbar thumb moves back up.
	bar = controlHit(t, driver, "分流规则滚动条")
	barX := bar.Bounds.X + bar.Bounds.Width/2
	dragStartY := bar.Bounds.Y + bar.Bounds.Height - 4
	if err := driver.Press(barX, dragStartY, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	beforeDrag := m.RuleTable.Scroll.Offset
	if err := driver.Move(barX, bar.Bounds.Y+10); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(barX, bar.Bounds.Y+10, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if m.RuleTable.Scroll.Offset >= beforeDrag {
		t.Fatalf("dragging scrollbar thumb upward did not decrease offset: before=%v after=%v", beforeDrag, m.RuleTable.Scroll.Offset)
	}

	// Keyboard navigation (End / Home) scrolls to the last / first rule.
	if err := driver.Click(tableX, tableY); err != nil {
		t.Fatal(err)
	}
	if err := driver.Key(gfx.KeyEnd, 0); err != nil {
		t.Fatal(err)
	}
	if m.RuleTable.Selected() != len(rules)-1 || !screenContains(driver, "rule-299.example.com") {
		t.Fatalf("KeyEnd did not jump to last rule: selected=%d offset=%v", m.RuleTable.Selected(), m.RuleTable.Scroll.Offset)
	}
	if err := driver.Key(gfx.KeyHome, 0); err != nil {
		t.Fatal(err)
	}
	if m.RuleTable.Selected() != 0 || !screenContains(driver, "rule-000.example.com") {
		t.Fatalf("KeyHome did not jump back to first rule: selected=%d offset=%v", m.RuleTable.Selected(), m.RuleTable.Scroll.Offset)
	}

	// Filtering clamps scroll offset and shows matching rows cleanly.
	m.RuleSearch = "rule-299"
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.RuleTable.Scroll.Offset != 0 || !screenContains(driver, "rule-299.example.com") {
		t.Fatalf("filtered rule not visible at offset %v", m.RuleTable.Scroll.Offset)
	}
	m.RuleSearch = ""
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}

	// Verify clean layout at desktop and compact window sizes.
	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Rules page layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}

	// Connections table also scrolls properly when there are hundreds of connections.
	conns := make([]mihomo.Connection, 200)
	now := time.Now()
	for i := range conns {
		conns[i] = mihomo.Connection{
			ID:       fmt.Sprintf("conn-%03d", i),
			Metadata: mihomo.ConnectionMetadata{Network: "tcp", Type: "HTTP", Host: fmt.Sprintf("conn-%03d.example.com", i), DestinationPort: "443"},
			Start:    now.Add(-time.Duration(i) * time.Second),
			Chains:   []string{"HK-01", "PROXY"},
			Rule:     "DOMAIN-SUFFIX",
		}
	}
	m.App.ActiveConns = conns
	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "连接")
	if m.ConnTable.Scroll.Max() <= 0 {
		t.Fatalf("connections table Max scroll = %v, want > 0 for 200 connections", m.ConnTable.Scroll.Max())
	}
	var firstConnBounds gfx.Rect
	for _, lbl := range driver.Snapshot().Labels {
		if strings.Contains(lbl.Value, "conn-000.example.com") {
			firstConnBounds = lbl.Bounds
			break
		}
	}
	if firstConnBounds.Width <= 0 {
		t.Fatal("could not locate first connection row bounds")
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: firstConnBounds.X + 20, Y: firstConnBounds.Y + 4, DeltaY: 50000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "conn-199.example.com") {
		t.Fatalf("scrolling connections table to bottom did not reveal last connection (offset=%v max=%v)", m.ConnTable.Scroll.Offset, m.ConnTable.Scroll.Max())
	}
}

func TestLogsAndProxiesPagesScrollWithManyEntries(t *testing.T) {
	driver, m, _ := newTestDriver(t)

	// 1. Logs page with 300 entries: follows the end, shows draggable scrollbar, scrolls up with wheel & thumb.
	logs := make([]mihomo.LogEntry, 300)
	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for i := range logs {
		logs[i] = mihomo.LogEntry{
			Time:    baseTime.Add(time.Duration(i) * time.Second),
			Type:    "info",
			Payload: fmt.Sprintf("log-entry-%03d test payload", i),
		}
	}
	m.App.Logs = logs

	clickControl(t, driver, "日志")
	for frames := 0; driver.Transitioning() && frames < 10; frames++ {
		if err := driver.Advance(16 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "log-entry-299") || !m.LogList.AtEnd() {
		first, last := m.LogList.Visible()
		t.Fatalf("logs list did not follow end: visible=[%d,%d] atEnd=%v", first, last, m.LogList.AtEnd())
	}

	var logRowBounds gfx.Rect
	for _, lbl := range driver.Snapshot().Labels {
		if strings.Contains(lbl.Value, "log-entry-299") {
			logRowBounds = lbl.Bounds
			break
		}
	}
	if logRowBounds.Width <= 0 {
		t.Fatal("could not locate last log row bounds")
	}
	logX := logRowBounds.X + logRowBounds.Width/2
	logY := logRowBounds.Y + logRowBounds.Height/2
	if err := driver.Move(logX, logY); err != nil {
		t.Fatal(err)
	}
	logBar := controlHit(t, driver, "日志列表滚动条")
	if logBar.Bounds.Height <= 0 || logBar.Bounds.Width <= 0 {
		t.Fatalf("invalid logs scrollbar bounds: %+v", logBar.Bounds)
	}

	// Scroll all the way up with mouse wheel to inspect oldest logs.
	if err := driver.Scroll(gfx.ScrollEvent{X: logX, Y: logY, DeltaY: -50000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "log-entry-000") {
		first, last := m.LogList.Visible()
		t.Fatalf("scrolling logs up did not reveal oldest log: visible=[%d,%d]", first, last)
	}

	// Appending a new log while scrolled up must not yank the user back to the bottom.
	m.App.Logs = append(m.App.Logs, mihomo.LogEntry{
		Time:    baseTime.Add(301 * time.Second),
		Type:    "info",
		Payload: "log-entry-300 newest",
	})
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "log-entry-000") {
		t.Fatal("appending a log yanked scrolled-up log view away from top")
	}

	// Dragging the logs scrollbar thumb downward moves away from the top.
	logBar = controlHit(t, driver, "日志列表滚动条")
	logBarX := logBar.Bounds.X + logBar.Bounds.Width/2
	if err := driver.Press(logBarX, logBar.Bounds.Y+4, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(logBarX, logBar.Bounds.Y+logBar.Bounds.Height-10); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(logBarX, logBar.Bounds.Y+logBar.Bounds.Height-10, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if screenContains(driver, "log-entry-000") {
		t.Fatal("dragging logs scrollbar thumb downward did not scroll away from first log")
	}

	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Logs page layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}

	// 2. Proxies page with 60 nodes: wheel scroll, draggable scrollbar, and locate scroll.
	members := make([]mihomo.Proxy, 60)
	allNames := make([]string, 60)
	for i := range members {
		name := fmt.Sprintf("Node-%03d", i)
		allNames[i] = name
		p := mihomo.Proxy{
			Name:    name,
			Type:    "VLESS",
			UDP:     true,
			Alive:   true,
			History: []mihomo.DelayHistory{{Delay: 30 + i}},
		}
		members[i] = p
		m.App.Proxies[name] = p
	}
	m.App.ProxyGroups = []state.ProxyGroupView{
		{
			Name:    "PROXY",
			Type:    "Selector",
			Now:     "Node-055",
			Members: members,
		},
	}

	if err := driver.Resize(1080, 700); err != nil {
		t.Fatal(err)
	}
	clickControl(t, driver, "代理组")
	if !screenContains(driver, "Node-000") {
		t.Fatal("first proxy node not visible at top of Proxies page")
	}
	if screenContains(driver, "Node-059") {
		t.Fatal("last proxy node should not be visible before scrolling")
	}

	firstNode := controlHit(t, driver, "PROXY Node-000")
	px := firstNode.Bounds.X + firstNode.Bounds.Width/2
	py := firstNode.Bounds.Y + firstNode.Bounds.Height/2
	if err := driver.Move(px, py); err != nil {
		t.Fatal(err)
	}
	proxyBar := controlHit(t, driver, "代理组滚动条")
	if proxyBar.Bounds.Height <= 0 || proxyBar.Bounds.Width <= 0 {
		t.Fatalf("invalid proxies scrollbar bounds: %+v", proxyBar.Bounds)
	}

	// Mouse wheel scrolls down to reveal the last proxy node.
	if err := driver.Scroll(gfx.ScrollEvent{X: px, Y: py, DeltaY: 50000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "Node-059") {
		t.Fatal("mouse wheel did not scroll proxies page to last node")
	}

	// Dragging the scrollbar thumb upward scrolls back toward the top.
	proxyBar = controlHit(t, driver, "代理组滚动条")
	proxyBarX := proxyBar.Bounds.X + proxyBar.Bounds.Width/2
	if err := driver.Press(proxyBarX, proxyBar.Bounds.Y+proxyBar.Bounds.Height-4, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(proxyBarX, proxyBar.Bounds.Y+4); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(proxyBarX, proxyBar.Bounds.Y+4, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if !screenContains(driver, "Node-000") {
		t.Fatal("dragging proxies scrollbar thumb upward did not return to top")
	}

	// Clicking Locate jumps down to selected node Node-055.
	clickControl(t, driver, "定位 PROXY")
	if !screenContains(driver, "Node-055") {
		t.Fatal("clicking Locate did not scroll selected node Node-055 into view")
	}

	for _, size := range [][2]int{{1080, 700}, {860, 560}} {
		if err := driver.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		if problems := headless.CheckLayout(driver.Snapshot()); len(problems) != 0 {
			t.Errorf("Proxies page layout at %dx%d problems: %+v", size[0], size[1], problems)
		}
	}
}
