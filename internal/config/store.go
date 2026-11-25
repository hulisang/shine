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
	"sync"
	"time"
)

// PageID identifies each main navigation view in Shine (mirroring Sparkle).
type PageID string

const (
	PageProxies     PageID = "proxies"
	PageProfiles    PageID = "profiles"
	PageConnections PageID = "connections"
	PageRules       PageID = "rules"
	PageLogs        PageID = "logs"
	PageSysProxy    PageID = "sysproxy"
	PageMihomo      PageID = "mihomo"
	PageSettings    PageID = "settings"
)

// ThemeMode controls light/dark appearance.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

// DefaultSiderCards returns the default Sparkle-inspired 2-column sidebar card order.
func DefaultSiderCards() []PageID {
	return []PageID{
		PageSysProxy,
		PageMihomo,
		PageProfiles,
		PageProxies,
		PageRules,
		PageConnections,
		PageLogs,
		PageSettings,
	}
}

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
}

// SysProxyConfig holds OS system proxy settings.
type SysProxyConfig struct {
	Enabled bool     `json:"enabled"`
	Host    string   `json:"host"`
	Bypass  []string `json:"bypass"`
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
}

// AppConfig is persisted as config.json in the Shine data directory.
type AppConfig struct {
	Theme          ThemeMode      `json:"theme"`
	AccentHex      uint32         `json:"accent_hex"`
	CloseToTray    bool           `json:"close_to_tray"`
	StartMinimized bool           `json:"start_minimized"`
	AutoStart      bool           `json:"auto_start"`
	SiderOrder     []PageID       `json:"sider_order"`
	ActiveProfile  string         `json:"active_profile"`
	Profiles       []ProfileMeta  `json:"profiles"`
	SysProxy       SysProxyConfig `json:"sys_proxy"`
	Core           CoreSettings   `json:"core"`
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
		Theme:       ThemeDark,
		AccentHex:   0x0EA5E9, // Sparkle sky-blue accent
		CloseToTray: true,
		SiderOrder:  DefaultSiderCards(),
		SysProxy: SysProxyConfig{
			Enabled: false,
			Host:    "127.0.0.1",
			Bypass:  DefaultBypass(),
		},
		Core: CoreSettings{
			ControllerAddr: "127.0.0.1:9090",
			UseIPC:         true,
			MixedPort:      7890,
			AllowLAN:       false,
			IPv6:           false,
			Mode:           "rule",
			LogLevel:       "info",
			DelayTestURL:   "https://www.gstatic.com/generate_204",
			DelayTimeoutMs: 5000,
		},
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
	for _, sub := range []string{"", "profiles", "work", "cores"} {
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

func (s *Store) DataDir() string    { return s.dataDir }
func (s *Store) WorkDir() string    { return filepath.Join(s.dataDir, "work") }
func (s *Store) CoresDir() string   { return filepath.Join(s.dataDir, "cores") }
func (s *Store) ProfileDir() string { return filepath.Join(s.dataDir, "profiles") }
func (s *Store) RuntimeConfigPath() string {
	return filepath.Join(s.WorkDir(), "config.yaml")
}

func (s *Store) ProfilePath(id string) string {
	return filepath.Join(s.ProfileDir(), id+".yaml")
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
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}
	cfg.normalize()
	s.cfg = cfg
	return nil
}

func (c *AppConfig) normalize() {
	if c.Theme != ThemeLight && c.Theme != ThemeDark && c.Theme != ThemeSystem {
		c.Theme = ThemeDark
	}
	if c.AccentHex == 0 {
		c.AccentHex = 0x0EA5E9
	}
	if c.Core.ControllerAddr == "" {
		c.Core.ControllerAddr = "127.0.0.1:9090"
	}
	if c.Core.MixedPort <= 0 || c.Core.MixedPort > 65535 {
		c.Core.MixedPort = 7890
	}
	if c.Core.Mode != "rule" && c.Core.Mode != "global" && c.Core.Mode != "direct" {
		c.Core.Mode = "rule"
	}
	if c.Core.LogLevel == "" {
		c.Core.LogLevel = "info"
	}
	if c.Core.DelayTestURL == "" {
		c.Core.DelayTestURL = "https://www.gstatic.com/generate_204"
	}
	if c.Core.DelayTimeoutMs <= 0 {
		c.Core.DelayTimeoutMs = 5000
	}
	if c.SysProxy.Host == "" {
		c.SysProxy.Host = "127.0.0.1"
	}
	if len(c.SysProxy.Bypass) == 0 {
		c.SysProxy.Bypass = DefaultBypass()
	}
	// Ensure SiderOrder contains every valid card exactly once.
	defaults := DefaultSiderCards()
	valid := make(map[PageID]bool, len(defaults))
	for _, id := range defaults {
		valid[id] = true
	}
	seen := make(map[PageID]bool, len(defaults))
	cleaned := make([]PageID, 0, len(defaults))
	for _, id := range c.SiderOrder {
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
	c.SiderOrder = cleaned
}

// Config returns a deep-enough copy of the current configuration.
func (s *Store) Config() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.clone()
}

func (c AppConfig) clone() AppConfig {
	c.SiderOrder = append([]PageID(nil), c.SiderOrder...)
	c.Profiles = append([]ProfileMeta(nil), c.Profiles...)
	c.SysProxy.Bypass = append([]string(nil), c.SysProxy.Bypass...)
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
	tmp := s.configPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.configPath())
}

// NewID generates a compact random identifier for profiles.
func NewID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
