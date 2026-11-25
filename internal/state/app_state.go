package state

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/sys"
)

const (
	TrafficHistoryLen = 40
	MaxLogEntries     = 500
	MaxClosedConns    = 200
)

// ToastMsg is queued from background goroutines and popped on the UI thread.
type ToastMsg struct {
	Title string
	Body  string
	Kind  ui.ToastKind
}

// ProxyGroupView is a sorted, UI-ready snapshot of one proxy group and its members.
type ProxyGroupView struct {
	Name    string
	Type    string
	Now     string
	Members []mihomo.Proxy
}

// AppState owns persistent configuration, Mihomo sidecar/client, OS integration,
// live streams, and thread-safe delivery to the Viva UI thread.
type AppState struct {
	Store    *config.Store
	Platform sys.Platform
	Inv      *app.Invalidator
	manager  coreManager

	// Core and system proxy transitions share this lock; the UI inbox does not.
	lifecycleMu      sync.Mutex
	runtimeMu        sync.Mutex
	coreTask         chan struct{}
	cancelCoreStart  context.CancelFunc
	shutdownDone     chan struct{}
	managedSession   uint64
	managedProxyPort int
	proxyHold        bool
	proxyRecovery    bool
	proxySuppressed  bool

	// --- UI-thread-only fields (mutated ONLY in Drain or UI event handlers) ---
	Cfg           config.AppConfig
	CoreStatus    mihomo.StatusSnapshot
	CoreConfig    mihomo.CoreConfig
	TrafficUp     int64
	TrafficDown   int64
	UpHistory     []float32
	DownHistory   []float32
	TrafficVer    uint32
	MemoryInuse   int64
	TotalUp       int64
	TotalDown     int64
	Proxies       map[string]mihomo.Proxy
	ProxyGroups   []ProxyGroupView
	Rules         []mihomo.Rule
	ActiveConns   []mihomo.Connection
	ClosedConns   []mihomo.Connection
	Logs          []mihomo.LogEntry
	LogsPaused    bool
	TestingGroup  string
	TestingProxy  string
	BusyProfileID string
	BusyCore      bool

	// --- Background-to-UI inbox (protected by mu) ---
	mu            sync.Mutex
	proxyStatus   SysProxyStatus
	streamCancel  context.CancelFunc
	dirtyCfg      bool
	inCoreStatus  *mihomo.StatusSnapshot
	inCoreConfig  *mihomo.CoreConfig
	inTraffic     []mihomo.TrafficSample
	inMemory      *mihomo.MemorySample
	inProxies     map[string]mihomo.Proxy
	inRules       []mihomo.Rule
	inConns       *mihomo.ConnectionsSnapshot
	inLogs        []mihomo.LogEntry
	inToasts      []ToastMsg
	inClearBusy   bool
	inClearCore   bool
	inTestingGrp  *string
	inTestingPrx  *string
	onStatusReady func()
}

// New creates an AppState wired to the given Store, Platform, and Invalidator.
func New(store *config.Store, platform sys.Platform, inv *app.Invalidator) *AppState {
	if inv == nil {
		inv = &app.Invalidator{}
	}
	cfg := store.Config()
	upHist := make([]float32, TrafficHistoryLen)
	downHist := make([]float32, TrafficHistoryLen)

	s := &AppState{
		Store:       store,
		Platform:    platform,
		Inv:         inv,
		Cfg:         cfg,
		UpHistory:   upHist,
		DownHistory: downHist,
		Proxies:     map[string]mihomo.Proxy{},
	}
	s.manager = mihomo.NewManager(func(line string) {
		s.pushLog(mihomo.LogEntry{
			Time:    time.Now(),
			Type:    "info",
			Payload: "[core] " + line,
		})
	}, s.coreExited)

	// Detect existing mihomo binary if none configured yet.
	if cfg.Core.BinaryPath == "" {
		if found := mihomo.DetectBinary("", store.CoresDir()); found != "" {
			_ = store.Update(func(c *config.AppConfig) {
				c.Core.BinaryPath = found
			})
			s.Cfg = store.Config()
		}
	}
	s.CoreStatus = s.manager.Status()
	return s
}

func (s *AppState) wake() {
	if s.Inv != nil {
		s.Inv.Invalidate()
	}
}

// PushToast safely queues a toast notification from any goroutine.
func (s *AppState) PushToast(title, body string, kind ui.ToastKind) {
	s.mu.Lock()
	s.inToasts = append(s.inToasts, ToastMsg{Title: title, Body: body, Kind: kind})
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) pushLog(e mihomo.LogEntry) {
	s.mu.Lock()
	if len(s.inLogs) > MaxLogEntries {
		s.inLogs = s.inLogs[len(s.inLogs)-MaxLogEntries:]
	}
	s.inLogs = append(s.inLogs, e)
	s.mu.Unlock()
	s.wake()
}

// Drain copies all queued background updates into UI-thread state.
// Must be called from Config.OnWake on the window thread.
func (s *AppState) Drain(toaster *ui.Toaster) {
	s.mu.Lock()
	dirtyCfg := s.dirtyCfg
	s.dirtyCfg = false
	coreStatus := s.inCoreStatus
	s.inCoreStatus = nil
	coreConfig := s.inCoreConfig
	s.inCoreConfig = nil
	traffic := s.inTraffic
	s.inTraffic = nil
	memory := s.inMemory
	s.inMemory = nil
	proxies := s.inProxies
	s.inProxies = nil
	rules := s.inRules
	s.inRules = nil
	conns := s.inConns
	s.inConns = nil
	logs := s.inLogs
	s.inLogs = nil
	toasts := s.inToasts
	s.inToasts = nil
	clearBusy := s.inClearBusy
	s.inClearBusy = false
	clearCore := s.inClearCore
	s.inClearCore = false
	testingGrp := s.inTestingGrp
	s.inTestingGrp = nil
	testingPrx := s.inTestingPrx
	s.inTestingPrx = nil
	s.mu.Unlock()

	if dirtyCfg {
		s.Cfg = s.Store.Config()
	}
	if clearBusy {
		s.BusyProfileID = ""
	}
	if clearCore {
		s.BusyCore = false
	}
	if testingGrp != nil {
		s.TestingGroup = *testingGrp
	}
	if testingPrx != nil {
		s.TestingProxy = *testingPrx
	}
	if coreStatus != nil {
		s.CoreStatus = *coreStatus
	}
	if coreConfig != nil {
		s.CoreConfig = *coreConfig
	}
	if len(traffic) > 0 {
		for _, t := range traffic {
			s.TrafficUp = t.Up
			s.TrafficDown = t.Down
			copy(s.UpHistory, s.UpHistory[1:])
			copy(s.DownHistory, s.DownHistory[1:])
			// Store in KB/s for crisp chart scaling
			s.UpHistory[len(s.UpHistory)-1] = float32(t.Up) / 1024.0
			s.DownHistory[len(s.DownHistory)-1] = float32(t.Down) / 1024.0
		}
		s.TrafficVer++
	}
	if s.CoreStatus.State != mihomo.StateRunning && s.CoreStatus.State != mihomo.StateExternal {
		s.MemoryInuse = 0
	} else if memory != nil {
		s.MemoryInuse = memory.Inuse
	}
	if proxies != nil {
		s.Proxies = proxies
		s.ProxyGroups = buildProxyGroups(proxies)
	}
	if rules != nil {
		s.Rules = rules
	}
	if conns != nil {
		s.updateConnections(*conns)
	}
	if len(logs) > 0 && !s.LogsPaused {
		s.Logs = append(s.Logs, logs...)
		if len(s.Logs) > MaxLogEntries {
			s.Logs = s.Logs[len(s.Logs)-MaxLogEntries:]
		}
	}
	if toaster != nil {
		for _, t := range toasts {
			toaster.Show(t.Title, t.Body, t.Kind)
		}
	}
}

func (s *AppState) updateConnections(snap mihomo.ConnectionsSnapshot) {
	// Track newly closed connections by comparing previous ActiveConns against incoming snapshot.
	alive := make(map[string]struct{}, len(snap.Connections))
	for _, c := range snap.Connections {
		alive[c.ID] = struct{}{}
	}
	for _, prev := range s.ActiveConns {
		if _, ok := alive[prev.ID]; !ok {
			s.ClosedConns = append([]mihomo.Connection{prev}, s.ClosedConns...)
		}
	}
	if len(s.ClosedConns) > MaxClosedConns {
		s.ClosedConns = s.ClosedConns[:MaxClosedConns]
	}
	s.ActiveConns = snap.Connections
	s.TotalUp = snap.UploadTotal
	s.TotalDown = snap.DownloadTotal
	if snap.Memory > 0 {
		s.MemoryInuse = snap.Memory
	}
}

// StopStreams cancels all active Mihomo WebSocket streaming goroutines.
func (s *AppState) StopStreams() {
	s.mu.Lock()
	cancel := s.streamCancel
	s.streamCancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// StartStreams opens resilient WebSocket loops for /traffic, /memory, /connections, and /logs.
func (s *AppState) StartStreams(cli *mihomo.Client) {
	s.StopStreams()
	if cli == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.streamCancel = cancel
	s.mu.Unlock()

	runLoop := func(fn func(context.Context) error) {
		for {
			if ctx.Err() != nil {
				return
			}
			_ = fn(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}

	go runLoop(func(c context.Context) error {
		return cli.StreamTraffic(c, func(sample mihomo.TrafficSample) {
			s.mu.Lock()
			s.inTraffic = append(s.inTraffic, sample)
			if len(s.inTraffic) > 8 {
				s.inTraffic = s.inTraffic[len(s.inTraffic)-8:]
			}
			s.mu.Unlock()
			s.wake()
		})
	})

	go runLoop(func(c context.Context) error {
		return cli.StreamMemory(c, func(sample mihomo.MemorySample) {
			s.mu.Lock()
			cp := sample
			s.inMemory = &cp
			s.mu.Unlock()
			s.wake()
		})
	})

	go runLoop(func(c context.Context) error {
		return cli.StreamConnections(c, func(snap mihomo.ConnectionsSnapshot) {
			s.mu.Lock()
			cp := snap
			s.inConns = &cp
			s.mu.Unlock()
			s.wake()
		})
	})

	go runLoop(func(c context.Context) error {
		level := s.Store.Config().Core.LogLevel
		return cli.StreamLogs(c, level, func(entry mihomo.LogEntry) {
			s.pushLog(entry)
		})
	})
}

// RefreshAllAsync fetches /configs, /proxies, and /rules from the active Mihomo client.
func (s *AppState) RefreshAllAsync() {
	cli := s.manager.Client()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		if cc, err := cli.GetConfig(ctx); err == nil {
			s.mu.Lock()
			s.inCoreConfig = &cc
			s.mu.Unlock()
		}
		if proxies, err := cli.Proxies(ctx); err == nil {
			s.mu.Lock()
			s.inProxies = proxies
			s.mu.Unlock()
		}
		if rules, err := cli.Rules(ctx); err == nil {
			s.mu.Lock()
			s.inRules = rules
			s.mu.Unlock()
		}
		s.wake()
	}()
}

// SetOutboundMode updates config + patches Mihomo's mode ("rule", "global", "direct").
func (s *AppState) SetOutboundMode(mode string) {
	_ = s.Store.Update(func(c *config.AppConfig) {
		c.Core.Mode = mode
	})
	s.Cfg = s.Store.Config()

	cli := s.manager.Client()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := cli.PatchConfig(ctx, map[string]any{"mode": mode}); err != nil {
			s.PushToast("Mode Switch Failed", err.Error(), ui.ToastError)
			return
		}
		s.RefreshAllAsync()
	}()
}

// SelectProxyAsync switches the active node inside a selector proxy group.
func (s *AppState) SelectProxyAsync(group, node string) {
	// Optimistic update on UI thread for instant responsiveness.
	if p, ok := s.Proxies[group]; ok {
		p.Now = node
		s.Proxies[group] = p
		s.ProxyGroups = buildProxyGroups(s.Proxies)
	}
	cli := s.manager.Client()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cli.SelectProxy(ctx, group, node); err != nil {
			s.PushToast("Switch Proxy Failed", err.Error(), ui.ToastError)
		}
		s.RefreshAllAsync()
	}()
}

// TestProxyDelayAsync probes latency of one node.
func (s *AppState) TestProxyDelayAsync(name string) {
	cli := s.manager.Client()
	if cli == nil {
		s.PushToast("Core Offline", "Start or connect Mihomo first", ui.ToastWarning)
		return
	}
	s.TestingProxy = name
	cfg := s.Cfg.Core
	go func() {
		defer func() {
			empty := ""
			s.mu.Lock()
			s.inTestingPrx = &empty
			s.mu.Unlock()
			s.wake()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.DelayTimeoutMs+1500)*time.Millisecond)
		defer cancel()
		delay, err := cli.ProxyDelay(ctx, name, cfg.DelayTestURL, cfg.DelayTimeoutMs)
		if err != nil {
			s.PushToast(name, "Timeout / unreachable", ui.ToastWarning)
		} else {
			s.PushToast(name, fmt.Sprintf("Latency: %d ms", delay), ui.ToastSuccess)
		}
		s.RefreshAllAsync()
	}()
}

// TestGroupDelayAsync probes latency of every node in a group.
func (s *AppState) TestGroupDelayAsync(group string) {
	cli := s.manager.Client()
	if cli == nil {
		s.PushToast("Core Offline", "Start or connect Mihomo first", ui.ToastWarning)
		return
	}
	s.TestingGroup = group
	cfg := s.Cfg.Core
	go func() {
		defer func() {
			empty := ""
			s.mu.Lock()
			s.inTestingGrp = &empty
			s.mu.Unlock()
			s.wake()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.DelayTimeoutMs+3000)*time.Millisecond)
		defer cancel()
		res, err := cli.GroupDelay(ctx, group, cfg.DelayTestURL, cfg.DelayTimeoutMs)
		if err != nil {
			s.PushToast("Delay Test", err.Error(), ui.ToastError)
		} else {
			s.PushToast(group, fmt.Sprintf("Tested %d nodes", len(res)), ui.ToastSuccess)
		}
		s.RefreshAllAsync()
	}()
}

// DownloadProfileAsync imports or refreshes a remote subscription URL.
func (s *AppState) DownloadProfileAsync(rawURL, name, existingID string) {
	s.BusyProfileID = existingID
	if s.BusyProfileID == "" {
		s.BusyProfileID = "__import__"
	}
	go func() {
		defer func() {
			s.mu.Lock()
			s.inClearBusy = true
			s.dirtyCfg = true
			s.mu.Unlock()
			s.wake()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		meta, err := s.Store.DownloadProfile(ctx, rawURL, name, existingID)
		if err != nil {
			s.PushToast("Subscription Failed", err.Error(), ui.ToastError)
			return
		}
		s.PushToast("Profile Updated", meta.Name, ui.ToastSuccess)
		if s.Store.Config().ActiveProfile == meta.ID {
			s.ReloadActiveProfileAsync()
		}
	}()
}

// ActivateProfile switches the active profile and reloads Mihomo if running.
func (s *AppState) ActivateProfile(id string) {
	_ = s.Store.Update(func(c *config.AppConfig) {
		c.ActiveProfile = id
	})
	s.Cfg = s.Store.Config()
	s.ReloadActiveProfileAsync()
}

// ReloadActiveProfileAsync regenerates work/config.yaml and sends PUT /configs?force=true to Mihomo.
func (s *AppState) ReloadActiveProfileAsync() {
	go func() {
		s.runtimeMu.Lock()
		defer s.runtimeMu.Unlock()
		s.lifecycleMu.Lock()
		if s.shutdownDone != nil {
			s.lifecycleMu.Unlock()
			return
		}
		if s.coreTask != nil {
			s.lifecycleMu.Unlock()
			s.PushToast("Profile Not Reloaded", "Try again after the core finishes starting or stopping.", ui.ToastWarning)
			return
		}
		cli := s.manager.Client()
		cfg := s.Store.Config()
		if s.managedSession != 0 {
			// A port edited in Settings takes effect on core restart, not a profile reload.
			cfg.Core.MixedPort = s.managedProxyPort
		}
		s.lifecycleMu.Unlock()
		ipcPath := ""
		if cfg.Core.UseIPC && !cfg.Core.ExternalMode {
			ipcPath = s.Platform.DefaultIPCPath()
		}
		outPath, err := s.Store.GenerateRuntimeConfig(cfg, ipcPath)
		if err != nil {
			s.PushToast("Config Merge Failed", err.Error(), ui.ToastError)
			return
		}
		if cli == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := cli.ReloadConfig(ctx, outPath); err != nil {
			s.PushToast("Reload Failed", err.Error(), ui.ToastError)
			return
		}
		s.PushToast("Config Reloaded", "Active profile applied to Mihomo", ui.ToastSuccess)
		s.RefreshAllAsync()
	}()
}

// CloseConnectionAsync closes a single active connection.
func (s *AppState) CloseConnectionAsync(id string) {
	cli := s.manager.Client()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = cli.CloseConnection(ctx, id)
	}()
}

// CloseAllConnectionsAsync closes every active connection.
func (s *AppState) CloseAllConnectionsAsync() {
	cli := s.manager.Client()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := cli.CloseAllConnections(ctx); err != nil {
			s.PushToast("Close Connections", err.Error(), ui.ToastError)
			return
		}
		s.PushToast("Connections Closed", "All active connections terminated", ui.ToastInfo)
	}()
}

// ActiveProfileMeta returns the currently selected profile metadata, if any.
func (s *AppState) ActiveProfileMeta() (config.ProfileMeta, bool) {
	for _, p := range s.Cfg.Profiles {
		if p.ID == s.Cfg.ActiveProfile {
			return p, true
		}
	}
	return config.ProfileMeta{}, false
}

// buildProxyGroups orders proxy groups cleanly (following GLOBAL.All order when present).
func buildProxyGroups(proxies map[string]mihomo.Proxy) []ProxyGroupView {
	if len(proxies) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var order []string
	if g, ok := proxies["GLOBAL"]; ok {
		for _, name := range g.All {
			if p, exists := proxies[name]; exists && p.IsGroup() && !p.Hidden && !seen[name] {
				seen[name] = true
				order = append(order, name)
			}
		}
	}
	var rest []string
	for name, p := range proxies {
		if name == "GLOBAL" || seen[name] || !p.IsGroup() || p.Hidden {
			continue
		}
		rest = append(rest, name)
	}
	sort.Strings(rest)
	order = append(order, rest...)

	groups := make([]ProxyGroupView, 0, len(order))
	for _, gname := range order {
		gp := proxies[gname]
		members := make([]mihomo.Proxy, 0, len(gp.All))
		for _, mname := range gp.All {
			if mp, ok := proxies[mname]; ok {
				members = append(members, mp)
			} else {
				members = append(members, mihomo.Proxy{Name: mname, Type: "Unknown"})
			}
		}
		groups = append(groups, ProxyGroupView{
			Name:    gp.Name,
			Type:    gp.Type,
			Now:     gp.Now,
			Members: members,
		})
	}
	return groups
}

// MatchQuery performs a case-insensitive substring check across candidate fields.
func MatchQuery(query string, fields ...string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}
