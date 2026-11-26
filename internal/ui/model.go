package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/chart"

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

	// Sidebar traffic sparkline chart view
	TrafficChart chart.AreaChartView
	SiderDrag    ui.DragState

	// Proxies page state
	ProxySearch     string
	ProxySort       string // "Default", "Latency", "Name"
	CollapsedGroups map[string]bool

	// Profiles page state
	SubURL          string
	SubName         string
	EditModalOpen   bool
	EditProfileID   string
	EditProfileName string
	EditYAML        string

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
}

// NewModel builds an initialized Model synced with AppState.
func NewModel(appState *state.AppState) *Model {
	cfg := appState.Cfg
	m := &Model{
		App:             appState,
		Theme:           BuildTheme(cfg.Theme, cfg.AccentHex),
		Page:            config.PageProxies,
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
	m.syncTrafficChart()
	return m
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
