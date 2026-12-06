package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// PageID identifies each main navigation view in Shine (mirroring Sparkle).
type PageID string

const (
	PageProxies     PageID = "proxies"
	PageProfiles    PageID = "profiles"
	PageOverrides   PageID = "overrides"
	PageConnections PageID = "connections"
	PageRules       PageID = "rules"
	PageResources   PageID = "resources"
	PageLogs        PageID = "logs"
	PageSysProxy    PageID = "sysproxy"
	PageTUN         PageID = "tun"
	PageMihomo      PageID = "mihomo"
	PageDNS         PageID = "dns"
	PageSniffer     PageID = "sniffer"
	PageSettings    PageID = "settings"
)

// ThemeMode controls light/dark appearance.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

// BackdropMode selects optional native Windows 11 translucent window materials.
type BackdropMode string

const (
	BackdropNone    BackdropMode = "none"
	BackdropMica    BackdropMode = "mica"
	BackdropAcrylic BackdropMode = "acrylic"
)

// LanguageMode selects the UI display language.
type LanguageMode string

const (
	LangSystem LanguageMode = "system"
	LangZH     LanguageMode = "zh-CN"
	LangEN     LanguageMode = "en"
)

// ShortcutSettings stores optional system-wide hotkey bindings (e.g. "Ctrl+Alt+P").
type ShortcutSettings struct {
	ToggleSysProxy string `json:"toggle_sys_proxy,omitempty"`
	CycleMode      string `json:"cycle_mode,omitempty"`
	ToggleWindow   string `json:"toggle_window,omitempty"`
}

// WebDAVConfig holds WebDAV remote backup settings.
// Password is never exported into backup archives.
type WebDAVConfig struct {
	URL            string `json:"url,omitempty"`
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
	Dir            string `json:"dir,omitempty"`
	IncludeSecrets bool   `json:"include_secrets,omitempty"`
}

func (w *WebDAVConfig) normalize() {
	w.URL = strings.TrimSpace(w.URL)
	w.Username = strings.TrimSpace(w.Username)
	w.Dir = strings.Trim(strings.TrimSpace(strings.ReplaceAll(w.Dir, `\`, "/")), "/")
	if w.Dir == "" {
		w.Dir = "shine"
	}
}

// DefaultSiderCards returns the default Sparkle-inspired 2-column sidebar card order.
func DefaultSiderCards() []PageID {
	return []PageID{
		PageSysProxy,
		PageTUN,
		PageMihomo,
		PageProfiles,
		PageOverrides,
		PageProxies,
		PageRules,
		PageResources,
		PageConnections,
		PageLogs,
		PageDNS,
		PageSniffer,
		PageSettings,
	}
}

// CurrentConfigVersion tracks config.json schema migrations.
const CurrentConfigVersion = 1

// ProfileMeta describes one saved Mihomo subscription or local YAML profile.
type ProfileMeta struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Type          string    `json:"type"` // "remote" or "local"
	URL           string    `json:"url,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
	Upload        int64     `json:"upload,omitempty"`
	Download      int64     `json:"download,omitempty"`
	Total         int64     `json:"total,omitempty"`
	Expire        int64     `json:"expire,omitempty"` // unix seconds
	HomeURL       string    `json:"home_url,omitempty"`
	UpdateMinutes int       `json:"update_minutes,omitempty"`
	Overrides     []string  `json:"overrides,omitempty"`
}

// OverrideMeta describes one saved YAML override file.
type OverrideMeta struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type,omitempty"` // "local" or "remote"
	URL       string    `json:"url,omitempty"`
	Enabled   bool      `json:"enabled"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SysProxyMode selects manual proxy or local PAC script mode.
type SysProxyMode string

const (
	SysProxyModeManual SysProxyMode = "manual"
	SysProxyModePAC    SysProxyMode = "pac"
)

// SysProxyConfig holds OS system proxy settings.
type SysProxyConfig struct {
	Enabled   bool         `json:"enabled"`
	Mode      SysProxyMode `json:"mode,omitempty"`
	Host      string       `json:"host"`
	Bypass    []string     `json:"bypass"`
	PACPort   int          `json:"pac_port,omitempty"`
	PACScript string       `json:"pac_script,omitempty"`
}

// CoreExplicitSettings tracks Mihomo fields explicitly set by the user in Shine's UI.
// Nil fields inherit values from lower layers (profile and overrides).
type CoreExplicitSettings struct {
	AllowLAN          *bool    `json:"allow_lan,omitempty"`
	IPv6              *bool    `json:"ipv6,omitempty"`
	Mode              *string  `json:"mode,omitempty"`
	LogLevel          *string  `json:"log_level,omitempty"`
	HTTPPort          *int     `json:"http_port,omitempty"`
	SocksPort         *int     `json:"socks_port,omitempty"`
	RedirPort         *int     `json:"redir_port,omitempty"`
	TProxyPort        *int     `json:"tproxy_port,omitempty"`
	BindAddress       *string  `json:"bind_address,omitempty"`
	Authentication    []string `json:"authentication,omitempty"`
	AuthenticationSet bool     `json:"authentication_set,omitempty"`
}

func (e CoreExplicitSettings) clone() CoreExplicitSettings {
	var out CoreExplicitSettings
	if e.AllowLAN != nil {
		v := *e.AllowLAN
		out.AllowLAN = &v
	}
	if e.IPv6 != nil {
		v := *e.IPv6
		out.IPv6 = &v
	}
	if e.Mode != nil {
		v := *e.Mode
		out.Mode = &v
	}
	if e.LogLevel != nil {
		v := *e.LogLevel
		out.LogLevel = &v
	}
	if e.HTTPPort != nil {
		v := *e.HTTPPort
		out.HTTPPort = &v
	}
	if e.SocksPort != nil {
		v := *e.SocksPort
		out.SocksPort = &v
	}
	if e.RedirPort != nil {
		v := *e.RedirPort
		out.RedirPort = &v
	}
	if e.TProxyPort != nil {
		v := *e.TProxyPort
		out.TProxyPort = &v
	}
	if e.BindAddress != nil {
		v := *e.BindAddress
		out.BindAddress = &v
	}
	out.Authentication = append([]string(nil), e.Authentication...)
	out.AuthenticationSet = e.AuthenticationSet
	return out
}

// CoreSettings holds Mihomo sidecar & external controller preferences.
type CoreSettings struct {
	// BinaryPath overrides auto-detection of mihomo(.exe).
	BinaryPath string `json:"binary_path"`
	// ExternalMode connects to an already-running controller instead of spawning sidecar.
	ExternalMode bool `json:"external_mode"`
	// ControllerAddr is the TCP external-controller address (e.g. 127.0.0.1:9090).
	ControllerAddr string `json:"controller_addr"`
	// UseIPC prefers Windows Named Pipe / Unix Domain Socket when running managed sidecar.
	UseIPC bool `json:"use_ipc"`
	// Secret is the Bearer token for external-controller.
	Secret string `json:"secret"`
	// MixedPort is the Mihomo mixed HTTP/SOCKS5 inbound port.
	MixedPort int `json:"mixed_port"`
	// HTTPPort is the standalone HTTP proxy port (Mihomo "port"). 0 disables when explicitly set.
	HTTPPort int `json:"http_port,omitempty"`
	// SocksPort is the standalone SOCKS5 proxy port (Mihomo "socks-port").
	SocksPort int `json:"socks_port,omitempty"`
	// RedirPort is the transparent Redir proxy port (Mihomo "redir-port").
	RedirPort int `json:"redir_port,omitempty"`
	// TProxyPort is the transparent TProxy port (Mihomo "tproxy-port").
	TProxyPort int `json:"tproxy_port,omitempty"`
	// BindAddress controls Mihomo's "bind-address" (e.g. "*" or "127.0.0.1").
	BindAddress string `json:"bind_address,omitempty"`
	// Authentication holds Mihomo proxy credentials ("user:pass" per entry).
	Authentication []string `json:"authentication,omitempty"`
	// AutoGCMinutes schedules periodic PUT /debug/gc calls when > 0.
	AutoGCMinutes int `json:"auto_gc_minutes,omitempty"`
	// AutoRestart opts into automatic backoff restart when the managed core crashes unexpectedly.
	AutoRestart bool `json:"auto_restart,omitempty"`
	// AutoRestartMax caps consecutive crash-restart attempts before halting auto-restart.
	AutoRestartMax int `json:"auto_restart_max,omitempty"`
	// AllowLAN permits connections from local network devices.
	AllowLAN bool `json:"allow_lan"`
	// IPv6 enables IPv6 support in Mihomo.
	IPv6 bool `json:"ipv6"`
	// Mode is the outbound routing mode: "rule", "global", or "direct".
	Mode string `json:"mode"`
	// LogLevel is "debug", "info", "warning", "error", or "silent".
	LogLevel string `json:"log_level"`
	// DelayTestURL is the URL used for node latency tests.
	DelayTestURL string `json:"delay_test_url"`
	// DelayTimeoutMs is the timeout per latency test in milliseconds.
	DelayTimeoutMs int `json:"delay_timeout_ms"`
	// Explicit records which UI-editable Mihomo fields were explicitly chosen by the user.
	Explicit CoreExplicitSettings `json:"explicit,omitempty"`
}

func (c *CoreSettings) SetAllowLAN(v bool) {
	c.AllowLAN = v
	c.Explicit.AllowLAN = boolPtr(v)
}

func (c *CoreSettings) SetIPv6(v bool) {
	c.IPv6 = v
	c.Explicit.IPv6 = boolPtr(v)
}

func (c *CoreSettings) SetMode(mode string) {
	c.Mode = mode
	c.Explicit.Mode = strPtr(mode)
}

func (c *CoreSettings) SetLogLevel(level string) {
	c.LogLevel = level
	c.Explicit.LogLevel = strPtr(level)
}

func (c *CoreSettings) SetHTTPPort(port int) {
	c.HTTPPort = port
	c.Explicit.HTTPPort = intPtr(port)
}

func (c *CoreSettings) ClearHTTPPort() {
	c.HTTPPort = 0
	c.Explicit.HTTPPort = nil
}

func (c *CoreSettings) SetSocksPort(port int) {
	c.SocksPort = port
	c.Explicit.SocksPort = intPtr(port)
}

func (c *CoreSettings) ClearSocksPort() {
	c.SocksPort = 0
	c.Explicit.SocksPort = nil
}

func (c *CoreSettings) SetRedirPort(port int) {
	c.RedirPort = port
	c.Explicit.RedirPort = intPtr(port)
}

func (c *CoreSettings) ClearRedirPort() {
	c.RedirPort = 0
	c.Explicit.RedirPort = nil
}

func (c *CoreSettings) SetTProxyPort(port int) {
	c.TProxyPort = port
	c.Explicit.TProxyPort = intPtr(port)
}

func (c *CoreSettings) ClearTProxyPort() {
	c.TProxyPort = 0
	c.Explicit.TProxyPort = nil
}

func (c *CoreSettings) SetBindAddress(addr string) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		c.ClearBindAddress()
		return
	}
	c.BindAddress = addr
	c.Explicit.BindAddress = strPtr(addr)
}

func (c *CoreSettings) ClearBindAddress() {
	c.BindAddress = ""
	c.Explicit.BindAddress = nil
}

func (c *CoreSettings) SetAuthentication(entries []string) {
	cleaned := cleanStringLines(entries)
	c.Authentication = cleaned
	c.Explicit.Authentication = append([]string(nil), cleaned...)
	c.Explicit.AuthenticationSet = true
}

func (c *CoreSettings) ClearAuthentication() {
	c.Authentication = nil
	c.Explicit.Authentication = nil
	c.Explicit.AuthenticationSet = false
}

// ValidateAuthEntry checks that an authentication entry has the "username:password" format.
func ValidateAuthEntry(entry string) error {
	trimmed := strings.TrimSpace(entry)
	idx := strings.IndexByte(trimmed, ':')
	if idx <= 0 || idx == len(trimmed)-1 {
		return fmt.Errorf("无效认证条目 %q（需为 user:pass 格式）", trimmed)
	}
	return nil
}

// ExplicitPatchMap returns only the Mihomo YAML keys explicitly configured by the user.
func (c CoreSettings) ExplicitPatchMap() map[string]any {
	out := make(map[string]any)
	if c.Explicit.AllowLAN != nil {
		out["allow-lan"] = *c.Explicit.AllowLAN
	}
	if c.Explicit.IPv6 != nil {
		out["ipv6"] = *c.Explicit.IPv6
	}
	if c.Explicit.Mode != nil && *c.Explicit.Mode != "" {
		out["mode"] = *c.Explicit.Mode
	}
	if c.Explicit.LogLevel != nil && *c.Explicit.LogLevel != "" {
		out["log-level"] = *c.Explicit.LogLevel
	}
	if c.Explicit.HTTPPort != nil {
		out["port"] = *c.Explicit.HTTPPort
	}
	if c.Explicit.SocksPort != nil {
		out["socks-port"] = *c.Explicit.SocksPort
	}
	if c.Explicit.RedirPort != nil {
		out["redir-port"] = *c.Explicit.RedirPort
	}
	if c.Explicit.TProxyPort != nil {
		out["tproxy-port"] = *c.Explicit.TProxyPort
	}
	if c.Explicit.BindAddress != nil && strings.TrimSpace(*c.Explicit.BindAddress) != "" {
		out["bind-address"] = strings.TrimSpace(*c.Explicit.BindAddress)
	}
	if c.Explicit.AuthenticationSet {
		cleaned := cleanStringLines(c.Explicit.Authentication)
		if len(cleaned) > 0 {
			arr := make([]any, len(cleaned))
			for i, item := range cleaned {
				arr[i] = item
			}
			out["authentication"] = arr
		} else {
			out["authentication"] = nil
		}
	}
	return out
}

func boolPtr(v bool) *bool    { return &v }
func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

// DNSSettings holds Sparkle-style managed Mihomo DNS and top-level hosts settings.
// When Control is false, Shine does not emit dns/hosts in Layer 4 and inherits lower layers.
type DNSSettings struct {
	Control           bool              `json:"control,omitempty"`
	Enable            bool              `json:"enable"`
	EnhancedMode      string            `json:"enhanced_mode"`
	Nameserver        []string          `json:"nameserver,omitempty"`
	Fallback          []string          `json:"fallback,omitempty"`
	DefaultNameserver []string          `json:"default_nameserver,omitempty"`
	FakeIPFilter      []string          `json:"fake_ip_filter,omitempty"`
	UseHosts          bool              `json:"use_hosts,omitempty"`
	Hosts             map[string]string `json:"hosts,omitempty"`
}

func (d *DNSSettings) normalize() {
	if d.EnhancedMode != "fake-ip" && d.EnhancedMode != "redir-host" {
		d.EnhancedMode = "fake-ip"
	}
}

// DefaultDNSSettings returns Sparkle-aligned initial DNS defaults (uncontrolled until opted in).
func DefaultDNSSettings() DNSSettings {
	return DNSSettings{
		Control:           false,
		Enable:            true,
		EnhancedMode:      "fake-ip",
		DefaultNameserver: []string{"223.5.5.5", "119.29.29.29"},
		Nameserver:        []string{"https://doh.pub/dns-query", "https://dns.alidns.com/dns-query"},
		FakeIPFilter:      []string{"*.lan", "*.local", "localhost.ptlogin2.qq.com"},
		UseHosts:          false,
	}
}

func (d DNSSettings) clone() DNSSettings {
	d.Nameserver = append([]string(nil), d.Nameserver...)
	d.Fallback = append([]string(nil), d.Fallback...)
	d.DefaultNameserver = append([]string(nil), d.DefaultNameserver...)
	d.FakeIPFilter = append([]string(nil), d.FakeIPFilter...)
	if len(d.Hosts) > 0 {
		hosts := make(map[string]string, len(d.Hosts))
		for k, v := range d.Hosts {
			hosts[k] = v
		}
		d.Hosts = hosts
	} else {
		d.Hosts = nil
	}
	return d
}

// PatchMap converts controlled DNS settings into a Layer 4 merge patch.
func (d DNSSettings) PatchMap() map[string]any {
	if !d.Control {
		return nil
	}
	d.normalize()
	dnsMap := map[string]any{
		"enable":        d.Enable,
		"enhanced-mode": d.EnhancedMode,
		"use-hosts":     d.UseHosts,
	}
	setOrDeleteList := func(m map[string]any, key string, items []string) {
		cleaned := cleanStringLines(items)
		if len(cleaned) == 0 {
			m[key] = nil
			return
		}
		arr := make([]any, len(cleaned))
		for i, s := range cleaned {
			arr[i] = s
		}
		m[key] = arr
	}
	setOrDeleteList(dnsMap, "default-nameserver", d.DefaultNameserver)
	setOrDeleteList(dnsMap, "nameserver", d.Nameserver)
	setOrDeleteList(dnsMap, "fallback", d.Fallback)
	setOrDeleteList(dnsMap, "fake-ip-filter", d.FakeIPFilter)

	out := map[string]any{"dns": dnsMap}
	if len(d.Hosts) > 0 {
		hosts := make(map[string]any, len(d.Hosts))
		for k, v := range d.Hosts {
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" && v != "" {
				hosts[k] = v
			}
		}
		if len(hosts) > 0 {
			out["hosts"] = hosts
		} else {
			out["hosts"] = nil
		}
	} else {
		out["hosts"] = nil
	}
	return out
}

// SnifferSettings holds Sparkle-style managed Mihomo domain sniffer settings.
// When Control is false, Shine does not emit sniffer in Layer 4 and inherits lower layers.
type SnifferSettings struct {
	Control     bool     `json:"control,omitempty"`
	Enable      bool     `json:"enable"`
	HTTP        bool     `json:"http"`
	TLS         bool     `json:"tls"`
	QUIC        bool     `json:"quic"`
	ForceDomain []string `json:"force_domain,omitempty"`
	SkipDomain  []string `json:"skip_domain,omitempty"`
}

// DefaultSnifferSettings returns Sparkle-aligned initial sniffer defaults (uncontrolled until opted in).
func DefaultSnifferSettings() SnifferSettings {
	return SnifferSettings{
		Control:    false,
		Enable:     true,
		HTTP:       true,
		TLS:        true,
		QUIC:       true,
		SkipDomain: []string{"Mijia Cloud", "+.push.apple.com"},
	}
}

func (s SnifferSettings) clone() SnifferSettings {
	s.ForceDomain = append([]string(nil), s.ForceDomain...)
	s.SkipDomain = append([]string(nil), s.SkipDomain...)
	return s
}

// PatchMap converts controlled Sniffer settings into a Layer 4 merge patch.
func (s SnifferSettings) PatchMap() map[string]any {
	if !s.Control {
		return nil
	}
	sniff := map[string]any{
		"HTTP": nil,
		"TLS":  nil,
		"QUIC": nil,
	}
	if s.HTTP {
		sniff["HTTP"] = map[string]any{
			"ports":                []any{80, "8080-8880"},
			"override-destination": true,
		}
	}
	if s.TLS {
		sniff["TLS"] = map[string]any{
			"ports": []any{443, 8443},
		}
	}
	if s.QUIC {
		sniff["QUIC"] = map[string]any{
			"ports": []any{443, 8443},
		}
	}
	snifferMap := map[string]any{
		"enable": s.Enable,
		"sniff":  sniff,
	}
	if force := cleanStringLines(s.ForceDomain); len(force) > 0 {
		arr := make([]any, len(force))
		for i, item := range force {
			arr[i] = item
		}
		snifferMap["force-domain"] = arr
	} else {
		snifferMap["force-domain"] = nil
	}
	if skip := cleanStringLines(s.SkipDomain); len(skip) > 0 {
		arr := make([]any, len(skip))
		for i, item := range skip {
			arr[i] = item
		}
		snifferMap["skip-domain"] = arr
	} else {
		snifferMap["skip-domain"] = nil
	}
	return map[string]any{"sniffer": snifferMap}
}

func cleanStringLines(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// TUNSettings holds Shine-managed Mihomo TUN configuration.
// Enable is managed in Layer 5, defaults to false, and is never auto-enabled by profiles or overrides.
type TUNSettings struct {
	Enable      bool     `json:"enable"`
	Stack       string   `json:"stack"`
	Device      string   `json:"device"`
	MTU         int      `json:"mtu"`
	AutoRoute   bool     `json:"auto_route"`
	StrictRoute bool     `json:"strict_route"`
	DNSHijack   []string `json:"dns_hijack,omitempty"`
}

// DefaultTUNSettings returns Sparkle-aligned initial TUN defaults (disabled by default).
func DefaultTUNSettings() TUNSettings {
	return TUNSettings{
		Enable:      false,
		Stack:       "mixed",
		Device:      "Mihomo",
		MTU:         9000,
		AutoRoute:   true,
		StrictRoute: false,
		DNSHijack:   []string{"any:53"},
	}
}

func (t TUNSettings) clone() TUNSettings {
	t.DNSHijack = append([]string(nil), t.DNSHijack...)
	return t
}

func (t *TUNSettings) normalize() {
	if t.Stack != "system" && t.Stack != "gvisor" && t.Stack != "mixed" {
		t.Stack = "mixed"
	}
	t.Device = strings.TrimSpace(t.Device)
	if t.Device == "" {
		t.Device = "Mihomo"
	}
	if t.MTU <= 0 {
		t.MTU = 9000
	}
}

// ManagedFields converts TUNSettings into Layer 5 ManagedTUNFields.
func (t TUNSettings) ManagedFields() ManagedTUNFields {
	t.normalize()
	return ManagedTUNFields{
		Enable:      t.Enable,
		Stack:       t.Stack,
		Device:      t.Device,
		MTU:         t.MTU,
		AutoRoute:   t.AutoRoute,
		StrictRoute: t.StrictRoute,
		DNSHijack:   cleanStringLines(t.DNSHijack),
	}
}

// AppConfig is persisted as config.json in the Shine data directory.
type AppConfig struct {
	ConfigVersion    int              `json:"config_version,omitempty"`
	Theme            ThemeMode        `json:"theme"`
	Backdrop         BackdropMode     `json:"backdrop,omitempty"`
	Language         LanguageMode     `json:"language,omitempty"`
	AccentHex        uint32           `json:"accent_hex"`
	CloseToTray      bool             `json:"close_to_tray"`
	StartMinimized   bool             `json:"start_minimized"`
	AutoStart        bool             `json:"auto_start"`
	Shortcuts        ShortcutSettings `json:"shortcuts,omitempty"`
	SiderOrder       []PageID         `json:"sider_order"`
	HiddenSiderCards []PageID         `json:"hidden_sider_cards,omitempty"`
	ActiveProfile    string           `json:"active_profile"`
	Profiles         []ProfileMeta    `json:"profiles"`
	Overrides        []OverrideMeta   `json:"overrides,omitempty"`
	GlobalOverrides  []string         `json:"global_overrides,omitempty"`
	SysProxy         SysProxyConfig   `json:"sys_proxy"`
	Core             CoreSettings     `json:"core"`
	DNS              DNSSettings      `json:"dns"`
	Sniffer          SnifferSettings  `json:"sniffer"`
	TUN              TUNSettings      `json:"tun"`
	WebDAV           WebDAVConfig     `json:"webdav,omitempty"`
}

// UserPatchMap builds the combined Layer 4 sparse patch from explicit Core, DNS, and Sniffer settings.
func (c AppConfig) UserPatchMap() map[string]any {
	out := c.Core.ExplicitPatchMap()
	for k, v := range c.DNS.PatchMap() {
		out[k] = v
	}
	for k, v := range c.Sniffer.PatchMap() {
		out[k] = v
	}
	return out
}

// IsSiderCardHidden reports whether a sidebar card is currently hidden.
func (c AppConfig) IsSiderCardHidden(id PageID) bool {
	for _, h := range c.HiddenSiderCards {
		if h == id {
			return true
		}
	}
	return false
}

// VisibleSiderCards returns sidebar cards in user order with hidden cards excluded.
func (c AppConfig) VisibleSiderCards() []PageID {
	out := make([]PageID, 0, len(c.SiderOrder))
	for _, id := range c.SiderOrder {
		if !c.IsSiderCardHidden(id) {
			out = append(out, id)
		}
	}
	return out
}

// SetSiderCardHidden shows or hides one sidebar card without altering SiderOrder.
func (c *AppConfig) SetSiderCardHidden(id PageID, hidden bool) {
	if id == PageSettings {
		return
	}
	out := make([]PageID, 0, len(c.HiddenSiderCards)+1)
	for _, existing := range c.HiddenSiderCards {
		if existing != id {
			out = append(out, existing)
		}
	}
	if hidden {
		out = append(out, id)
	}
	c.HiddenSiderCards = out
}

// MoveSiderCard moves fromID to the slot currently occupied by toID in SiderOrder.
func (c *AppConfig) MoveSiderCard(fromID, toID PageID) bool {
	if fromID == toID {
		return false
	}
	fromIdx, toIdx := -1, -1
	for i, id := range c.SiderOrder {
		if id == fromID {
			fromIdx = i
		}
		if id == toID {
			toIdx = i
		}
	}
	if fromIdx < 0 || toIdx < 0 {
		return false
	}
	order := append([]PageID(nil), c.SiderOrder...)
	moved := order[fromIdx]
	order = append(order[:fromIdx], order[fromIdx+1:]...)
	order = append(order[:toIdx], append([]PageID{moved}, order[toIdx:]...)...)
	c.SiderOrder = order
	return true
}

// ResetSiderCards restores the default sidebar order and shows all hidden cards.
func (c *AppConfig) ResetSiderCards() {
	c.SiderOrder = DefaultSiderCards()
	c.HiddenSiderCards = nil
}

// DefaultBypass returns sensible default proxy bypass rules per OS.
func DefaultBypass() []string {
	if runtime.GOOS == "windows" {
		return []string{
			"localhost",
			"127.*",
			"10.*",
			"172.16.*",
			"172.17.*",
			"172.18.*",
			"172.19.*",
			"172.20.*",
			"172.21.*",
			"172.22.*",
			"172.23.*",
			"172.24.*",
			"172.25.*",
			"172.26.*",
			"172.27.*",
			"172.28.*",
			"172.29.*",
			"172.30.*",
			"172.31.*",
			"192.168.*",
			"<local>",
		}
	}
	return []string{"localhost", "127.0.0.1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "::1"}
}

// DefaultConfig returns a ready-to-use initial configuration.
func DefaultConfig() AppConfig {
	return AppConfig{
		ConfigVersion: CurrentConfigVersion,
		Theme:         ThemeSystem,
		Backdrop:      BackdropNone,
		Language:      LangSystem,
		AccentHex:     0x0EA5E9, // Sparkle sky-blue accent
		CloseToTray:   true,
		SiderOrder:    DefaultSiderCards(),
		SysProxy: SysProxyConfig{
			Enabled: false,
			Mode:    SysProxyModeManual,
			Host:    "127.0.0.1",
			Bypass:  DefaultBypass(),
		},
		Core: CoreSettings{
			ControllerAddr: "127.0.0.1:9090",
			UseIPC:         true,
			MixedPort:      7890,
			AutoGCMinutes:  0,
			AutoRestart:    false,
			AutoRestartMax: 3,
			AllowLAN:       false,
			IPv6:           false,
			Mode:           "rule",
			LogLevel:       "info",
			DelayTestURL:   "https://www.gstatic.com/generate_204",
			DelayTimeoutMs: 5000,
		},
		DNS:     DefaultDNSSettings(),
		Sniffer: DefaultSnifferSettings(),
		TUN:     DefaultTUNSettings(),
		WebDAV:  WebDAVConfig{Dir: "shine"},
	}
}

// Store manages persistence of Shine's configuration and profile YAML files.
type Store struct {
	mu      sync.RWMutex
	dataDir string
	cfg     AppConfig
}

// DefaultDataDir resolves the user-scoped directory for Shine data.
func DefaultDataDir() (string, error) {
	if custom := os.Getenv("SHINE_DATA_DIR"); custom != "" {
		return custom, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", fmt.Errorf("resolve config dir: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "shine"), nil
}

// OpenStore loads or initializes a Store at dataDir.
func OpenStore(dataDir string) (*Store, error) {
	if dataDir == "" {
		var err error
		dataDir, err = DefaultDataDir()
		if err != nil {
			return nil, err
		}
	}
	for _, sub := range []string{"", "profiles", "overrides", "work", "cores"} {
		if err := os.MkdirAll(filepath.Join(dataDir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create dir %q: %w", sub, err)
		}
	}

	s := &Store{
		dataDir: dataDir,
		cfg:     DefaultConfig(),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) DataDir() string     { return s.dataDir }
func (s *Store) WorkDir() string     { return filepath.Join(s.dataDir, "work") }
func (s *Store) CoresDir() string    { return filepath.Join(s.dataDir, "cores") }
func (s *Store) ProfileDir() string  { return filepath.Join(s.dataDir, "profiles") }
func (s *Store) OverrideDir() string { return filepath.Join(s.dataDir, "overrides") }
func (s *Store) RuntimeConfigPath() string {
	return filepath.Join(s.WorkDir(), "config.yaml")
}

func (s *Store) ProfilePath(id string) string {
	return filepath.Join(s.ProfileDir(), id+".yaml")
}

func (s *Store) OverridePath(id string) string {
	return filepath.Join(s.OverrideDir(), id+".yaml")
}

func (s *Store) configPath() string {
	return filepath.Join(s.dataDir, "config.json")
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.configPath())
	if errors.Is(err, os.ErrNotExist) {
		return s.saveLocked()
	}
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	cfg := DefaultConfig()
	cfg.ConfigVersion = 0 // Detect legacy configs without config_version during migration.
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}
	cfg.normalize()
	s.cfg = cfg
	return nil
}

func (c *AppConfig) normalize() {
	if c.ConfigVersion < 1 {
		// Migrate Phase 1 non-default UI settings into explicit overrides while allowing
		// untouched defaults to inherit from profiles and overrides.
		if c.Core.Explicit.AllowLAN == nil && c.Core.AllowLAN {
			c.Core.Explicit.AllowLAN = boolPtr(true)
		}
		if c.Core.Explicit.IPv6 == nil && c.Core.IPv6 {
			c.Core.Explicit.IPv6 = boolPtr(true)
		}
		if c.Core.Explicit.Mode == nil && (c.Core.Mode == "global" || c.Core.Mode == "direct") {
			c.Core.Explicit.Mode = strPtr(c.Core.Mode)
		}
		if c.Core.Explicit.LogLevel == nil && c.Core.LogLevel != "" && c.Core.LogLevel != "info" {
			c.Core.Explicit.LogLevel = strPtr(c.Core.LogLevel)
		}
		c.ConfigVersion = CurrentConfigVersion
	}
	if c.Theme != ThemeLight && c.Theme != ThemeDark && c.Theme != ThemeSystem {
		c.Theme = ThemeSystem
	}
	if c.Backdrop != BackdropNone && c.Backdrop != BackdropMica && c.Backdrop != BackdropAcrylic {
		c.Backdrop = BackdropNone
	}
	if c.Language != LangSystem && c.Language != LangZH && c.Language != LangEN {
		c.Language = LangSystem
	}
	c.Shortcuts.ToggleSysProxy = strings.TrimSpace(c.Shortcuts.ToggleSysProxy)
	c.Shortcuts.CycleMode = strings.TrimSpace(c.Shortcuts.CycleMode)
	c.Shortcuts.ToggleWindow = strings.TrimSpace(c.Shortcuts.ToggleWindow)
	c.WebDAV.normalize()
	if c.AccentHex == 0 {
		c.AccentHex = 0x0EA5E9
	}
	if c.Core.ControllerAddr == "" {
		c.Core.ControllerAddr = "127.0.0.1:9090"
	}
	if c.Core.MixedPort <= 0 || c.Core.MixedPort > 65535 {
		c.Core.MixedPort = 7890
	}
	if c.Core.Explicit.Mode != nil {
		m := *c.Core.Explicit.Mode
		if m != "rule" && m != "global" && m != "direct" {
			c.Core.Explicit.Mode = nil
		} else {
			c.Core.Mode = m
		}
	}
	if c.Core.Mode != "rule" && c.Core.Mode != "global" && c.Core.Mode != "direct" {
		c.Core.Mode = "rule"
	}
	if c.Core.Explicit.LogLevel != nil {
		lvl := *c.Core.Explicit.LogLevel
		if lvl == "" {
			c.Core.Explicit.LogLevel = nil
		} else {
			c.Core.LogLevel = lvl
		}
	}
	if c.Core.LogLevel == "" {
		c.Core.LogLevel = "info"
	}
	if c.Core.Explicit.AllowLAN != nil {
		c.Core.AllowLAN = *c.Core.Explicit.AllowLAN
	}
	if c.Core.Explicit.IPv6 != nil {
		c.Core.IPv6 = *c.Core.Explicit.IPv6
	}
	normalizeOptionalPort := func(dst *int, exp **int) {
		if *exp != nil {
			if **exp < 0 || **exp > 65535 {
				*exp = nil
				*dst = 0
			} else {
				*dst = **exp
			}
			return
		}
		if *dst < 0 || *dst > 65535 {
			*dst = 0
		}
	}
	normalizeOptionalPort(&c.Core.HTTPPort, &c.Core.Explicit.HTTPPort)
	normalizeOptionalPort(&c.Core.SocksPort, &c.Core.Explicit.SocksPort)
	normalizeOptionalPort(&c.Core.RedirPort, &c.Core.Explicit.RedirPort)
	normalizeOptionalPort(&c.Core.TProxyPort, &c.Core.Explicit.TProxyPort)
	if c.Core.Explicit.BindAddress != nil {
		trimmed := strings.TrimSpace(*c.Core.Explicit.BindAddress)
		if trimmed == "" {
			c.Core.Explicit.BindAddress = nil
			c.Core.BindAddress = ""
		} else {
			c.Core.Explicit.BindAddress = strPtr(trimmed)
			c.Core.BindAddress = trimmed
		}
	} else {
		c.Core.BindAddress = strings.TrimSpace(c.Core.BindAddress)
	}
	if c.Core.Explicit.AuthenticationSet {
		c.Core.Explicit.Authentication = cleanStringLines(c.Core.Explicit.Authentication)
		c.Core.Authentication = append([]string(nil), c.Core.Explicit.Authentication...)
	} else {
		c.Core.Authentication = cleanStringLines(c.Core.Authentication)
	}
	if c.Core.AutoGCMinutes < 0 {
		c.Core.AutoGCMinutes = 0
	}
	if c.Core.AutoRestartMax <= 0 {
		c.Core.AutoRestartMax = 3
	} else if c.Core.AutoRestartMax > 10 {
		c.Core.AutoRestartMax = 10
	}
	if c.Core.DelayTestURL == "" {
		c.Core.DelayTestURL = "https://www.gstatic.com/generate_204"
	}
	if c.Core.DelayTimeoutMs <= 0 {
		c.Core.DelayTimeoutMs = 5000
	}
	if c.SysProxy.Mode != SysProxyModePAC {
		c.SysProxy.Mode = SysProxyModeManual
	}
	if c.SysProxy.PACPort < 0 || c.SysProxy.PACPort > 65535 {
		c.SysProxy.PACPort = 0
	}
	if c.SysProxy.Host == "" {
		c.SysProxy.Host = "127.0.0.1"
	}
	if len(c.SysProxy.Bypass) == 0 {
		c.SysProxy.Bypass = DefaultBypass()
	}
	c.DNS.normalize()
	c.TUN.normalize()
	c.GlobalOverrides = dedupeStrings(c.GlobalOverrides)
	for i := range c.Overrides {
		if c.Overrides[i].Type != "remote" {
			c.Overrides[i].Type = "local"
		}
	}
	for i := range c.Profiles {
		c.Profiles[i].Overrides = dedupeStrings(c.Profiles[i].Overrides)
	}
	defaults := DefaultSiderCards()
	c.SiderOrder = NormalizeSiderOrder(c.SiderOrder, defaults)
	c.HiddenSiderCards = NormalizeHiddenSiderCards(c.HiddenSiderCards, defaults)
}

// NormalizeSiderOrder preserves existing valid card order and appends any newly introduced
// default cards (such as DNS, Sniffer, or future TUN) at the end without disturbing prior order.
func NormalizeSiderOrder(saved, defaults []PageID) []PageID {
	valid := make(map[PageID]bool, len(defaults))
	for _, id := range defaults {
		valid[id] = true
	}
	seen := make(map[PageID]bool, len(defaults))
	cleaned := make([]PageID, 0, len(defaults))
	for _, id := range saved {
		if valid[id] && !seen[id] {
			seen[id] = true
			cleaned = append(cleaned, id)
		}
	}
	for _, id := range defaults {
		if !seen[id] {
			cleaned = append(cleaned, id)
		}
	}
	return cleaned
}

// NormalizeHiddenSiderCards deduplicates hidden card IDs, drops unknown IDs, and keeps Settings visible.
func NormalizeHiddenSiderCards(hidden, defaults []PageID) []PageID {
	if len(hidden) == 0 {
		return nil
	}
	valid := make(map[PageID]bool, len(defaults))
	for _, id := range defaults {
		valid[id] = true
	}
	seen := make(map[PageID]bool, len(hidden))
	out := make([]PageID, 0, len(hidden))
	for _, id := range hidden {
		if id == PageSettings || !valid[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Config returns a deep-enough copy of the current configuration.
func (s *Store) Config() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.clone()
}

func (c AppConfig) clone() AppConfig {
	c.SiderOrder = append([]PageID(nil), c.SiderOrder...)
	c.HiddenSiderCards = append([]PageID(nil), c.HiddenSiderCards...)
	if len(c.Profiles) > 0 {
		profiles := make([]ProfileMeta, len(c.Profiles))
		for i, p := range c.Profiles {
			p.Overrides = append([]string(nil), p.Overrides...)
			profiles[i] = p
		}
		c.Profiles = profiles
	} else {
		c.Profiles = nil
	}
	c.Overrides = append([]OverrideMeta(nil), c.Overrides...)
	c.GlobalOverrides = append([]string(nil), c.GlobalOverrides...)
	c.SysProxy.Bypass = append([]string(nil), c.SysProxy.Bypass...)
	c.Core.Authentication = append([]string(nil), c.Core.Authentication...)
	c.Core.Explicit = c.Core.Explicit.clone()
	c.DNS = c.DNS.clone()
	c.Sniffer = c.Sniffer.clone()
	c.TUN = c.TUN.clone()
	return c
}

// Update commits the new config only if it can be written to disk.
func (s *Store) Update(fn func(*AppConfig)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.cfg
	s.cfg = previous.clone()
	fn(&s.cfg)
	s.cfg.normalize()
	if err := s.saveLocked(); err != nil {
		s.cfg = previous
		return err
	}
	return nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeStaged(s.configPath(), data)
}

// SnapshotForBackup reads a consistent snapshot of AppConfig together with every referenced
// profile YAML and override YAML under Store's read lock.
func (s *Store) SnapshotForBackup() (AppConfig, map[string][]byte, map[string][]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cfg := s.cfg.clone()
	profiles := make(map[string][]byte, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		if !IsSafeResourceID(p.ID) {
			return AppConfig{}, nil, nil, fmt.Errorf("invalid profile id %q", p.ID)
		}
		data, err := os.ReadFile(s.ProfilePath(p.ID))
		if err != nil {
			return AppConfig{}, nil, nil, fmt.Errorf("read profile %s (%s): %w", p.Name, p.ID, err)
		}
		profiles[p.ID] = data
	}
	overrides := make(map[string][]byte, len(cfg.Overrides))
	for _, ov := range cfg.Overrides {
		if !IsSafeResourceID(ov.ID) {
			return AppConfig{}, nil, nil, fmt.Errorf("invalid override id %q", ov.ID)
		}
		data, err := os.ReadFile(s.OverridePath(ov.ID))
		if err != nil {
			return AppConfig{}, nil, nil, fmt.Errorf("read override %s (%s): %w", ov.Name, ov.ID, err)
		}
		overrides[ov.ID] = data
	}
	return cfg, profiles, overrides, nil
}

// ReplaceBackupState atomically replaces config.json, profiles/*.yaml, and overrides/*.yaml
// under Store's write lock, rolling back every touched file if any step fails.
func (s *Store) ReplaceBackupState(nextCfg AppConfig, profiles map[string][]byte, overrides map[string][]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	prevCfg := s.cfg.clone()
	prevProfiles, err := snapshotYAMLDir(s.ProfileDir())
	if err != nil {
		return fmt.Errorf("snapshot existing profiles: %w", err)
	}
	prevOverrides, err := snapshotYAMLDir(s.OverrideDir())
	if err != nil {
		return fmt.Errorf("snapshot existing overrides: %w", err)
	}

	rollback := func() {
		_ = restoreYAMLDir(s.ProfileDir(), prevProfiles)
		_ = restoreYAMLDir(s.OverrideDir(), prevOverrides)
		s.cfg = prevCfg
		_ = s.saveLocked()
	}

	if err := restoreYAMLDir(s.ProfileDir(), profiles); err != nil {
		rollback()
		return fmt.Errorf("restore profiles: %w", err)
	}
	if err := restoreYAMLDir(s.OverrideDir(), overrides); err != nil {
		rollback()
		return fmt.Errorf("restore overrides: %w", err)
	}

	normalized := nextCfg.clone()
	normalized.normalize()
	s.cfg = normalized
	if err := s.saveLocked(); err != nil {
		rollback()
		return fmt.Errorf("save restored config: %w", err)
	}
	return nil
}

// IsSafeResourceID checks that a profile or override ID is a plain filename stem with no path separators.
func IsSafeResourceID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func snapshotYAMLDir(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]byte{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".yaml")
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out[id] = data
	}
	return out, nil
}

func restoreYAMLDir(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for id, data := range files {
		if !IsSafeResourceID(id) {
			return fmt.Errorf("invalid yaml resource id %q", id)
		}
		if err := writeStaged(filepath.Join(dir, id+".yaml"), data); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".yaml")
		if _, keep := files[id]; !keep {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// NewID generates a compact random identifier for profiles.
func NewID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
