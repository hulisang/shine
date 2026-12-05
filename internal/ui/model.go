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
	ProxySort            string // "默认", "延迟", "名称"
	ProxyHideUnavailable bool
	CollapsedGroups      map[string]bool
	ProxyLocateGroup     string
	ProxyLocateNode      string
	proxyScrollTarget    float32
	proxyScrollPending   bool

	// Profiles page state
	SubURL           string
	SubName          string
	EditModalOpen    bool
	EditTargetKind   string // "profile" or "override"
	EditProfileID    string
	EditProfileName  string
	EditYAML         string
	EditDoc          *text.Editor
	EditCode         codeeditor.Editor
	editCodeHandlers ui.Handlers
	EditFindOpen     bool
	EditFind         codeeditor.FindBar
	EditFindSession  find.Session
	editFindFocus    gfx.ID
	editCodeDrag     bool
	fileDialogOpen   bool

	// Profile schedule edit modal state
	ScheduleModalOpen  bool
	ScheduleProfileID  string
	ScheduleName       string
	ScheduleMinutesStr string

	// Profile override binding modal state
	ProfileOverridesModalOpen bool
	ProfileOverridesID        string
	ProfileOverridesName      string

	// Overrides page state
	OverrideTab             string // "覆写列表" or "生效配置与差异"
	OverrideURL             string
	OverrideName            string
	OverrideImportGlobal    bool
	OverrideMaskSecrets     bool
	OverrideDiffLayout      string // "并排" or "统一"
	OverrideDiff            codeeditor.Diff
	OverridePreview         config.EffectiveConfigPreview
	OverridePreviewErr      string
	overridePreviewLoaded   bool
	overridePreviewRev      uint64
	overridePreviewMask     bool
	overridePreviewCore     mihomo.CoreState
	OverrideRenameModalOpen bool
	OverrideRenameID        string
	OverrideRenameName      string

	// Connections page state
	ConnTab          string // "活动中" or "已关闭"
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
	LogLevel  string // "全部", "信息", "警告", "错误", "调试"
	LogList   ui.ListState

	// SysProxy page draft fields
	SysProxyMode      config.SysProxyMode
	SysProxyHost      string
	SysProxyBypass    string
	SysProxyPACPort   string
	SysProxyPACScript string

	// Mihomo Core page draft fields
	CoreChannel        mihomo.CoreChannel
	CoreBinPath        string
	syncedCoreBinPath  string
	CoreController     string
	CoreSecret         string
	CoreMixedPort      string
	CoreHTTPPort       string
	CoreSocksPort      string
	CoreRedirPort      string
	CoreTProxyPort     string
	CoreBindAddress    string
	CoreAuth           string
	CoreDelayURL       string
	CoreAutoGCMinutes  string
	CoreAutoRestartMax string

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
		App:                  appState,
		Theme:                BuildTheme(cfg.Theme, cfg.AccentHex),
		Page:                 config.PageProxies,
		siderCardIDs:         map[gfx.ID]config.PageID{},
		ProxySort:            "默认",
		CollapsedGroups:      map[string]bool{},
		OverrideTab:          "覆写列表",
		OverrideImportGlobal: false,
		OverrideMaskSecrets:  true,
		OverrideDiffLayout:   "并排",
		ConnTab:              "活动中",
		LogLevel:             "全部",
		SysProxyMode:         cfg.SysProxy.Mode,
		SysProxyHost:         cfg.SysProxy.Host,
		SysProxyBypass:       strings.Join(cfg.SysProxy.Bypass, "\n"),
		SysProxyPACPort:      strconv.Itoa(cfg.SysProxy.PACPort),
		SysProxyPACScript:    cfg.SysProxy.PACScript,
		CoreChannel:          mihomo.ChannelStable,
		CoreBinPath:          cfg.Core.BinaryPath,
		syncedCoreBinPath:    cfg.Core.BinaryPath,
		CoreController:       cfg.Core.ControllerAddr,
		CoreSecret:           cfg.Core.Secret,
		CoreMixedPort:        strconv.Itoa(cfg.Core.MixedPort),
		CoreHTTPPort:         formatOptionalPort(cfg.Core.Explicit.HTTPPort),
		CoreSocksPort:        formatOptionalPort(cfg.Core.Explicit.SocksPort),
		CoreRedirPort:        formatOptionalPort(cfg.Core.Explicit.RedirPort),
		CoreTProxyPort:       formatOptionalPort(cfg.Core.Explicit.TProxyPort),
		CoreBindAddress:      cfg.Core.BindAddress,
		CoreAuth:             strings.Join(cfg.Core.Authentication, "\n"),
		CoreDelayURL:         cfg.Core.DelayTestURL,
		CoreAutoGCMinutes:    strconv.Itoa(cfg.Core.AutoGCMinutes),
		CoreAutoRestartMax:   strconv.Itoa(cfg.Core.AutoRestartMax),
	}
	m.initProfileEditor()
	m.initOverrideDiff()
	m.syncDNSDraft(cfg.DNS)
	m.syncSnifferDraft(cfg.Sniffer)
	m.syncTUNDraft(cfg.TUN)
	m.syncTrafficChart()
	return m
}

func formatOptionalPort(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func (m *Model) syncDNSDraft(dns config.DNSSettings) {
	m.DNSControl = dns.Control
	m.DNSEnable = dns.Enable
	m.DNSEnhancedMode = dns.EnhancedMode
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
	m.TUNDevice = t.Device
	m.TUNMTU = strconv.Itoa(t.MTU)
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
	if m.App.Cfg.Core.BinaryPath != m.syncedCoreBinPath {
		m.CoreBinPath = m.App.Cfg.Core.BinaryPath
		m.syncedCoreBinPath = m.App.Cfg.Core.BinaryPath
	}
	m.syncTrafficChart()
}

func (m *Model) syncTrafficChart() {
	m.TrafficChart.Chart = components.AreaChart{
		Series: []components.ChartSeries{
			{Key: "down", Label: "下载", Color: m.Theme.Chart[0]},
			{Key: "up", Label: "上传", Color: m.Theme.Chart[1]},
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
		Label:       "实时网络流量",
		Version:     m.App.TrafficVer,
	}
}

func (m *Model) updateConfig(errTitle string, fn func(*config.AppConfig)) bool {
	if err := m.App.Store.Update(fn); err != nil {
		m.Toaster.Show(errTitle, err.Error(), ui.ToastError)
		return false
	}
	m.App.Cfg = m.App.Store.Config()
	return true
}

// ApplyTheme updates the live gfx.Theme and persists the preference.
func (m *Model) ApplyTheme(mode config.ThemeMode, accent uint32) {
	if !m.updateConfig("保存主题失败", func(c *config.AppConfig) {
		c.Theme = mode
		if accent != 0 {
			c.AccentHex = accent
		}
	}) {
		return
	}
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
		return formatConnSpeed(c.DownSpeed, c.UpSpeed)
	case 4:
		return state.FormatBytes(c.Download)
	case 5:
		return state.FormatBytes(c.Upload)
	case 6:
		return state.FormatDurationShort(c.Start)
	default:
		return ""
	}
}

func formatConnSpeed(down, up int64) string {
	switch {
	case down <= 0 && up <= 0:
		return "-"
	case down > 0 && up > 0:
		return "↓" + state.FormatSpeed(down) + " ↑" + state.FormatSpeed(up)
	case down > 0:
		return "↓" + state.FormatSpeed(down)
	default:
		return "↑" + state.FormatSpeed(up)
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
		return "运行中"
	case mihomo.StateExternal:
		return "外部内核"
	case mihomo.StateStarting:
		return "启动中"
	case mihomo.StateStopping:
		return "停止中"
	case mihomo.StateError:
		return "异常"
	default:
		return "已停止"
	}
}

func modeDisplayName(mode string) string {
	switch mode {
	case "global":
		return "全局"
	case "direct":
		return "直连"
	default:
		return "规则"
	}
}

func modeFromDisplay(label string) string {
	switch label {
	case "全局":
		return "global"
	case "直连":
		return "direct"
	default:
		return "rule"
	}
}

func themeDisplayName(mode config.ThemeMode) string {
	switch mode {
	case config.ThemeLight:
		return "浅色"
	case config.ThemeSystem:
		return "跟随系统"
	default:
		return "深色"
	}
}

func logLevelLabel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return "调试"
	case "info":
		return "信息"
	case "warning":
		return "警告"
	case "error":
		return "错误"
	case "silent":
		return "静默"
	default:
		return level
	}
}

func formatUsageFraction(p config.ProfileMeta) (float32, string) {
	if p.Total <= 0 {
		return 0, "本地 / 不限流量"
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
