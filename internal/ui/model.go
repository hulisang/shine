package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/text/find"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/chart"
	"github.com/vivaui/viva/ui/codeeditor"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

// Model holds all UI-thread view state for the Shine desktop window.
type Model struct {
	App     *state.AppState
	Theme   gfx.Theme
	Page    config.PageID
	Toaster ui.Toaster

	// Sidebar traffic sparkline chart view & card drag state
	TrafficChart chart.AreaChartView
	SiderDrag    ui.DragState
	siderCardIDs map[gfx.ID]config.PageID

	// Proxies page state
	ProxySearch          string
	ProxySort            string // "Default", "Latency", "Name"
	ProxyHideUnavailable bool
	CollapsedGroups      map[string]bool
	ProxyLocateGroup     string
	ProxyLocateNode      string
	proxyScrollTarget    float32
	proxyScrollPending   bool

	// Profiles page state
	SubURL          string
	SubName         string
	EditModalOpen   bool
	EditProfileID   string
	EditProfileName string
	EditYAML        string
	EditDoc         *text.Editor
	EditCode        codeeditor.Editor
	EditFindOpen    bool
	EditFind        codeeditor.FindBar
	EditFindSession find.Session
	editFindFocus   gfx.ID
	editCodeDrag    bool
	fileDialogOpen  bool

	// Profile schedule edit modal state
	ScheduleModalOpen  bool
	ScheduleProfileID  string
	ScheduleName       string
	ScheduleMinutesStr string

	// Connections page state
	ConnTab          string // "Active" or "Closed"
	ConnSearch       string
	ConnTable        ui.TableState
	ConnRows         connTableSource
	ConnDetailOpen   bool
	ConnDetailTarget mihomo.Connection

	// Rules page state
	RuleSearch string
	RuleTable  ui.TableState
	RuleRows   ruleTableSource

	// Logs page state
	LogSearch string
	LogLevel  string // "All", "Info", "Warning", "Error", "Debug"
	LogList   ui.ListState

	// SysProxy page draft fields
	SysProxyHost   string
	SysProxyBypass string

	// Mihomo Core page draft fields
	CoreBinPath    string
	CoreController string
	CoreSecret     string
	CoreMixedPort  string
	CoreDelayURL   string

	// DNS page draft fields
	DNSControl           bool
	DNSEnable            bool
	DNSEnhancedMode      string
	DNSDefaultNameserver string
	DNSNameserver        string
	DNSFallback          string
	DNSFakeIPFilter      string
	DNSUseHosts          bool
	DNSHosts             string

	// Sniffer page draft fields
	SnifferControl     bool
	SnifferEnable      bool
	SnifferHTTP        bool
	SnifferTLS         bool
	SnifferQUIC        bool
	SnifferForceDomain string
	SnifferSkipDomain  string

	// TUN page draft fields
	TUNEnable      bool
	TUNStack       string
	TUNDevice      string
	TUNMTU         string
	TUNAutoRoute   bool
	TUNStrictRoute bool
	TUNDNSHijack   string
}

// NewModel builds an initialized Model synced with AppState.
func NewModel(appState *state.AppState) *Model {
	cfg := appState.Cfg
	m := &Model{
		App:             appState,
		Theme:           BuildTheme(cfg.Theme, cfg.AccentHex),
		Page:            config.PageProxies,
		siderCardIDs:    map[gfx.ID]config.PageID{},
		ProxySort:       "Default",
		CollapsedGroups: map[string]bool{},
		ConnTab:         "Active",
		LogLevel:        "All",
		SysProxyHost:    cfg.SysProxy.Host,
		SysProxyBypass:  strings.Join(cfg.SysProxy.Bypass, "\n"),
		CoreBinPath:     cfg.Core.BinaryPath,
		CoreController:  cfg.Core.ControllerAddr,
		CoreSecret:      cfg.Core.Secret,
		CoreMixedPort:   strconv.Itoa(cfg.Core.MixedPort),
		CoreDelayURL:    cfg.Core.DelayTestURL,
	}
	m.initProfileEditor()
	m.syncDNSDraft(cfg.DNS)
	m.syncSnifferDraft(cfg.Sniffer)
	m.syncTUNDraft(cfg.TUN)
	m.syncTrafficChart()
	return m
}

func (m *Model) syncDNSDraft(dns config.DNSSettings) {
	m.DNSControl = dns.Control
	m.DNSEnable = dns.Enable
	m.DNSEnhancedMode = dns.EnhancedMode
	if m.DNSEnhancedMode != "fake-ip" && m.DNSEnhancedMode != "redir-host" {
		m.DNSEnhancedMode = "fake-ip"
	}
	m.DNSDefaultNameserver = strings.Join(dns.DefaultNameserver, "\n")
	m.DNSNameserver = strings.Join(dns.Nameserver, "\n")
	m.DNSFallback = strings.Join(dns.Fallback, "\n")
	m.DNSFakeIPFilter = strings.Join(dns.FakeIPFilter, "\n")
	m.DNSUseHosts = dns.UseHosts
	m.DNSHosts = formatHostsMap(dns.Hosts)
}

func (m *Model) syncSnifferDraft(s config.SnifferSettings) {
	m.SnifferControl = s.Control
	m.SnifferEnable = s.Enable
	m.SnifferHTTP = s.HTTP
	m.SnifferTLS = s.TLS
	m.SnifferQUIC = s.QUIC
	m.SnifferForceDomain = strings.Join(s.ForceDomain, "\n")
	m.SnifferSkipDomain = strings.Join(s.SkipDomain, "\n")
}

func (m *Model) syncTUNDraft(t config.TUNSettings) {
	m.TUNEnable = t.Enable
	m.TUNStack = t.Stack
	if m.TUNStack != "system" && m.TUNStack != "gvisor" && m.TUNStack != "mixed" {
		m.TUNStack = "mixed"
	}
	m.TUNDevice = t.Device
	if m.TUNDevice == "" {
		m.TUNDevice = "Mihomo"
	}
	mtu := t.MTU
	if mtu <= 0 {
		mtu = 9000
	}
	m.TUNMTU = strconv.Itoa(mtu)
	m.TUNAutoRoute = t.AutoRoute
	m.TUNStrictRoute = t.StrictRoute
	m.TUNDNSHijack = strings.Join(t.DNSHijack, "\n")
}

func formatHostsMap(hosts map[string]string) string {
	if len(hosts) == 0 {
		return ""
	}
	keys := make([]string, 0, len(hosts))
	for k := range hosts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, fmt.Sprintf("%s=%s", k, hosts[k]))
	}
	return strings.Join(lines, "\n")
}

func parseHostsMap(raw string) map[string]string {
	out := make(map[string]string)
	for _, line := range parseLines(raw) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		var k, v string
		if idx := strings.IndexByte(line, '='); idx > 0 {
			k, v = strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:])
		} else if idx := strings.IndexByte(line, ':'); idx > 0 {
			k, v = strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:])
		} else if parts := strings.Fields(line); len(parts) >= 2 {
			k, v = parts[0], parts[1]
		}
		if k != "" && v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// OnWake drains background AppState inbox updates on the window thread before repaint.
func (m *Model) OnWake() {
	m.App.Drain(&m.Toaster)
	m.syncTrafficChart()
}

func (m *Model) syncTrafficChart() {
	m.TrafficChart.Chart = components.AreaChart{
		Series: []components.ChartSeries{
			{Key: "down", Label: "Down", Color: m.Theme.Chart[0]},
			{Key: "up", Label: "Up", Color: m.Theme.Chart[1]},
		},
		Values:      [][]float32{m.App.DownHistory, m.App.UpHistory},
		Curve:       components.ChartCurveMonotone,
		Fill:        components.ChartFillGradient,
		StrokeWidth: 1.75,
		XAxis:       components.ChartAxis{Hidden: true},
		YAxis:       components.ChartAxis{Hidden: true},
		Grid:        components.ChartGridNone,
		Legend:      components.ChartLegendNone,
		HideTooltip: true,
		Label:       "Realtime network traffic",
		Version:     m.App.TrafficVer,
	}
}

// ApplyTheme updates the live gfx.Theme and persists the preference.
func (m *Model) ApplyTheme(mode config.ThemeMode, accent uint32) {
	_ = m.App.Store.Update(func(c *config.AppConfig) {
		c.Theme = mode
		if accent != 0 {
			c.AccentHex = accent
		}
	})
	m.App.Cfg = m.App.Store.Config()
	m.Theme = BuildTheme(m.App.Cfg.Theme, m.App.Cfg.AccentHex)
	m.syncTrafficChart()
}

// ToggleDarkLight switches between Dark and Light mode from the titlebar.
func (m *Model) ToggleDarkLight() {
	if m.App.Cfg.Theme == config.ThemeLight {
		m.ApplyTheme(config.ThemeDark, m.App.Cfg.AccentHex)
	} else {
		m.ApplyTheme(config.ThemeLight, m.App.Cfg.AccentHex)
	}
}

// --- Table sources ---

type connTableSource struct {
	rows []mihomo.Connection
}

func (s *connTableSource) Len() int { return len(s.rows) }

func (s *connTableSource) Cell(row, col int) string {
	if row < 0 || row >= len(s.rows) {
		return ""
	}
	c := s.rows[row]
	switch col {
	case 0:
		return c.Target()
	case 1:
		if len(c.Chains) > 0 {
			return c.Chains[0]
		}
		return "-"
	case 2:
		if c.RulePayload != "" {
			return c.Rule + "(" + c.RulePayload + ")"
		}
		return c.Rule
	case 3:
		return state.FormatBytes(c.Download)
	case 4:
		return state.FormatBytes(c.Upload)
	case 5:
		return state.FormatDurationShort(c.Start)
	default:
		return ""
	}
}

type ruleTableSource struct {
	rows []mihomo.Rule
}

func (s *ruleTableSource) Len() int { return len(s.rows) }

func (s *ruleTableSource) Cell(row, col int) string {
	if row < 0 || row >= len(s.rows) {
		return ""
	}
	r := s.rows[row]
	switch col {
	case 0:
		return r.Type
	case 1:
		if r.Payload == "" {
			return "*"
		}
		return r.Payload
	case 2:
		return r.Proxy
	default:
		return ""
	}
}

// helper to format core state label cleanly.
func coreStateLabel(st mihomo.CoreState) string {
	switch st {
	case mihomo.StateRunning:
		return "Running"
	case mihomo.StateExternal:
		return "External"
	case mihomo.StateStarting:
		return "Starting"
	case mihomo.StateStopping:
		return "Stopping"
	case mihomo.StateError:
		return "Error"
	default:
		return "Stopped"
	}
}

func modeDisplayName(mode string) string {
	switch mode {
	case "global":
		return "Global"
	case "direct":
		return "Direct"
	default:
		return "Rule"
	}
}

func modeFromDisplay(label string) string {
	switch label {
	case "Global":
		return "global"
	case "Direct":
		return "direct"
	default:
		return "rule"
	}
}

func formatUsageFraction(p config.ProfileMeta) (float32, string) {
	if p.Total <= 0 {
		return 0, "Local / Unlimited"
	}
	used := p.Upload + p.Download
	frac := float32(used) / float32(p.Total)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	return frac, fmt.Sprintf("%s / %s", state.FormatBytes(used), state.FormatBytes(p.Total))
}
