package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/sys"
)

type proxyTestLog struct {
	mu      sync.Mutex
	entries []string
}

func (l *proxyTestLog) add(event string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, event)
}

func (l *proxyTestLog) want(t *testing.T, want ...string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !reflect.DeepEqual(l.entries, want) {
		t.Fatalf("operations: got %v, want %v", l.entries, want)
	}
	l.entries = nil
}

type proxyTestPlatform struct {
	sys.Platform
	calls                                         *proxyTestLog
	beforeListenerCheck                           func()
	lastCheckPID                                  int
	recoverErr, listenerErr, applyErr, releaseErr error
	autoStart                                     bool
	autoStartErr                                  error
	autoStartQueried                              bool
}

func (p *proxyTestPlatform) DefaultIPCPath() string { return "" }
func (p *proxyTestPlatform) IsElevated() bool       { return false }

func (p *proxyTestPlatform) GetAutoStart() (bool, error) {
	p.autoStartQueried = true
	return p.autoStart, p.autoStartErr
}

func (p *proxyTestPlatform) RecoverSysProxy() error {
	p.calls.add("recover")
	return p.recoverErr
}

func (p *proxyTestPlatform) CheckProxyListener(_ context.Context, pid int, host string, port int) error {
	p.lastCheckPID = pid
	p.calls.add(fmt.Sprintf("check:%s:%d", host, port))
	if p.beforeListenerCheck != nil {
		p.beforeListenerCheck()
	}
	return p.listenerErr
}

func (p *proxyTestPlatform) ApplySysProxy(spec sys.SysProxySpec) error {
	if !spec.Enabled {
		p.calls.add("restore")
		return p.releaseErr
	}
	p.calls.add(fmt.Sprintf("apply:%d", spec.Port))
	return p.applyErr
}

type proxyTestCore struct {
	mu          sync.Mutex
	st          mihomo.StatusSnapshot
	calls       *proxyTestLog
	beforeStart func(context.Context) error
	stopErr     error
}

func (m *proxyTestCore) Status() mihomo.StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

func (m *proxyTestCore) Client() *mihomo.Client { return nil }

func (m *proxyTestCore) StartSidecar(ctx context.Context, _, _, _ string, _ mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	m.calls.add("start")
	if m.beforeStart != nil {
		if err := m.beforeStart(ctx); err != nil {
			return nil, mihomo.VersionInfo{}, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st = mihomo.StatusSnapshot{State: mihomo.StateRunning, PID: 1024, Session: m.st.Session + 1}
	return nil, mihomo.VersionInfo{}, nil
}

func (m *proxyTestCore) StartSidecarElevated(ctx context.Context, _, _, _ string, _ mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	m.calls.add("start-elevated")
	if m.beforeStart != nil {
		if err := m.beforeStart(ctx); err != nil {
			return nil, mihomo.VersionInfo{}, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st = mihomo.StatusSnapshot{State: mihomo.StateRunning, PID: 1024, Elevated: true, Session: m.st.Session + 1}
	return nil, mihomo.VersionInfo{}, nil
}

func (m *proxyTestCore) ConnectExternal(context.Context, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	m.calls.add("external")
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st = mihomo.StatusSnapshot{State: mihomo.StateExternal, Session: m.st.Session + 1}
	return nil, mihomo.VersionInfo{}, nil
}

func (m *proxyTestCore) Stop() error {
	m.calls.add("stop")
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopErr != nil {
		m.st.State, m.st.StopMethod, m.st.LastError = mihomo.StateStopping, mihomo.StopForced, m.stopErr.Error()
		return m.stopErr
	}
	m.st.State, m.st.PID = mihomo.StateStopped, 0
	return nil
}

func newProxyTestApp(t *testing.T) (*AppState, *proxyTestPlatform, *proxyTestCore, *proxyTestLog) {
	t.Helper()
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	calls := &proxyTestLog{}
	platform := &proxyTestPlatform{calls: calls}
	s := New(store, platform, nil)
	s.SetLanguage(config.LangZH)
	core := &proxyTestCore{calls: calls, st: mihomo.StatusSnapshot{State: mihomo.StateStopped}}
	s.manager = core
	t.Cleanup(s.Shutdown)
	return s, platform, core, calls
}

func waitCoreTask(t *testing.T, s *AppState) {
	t.Helper()
	s.lifecycleMu.Lock()
	done := s.coreTask
	s.lifecycleMu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
		// The task closes done before publishing the final UI status under lifecycleMu.
		s.lifecycleMu.Lock()
		s.lifecycleMu.Unlock()
	case <-time.After(3 * time.Second):
		t.Fatal("core task did not finish")
	}
}

func TestPreviewDoesNotStartOrConnectCore(t *testing.T) {
	for _, mode := range []string{"managed", "external"} {
		t.Run(mode, func(t *testing.T) {
			store, err := config.OpenStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Update(func(cfg *config.AppConfig) {
				cfg.Core.ExternalMode = mode == "external"
				cfg.SysProxy.Enabled = true
			}); err != nil {
				t.Fatal(err)
			}
			calls := &proxyTestLog{}
			s := NewPreview(store, &proxyTestPlatform{calls: calls}, nil)
			s.manager = &proxyTestCore{calls: calls, st: mihomo.StatusSnapshot{State: mihomo.StateStopped}}
			t.Cleanup(s.Shutdown)
			s.StartCoreAsync()
			if s.BusyCore {
				t.Fatal("preview queued a Mihomo start")
			}
			calls.want(t)
		})
	}
}

func TestGeoResourcesInitializeOnStartup(t *testing.T) {
	for _, tt := range []struct {
		name    string
		preview bool
		initErr error
	}{
		{name: "managed"},
		{name: "preview", preview: true},
		{name: "copy error", initErr: errors.New("copy geoip.dat: access denied")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store, err := config.OpenStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			initCalled := false
			s := newAppState(store, &proxyTestPlatform{calls: &proxyTestLog{}}, nil, tt.preview, func(workDir string) error {
				initCalled = true
				if workDir != store.WorkDir() {
					t.Errorf("initialization directory = %q, want %q", workDir, store.WorkDir())
				}
				return tt.initErr
			})
			t.Cleanup(s.Shutdown)
			if initCalled == tt.preview {
				t.Fatalf("initialization called = %v, preview = %v", initCalled, tt.preview)
			}
			if tt.initErr != nil {
				if len(s.inToasts) != 1 || s.inToasts[0].Body != tt.initErr.Error() || len(s.inLogs) != 1 {
					t.Fatalf("copy failure notification = %v, logs = %v", s.inToasts, s.inLogs)
				}
			} else if len(s.inToasts) != 0 || len(s.inLogs) != 0 {
				t.Fatalf("unexpected initialization notification = %v, logs = %v", s.inToasts, s.inLogs)
			}
		})
	}
}

func TestAutoStartSyncsOnStartup(t *testing.T) {
	tests := []struct {
		name        string
		saved       bool
		actual      bool
		err         error
		preview     bool
		want        bool
		wantQueried bool
	}{
		{"external_deleted", true, false, nil, false, false, true},
		{"external_enabled", false, true, nil, false, true, true},
		{"query_error_keeps_saved", true, false, errors.New("registry denied"), false, true, true},
		{"preview_skips_query", true, false, nil, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, err := config.OpenStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Update(func(cfg *config.AppConfig) {
				cfg.AutoStart = tt.saved
			}); err != nil {
				t.Fatal(err)
			}
			plat := &proxyTestPlatform{calls: &proxyTestLog{}, autoStart: tt.actual, autoStartErr: tt.err}
			var s *AppState
			if tt.preview {
				s = NewPreview(store, plat, nil)
			} else {
				s = New(store, plat, nil)
			}
			t.Cleanup(s.Shutdown)
			if plat.autoStartQueried != tt.wantQueried {
				t.Fatalf("autoStartQueried = %v, want %v", plat.autoStartQueried, tt.wantQueried)
			}
			if s.Cfg.AutoStart != tt.want || store.Config().AutoStart != tt.want {
				t.Fatalf("AutoStart = (ui:%v, store:%v), want %v", s.Cfg.AutoStart, store.Config().AutoStart, tt.want)
			}
		})
	}
}

func TestSystemProxyPreferenceAndLifecycle(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.ReportSysProxyRecovery(nil)
	s.ToggleSysProxy()
	if !s.Store.Config().SysProxy.Enabled || s.SystemProxyStatus().Port != 0 {
		t.Fatal("offline enable should only save the desired preference")
	}
	calls.want(t)

	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")
	if s.SystemProxyStatus().Port != 7890 {
		t.Fatal("managed listener was not applied")
	}

	if err := s.Store.Update(func(c *config.AppConfig) { c.Core.MixedPort = 7891 }); err != nil {
		t.Fatal(err)
	}
	s.SaveSysProxySettings("127.0.0.1", []string{"localhost"})
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")
	old := core.Status()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "stop", "start", "check:127.0.0.1:7891", "apply:7891")
	s.coreExited(old)
	calls.want(t)

	core.mu.Lock()
	core.st.State, core.st.PID = mihomo.StateStopped, 0
	exit := core.st
	core.mu.Unlock()
	s.coreExited(exit)
	calls.want(t, "restore")
	if s.SystemProxyStatus().Port != 0 || !s.Store.Config().SysProxy.Enabled {
		t.Fatal("unexpected exit should restore the OS settings without changing the preference")
	}

	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7891", "apply:7891")
	s.StopCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "stop")
	if !s.Store.Config().SysProxy.Enabled {
		t.Fatal("stopping should preserve the preference")
	}

	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7891", "apply:7891")
	s.ToggleSysProxy()
	calls.want(t, "restore")
	if s.Store.Config().SysProxy.Enabled || s.SystemProxyStatus().Port != 0 {
		t.Fatal("explicit off must clear preference and ownership")
	}
}

func TestSystemProxyRefusesUnverifiedAndExternalListeners(t *testing.T) {
	s, platform, _, calls := newProxyTestApp(t)
	platform.listenerErr = errors.New("listener belongs to another process")
	s.ToggleSysProxy()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7890")
	if s.SystemProxyStatus().Port != 0 {
		t.Fatal("unverified listener must not be active")
	}

	if err := s.Store.Update(func(c *config.AppConfig) { c.Core.ExternalMode = true }); err != nil {
		t.Fatal(err)
	}
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "stop", "external")
	if s.SystemProxyStatus().Port != 0 {
		t.Fatal("external controller must not take over the proxy")
	}
}

func TestSystemProxyRechecksCoreAfterListenerVerification(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*mihomo.StatusSnapshot)
	}{
		{"CoreExited", func(st *mihomo.StatusSnapshot) { st.State, st.PID = mihomo.StateStopped, 0 }},
		{"SessionChanged", func(st *mihomo.StatusSnapshot) { st.Session++ }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, platform, core, calls := newProxyTestApp(t)
			s.ToggleSysProxy()
			checking, release := make(chan struct{}), make(chan struct{})
			finishCheck := sync.OnceFunc(func() { close(release) })
			defer finishCheck()
			platform.beforeListenerCheck = func() {
				close(checking)
				<-release
			}

			s.StartCoreAsync()
			waitSignal(t, checking)
			core.mu.Lock()
			tt.change(&core.st)
			advanced := core.st
			core.mu.Unlock()
			finishCheck() // The stale check still returns success.
			waitCoreTask(t, s)
			calls.want(t, "start", "check:127.0.0.1:7890")
			if got := s.SystemProxyStatus(); got != (SysProxyStatus{}) || !s.Store.Config().SysProxy.Enabled {
				t.Fatalf("stale listener: proxy=%+v enabled=%v", got, s.Store.Config().SysProxy.Enabled)
			}

			platform.beforeListenerCheck = nil
			s.StartCoreAsync()
			waitCoreTask(t, s)
			want := []string{"start", "check:127.0.0.1:7890", "apply:7890"}
			if advanced.State == mihomo.StateRunning {
				want = append([]string{"stop"}, want...)
			}
			calls.want(t, want...)
			if got := s.SystemProxyStatus(); got != (SysProxyStatus{Port: 7890, Mode: config.SysProxyModeManual}) || core.Status().Session == advanced.Session {
				t.Fatalf("fresh listener not applied: proxy=%+v core=%+v", got, core.Status())
			}
		})
	}
}

func TestSystemProxyRecoveryFailureAndExternalChange(t *testing.T) {
	s, platform, _, calls := newProxyTestApp(t)
	s.ReportSysProxyRecovery(errors.New("restore blocked"))
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start")
	if !s.SystemProxyStatus().RecoveryPending {
		t.Fatal("failed startup recovery was not reported")
	}

	s.ToggleSysProxy()
	calls.want(t, "recover", "check:127.0.0.1:7890", "apply:7890")
	if s.SystemProxyStatus().RecoveryPending {
		t.Fatal("successful recovery did not clear pending")
	}

	platform.releaseErr = sys.ErrSysProxyChanged
	s.StopCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "stop")
	if s.Store.Config().SysProxy.Enabled || s.SystemProxyStatus().RecoveryPending {
		t.Fatal("an external change must suspend automatic takeover, not leave a pending restore")
	}
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start")
}

func TestSystemProxyRetriesReleaseBeforeTakingOver(t *testing.T) {
	s, platform, _, calls := newProxyTestApp(t)
	platform.applyErr = errors.New("partial proxy write")
	platform.releaseErr = errors.New("restore failed")
	s.ToggleSysProxy()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")
	if got := s.SystemProxyStatus(); got.Port != 0 || !got.RecoveryPending {
		t.Fatalf("failed apply must remain recoverable, got %+v", got)
	}
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "stop", "start")
	platform.applyErr, platform.releaseErr = nil, nil
	s.ToggleSysProxy()
	calls.want(t, "restore")
	s.ToggleSysProxy()
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")
}

func TestSystemProxyCrashRestoreFailureBlocksTakeover(t *testing.T) {
	s, platform, core, calls := newProxyTestApp(t)
	s.ToggleSysProxy()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")
	s.Drain(nil)
	running := core.Status()
	if !s.ProfileApply.Applied || s.SystemProxyStatus().Port != 7890 {
		t.Fatalf("initial takeover: profile=%+v proxy=%+v", s.ProfileApply, s.SystemProxyStatus())
	}

	restoreErr := errors.New("restore after crash failed")
	platform.releaseErr = restoreErr
	core.mu.Lock()
	core.st.State, core.st.PID, core.st.LastError = mihomo.StateStopped, 0, "child crashed"
	exited := core.st
	core.mu.Unlock()
	s.coreExited(exited)
	calls.want(t, "restore")
	s.mu.Lock()
	reported := false
	for _, toast := range s.inToasts {
		reported = reported || (toast.Title == "系统代理" && toast.Body == restoreErr.Error())
	}
	s.mu.Unlock()
	s.Drain(nil)
	if s.BusyCore || s.CoreStatus != exited || exited.Session != running.Session || s.ProfileApply.Applied {
		t.Fatalf("crash delivery: busy=%v status=%+v profile=%+v", s.BusyCore, s.CoreStatus, s.ProfileApply)
	}
	if got := s.SystemProxyStatus(); got.Port != 0 || !got.RecoveryPending || !s.Store.Config().SysProxy.Enabled || !reported {
		t.Fatalf("failed restore: proxy=%+v enabled=%v diagnostic=%v", got, s.Store.Config().SysProxy.Enabled, reported)
	}

	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "start") // Failed restore prevents even checking the listener.
	if got := s.SystemProxyStatus(); got.Port != 0 || !got.RecoveryPending || !s.Store.Config().SysProxy.Enabled {
		t.Fatalf("restart with restore failure: proxy=%+v enabled=%v", got, s.Store.Config().SysProxy.Enabled)
	}

	platform.releaseErr = nil
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "stop", "start", "check:127.0.0.1:7890", "apply:7890")
	if got := s.SystemProxyStatus(); got.Port != 7890 || got.RecoveryPending || !s.Store.Config().SysProxy.Enabled {
		t.Fatalf("restart after restore: proxy=%+v enabled=%v", got, s.Store.Config().SysProxy.Enabled)
	}
}

func TestSystemProxyShutdownCancelsStartingCore(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.ToggleSysProxy()
	starting := make(chan struct{})
	core.beforeStart = func(ctx context.Context) error {
		close(starting)
		<-ctx.Done()
		return ctx.Err()
	}
	s.StartCoreAsync()
	select {
	case <-starting:
	case <-time.After(3 * time.Second):
		t.Fatal("core did not begin starting")
	}
	s.Shutdown()
	calls.want(t, "start", "stop")
	s.StartCoreAsync()
	s.ToggleSysProxy()
	s.Shutdown()
	calls.want(t)
	if s.SystemProxyStatus().Port != 0 || !s.Store.Config().SysProxy.Enabled {
		t.Fatal("shutdown may not apply or erase the last saved preference")
	}
}

func TestCancelStartStopsCoreThatBecameReady(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.ToggleSysProxy()
	runtimePath := s.Store.RuntimeConfigPath()
	if _, err := os.Stat(runtimePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runtime must be absent before first start: stat error = %v", err)
	}
	starting := make(chan struct{})
	core.beforeStart = func(ctx context.Context) error {
		close(starting)
		<-ctx.Done()
		return nil // Readiness won inside the manager just as the user canceled.
	}
	s.StartCoreAsync()
	waitSignal(t, starting)
	if readRuntime(t, s) == "" {
		t.Fatal("startup did not write runtime config before waiting for readiness")
	}
	s.Drain(nil)
	if !s.BusyCore || s.CoreStatus.State != mihomo.StateStarting {
		t.Fatalf("start in progress: busy=%v status=%+v", s.BusyCore, s.CoreStatus)
	}

	s.StopCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "stop")
	s.mu.Lock()
	attached := s.streamCtx != nil || s.streamClient != nil
	ready := false
	for _, toast := range s.inToasts {
		ready = ready || toast.Title == "内核已就绪"
	}
	s.mu.Unlock()
	if ready {
		t.Fatal("canceled start announced readiness")
	}
	s.Drain(nil)
	if st := s.CoreStatus; s.BusyCore || st.State != mihomo.StateStopped || st.PID != 0 || st.Session == 0 {
		t.Fatalf("after canceling a ready core: busy=%v status=%+v", s.BusyCore, st)
	}
	if attached || s.ProfileApply != (ProfileApplySnapshot{}) {
		t.Fatalf("canceled start left controller state: attached=%v profile=%+v", attached, s.ProfileApply)
	}
	if s.SystemProxyStatus().Port != 0 || !s.Cfg.SysProxy.Enabled {
		t.Fatal("canceling start must preserve the proxy preference without taking over")
	}
}

func TestLateExitClearsUnconfirmedStopStatus(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.ToggleSysProxy()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")
	running := core.Status()

	stopErr := errors.New("stop not confirmed")
	core.mu.Lock()
	core.stopErr = stopErr
	core.mu.Unlock()
	s.StopCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "stop")
	s.Drain(nil)
	if st := s.CoreStatus; s.BusyCore || st.State != mihomo.StateStopping || st.PID != running.PID || st.Session != running.Session || st.LastError != stopErr.Error() {
		t.Fatalf("after unconfirmed stop: busy=%v status=%+v", s.BusyCore, st)
	}
	if s.SystemProxyStatus().Port != 0 || !s.Cfg.SysProxy.Enabled {
		t.Fatal("unconfirmed stop must release the proxy without changing the preference")
	}

	core.mu.Lock()
	core.st.State, core.st.PID, core.st.LastError = mihomo.StateStopped, 0, ""
	core.stopErr = nil
	exited := core.st
	core.mu.Unlock()
	s.coreExited(exited)
	s.Drain(nil)
	if s.BusyCore || s.CoreStatus != exited {
		t.Fatalf("after late exit: busy=%v status=%+v, want %+v", s.BusyCore, s.CoreStatus, exited)
	}
	calls.want(t)
}

func TestSystemProxyQuitRestoresOnlyOnce(t *testing.T) {
	s, _, _, calls := newProxyTestApp(t)
	s.ToggleSysProxy()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")
	s.Shutdown()
	s.Shutdown()
	calls.want(t, "restore", "stop")
	if s.SystemProxyStatus().Port != 0 || !s.Store.Config().SysProxy.Enabled {
		t.Fatal("quit should restore the OS settings without changing the preference")
	}
}

func TestSessionIPCPathGeneratesUniquePaths(t *testing.T) {
	if got := sessionIPCPath(""); got != "" {
		t.Fatalf("empty base = %q, want empty", got)
	}
	a, b := sessionIPCPath(`\\.\pipe\shine-mihomo`), sessionIPCPath(`\\.\pipe\shine-mihomo`)
	if a == b || a == `\\.\pipe\shine-mihomo` {
		t.Fatalf("expected unique pipe paths, got %q and %q", a, b)
	}
	u1, u2 := sessionIPCPath("/tmp/shine-mihomo.sock"), sessionIPCPath("/tmp/shine-mihomo.sock")
	if u1 == u2 || u1 == "/tmp/shine-mihomo.sock" || filepath.Ext(u1) != ".sock" {
		t.Fatalf("expected unique .sock paths, got %q and %q", u1, u2)
	}
}

func TestSystemProxyVerifiesManagedPIDBeforeTakeover(t *testing.T) {
	s, platform, core, calls := newProxyTestApp(t)
	s.ToggleSysProxy()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")
	if platform.lastCheckPID != core.Status().PID {
		t.Fatalf("CheckProxyListener PID = %d, want %d", platform.lastCheckPID, core.Status().PID)
	}
}
