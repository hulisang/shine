package state

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"shine/internal/appupdate"
	"shine/internal/config"
	"shine/internal/geodata"
	"shine/internal/i18n"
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
	session uint64
}

type connTrafficSample struct {
	download int64
	upload   int64
	at       time.Time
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
	Store             *config.Store
	Platform          sys.Platform
	Inv               *app.Invalidator
	manager           coreManager
	coreReleaseClient mihomo.ReleaseClient
	preview           bool
	english           atomic.Bool

	// runtimeMu serializes core transitions and profile application. When both
	// are needed, acquire runtimeMu before lifecycleMu.
	runtimeMu                sync.Mutex
	lifecycleMu              sync.Mutex
	corePatchMu              sync.Mutex
	coreDownloadMu           sync.Mutex
	coreDownloadTask         chan struct{}
	cancelCoreDownload       context.CancelFunc
	coreTask                 chan struct{}
	cancelCoreStart          context.CancelFunc
	shutdownDone             chan struct{}
	managedSession           uint64
	managedProxyPort         int
	managedEndpoint          mihomo.Endpoint
	profileTask              chan struct{}
	profilePending           bool
	profileManual            bool
	profileApply             ProfileApplySnapshot
	proxyHold                bool
	proxyRecovery            bool
	proxySuppressed          bool
	pacServer                *localPACServer
	pacServerGen             uint64
	autoRestartCount         int
	autoRestartPending       bool
	autoRestartHalted        bool
	autoRestartGen           uint64
	autoRestartTimer         *time.Timer
	autoRestartStableTimer   *time.Timer
	autoRestartDeferredProxy bool
	autoRestartDelays        []time.Duration
	autoRestartStableWindow  time.Duration

	// --- UI-thread-only fields (mutated ONLY in Drain or UI event handlers) ---
	Cfg                   config.AppConfig
	CoreStatus            mihomo.StatusSnapshot
	CoreConfig            mihomo.CoreConfig
	ProfileApply          ProfileApplySnapshot
	TrafficUp             int64
	TrafficDown           int64
	UpHistory             []float32
	DownHistory           []float32
	TrafficVer            uint32
	MemoryInuse           int64
	TotalUp               int64
	TotalDown             int64
	Proxies               map[string]mihomo.Proxy
	ProxyGroups           []ProxyGroupView
	Rules                 []mihomo.Rule
	ProxyProviders        []mihomo.ProxyProvider
	RuleProviders         []mihomo.RuleProvider
	GeoResources          []geodata.ResourceStatus
	ActiveConns           []mihomo.Connection
	ClosedConns           []mihomo.Connection
	connSamples           map[string]connTrafficSample
	Logs                  []mihomo.LogEntry
	LogsPaused            bool
	TestingGroup          string
	TestingProxy          string
	FlushingFakeIP        bool
	UpdatingGeo           bool
	RefreshingResources   bool
	UpdatingProxyProvider map[string]bool
	UpdatingRuleProvider  map[string]bool
	BusyProfileID         string
	BusyProfiles          map[string]bool
	BusyOverrides         map[string]bool
	BusyCore              bool
	InstalledCores        []mihomo.InstalledCore
	CoreReleases          map[mihomo.CoreChannel]*mihomo.ReleaseInfo
	CoreReleaseErrors     map[mihomo.CoreChannel]string
	CheckingCoreRelease   map[mihomo.CoreChannel]bool
	DownloadingCore       bool
	DownloadingChannel    mihomo.CoreChannel
	CoreDownloadProgress  mihomo.DownloadProgress
	SwitchingCorePath     string
	GCInFlight            bool
	LastGCAt              time.Time
	LastGCError           string
	AutoRestartCount      int
	AutoRestartPending    bool
	AutoRestartHalted     bool
	ShortcutStatuses      map[string]ShortcutBindingStatus
	AppUpdate             AppUpdateState
	WebDAV                WebDAVState
	ConfigRev             uint64

	testingGroupSession   uint64
	testingProxySession   uint64
	flushingFakeIPSession uint64
	updatingGeoSession    uint64
	refreshingResSession  uint64

	// --- Background-to-UI inbox (protected by mu) ---
	mu                     sync.Mutex
	proxyStatus            SysProxyStatus
	tunLastError           string
	inFlightProfiles       map[string]struct{}
	inFlightOverrides      map[string]struct{}
	inFlightProxyProviders map[string]struct{}
	inFlightRuleProviders  map[string]struct{}
	inFlightCoreReleases   map[mihomo.CoreChannel]struct{}
	liveCoreMode           string
	schedulerStop          chan struct{}
	schedulerDone          chan struct{}
	streamSession          uint64
	streamCancel           context.CancelFunc
	streamCtx              context.Context
	streamClient           *mihomo.Client
	logStreamCancel        context.CancelFunc
	refreshCancel          context.CancelFunc
	gcSessionStartedAt     time.Time
	gcLastAttemptAt        time.Time
	gcInFlightSession      uint64
	inResetCore            bool
	dirtyCfg               bool
	inReapplyShortcuts     bool
	inCoreStatus           *mihomo.StatusSnapshot
	inCoreConfig           *mihomo.CoreConfig
	inProfileApply         *ProfileApplySnapshot
	inTraffic              []mihomo.TrafficSample
	inMemory               *mihomo.MemorySample
	inProxies              map[string]mihomo.Proxy
	inRules                []mihomo.Rule
	inProxyProviders       []mihomo.ProxyProvider
	inHasProxyProviders    bool
	inRuleProviders        []mihomo.RuleProvider
	inHasRuleProviders     bool
	inGeoResources         []geodata.ResourceStatus
	inHasGeoResources      bool
	inConns                *mihomo.ConnectionsSnapshot
	inLogs                 []mihomo.LogEntry
	inToasts               []ToastMsg
	inClearBusy            bool
	inDirtyBusy            bool
	inDirtyOvBusy          bool
	inDirtyProxyProvBusy   bool
	inDirtyRuleProvBusy    bool
	inDirtyCoreReleaseBusy bool
	inBusyCore             *bool
	inInstalledCores       []mihomo.InstalledCore
	inHasInstalledCores    bool
	inCoreReleases         []coreReleaseUpdate
	inCoreDownload         *coreDownloadSnapshot
	inSwitchingCorePath    *string
	inGCState              *coreGCSnapshot
	inAutoRestart          *coreAutoRestartSnapshot
	shortcuts              *ShortcutManager
	toggleWindowFn         func()
	inShortcutStatuses     map[string]ShortcutBindingStatus
	appUpdateMu            sync.Mutex
	appUpdateSvc           *appupdate.Service
	appUpdateCur           AppUpdateState
	appUpdateCancel        context.CancelFunc
	appQuitFn              func()
	inAppUpdate            *AppUpdateState
	webdavMu               sync.Mutex
	webdavHTTP             *http.Client
	webdavCur              WebDAVState
	inWebDAV               *WebDAVState
	inTestingGrp           bool
	inTestingPrx           bool
	inClearFlushFakeIP     bool
	inClearUpdatingGeo     bool
	inClearRefreshingRes   bool
	onStatusReady          func()
}

// New creates an AppState wired to the given Store, Platform, and Invalidator.
func New(store *config.Store, platform sys.Platform, inv *app.Invalidator) *AppState {
	return newAppState(store, platform, inv, false, geodata.InitFiles)
}

// NewPreview creates an AppState that cannot start or connect to a core.
func NewPreview(store *config.Store, platform sys.Platform, inv *app.Invalidator) *AppState {
	return newAppState(store, platform, inv, true, geodata.InitFiles)
}

func newAppState(store *config.Store, platform sys.Platform, inv *app.Invalidator, preview bool, initGeoFiles func(string) error) *AppState {
	if inv == nil {
		inv = &app.Invalidator{}
	}
	cfg := store.Config()
	upHist := make([]float32, TrafficHistoryLen)
	downHist := make([]float32, TrafficHistoryLen)

	s := &AppState{
		Store:                  store,
		Platform:               platform,
		Inv:                    inv,
		coreReleaseClient:      mihomo.DefaultReleaseClient(),
		preview:                preview,
		Cfg:                    cfg,
		UpHistory:              upHist,
		DownHistory:            downHist,
		Proxies:                map[string]mihomo.Proxy{},
		UpdatingProxyProvider:  map[string]bool{},
		UpdatingRuleProvider:   map[string]bool{},
		BusyProfiles:           map[string]bool{},
		BusyOverrides:          map[string]bool{},
		CoreReleases:           map[mihomo.CoreChannel]*mihomo.ReleaseInfo{},
		CoreReleaseErrors:      map[mihomo.CoreChannel]string{},
		CheckingCoreRelease:    map[mihomo.CoreChannel]bool{},
		ShortcutStatuses:       map[string]ShortcutBindingStatus{},
		AppUpdate:              initialAppUpdateState(),
		appUpdateCur:           initialAppUpdateState(),
		shortcuts:              NewShortcutManager(nil),
		inFlightProfiles:       map[string]struct{}{},
		inFlightOverrides:      map[string]struct{}{},
		inFlightProxyProviders: map[string]struct{}{},
		inFlightRuleProviders:  map[string]struct{}{},
		inFlightCoreReleases:   map[mihomo.CoreChannel]struct{}{},
	}
	s.SetLanguage(i18n.Resolve(cfg.Language, app.PreferredLanguages()))
	s.manager = mihomo.NewManager(func(line string) {
		s.pushLog(mihomo.LogEntry{
			Time:    time.Now(),
			Type:    "info",
			Payload: "[core] " + line,
		})
	}, s.coreExited)

	if !preview {
		if err := initGeoFiles(store.WorkDir()); err != nil {
			s.pushLog(mihomo.LogEntry{Time: time.Now(), Type: "warning", Payload: "GEO 资源初始化：" + err.Error()})
			s.PushToast(s.T("GEO 资源初始化失败", "Failed to initialize Geo data"), err.Error(), ui.ToastWarning)
		}
	}

	// Detect existing mihomo binary if none configured yet.
	if !preview && cfg.Core.BinaryPath == "" {
		if found := mihomo.DetectBinary("", store.CoresDir()); found != "" {
			_ = store.Update(func(c *config.AppConfig) {
				c.Core.BinaryPath = found
			})
			s.Cfg = store.Config()
		}
	}
	if !preview {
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
	s.GeoResources = geodata.InspectStatus(store.WorkDir())
	s.InstalledCores = mihomo.ListInstalledCores(store.CoresDir(), s.Cfg.Core.BinaryPath)
	return s
}

func (s *AppState) wake() {
	if s.Inv != nil {
		s.Inv.Invalidate()
	}
}

// SetLanguage publishes the window's resolved language to background tasks.
func (s *AppState) SetLanguage(lang config.LanguageMode) {
	s.english.Store(lang == config.LangEN)
}

func (s *AppState) Language() config.LanguageMode {
	if s.english.Load() {
		return config.LangEN
	}
	return config.LangZH
}

// T selects notification text without reading UI-thread state.
func (s *AppState) T(zh, en string) string {
	return i18n.T(s.Language(), zh, en)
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
	reapplyShortcuts := s.inReapplyShortcuts
	s.inReapplyShortcuts = false
	s.dirtyCfg = false
	coreStatus := s.inCoreStatus
	s.inCoreStatus = nil
	resetCore := s.inResetCore
	s.inResetCore = false
	coreConfig := s.inCoreConfig
	s.inCoreConfig = nil
	if resetCore {
		s.liveCoreMode = ""
	}
	if coreConfig != nil {
		s.liveCoreMode = coreConfig.Mode
	}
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
	hasProxyProviders := s.inHasProxyProviders
	proxyProviders := s.inProxyProviders
	s.inProxyProviders, s.inHasProxyProviders = nil, false
	hasRuleProviders := s.inHasRuleProviders
	ruleProviders := s.inRuleProviders
	s.inRuleProviders, s.inHasRuleProviders = nil, false
	hasGeoResources := s.inHasGeoResources
	geoResources := s.inGeoResources
	s.inGeoResources, s.inHasGeoResources = nil, false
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
	dirtyOvBusy := s.inDirtyOvBusy
	s.inDirtyOvBusy = false
	dirtyProxyProvBusy := s.inDirtyProxyProvBusy
	s.inDirtyProxyProvBusy = false
	dirtyRuleProvBusy := s.inDirtyRuleProvBusy
	s.inDirtyRuleProvBusy = false
	dirtyCoreReleaseBusy := s.inDirtyCoreReleaseBusy
	s.inDirtyCoreReleaseBusy = false
	busyCore := s.inBusyCore
	s.inBusyCore = nil
	hasInstalledCores := s.inHasInstalledCores
	installedCores := s.inInstalledCores
	s.inInstalledCores, s.inHasInstalledCores = nil, false
	coreReleases := s.inCoreReleases
	s.inCoreReleases = nil
	coreDownload := s.inCoreDownload
	s.inCoreDownload = nil
	switchingCorePath := s.inSwitchingCorePath
	s.inSwitchingCorePath = nil
	gcState := s.inGCState
	s.inGCState = nil
	autoRestart := s.inAutoRestart
	s.inAutoRestart = nil
	shortcutStatuses := s.inShortcutStatuses
	s.inShortcutStatuses = nil
	appUpdate := s.inAppUpdate
	s.inAppUpdate = nil
	webdavState := s.inWebDAV
	s.inWebDAV = nil
	clearGroupDelay, clearProxyDelay := s.inTestingGrp, s.inTestingPrx
	s.inTestingGrp, s.inTestingPrx = false, false
	clearFlushFakeIP := s.inClearFlushFakeIP
	s.inClearFlushFakeIP = false
	clearUpdatingGeo := s.inClearUpdatingGeo
	s.inClearUpdatingGeo = false
	clearRefreshingRes := s.inClearRefreshingRes
	s.inClearRefreshingRes = false
	var busySnapshot map[string]bool
	if dirtyBusy || clearBusy {
		busySnapshot = make(map[string]bool, len(s.inFlightProfiles))
		for id := range s.inFlightProfiles {
			busySnapshot[id] = true
		}
	}
	var busyOvSnapshot map[string]bool
	if dirtyOvBusy {
		busyOvSnapshot = make(map[string]bool, len(s.inFlightOverrides))
		for id := range s.inFlightOverrides {
			busyOvSnapshot[id] = true
		}
	}
	var busyProxyProvSnapshot map[string]bool
	if dirtyProxyProvBusy {
		busyProxyProvSnapshot = make(map[string]bool, len(s.inFlightProxyProviders))
		for name := range s.inFlightProxyProviders {
			busyProxyProvSnapshot[name] = true
		}
	}
	var busyRuleProvSnapshot map[string]bool
	if dirtyRuleProvBusy {
		busyRuleProvSnapshot = make(map[string]bool, len(s.inFlightRuleProviders))
		for name := range s.inFlightRuleProviders {
			busyRuleProvSnapshot[name] = true
		}
	}
	var busyCoreReleaseSnapshot map[mihomo.CoreChannel]bool
	if dirtyCoreReleaseBusy {
		busyCoreReleaseSnapshot = make(map[mihomo.CoreChannel]bool, len(s.inFlightCoreReleases))
		for ch := range s.inFlightCoreReleases {
			busyCoreReleaseSnapshot[ch] = true
		}
	}
	streamSession := s.streamSession
	s.mu.Unlock()

	if busySnapshot != nil {
		s.BusyProfiles = busySnapshot
	}
	if busyOvSnapshot != nil {
		s.BusyOverrides = busyOvSnapshot
	}
	if busyProxyProvSnapshot != nil {
		s.UpdatingProxyProvider = busyProxyProvSnapshot
	}
	if busyRuleProvSnapshot != nil {
		s.UpdatingRuleProvider = busyRuleProvSnapshot
	}
	if busyCoreReleaseSnapshot != nil {
		s.CheckingCoreRelease = busyCoreReleaseSnapshot
	}
	if hasInstalledCores {
		s.InstalledCores = installedCores
	}
	for _, upd := range coreReleases {
		if upd.info != nil {
			cp := *upd.info
			s.CoreReleases[upd.channel] = &cp
			delete(s.CoreReleaseErrors, upd.channel)
		} else if upd.err != "" {
			s.CoreReleaseErrors[upd.channel] = upd.err
		}
	}
	if coreDownload != nil {
		s.DownloadingCore = coreDownload.active
		s.DownloadingChannel = coreDownload.channel
		s.CoreDownloadProgress = coreDownload.progress
	}
	if switchingCorePath != nil {
		s.SwitchingCorePath = *switchingCorePath
	}
	if autoRestart != nil {
		s.AutoRestartCount = autoRestart.count
		s.AutoRestartPending = autoRestart.pending
		s.AutoRestartHalted = autoRestart.halted
	}
	if shortcutStatuses != nil {
		s.ShortcutStatuses = shortcutStatuses
	}
	if appUpdate != nil {
		s.AppUpdate = *appUpdate
	}
	if webdavState != nil {
		s.WebDAV = *webdavState
	}
	if dirtyCfg {
		s.Cfg = s.Store.Config()
		s.ConfigRev++
	}
	if reapplyShortcuts {
		s.ApplyGlobalShortcuts(s.Cfg.Shortcuts)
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
	if busyCore != nil {
		s.BusyCore = *busyCore
	}
	if clearGroupDelay || s.testingGroupSession != streamSession {
		s.TestingGroup, s.testingGroupSession = "", 0
	}
	if clearProxyDelay || s.testingProxySession != streamSession {
		s.TestingProxy, s.testingProxySession = "", 0
	}
	if clearFlushFakeIP || s.flushingFakeIPSession != streamSession {
		s.FlushingFakeIP, s.flushingFakeIPSession = false, 0
	}
	if clearUpdatingGeo || s.updatingGeoSession != streamSession {
		s.UpdatingGeo, s.updatingGeoSession = false, 0
	}
	if clearRefreshingRes || s.refreshingResSession != streamSession {
		s.RefreshingResources, s.refreshingResSession = false, 0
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
		s.ProxyProviders, s.RuleProviders = nil, nil
		s.UpdatingProxyProvider = map[string]bool{}
		s.UpdatingRuleProvider = map[string]bool{}
		s.ActiveConns, s.ClosedConns = nil, nil
		s.connSamples = nil
		s.GCInFlight = false
		s.LastGCError = ""
	}
	if gcState != nil {
		s.GCInFlight = gcState.inFlight
		if gcState.hasResult {
			if !gcState.lastAt.IsZero() {
				s.LastGCAt = gcState.lastAt
			}
			s.LastGCError = gcState.lastErr
		}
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
	if hasProxyProviders {
		s.ProxyProviders = proxyProviders
	}
	if hasRuleProviders {
		s.RuleProviders = ruleProviders
	}
	if hasGeoResources {
		s.GeoResources = geoResources
	}
	if conns != nil {
		s.UpdateConnectionsAt(*conns, time.Now())
	}
	if len(logs) > 0 && !s.LogsPaused {
		s.Logs = append(s.Logs, logs...)
		if len(s.Logs) > MaxLogEntries {
			s.Logs = s.Logs[len(s.Logs)-MaxLogEntries:]
		}
	}
	if toaster != nil {
		for _, t := range toasts {
			if t.session == 0 || t.session == streamSession {
				toaster.Show(t.Title, t.Body, t.Kind)
			}
		}
	}
}

// UpdateConnectionsAt ingests one /connections snapshot at timestamp now, computing
// per-connection download/upload byte rates and moving disappeared connections to ClosedConns.
func (s *AppState) UpdateConnectionsAt(snap mihomo.ConnectionsSnapshot, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	nextSamples := make(map[string]connTrafficSample, len(snap.Connections))
	active := make([]mihomo.Connection, len(snap.Connections))
	alive := make(map[string]struct{}, len(snap.Connections))
	for i, c := range snap.Connections {
		alive[c.ID] = struct{}{}
		if prev, ok := s.connSamples[c.ID]; ok {
			dt := now.Sub(prev.at).Seconds()
			if dt >= 0.05 {
				dDown := c.Download - prev.download
				if dDown < 0 {
					dDown = 0
				}
				dUp := c.Upload - prev.upload
				if dUp < 0 {
					dUp = 0
				}
				c.DownSpeed = int64(float64(dDown) / dt)
				c.UpSpeed = int64(float64(dUp) / dt)
			} else {
				// Preserve previous rate when two frames arrive within the same sub-50ms window.
				for _, old := range s.ActiveConns {
					if old.ID == c.ID {
						c.DownSpeed, c.UpSpeed = old.DownSpeed, old.UpSpeed
						break
					}
				}
			}
		}
		active[i] = c
		nextSamples[c.ID] = connTrafficSample{download: c.Download, upload: c.Upload, at: now}
	}
	for _, prev := range s.ActiveConns {
		if _, ok := alive[prev.ID]; !ok {
			prev.DownSpeed, prev.UpSpeed = 0, 0
			s.ClosedConns = append([]mihomo.Connection{prev}, s.ClosedConns...)
		}
	}
	if len(s.ClosedConns) > MaxClosedConns {
		s.ClosedConns = s.ClosedConns[:MaxClosedConns]
	}
	s.connSamples = nextSamples
	s.ActiveConns = active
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
		s.streamCancel, s.streamCtx, s.streamClient, s.logStreamCancel, s.refreshCancel = nil, nil, nil, nil, nil
	}
	s.streamSession++
	s.gcSessionStartedAt = time.Time{}
	s.gcLastAttemptAt = time.Time{}
	s.gcInFlightSession = 0
	s.inGCState = nil
	s.inResetCore = true
	s.inTestingGrp, s.inTestingPrx, s.inClearFlushFakeIP = false, false, false
	s.inClearUpdatingGeo, s.inClearRefreshingRes = false, false
	clear(s.inFlightProxyProviders)
	clear(s.inFlightRuleProviders)
	s.inDirtyProxyProvBusy, s.inDirtyRuleProvBusy = true, true
	s.inCoreConfig, s.inTraffic, s.inMemory, s.inProxies, s.inRules, s.inConns = nil, nil, nil, nil, nil, nil
	s.inProxyProviders, s.inHasProxyProviders = nil, false
	s.inRuleProviders, s.inHasRuleProviders = nil, false
}

// StartStreams opens resilient WebSocket loops for /traffic, /memory, /connections, and /logs.
func (s *AppState) StartStreams(cli *mihomo.Client) {
	s.StopStreams()
	if cli == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.streamSession++
	s.streamCancel = cancel
	s.streamCtx = ctx
	s.streamClient = cli
	s.gcSessionStartedAt = time.Now()
	s.gcLastAttemptAt = time.Time{}
	s.gcInFlightSession = 0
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
	go runLoop(func(c context.Context) error {
		attempt, cancelAttempt := context.WithCancel(c)
		s.mu.Lock()
		if s.streamCtx != c {
			s.mu.Unlock()
			cancelAttempt()
			return context.Canceled
		}
		s.logStreamCancel = cancelAttempt
		s.mu.Unlock()

		err := cli.StreamLogs(attempt, s.Store.Config().Core.LogLevel, callbacks.log)
		cancelAttempt()
		s.mu.Lock()
		if s.streamCtx == c {
			s.logStreamCancel = nil
		}
		s.mu.Unlock()
		if c.Err() != nil {
			return context.Canceled
		}
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	})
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
		rawProxyProvs, proxyProvErr := cli.ProxyProviders(ctx)
		rawRuleProvs, ruleProvErr := cli.RuleProviders(ctx)
		geoStatus := geodata.InspectStatus(s.Store.WorkDir())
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
		if proxyProvErr == nil {
			s.inProxyProviders = normalizeProxyProviders(rawProxyProvs)
			s.inHasProxyProviders = true
		}
		if ruleProvErr == nil {
			s.inRuleProviders = normalizeRuleProviders(rawRuleProvs)
			s.inHasRuleProviders = true
		}
		s.inGeoResources = geoStatus
		s.inHasGeoResources = true
		s.mu.Unlock()
		s.wake()
	}()
}

func (s *AppState) controllerSession() (uint64, *mihomo.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streamSession, s.streamClient
}

func (s *AppState) finishControllerOperation(session uint64, toast ToastMsg, refresh bool, clearDelay *bool) {
	s.mu.Lock()
	if session != s.streamSession {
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

func (s *AppState) updateCoreSetting(toastTitle string, update func(*config.CoreSettings), buildPatch func(config.CoreSettings) map[string]any) {
	s.updateCoreSettingAfter(toastTitle, update, buildPatch, nil)
}

func (s *AppState) updateCoreSettingAfter(toastTitle string, update func(*config.CoreSettings), buildPatch func(config.CoreSettings) map[string]any, afterSuccess func()) {
	if err := s.Store.Update(func(c *config.AppConfig) {
		update(&c.Core)
	}); err != nil {
		s.PushToast(toastTitle, err.Error(), ui.ToastError)
		return
	}
	s.Cfg = s.Store.Config()

	session, cli := s.controllerSession()
	if cli == nil {
		return
	}
	go func() {
		// Serialize PATCH calls and full reloads under corePatchMu so rapid toggles
		// and profile reloads share one total order against Store.Config().
		s.corePatchMu.Lock()
		defer s.corePatchMu.Unlock()
		if curSession, _ := s.controllerSession(); curSession != session {
			return
		}
		patch := buildPatch(s.Store.Config().Core)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := cli.PatchConfig(ctx, patch); err != nil {
			s.finishControllerOperation(session, ToastMsg{Title: toastTitle, Body: err.Error(), Kind: ui.ToastError}, false, nil)
			return
		}
		if afterSuccess != nil {
			afterSuccess()
		}
		s.finishControllerOperation(session, ToastMsg{}, true, nil)
	}()
}

func (s *AppState) restartLogStream() {
	s.mu.Lock()
	cancel := s.logStreamCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// syncStartupCoreSettings reconciles live-patchable core settings saved while the sidecar was starting.
func (s *AppState) syncStartupCoreSettings(startExplicit config.CoreExplicitSettings) {
	if len(startupCoreSettingsPatch(startExplicit, s.Store.Config().Core.Explicit)) == 0 {
		return
	}
	session, cli := s.controllerSession()
	if cli == nil {
		return
	}
	go func() {
		s.corePatchMu.Lock()
		defer s.corePatchMu.Unlock()
		if curSession, _ := s.controllerSession(); curSession != session {
			return
		}
		patch := startupCoreSettingsPatch(startExplicit, s.Store.Config().Core.Explicit)
		if len(patch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := cli.PatchConfig(ctx, patch); err != nil {
			s.finishControllerOperation(session, ToastMsg{Title: s.T("应用内核设置失败", "Failed to apply core settings"), Body: err.Error(), Kind: ui.ToastError}, false, nil)
			return
		}
		s.finishControllerOperation(session, ToastMsg{}, true, nil)
	}()
}

func startupCoreSettingsPatch(start, latest config.CoreExplicitSettings) map[string]any {
	patch := make(map[string]any)
	if !sameBoolPtr(start.AllowLAN, latest.AllowLAN) && latest.AllowLAN != nil {
		patch["allow-lan"] = *latest.AllowLAN
	}
	if !sameBoolPtr(start.IPv6, latest.IPv6) && latest.IPv6 != nil {
		patch["ipv6"] = *latest.IPv6
	}
	if !sameStringPtr(start.Mode, latest.Mode) && latest.Mode != nil {
		patch["mode"] = *latest.Mode
	}
	if !sameStringPtr(start.LogLevel, latest.LogLevel) && latest.LogLevel != nil {
		patch["log-level"] = *latest.LogLevel
	}
	return patch
}

func sameBoolPtr(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// SetOutboundMode updates config + patches Mihomo's mode ("rule", "global", "direct").
func (s *AppState) SetOutboundMode(mode string) {
	s.updateCoreSetting(
		s.T("切换出站模式失败", "Failed to switch outbound mode"),
		func(c *config.CoreSettings) { c.SetMode(mode) },
		func(c config.CoreSettings) map[string]any { return map[string]any{"mode": c.Mode} },
	)
}

// SetAllowLAN persists allow-lan and patches the active Mihomo core.
func (s *AppState) SetAllowLAN(allow bool) {
	s.updateCoreSetting(
		s.T("更新允许局域网连接失败", "Failed to change LAN access"),
		func(c *config.CoreSettings) { c.SetAllowLAN(allow) },
		func(c config.CoreSettings) map[string]any { return map[string]any{"allow-lan": c.AllowLAN} },
	)
}

// SetIPv6 persists ipv6 and patches the active Mihomo core.
func (s *AppState) SetIPv6(enabled bool) {
	s.updateCoreSetting(
		s.T("更新 IPv6 设置失败", "Failed to update IPv6 settings"),
		func(c *config.CoreSettings) { c.SetIPv6(enabled) },
		func(c config.CoreSettings) map[string]any { return map[string]any{"ipv6": c.IPv6} },
	)
}

// SetLogLevel persists log-level and patches the active Mihomo core.
func (s *AppState) SetLogLevel(level string) {
	s.updateCoreSettingAfter(
		s.T("更新日志等级失败", "Failed to change log level"),
		func(c *config.CoreSettings) { c.SetLogLevel(level) },
		func(c config.CoreSettings) map[string]any { return map[string]any{"log-level": c.LogLevel} },
		s.restartLogStream,
	)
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
			toast = ToastMsg{Title: s.T("切换节点失败", "Failed to switch nodes"), Body: err.Error(), Kind: ui.ToastError}
		}
		s.finishControllerOperation(session, toast, true, nil)
	}()
}

// TestProxyDelayAsync probes latency of one node.
func (s *AppState) TestProxyDelayAsync(name string) {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast(s.T("内核未运行", "Core not running"), s.T("请先启动或连接 Mihomo 内核", "Start or connect to Mihomo first."), ui.ToastWarning)
		return
	}
	s.TestingProxy, s.testingProxySession = name, session
	go s.testProxyDelay(session, cli, name, s.Cfg.Core)
}

func (s *AppState) testProxyDelay(session uint64, cli *mihomo.Client, name string, cfg config.CoreSettings) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.DelayTimeoutMs+1500)*time.Millisecond)
	defer cancel()
	delay, err := cli.ProxyDelay(ctx, name, cfg.DelayTestURL, cfg.DelayTimeoutMs)
	toast := ToastMsg{Title: name, Body: s.T("超时或不可用", "Timed out or unavailable"), Kind: ui.ToastWarning}
	if err == nil {
		toast.Body, toast.Kind = fmt.Sprintf(s.T("延迟：%d ms", "Latency: %d ms"), delay), ui.ToastSuccess
	}
	s.finishControllerOperation(session, toast, true, &s.inTestingPrx)
}

// TestGroupDelayAsync probes latency of every node in a group.
func (s *AppState) TestGroupDelayAsync(group string) {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast(s.T("内核未运行", "Core not running"), s.T("请先启动或连接 Mihomo 内核", "Start or connect to Mihomo first."), ui.ToastWarning)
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
			toast = ToastMsg{Title: s.T("延迟测试失败", "Latency test failed"), Body: err.Error(), Kind: ui.ToastError}
		} else {
			toast = ToastMsg{Title: group, Body: fmt.Sprintf(s.T("已测试 %d 个节点", "Nodes tested: %d"), len(res)), Kind: ui.ToastSuccess}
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
	if _, busy := s.inFlightProfiles[key]; busy {
		s.mu.Unlock()
		return false
	}
	s.inFlightProfiles[key] = struct{}{}
	s.inDirtyBusy = true
	s.mu.Unlock()

	if !scheduled {
		s.BusyProfileID = key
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
			title := s.T("订阅更新失败", "Profile update failed")
			if scheduled {
				title = s.T("定时更新订阅失败", "Scheduled profile update failed")
			}
			s.PushToast(title, err.Error(), ui.ToastError)
			return
		}
		title := s.T("订阅已更新", "Profile updated")
		if scheduled {
			title = s.T("订阅已自动更新", "Profile updated automatically")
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
		s.PushToast(s.T("内核未运行", "Core not running"), s.T("请先启动或连接 Mihomo 内核", "Start or connect to Mihomo first."), ui.ToastWarning)
		return
	}
	s.FlushingFakeIP, s.flushingFakeIPSession = true, session
	go s.flushFakeIP(session, cli)
}

func (s *AppState) flushFakeIP(session uint64, cli *mihomo.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := cli.FlushFakeIP(ctx)
	toast := ToastMsg{
		Title: s.T("已清除 Fake-IP 缓存", "Fake-IP cache cleared"),
		Body:  s.T("已清空 Mihomo 的 Fake-IP DNS 映射记录。", "Cleared all Fake-IP DNS mappings in Mihomo."),
		Kind:  ui.ToastSuccess,
	}
	if errors.Is(err, mihomo.ErrUnsupported) {
		toast = ToastMsg{
			Title: s.T("不支持清除 Fake-IP 缓存", "Cannot clear Fake-IP cache"),
			Body:  s.T("当前 Mihomo 内核不支持清除 Fake-IP 缓存接口。", "This version of Mihomo cannot clear the Fake-IP cache."),
			Kind:  ui.ToastWarning,
		}
	} else if err != nil {
		toast = ToastMsg{
			Title: s.T("清除 Fake-IP 缓存失败", "Failed to clear Fake-IP cache"),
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
		toast := ToastMsg{Title: s.T("连接已全部关闭", "All connections closed"), Body: s.T("已断开所有活动连接", "Disconnected all active connections."), Kind: ui.ToastInfo}
		if err := cli.CloseAllConnections(ctx); err != nil {
			toast = ToastMsg{Title: s.T("关闭连接失败", "Failed to close connections"), Body: err.Error(), Kind: ui.ToastError}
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
