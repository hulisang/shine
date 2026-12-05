package state

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"shine/internal/config"
	"shine/internal/mihomo"
)

func TestPeriodicAndManualCoreGC(t *testing.T) {
	var gcCalls atomic.Int32
	var gcStatus atomic.Int32
	gcStatus.Store(http.StatusNoContent)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/debug/gc" {
			gcCalls.Add(1)
			w.WriteHeader(int(gcStatus.Load()))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s, _, _, _ := newProxyTestApp(t)
	cli := mihomo.NewClient(mihomo.Endpoint{Addr: srv.Listener.Addr().String()})
	s.StartStreams(cli)
	defer s.StopStreams()

	startTime := time.Now()
	s.mu.Lock()
	s.gcSessionStartedAt = startTime
	s.mu.Unlock()

	// Disabled when AutoGCMinutes == 0.
	if s.CheckDueCoreGC(startTime.Add(30 * time.Minute)) {
		t.Fatal("CheckDueCoreGC fired while AutoGCMinutes == 0")
	}

	if !s.SaveCoreOpsSettings(10, 3) {
		t.Fatal("SaveCoreOpsSettings failed")
	}
	// Too early (5m < 10m).
	if s.CheckDueCoreGC(startTime.Add(5 * time.Minute)) {
		t.Fatal("CheckDueCoreGC fired before interval elapsed")
	}
	// Due at 10m.
	dueAt := startTime.Add(10 * time.Minute)
	if !s.CheckDueCoreGC(dueAt) {
		t.Fatal("CheckDueCoreGC did not fire at 10m interval")
	}
	waitUntil(t, 3*time.Second, "scheduled GC finished", func() bool {
		s.Drain(nil)
		return !s.GCInFlight && !s.LastGCAt.IsZero() && gcCalls.Load() == 1
	})

	// Should not fire again before another 10m elapses.
	if s.CheckDueCoreGC(dueAt.Add(9 * time.Minute)) {
		t.Fatal("CheckDueCoreGC re-fired before next interval")
	}

	// Unsupported 404 reports clean message on manual trigger.
	gcStatus.Store(http.StatusNotFound)
	if !s.TriggerCoreGCAsync(true) {
		t.Fatal("manual TriggerCoreGCAsync did not start")
	}
	waitUntil(t, 3*time.Second, "unsupported GC finished", func() bool {
		s.Drain(nil)
		return !s.GCInFlight && s.LastGCError != ""
	})
}

func TestAutoRestartDisabledDoesNotRestartOnCrash(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.SysProxy.Enabled = true
		c.Core.AutoRestart = false
	}); err != nil {
		t.Fatal(err)
	}
	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")

	// Simulate unexpected crash.
	crashed := core.Status()
	crashed.State, crashed.PID, crashed.LastError = mihomo.StateStopped, 0, "mihomo exited unexpectedly"
	core.mu.Lock()
	core.st = crashed
	core.mu.Unlock()
	s.coreExited(crashed)
	s.Drain(nil)

	calls.want(t, "restore")
	if s.AutoRestartPending || s.AutoRestartCount != 0 {
		t.Fatalf("unexpected auto-restart when disabled: pending=%v count=%d", s.AutoRestartPending, s.AutoRestartCount)
	}
}

func TestAutoRestartTransientCrashRecoversAndResetsAfterStability(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.autoRestartDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	s.autoRestartStableWindow = 80 * time.Millisecond
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.SysProxy.Enabled = true
		c.Core.AutoRestart = true
		c.Core.AutoRestartMax = 3
	}); err != nil {
		t.Fatal(err)
	}

	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")

	// Simulate one unexpected crash -> releases OS proxy, restarts, re-applies OS proxy.
	crashed := core.Status()
	crashed.State, crashed.PID, crashed.LastError = mihomo.StateStopped, 0, "crash 1"
	core.mu.Lock()
	core.st = crashed
	core.mu.Unlock()
	s.coreExited(crashed)

	waitUntil(t, 3*time.Second, "auto-restart recovered and stabilized", func() bool {
		s.Drain(nil)
		return s.CoreStatus.State == mihomo.StateRunning &&
			s.CoreStatus.Session > crashed.Session &&
			!s.AutoRestartPending &&
			s.AutoRestartCount == 0
	})
	calls.want(t, "restore", "start", "check:127.0.0.1:7890", "apply:7890")
}

func TestAutoRestartContinuousStartFailuresHaltWithoutProxyTakeover(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.autoRestartDelays = []time.Duration{15 * time.Millisecond, 15 * time.Millisecond, 15 * time.Millisecond}
	s.autoRestartStableWindow = 200 * time.Millisecond
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.SysProxy.Enabled = true
		c.Core.AutoRestart = true
		c.Core.AutoRestartMax = 3
	}); err != nil {
		t.Fatal(err)
	}

	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")

	// All subsequent starts fail.
	core.beforeStart = func(context.Context) error {
		return errors.New("broken core")
	}

	crashed := core.Status()
	crashed.State, crashed.PID, crashed.LastError = mihomo.StateStopped, 0, "crash"
	core.mu.Lock()
	core.st = crashed
	core.mu.Unlock()
	s.coreExited(crashed)

	waitUntil(t, 3*time.Second, "auto-restart circuit breaker halted", func() bool {
		s.Drain(nil)
		return s.AutoRestartHalted && !s.AutoRestartPending && !s.BusyCore
	})

	// OS proxy was released on crash and NEVER re-taken during the 3 failed retries.
	calls.want(t, "restore", "start", "start", "start")
	if st := s.SystemProxyStatus(); st.Port != 0 {
		t.Fatalf("system proxy should remain released after halted auto-restart, got %+v", st)
	}
}

func TestAutoRestartRapidCrashLoopDefersSystemProxyUntilStable(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.autoRestartDelays = []time.Duration{15 * time.Millisecond, 15 * time.Millisecond, 15 * time.Millisecond}
	s.autoRestartStableWindow = 120 * time.Millisecond
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.SysProxy.Enabled = true
		c.Core.AutoRestart = true
		c.Core.AutoRestartMax = 3
	}); err != nil {
		t.Fatal(err)
	}

	// Initial manual start.
	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")

	crashCurrent := func(msg string) mihomo.StatusSnapshot {
		st := core.Status()
		st.State, st.PID, st.LastError = mihomo.StateStopped, 0, msg
		core.mu.Lock()
		core.st = st
		core.mu.Unlock()
		s.coreExited(st)
		return st
	}

	// Crash #1: isolated crash -> restarts and recovers proxy normally.
	s1 := crashCurrent("crash 1")
	waitUntil(t, 3*time.Second, "restart 1 running", func() bool {
		s.Drain(nil)
		return s.CoreStatus.State == mihomo.StateRunning && s.CoreStatus.Session > s1.Session && !s.BusyCore
	})
	calls.want(t, "restore", "start", "check:127.0.0.1:7890", "apply:7890")

	// Crash #2 before stability window expires -> enters deferred-proxy mode!
	s2 := crashCurrent("crash 2")
	waitUntil(t, 3*time.Second, "restart 2 running", func() bool {
		s.Drain(nil)
		return s.CoreStatus.State == mihomo.StateRunning && s.CoreStatus.Session > s2.Session && !s.BusyCore
	})
	// Immediately after restart #2, proxy must NOT be taken over yet (only restore + start).
	calls.want(t, "restore", "start")
	if st := s.SystemProxyStatus(); st.Port != 0 {
		t.Fatalf("proxy should be deferred during crash loop, got %+v", st)
	}

	// Now let restart #2 survive the stability window -> proxy is re-applied and crash counter resets!
	waitUntil(t, 3*time.Second, "stability window promotes deferred proxy", func() bool {
		s.Drain(nil)
		return s.AutoRestartCount == 0 && s.SystemProxyStatus().Port == 7890
	})
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")
}

func TestAutoRestartCanceledByManualStop(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	s.autoRestartDelays = []time.Duration{5 * time.Second}
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.SysProxy.Enabled = true
		c.Core.AutoRestart = true
		c.Core.AutoRestartMax = 3
	}); err != nil {
		t.Fatal(err)
	}

	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")

	crashed := core.Status()
	crashed.State, crashed.PID, crashed.LastError = mihomo.StateStopped, 0, "crash"
	core.mu.Lock()
	core.st = crashed
	core.mu.Unlock()
	s.coreExited(crashed)
	s.Drain(nil)
	if !s.AutoRestartPending {
		t.Fatal("expected AutoRestartPending after crash")
	}

	s.StopCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	if s.AutoRestartPending || s.AutoRestartCount != 0 {
		t.Fatalf("StopCoreAsync did not cancel pending auto-restart: pending=%v count=%d", s.AutoRestartPending, s.AutoRestartCount)
	}
}
