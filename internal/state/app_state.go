package state

import (
	"context"
	"errors"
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
	Title   string
	Body    string
	Kind    ui.ToastKind
	session context.Context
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
	preview  bool

	// runtimeMu serializes core transitions and profile application. When both
	// are needed, acquire runtimeMu before lifecycleMu.
	runtimeMu        sync.Mutex
	lifecycleMu      sync.Mutex
	coreTask         chan struct{}
	cancelCoreStart  context.CancelFunc
	shutdownDone     chan struct{}
	managedSession   uint64
	managedProxyPort int
	managedEndpoint  mihomo.Endpoint
	profileTask      chan struct{}
	profilePending   bool
	profileManual    bool
	profileApply     ProfileApplySnapshot
	proxyHold        bool
	proxyRecovery    bool
	proxySuppressed  bool

	// --- UI-thread-only fields (mutated ONLY in Drain or UI event handlers) ---
	Cfg            config.AppConfig
	CoreStatus     mihomo.StatusSnapshot
	CoreConfig     mihomo.CoreConfig
	ProfileApply   ProfileApplySnapshot
	TrafficUp      int64
	TrafficDown    int64
	UpHistory      []float32
	DownHistory    []float32
	TrafficVer     uint32
	MemoryInuse    int64
	TotalUp        int64
	TotalDown      int64
	Proxies        map[string]mihomo.Proxy
	ProxyGroups    []ProxyGroupView
	Rules          []mihomo.Rule
	ActiveConns    []mihomo.Connection
	ClosedConns    []mihomo.Connection
	Logs           []mihomo.LogEntry
	LogsPaused     bool
	TestingGroup   string
	TestingProxy   string
	FlushingFakeIP bool
	BusyProfileID  string
	BusyProfiles   map[string]bool
	BusyCore       bool

	testingGroupSession   context.Context
	testingProxySession   context.Context
	flushingFakeIPSession context.Context

	// --- Background-to-UI inbox (protected by mu) ---
	mu                 sync.Mutex
	proxyStatus        SysProxyStatus
	tunLastError       string
	inFlightProfiles   map[string]struct{}
	schedulerStop      chan struct{}
	schedulerDone      chan struct{}
	streamCancel       context.CancelFunc
	streamCtx          context.Context
	streamClient       *mihomo.Client
	refreshCancel      context.CancelFunc
	inResetCore        bool
	dirtyCfg           bool
	inCoreStatus       *mihomo.StatusSnapshot
	inCoreConfig       *mihomo.CoreConfig
	inProfileApply     *ProfileApplySnapshot
	inTraffic          []mihomo.TrafficSample
	inMemory           *mihomo.MemorySample
	inProxies          map[string]mihomo.Proxy
	inRules            []mihomo.Rule
	inConns            *mihomo.ConnectionsSnapshot
	inLogs             []mihomo.LogEntry
	inToasts           []ToastMsg
	inClearBusy        bool
	inDirtyBusy        bool
	inClearCore        bool
	inTestingGrp       bool
	inTestingPrx       bool
	inClearFlushFakeIP bool
	onStatusReady      func()
}

// New creates an AppState wired to the given Store, Platform, and Invalidator.
func New(store *config.Store, platform sys.Platform, inv *app.Invalidator) *AppState {
	return newAppState(store, platform, inv, false)
}

// NewPreview creates an AppState that cannot start or connect to a core.
func NewPreview(store *config.Store, platform sys.Platform, inv *app.Invalidator) *AppState {
	return newAppState(store, platform, inv, true)
}

func newAppState(store *config.Store, platform sys.Platform, inv *app.Invalidator, preview bool) *AppState {
	if inv == nil {
		inv = &app.Invalidator{}
	}
	cfg := store.Config()
	upHist := make([]float32, TrafficHistoryLen)
	downHist := make([]float32, TrafficHistoryLen)

	s := &AppState{
		Store:            store,
		Platform:         platform,
		Inv:              inv,
		preview:          preview,
		Cfg:              cfg,
		UpHistory:        upHist,
		DownHistory:      downHist,
		Proxies:          map[string]mihomo.Proxy{},
		BusyProfiles:     map[string]bool{},
		inFlightProfiles: map[string]struct{}{},
	}
	s.manager = mihomo.NewManager(func(line string) {
		s.pushLog(mihomo.LogEntry{
			Time:    time.Now(),
			Type:    "info",
			Payload: "[core] " + line,
		})
	}, s.coreExited)

	// Detect existing mihomo binary if none configured yet.
	if !preview && cfg.Core.BinaryPath == "" {
		if found := mihomo.DetectBinary("", store.CoresDir()); found != "" {
			_ = store.Update(func(c *config.AppConfig) {
				c.Core.BinaryPath = found
			})
			s.Cfg = store.Config()
		}
	}
	if !preview && platform != nil {
		if enabled, err := platform.GetAutoStart(); err == nil && enabled != s.Cfg.AutoStart {
			if err := store.Update(func(c *config.AppConfig) {
				c.AutoStart = enabled
			}); err == nil {
				s.Cfg = store.Config()
			} else {
				s.Cfg.AutoStart = enabled
			}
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
	s.appendLog(e)
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) appendLog(e mihomo.LogEntry) {
	if len(s.inLogs) > MaxLogEntries {
		s.inLogs = s.inLogs[len(s.inLogs)-MaxLogEntries:]
	}
	s.inLogs = append(s.inLogs, e)
}

// Drain copies all queued background updates into UI-thread state.
// Must be called from Config.OnWake on the window thread.
func (s *AppState) Drain(toaster *ui.Toaster) {
	s.mu.Lock()
	dirtyCfg := s.dirtyCfg
	s.dirtyCfg = false
	coreStatus := s.inCoreStatus
	s.inCoreStatus = nil
	resetCore := s.inResetCore
	s.inResetCore = false
	coreConfig := s.inCoreConfig
	s.inCoreConfig = nil
	profileApply := s.inProfileApply
	s.inProfileApply = nil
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
	dirtyBusy := s.inDirtyBusy
	s.inDirtyBusy = false
	clearCore := s.inClearCore
	s.inClearCore = false
	clearGroupDelay, clearProxyDelay := s.inTestingGrp, s.inTestingPrx
	s.inTestingGrp, s.inTestingPrx = false, false
	clearFlushFakeIP := s.inClearFlushFakeIP
	s.inClearFlushFakeIP = false
	var busySnapshot map[string]bool
	if dirtyBusy || clearBusy {
		busySnapshot = make(map[string]bool, len(s.inFlightProfiles))
		for id := range s.inFlightProfiles {
			busySnapshot[id] = true
		}
	}
	streamCtx := s.streamCtx
	s.mu.Unlock()

	if busySnapshot != nil {
		s.BusyProfiles = busySnapshot
	}
	if dirtyCfg {
		s.Cfg = s.Store.Config()
	}
	if clearBusy {
		s.BusyProfileID = ""
	} else if dirtyBusy && s.BusyProfileID != "" && !s.BusyProfiles[s.BusyProfileID] {
		s.BusyProfileID = ""
		for id := range s.BusyProfiles {
			s.BusyProfileID = id
			break
		}
	}
	if clearCore {
		s.BusyCore = false
	}
	if clearGroupDelay || s.testingGroupSession != streamCtx {
		s.TestingGroup, s.testingGroupSession = "", nil
	}
	if clearProxyDelay || s.testingProxySession != streamCtx {
		s.TestingProxy, s.testingProxySession = "", nil
	}
	if clearFlushFakeIP || s.flushingFakeIPSession != streamCtx {
		s.FlushingFakeIP, s.flushingFakeIPSession = false, nil
	}
	if coreStatus != nil {
		s.CoreStatus = *coreStatus
	}
	if profileApply != nil {
		s.ProfileApply = *profileApply
	}
	if resetCore {
		s.CoreConfig = mihomo.CoreConfig{}
		s.TrafficUp, s.TrafficDown, s.TotalUp, s.TotalDown, s.MemoryInuse = 0, 0, 0, 0, 0
		clear(s.UpHistory)
		clear(s.DownHistory)
		s.TrafficVer++
		s.Proxies, s.ProxyGroups, s.Rules = nil, nil, nil
		s.ActiveConns, s.ClosedConns = nil, nil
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
			if t.session == nil || t.session == streamCtx {
				toaster.Show(t.Title, t.Body, t.Kind)
			}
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

// StopStreams cancels the active Mihomo streams and refresh.
func (s *AppState) StopStreams() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streamCancel != nil {
		s.streamCancel()
		s.streamCancel, s.streamCtx, s.streamClient, s.refreshCancel = nil, nil, nil, nil
	}
	s.inResetCore = true
	s.inTestingGrp, s.inTestingPrx, s.inClearFlushFakeIP = false, false, false
	s.inCoreConfig, s.inTraffic, s.inMemory, s.inProxies, s.inRules, s.inConns = nil, nil, nil, nil, nil, nil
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
	s.streamCtx = ctx
	s.streamClient = cli
	s.mu.Unlock()
	callbacks := s.newStreamCallbacks(ctx)

	runLoop := func(fn func(context.Context) error) {
		for {
			if ctx.Err() != nil {
				return
			}
			if fn(ctx) == context.Canceled {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}

	go runLoop(func(c context.Context) error { return cli.StreamTraffic(c, callbacks.traffic) })
	go runLoop(func(c context.Context) error { return cli.StreamMemory(c, callbacks.memory) })
	go runLoop(func(c context.Context) error { return cli.StreamConnections(c, callbacks.connections) })
	go runLoop(func(c context.Context) error { return cli.StreamLogs(c, s.Store.Config().Core.LogLevel, callbacks.log) })
}

type streamCallbacks struct {
	traffic     func(mihomo.TrafficSample)
	memory      func(mihomo.MemorySample)
	connections func(mihomo.ConnectionsSnapshot)
	log         func(mihomo.LogEntry)
}

func (s *AppState) newStreamCallbacks(ctx context.Context) streamCallbacks {
	publish := func(update func()) {
		s.mu.Lock()
		if ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		update()
		s.mu.Unlock()
		s.wake()
	}
	return streamCallbacks{
		traffic: func(sample mihomo.TrafficSample) {
			publish(func() {
				s.inTraffic = append(s.inTraffic, sample)
				if len(s.inTraffic) > 8 {
					s.inTraffic = s.inTraffic[len(s.inTraffic)-8:]
				}
			})
		},
		memory: func(sample mihomo.MemorySample) {
			publish(func() { s.inMemory = &sample })
		},
		connections: func(snap mihomo.ConnectionsSnapshot) {
			publish(func() { s.inConns = &snap })
		},
		log: func(entry mihomo.LogEntry) {
			publish(func() { s.appendLog(entry) })
		},
	}
}

// RefreshAllAsync fetches /configs, /proxies, and /rules, superseding any older refresh.
func (s *AppState) RefreshAllAsync() {
	s.refreshAllAsync(nil)
}

func (s *AppState) refreshAllAsync(checkedConfig *mihomo.CoreConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshAllLocked(checkedConfig)
}

func (s *AppState) refreshAllLocked(checkedConfig *mihomo.CoreConfig) {
	cli := s.streamClient
	if cli == nil {
		return
	}
	if s.refreshCancel != nil {
		s.refreshCancel()
	}
	refreshCtx, cancelRefresh := context.WithCancel(s.streamCtx)
	s.refreshCancel = cancelRefresh
	// Publish a verified config without waiting for the proxy and rule requests.
	s.inCoreConfig, s.inProxies, s.inRules = checkedConfig, nil, nil

	go func() {
		defer cancelRefresh()
		ctx, cancel := context.WithTimeout(refreshCtx, 6*time.Second)
		defer cancel()

		var nextConfig *mihomo.CoreConfig
		if checkedConfig == nil {
			if cc, err := cli.GetConfig(ctx); err == nil {
				nextConfig = &cc
			}
		}
		proxies, proxyErr := cli.Proxies(ctx)
		rules, rulesErr := cli.Rules(ctx)
		s.mu.Lock()
		// A request deadline can leave partial results; superseding or stopping cannot.
		if refreshCtx.Err() != nil {
			s.mu.Unlock()
			return
		}
		if nextConfig != nil {
			s.inCoreConfig = nextConfig
		}
		if proxyErr == nil {
			s.inProxies = proxies
		}
		if rulesErr == nil {
			s.inRules = rules
		}
		s.mu.Unlock()
		s.wake()
	}()
}

func (s *AppState) controllerSession() (context.Context, *mihomo.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streamCtx, s.streamClient
}

func (s *AppState) finishControllerOperation(session context.Context, toast ToastMsg, refresh bool, clearDelay *bool) {
	s.mu.Lock()
	if session != s.streamCtx {
		s.mu.Unlock()
		return
	}
	notify := toast != (ToastMsg{})
	if notify {
		toast.session = session
		s.inToasts = append(s.inToasts, toast)
	}
	if clearDelay != nil {
		*clearDelay = true
	}
	if refresh {
		// Keep the session check and refresh scheduling atomic with StopStreams.
		s.refreshAllLocked(nil)
	}
	s.mu.Unlock()
	if notify || clearDelay != nil {
		s.wake()
	}
}

// SetOutboundMode updates config + patches Mihomo's mode ("rule", "global", "direct").
func (s *AppState) SetOutboundMode(mode string) {
	_ = s.Store.Update(func(c *config.AppConfig) {
		c.Core.SetMode(mode)
	})
	s.Cfg = s.Store.Config()

	session, cli := s.controllerSession()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := cli.PatchConfig(ctx, map[string]any{"mode": mode}); err != nil {
			s.finishControllerOperation(session, ToastMsg{Title: "Mode Switch Failed", Body: err.Error(), Kind: ui.ToastError}, false, nil)
			return
		}
		s.finishControllerOperation(session, ToastMsg{}, true, nil)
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
	session, cli := s.controllerSession()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var toast ToastMsg
		if err := cli.SelectProxy(ctx, group, node); err != nil {
			toast = ToastMsg{Title: "Switch Proxy Failed", Body: err.Error(), Kind: ui.ToastError}
		}
		s.finishControllerOperation(session, toast, true, nil)
	}()
}

// TestProxyDelayAsync probes latency of one node.
func (s *AppState) TestProxyDelayAsync(name string) {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast("Core Offline", "Start or connect Mihomo first", ui.ToastWarning)
		return
	}
	s.TestingProxy, s.testingProxySession = name, session
	go s.testProxyDelay(session, cli, name, s.Cfg.Core)
}

func (s *AppState) testProxyDelay(session context.Context, cli *mihomo.Client, name string, cfg config.CoreSettings) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.DelayTimeoutMs+1500)*time.Millisecond)
	defer cancel()
	delay, err := cli.ProxyDelay(ctx, name, cfg.DelayTestURL, cfg.DelayTimeoutMs)
	toast := ToastMsg{Title: name, Body: "Timeout / unreachable", Kind: ui.ToastWarning}
	if err == nil {
		toast.Body, toast.Kind = fmt.Sprintf("Latency: %d ms", delay), ui.ToastSuccess
	}
	s.finishControllerOperation(session, toast, true, &s.inTestingPrx)
}

// TestGroupDelayAsync probes latency of every node in a group.
func (s *AppState) TestGroupDelayAsync(group string) {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast("Core Offline", "Start or connect Mihomo first", ui.ToastWarning)
		return
	}
	s.TestingGroup, s.testingGroupSession = group, session
	cfg := s.Cfg.Core
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.DelayTimeoutMs+3000)*time.Millisecond)
		defer cancel()
		res, err := cli.GroupDelay(ctx, group, cfg.DelayTestURL, cfg.DelayTimeoutMs)
		var toast ToastMsg
		if err != nil {
			toast = ToastMsg{Title: "Delay Test", Body: err.Error(), Kind: ui.ToastError}
		} else {
			toast = ToastMsg{Title: group, Body: fmt.Sprintf("Tested %d nodes", len(res)), Kind: ui.ToastSuccess}
		}
		s.finishControllerOperation(session, toast, true, &s.inTestingGrp)
	}()
}

// IsProfileBusy reports whether a profile (or "__import__") currently has an in-flight download.
func (s *AppState) IsProfileBusy(id string) bool {
	if s.BusyProfileID == id {
		return true
	}
	return s.BusyProfiles[id]
}

// DownloadProfileAsync imports or refreshes a remote subscription URL.
// Concurrent requests for the same profile ID (or import slot) are deduplicated.
func (s *AppState) DownloadProfileAsync(rawURL, name, existingID string) {
	s.downloadProfileAsync(rawURL, name, existingID, false)
}

func (s *AppState) downloadProfileAsync(rawURL, name, existingID string, scheduled bool) bool {
	key := existingID
	if key == "" {
		key = "__import__"
	}
	s.mu.Lock()
	if s.inFlightProfiles == nil {
		s.inFlightProfiles = make(map[string]struct{})
	}
	if _, busy := s.inFlightProfiles[key]; busy {
		s.mu.Unlock()
		return false
	}
	s.inFlightProfiles[key] = struct{}{}
	s.inDirtyBusy = true
	s.mu.Unlock()

	if !scheduled {
		s.BusyProfileID = key
		if s.BusyProfiles == nil {
			s.BusyProfiles = make(map[string]bool)
		}
		s.BusyProfiles[key] = true
	} else {
		s.wake()
	}

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.inFlightProfiles, key)
			s.inDirtyBusy = true
			if len(s.inFlightProfiles) == 0 {
				s.inClearBusy = true
			}
			s.dirtyCfg = true
			s.mu.Unlock()
			s.wake()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		meta, err := s.Store.DownloadProfile(ctx, rawURL, name, existingID)
		if err != nil {
			title := "Subscription Failed"
			if scheduled {
				title = "Scheduled Update Failed"
			}
			s.PushToast(title, err.Error(), ui.ToastError)
			return
		}
		title := "Profile Updated"
		if scheduled {
			title = "Profile Auto-Updated"
		}
		s.PushToast(title, meta.Name, ui.ToastSuccess)
		if s.Store.Config().ActiveProfile == meta.ID {
			s.queueProfileApply(false)
		}
	}()
	return true
}

// FlushFakeIPAsync calls POST /cache/fakeip/flush on the active Mihomo controller.
func (s *AppState) FlushFakeIPAsync() {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast("Core Offline", "Start or connect Mihomo first", ui.ToastWarning)
		return
	}
	s.FlushingFakeIP, s.flushingFakeIPSession = true, session
	go s.flushFakeIP(session, cli)
}

func (s *AppState) flushFakeIP(session context.Context, cli *mihomo.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := cli.FlushFakeIP(ctx)
	toast := ToastMsg{
		Title: "Fake-IP Cache Flushed",
		Body:  "Cleared Mihomo fake-IP DNS mappings.",
		Kind:  ui.ToastSuccess,
	}
	if errors.Is(err, mihomo.ErrUnsupported) {
		toast = ToastMsg{
			Title: "Fake-IP Flush Unsupported",
			Body:  "Active Mihomo core does not support POST /cache/fakeip/flush.",
			Kind:  ui.ToastWarning,
		}
	} else if err != nil {
		toast = ToastMsg{
			Title: "Fake-IP Flush Failed",
			Body:  err.Error(),
			Kind:  ui.ToastError,
		}
	}
	s.finishControllerOperation(session, toast, false, &s.inClearFlushFakeIP)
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
	session, cli := s.controllerSession()
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		toast := ToastMsg{Title: "Connections Closed", Body: "All active connections terminated", Kind: ui.ToastInfo}
		if err := cli.CloseAllConnections(ctx); err != nil {
			toast = ToastMsg{Title: "Close Connections", Body: err.Error(), Kind: ui.ToastError}
		}
		s.finishControllerOperation(session, toast, false, nil)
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

func (s *AppState) hasLiveCoreConfig() bool {
	return (s.CoreStatus.State == mihomo.StateRunning || s.CoreStatus.State == mihomo.StateExternal) &&
		s.CoreConfig.Mode != ""
}

// EffectiveCoreMode returns the active outbound mode, reflecting Mihomo's runtime mode
// when the user has not explicitly overridden mode in Shine's UI.
func (s *AppState) EffectiveCoreMode() string {
	if s.Cfg.Core.Explicit.Mode != nil && *s.Cfg.Core.Explicit.Mode != "" {
		return *s.Cfg.Core.Explicit.Mode
	}
	if s.hasLiveCoreConfig() {
		switch m := strings.ToLower(strings.TrimSpace(s.CoreConfig.Mode)); m {
		case "rule", "global", "direct":
			return m
		}
	}
	return s.Cfg.Core.Mode
}

// EffectiveAllowLAN returns the active allow-lan setting, reflecting Mihomo's runtime
// config when not explicitly overridden in Shine's UI.
func (s *AppState) EffectiveAllowLAN() bool {
	if s.Cfg.Core.Explicit.AllowLAN != nil {
		return *s.Cfg.Core.Explicit.AllowLAN
	}
	if s.hasLiveCoreConfig() {
		return s.CoreConfig.AllowLAN
	}
	return s.Cfg.Core.AllowLAN
}

// EffectiveIPv6 returns the active ipv6 setting, reflecting Mihomo's runtime config
// when not explicitly overridden in Shine's UI.
func (s *AppState) EffectiveIPv6() bool {
	if s.Cfg.Core.Explicit.IPv6 != nil {
		return *s.Cfg.Core.Explicit.IPv6
	}
	if s.hasLiveCoreConfig() {
		return s.CoreConfig.IPv6
	}
	return s.Cfg.Core.IPv6
}

// EffectiveLogLevel returns the active log-level setting, reflecting Mihomo's runtime
// config when not explicitly overridden in Shine's UI.
func (s *AppState) EffectiveLogLevel() string {
	if s.Cfg.Core.Explicit.LogLevel != nil && *s.Cfg.Core.Explicit.LogLevel != "" {
		return *s.Cfg.Core.Explicit.LogLevel
	}
	if s.hasLiveCoreConfig() {
		if lvl := strings.ToLower(strings.TrimSpace(s.CoreConfig.LogLevel)); lvl != "" {
			return lvl
		}
	}
	return s.Cfg.Core.LogLevel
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
