package state

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

func TestProfileSchedulerAndDownloadDeduplication(t *testing.T) {
	s, _, srv := newApplyTest(t)
	startApplyCore(t, s)

	var gets atomic.Int32
	gate := make(chan struct{})
	firstEntered := make(chan struct{}, 1)
	var failFirst atomic.Bool
	failFirst.Store(true)

	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := gets.Add(1)
		if n == 1 {
			_, _ = w.Write([]byte("rules:\n  - MATCH,DIRECT\n"))
			return
		}
		if n == 2 {
			select {
			case firstEntered <- struct{}{}:
			default:
			}
			<-gate
			if failFirst.Load() {
				http.Error(w, "upstream temporary error", http.StatusServiceUnavailable)
				return
			}
		}
		_, _ = w.Write([]byte("rules:\n  - MATCH,REJECT\n"))
	}))
	defer sub.Close()

	// Seed initial remote profile with 60-minute update schedule.
	meta, err := s.Store.DownloadProfile(context.Background(), sub.URL+"/sub.yaml", "SchedSub", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProfileSchedule(meta.ID, meta.Name, 60); err != nil {
		t.Fatal(err)
	}
	// Backdate UpdatedAt so it is due for scheduled update.
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Profiles[0].UpdatedAt = oldTime
	}); err != nil {
		t.Fatal(err)
	}
	s.Cfg = s.Store.Config()

	// Trigger concurrent manual + scheduled updates for the same profile ID.
	s.DownloadProfileAsync(meta.URL, meta.Name, meta.ID)
	select {
	case <-firstEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("first download did not reach server")
	}
	// Second manual trigger and scheduler trigger must be deduplicated while in flight.
	s.DownloadProfileAsync(meta.URL, meta.Name, meta.ID)
	if started := s.CheckDueProfileUpdates(time.Now()); started != 0 {
		t.Fatalf("scheduler started %d duplicate downloads while profile was busy", started)
	}

	// Release first download to fail with 503; old YAML must be preserved.
	close(gate)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		inFlight := len(s.inFlightProfiles)
		s.mu.Unlock()
		if inFlight == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Drain(nil)
	if gets.Load() != 2 {
		t.Fatalf("server saw %d GETs (1 seed + 1 deduped failure), want 2", gets.Load())
	}
	raw, err := s.Store.ReadProfileYAML(meta.ID)
	if err != nil || !strings.Contains(raw, "MATCH,DIRECT") {
		t.Fatalf("failed update altered saved YAML: %q (err=%v)", raw, err)
	}

	// Next scheduler check succeeds and reloads active core.
	failFirst.Store(false)
	if started := s.CheckDueProfileUpdates(time.Now()); started != 1 {
		t.Fatalf("scheduler started %d updates after previous failure cleared, want 1", started)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		inFlight := len(s.inFlightProfiles)
		s.mu.Unlock()
		if inFlight == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitApply(t, s)
	s.Drain(nil)

	raw, err = s.Store.ReadProfileYAML(meta.ID)
	if err != nil || !strings.Contains(raw, "MATCH,REJECT") {
		t.Fatalf("scheduled retry did not update YAML: %q (err=%v)", raw, err)
	}
	if len(srv.puts()) == 0 {
		t.Fatal("expected active profile reload after scheduled update")
	}
	// Immediately checking again before 60 minutes elapse must not trigger another download.
	if started := s.CheckDueProfileUpdates(time.Now()); started != 0 {
		t.Fatalf("scheduler re-triggered non-due profile: %d", started)
	}
}

func TestFlushFakeIPStatusHandling(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		wantTitle string
		wantKind  ui.ToastKind
	}{
		{name: "Success", status: http.StatusNoContent, wantTitle: "Fake-IP Cache Flushed", wantKind: ui.ToastSuccess},
		{name: "Unsupported404", status: http.StatusNotFound, wantTitle: "Fake-IP Flush Unsupported", wantKind: ui.ToastWarning},
		{name: "Unsupported501", status: http.StatusNotImplemented, wantTitle: "Fake-IP Flush Unsupported", wantKind: ui.ToastWarning},
		{name: "ServerError", status: http.StatusInternalServerError, wantTitle: "Fake-IP Flush Failed", wantKind: ui.ToastError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store, err := config.OpenStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s := New(store, &proxyTestPlatform{calls: &proxyTestLog{}}, nil)
			t.Cleanup(s.Shutdown)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/cache/fakeip/flush" {
					w.WriteHeader(tc.status)
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()

			cli := mihomo.NewClient(mihomo.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://")})
			s.StartStreams(cli)
			defer s.StopStreams()

			session, gotCli := s.controllerSession()
			s.FlushingFakeIP, s.flushingFakeIPSession = true, session
			s.flushFakeIP(session, gotCli)

			s.mu.Lock()
			toasts := append([]ToastMsg(nil), s.inToasts...)
			s.mu.Unlock()
			s.Drain(nil)

			if s.FlushingFakeIP {
				t.Fatal("FlushingFakeIP should clear after completion")
			}
			if len(toasts) != 1 || toasts[0].Title != tc.wantTitle || toasts[0].Kind != tc.wantKind {
				t.Fatalf("toasts = %+v, want title %q kind %v", toasts, tc.wantTitle, tc.wantKind)
			}
		})
	}
}

func TestSaveDNSAndSnifferAppliesAndRollsBackOnRejection(t *testing.T) {
	s, _, srv := newApplyTest(t)
	if _, err := s.CreateLocalProfile("Base"); err != nil {
		t.Fatal(err)
	}
	startApplyCore(t, s)

	// Save controlled DNS settings -> core reload receives dns & hosts.
	if err := s.SaveDNSSettings(config.DNSSettings{
		Control:           true,
		Enable:            true,
		EnhancedMode:      "fake-ip",
		DefaultNameserver: []string{"223.5.5.5"},
		Nameserver:        []string{"https://doh.pub/dns-query"},
		UseHosts:          true,
		Hosts:             map[string]string{"app.local": "127.0.0.1"},
	}); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	applyDrain(s)

	runtimeYAML := readRuntime(t, s)
	if !strings.Contains(runtimeYAML, "enhanced-mode: fake-ip") || !strings.Contains(runtimeYAML, "app.local: 127.0.0.1") {
		t.Fatalf("runtime YAML missing DNS settings:\n%s", runtimeYAML)
	}

	// Reject next reload (e.g. bad sniffer option rejected by core) -> previous runtime YAML preserved.
	srv.setStatus(http.StatusBadRequest)
	if err := s.SaveSnifferSettings(config.SnifferSettings{
		Control:     true,
		Enable:      true,
		HTTP:        true,
		TLS:         true,
		ForceDomain: []string{"bad.example"},
	}); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	applyDrain(s)

	if s.ProfileApply.LastError == "" {
		t.Fatal("expected ProfileApply.LastError when core rejected Sniffer reload")
	}
	if got := readRuntime(t, s); got != runtimeYAML {
		t.Fatalf("rejected Sniffer reload overwrote confirmed runtime config:\ngot:\n%s\nwant:\n%s", got, runtimeYAML)
	}
}

func TestTUNElevationAndDesiredVsActualStatus(t *testing.T) {
	s, core, srv := newApplyTest(t)
	if _, err := s.CreateLocalProfile("TUNProfile"); err != nil {
		t.Fatal(err)
	}
	startApplyCore(t, s)

	if st := s.TUNStatus(); st.Desired || st.Active || st.Elevated {
		t.Fatalf("unexpected initial TUN status: %+v", st)
	}

	// Enabling TUN on an unprivileged managed core must restart via StartSidecarElevated.
	srv.setConfigs(`{"tun":{"enable":true}}`)
	s.SetTUNEnabled(true)
	waitCoreTask(t, s)
	applyDrain(s)
	if !core.Status().Elevated {
		t.Fatal("expected managed core to restart elevated when TUN was enabled")
	}
	if rt := readRuntime(t, s); !strings.Contains(rt, "enable: true") || !strings.Contains(rt, "stack: mixed") {
		t.Fatalf("runtime config missing enabled TUN:\n%s", rt)
	}

	// Disabling TUN while already elevated reloads in place with tun.enable: false.
	reloadsBefore := len(srv.puts())
	s.SetTUNEnabled(false)
	waitApply(t, s)
	applyDrain(s)
	if len(srv.puts()) != reloadsBefore+1 {
		t.Fatalf("disabling TUN on elevated core should reload in place; reloads=%d", len(srv.puts()))
	}
	if rt := readRuntime(t, s); !strings.Contains(rt, "enable: false") {
		t.Fatalf("runtime config missing tun.enable=false:\n%s", rt)
	}

	// Simulate UAC denial when elevating: Desired=true, Active=false, LastError populated.
	s.StopCoreAsync()
	waitCoreTask(t, s)
	applyDrain(s)

	core.startErr = mihomo.ErrElevationDenied
	s.SetTUNEnabled(true)
	s.StartCoreAsync()
	waitCoreTask(t, s)
	applyDrain(s)

	st := s.TUNStatus()
	if !st.Desired || st.Active || !strings.Contains(st.LastError, "elevation") {
		t.Fatalf("expected Desired=true, Active=false, elevation error after UAC denial; got %+v", st)
	}
}

func TestTUNStartupWaitsForConsentWithoutDeadline(t *testing.T) {
	s, _, core, calls := newProxyTestApp(t)
	pending := make(chan context.Context, 1)
	core.beforeStart = func(ctx context.Context) error {
		pending <- ctx
		<-ctx.Done()
		return ctx.Err()
	}
	s.SetTUNEnabled(true)
	s.StartCoreAsync()
	select {
	case ctx := <-pending:
		if _, ok := ctx.Deadline(); ok {
			t.Error("startup deadline includes the UAC consent wait")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("core did not begin elevated startup")
	}

	s.StopCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "start-elevated", "stop")
}

func TestTUNStartupWaitsForActualActivation(t *testing.T) {
	s, _, srv := newApplyTest(t)
	// /version is ready before Mihomo finishes creating the adapter.
	srv.setConfigs(`{"tun":{"enable":false}}`, `{"tun":{"enable":true,"stack":"gVisor"}}`)
	s.SetTUNEnabled(true)
	startApplyCore(t, s)

	if st := s.TUNStatus(); !st.Desired || !st.Active || !st.ActualKnown || !st.Elevated || st.LastError != "" {
		t.Fatalf("expected activation confirmed during startup, got %+v", st)
	}
	if got := s.CoreConfig.Tun.Stack; got != "gVisor" {
		t.Fatalf("expected the confirmed core stack, got %q", got)
	}
}

func TestTUNDisableDuringStartupIsApplied(t *testing.T) {
	s, core, srv := newApplyTest(t)
	srv.setConfigs(`{"tun":{"enable":true}}`)
	core.startEntered, core.startRelease = make(chan struct{}), make(chan struct{})
	applyEntered, applyRelease := srv.blockNext()
	s.SetTUNEnabled(true)
	s.StartCoreAsync()
	waitSignal(t, core.startEntered)
	s.SetTUNEnabled(false)
	close(core.startRelease)
	waitCoreTask(t, s)
	waitSignal(t, applyEntered)
	srv.setConfigs(`{"tun":{"enable":false}}`)
	close(applyRelease)
	waitApply(t, s)

	if got := len(srv.puts()); got != 1 {
		t.Fatalf("expected one reload for the saved off preference, got %d", got)
	}
	if rt := readRuntime(t, s); !strings.Contains(rt, "enable: false") {
		t.Fatalf("runtime did not apply the off preference:\n%s", rt)
	}
	s.mu.Lock()
	for _, toast := range s.inToasts {
		if toast.Title == "TUN Enable Failed" || toast.Title == "TUN Status Unverified" {
			s.mu.Unlock()
			t.Fatalf("superseded startup reported %q", toast.Title)
		}
	}
	s.mu.Unlock()
	applyDrain(s)
	if st := s.TUNStatus(); st.Desired || !st.CoreRunning || st.LastError != "" {
		t.Fatalf("expected TUN off with the core still running, got %+v", st)
	}
}

func TestTUNReloadReportsActivationSeparately(t *testing.T) {
	s, core, srv := newApplyTest(t)
	srv.setConfigs(`{"tun":{"enable":true}}`)
	s.SetTUNEnabled(true)
	startApplyCore(t, s)
	session := core.Status().Session

	for _, tc := range []struct {
		name, result, toast   string
		known, active, failed bool
	}{
		{"disabled", `{"tun":{"enable":false}}`, "TUN Enable Failed", true, false, true},
		{"recovered", `{"tun":{"enable":true}}`, "Config Reloaded", true, true, false},
		{"missing", `{"tun":{}}`, "TUN Status Unverified", false, false, false},
		{"unavailable", "", "TUN Status Unverified", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv.setConfigs(tc.result)
			s.ReloadActiveProfileAsync()
			waitApply(t, s)
			s.mu.Lock()
			var titles []string
			for _, toast := range s.inToasts {
				titles = append(titles, toast.Title)
			}
			s.mu.Unlock()
			applyDrain(s)
			if len(titles) != 1 || titles[0] != tc.toast {
				t.Fatalf("expected only %q, got %v", tc.toast, titles)
			}
			if st := s.TUNStatus(); !st.Desired || !st.CoreRunning || st.ActualKnown != tc.known || st.Active != tc.active || (st.LastError != "") != tc.failed {
				t.Fatalf("unexpected TUN outcome: %+v", st)
			}
			if core.Status().Session != session || !s.ProfileApply.Applied || s.ProfileApply.LastError != "" {
				t.Fatalf("TUN outcome changed successful profile or core state: %+v; %+v", s.ProfileApply, core.Status())
			}
			if rt := readRuntime(t, s); !strings.Contains(rt, "enable: true") {
				t.Fatalf("applied runtime omitted desired TUN configuration:\n%s", rt)
			}
		})
	}
}

func TestEffectiveCoreSettingsReflectInheritedLiveCoreConfig(t *testing.T) {
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(store, &proxyTestPlatform{calls: &proxyTestLog{}}, nil)
	t.Cleanup(s.Shutdown)

	s.CoreStatus = mihomo.StatusSnapshot{State: mihomo.StateRunning, Version: "v1.19.34"}
	s.CoreConfig = mihomo.CoreConfig{
		Mode:     "global",
		AllowLAN: true,
		IPv6:     true,
		LogLevel: "warning",
	}
	if s.EffectiveCoreMode() != "global" || !s.EffectiveAllowLAN() || !s.EffectiveIPv6() || s.EffectiveLogLevel() != "warning" {
		t.Fatalf("expected inherited live values, got mode=%q allowLAN=%v ipv6=%v logLevel=%q",
			s.EffectiveCoreMode(), s.EffectiveAllowLAN(), s.EffectiveIPv6(), s.EffectiveLogLevel())
	}

	s.SetOutboundMode("rule")
	if s.EffectiveCoreMode() != "rule" {
		t.Fatalf("expected explicit mode rule, got %q", s.EffectiveCoreMode())
	}
	s.SetAllowLAN(false)
	s.SetIPv6(false)
	s.SetLogLevel("debug")
	if s.EffectiveAllowLAN() || s.EffectiveIPv6() || s.EffectiveLogLevel() != "debug" {
		t.Fatalf("expected explicit UI overrides to win, got allowLAN=%v ipv6=%v logLevel=%q",
			s.EffectiveAllowLAN(), s.EffectiveIPv6(), s.EffectiveLogLevel())
	}
}

func TestRapidAllowLANToggleAppliesLatestValueLast(t *testing.T) {
	s, _, h := newApplyTest(t)
	startApplyCore(t, s)

	var mu sync.Mutex
	var seen []bool
	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	allDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/configs" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			val, _ := body["allow-lan"].(bool)
			mu.Lock()
			n := len(seen)
			seen = append(seen, val)
			mu.Unlock()
			if n == 0 {
				close(firstEntered)
				<-firstRelease
			} else if n == 1 {
				close(allDone)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	_ = h

	s.StartStreams(mihomo.NewClient(mihomo.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://")}))
	defer s.StopStreams()

	s.SetAllowLAN(true)
	waitSignal(t, firstEntered)
	s.SetAllowLAN(false)
	close(firstRelease)
	waitSignal(t, allDone)

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[len(seen)-1] {
		t.Fatalf("final PATCH allow-lan should be false, got sequence %v", seen)
	}
}

func TestProfileReloadAndAllowLANPatchShareOrder(t *testing.T) {
	s, _, h := newApplyTest(t)
	s.SetAllowLAN(true)
	startApplyCore(t, s)

	entered, release := h.blockNext()
	patchDone := make(chan struct{})
	h.mu.Lock()
	h.patch = patchDone
	h.mu.Unlock()

	s.ReloadActiveProfileAsync()
	waitSignal(t, entered)

	// Toggle Allow LAN off while full PUT reload is in flight; PATCH must serialize after PUT.
	s.SetAllowLAN(false)
	select {
	case <-patchDone:
		t.Fatal("PATCH bypassed an in-flight full PUT reload")
	case <-time.After(60 * time.Millisecond):
	}
	close(release)
	waitApply(t, s)
	waitSignal(t, patchDone)

	h.mu.Lock()
	reqs := append([]applyRequest(nil), h.requests...)
	h.mu.Unlock()
	if len(reqs) != 2 || reqs[0].method != http.MethodPut || reqs[1].method != http.MethodPatch {
		t.Fatalf("expected [PUT, PATCH], got %+v", reqs)
	}
	if v, ok := reqs[1].body["allow-lan"].(bool); !ok || v {
		t.Fatalf("final PATCH body = %+v, want allow-lan=false", reqs[1].body)
	}
}

func TestCoreSettingsChangedDuringStartupAppliedWhenReady(t *testing.T) {
	s, core, h := newApplyTest(t)
	s.SetAllowLAN(true)

	core.startEntered, core.startRelease = make(chan struct{}), make(chan struct{})
	patchDone := make(chan struct{})
	h.mu.Lock()
	h.patch = patchDone
	h.mu.Unlock()

	s.StartCoreAsync()
	waitSignal(t, core.startEntered)

	// Change Allow LAN and Log Level while core startup is still waiting.
	s.SetAllowLAN(false)
	s.SetLogLevel("debug")
	close(core.startRelease)
	waitCoreTask(t, s)
	waitSignal(t, patchDone)

	h.mu.Lock()
	reqs := append([]applyRequest(nil), h.requests...)
	h.mu.Unlock()
	if len(reqs) == 0 || reqs[len(reqs)-1].method != http.MethodPatch {
		t.Fatalf("expected startup reconciliation PATCH, got %+v", reqs)
	}
	body := reqs[len(reqs)-1].body
	if allow, ok := body["allow-lan"].(bool); !ok || allow {
		t.Fatalf("startup reconciliation PATCH missing allow-lan=false: %+v", body)
	}
	if lvl, ok := body["log-level"].(string); !ok || lvl != "debug" {
		t.Fatalf("startup reconciliation PATCH missing log-level=debug: %+v", body)
	}
}

func TestCoreSettingsChangedDuringExternalConnectAppliedWhenReady(t *testing.T) {
	s, core, h := newApplyTest(t)
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Core.ExternalMode = true
		c.Core.SetAllowLAN(true)
		c.Core.SetLogLevel("warning")
	}); err != nil {
		t.Fatal(err)
	}
	s.Cfg = s.Store.Config()

	core.startEntered, core.startRelease = make(chan struct{}), make(chan struct{})
	patchDone := make(chan struct{})
	h.mu.Lock()
	h.patch = patchDone
	h.mu.Unlock()

	s.StartCoreAsync()
	waitSignal(t, core.startEntered)

	// Toggle Allow LAN during external connect wait; unchanged pre-existing LogLevel must not be pushed.
	s.SetAllowLAN(false)
	close(core.startRelease)
	waitCoreTask(t, s)
	waitSignal(t, patchDone)

	h.mu.Lock()
	reqs := append([]applyRequest(nil), h.requests...)
	h.mu.Unlock()
	if len(reqs) != 1 || reqs[0].method != http.MethodPatch {
		t.Fatalf("expected single external connect reconciliation PATCH, got %+v", reqs)
	}
	body := reqs[0].body
	if allow, ok := body["allow-lan"].(bool); !ok || allow {
		t.Fatalf("external connect PATCH missing allow-lan=false: %+v", body)
	}
	if _, leaked := body["log-level"]; leaked {
		t.Fatalf("external connect PATCH unexpectedly pushed unchanged log-level: %+v", body)
	}
}

func TestTUNReloadReportsFailureAndRecoveryWhenRuntimeWriteFails(t *testing.T) {
	s, _, srv := newApplyTest(t)
	srv.setConfigs(`{"tun":{"enable":true}}`)
	s.SetTUNEnabled(true)
	startApplyCore(t, s)

	// Break WriteRuntimeConfig by replacing work/config.yaml with a directory.
	rtPath := s.Store.RuntimeConfigPath()
	if err := os.Remove(rtPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(rtPath, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rtPath) })

	// 1. TUN did not activate while disk save also failed: both errors must be reported.
	srv.setConfigs(`{"tun":{"enable":false}}`)
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	s.mu.Lock()
	var titles []string
	for _, toast := range s.inToasts {
		titles = append(titles, toast.Title)
	}
	s.mu.Unlock()
	applyDrain(s)

	if !slices.Contains(titles, "Runtime Config Save Failed") || !slices.Contains(titles, "TUN Enable Failed") {
		t.Fatalf("expected both save warning and TUN Enable Failed toast, got %v", titles)
	}
	if st := s.TUNStatus(); !st.ActualKnown || st.Active || st.LastError == "" {
		t.Fatalf("expected TUN failure recorded despite write error, got %+v", st)
	}
	if !s.ProfileApply.Applied || s.ProfileApply.LastError == "" {
		t.Fatalf("expected applied profile with write error, got %+v", s.ProfileApply)
	}

	// 2. TUN recovers while disk save still fails: stale TUN error must clear, without Config Reloaded toast.
	srv.setConfigs(`{"tun":{"enable":true}}`)
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	s.mu.Lock()
	titles = nil
	for _, toast := range s.inToasts {
		titles = append(titles, toast.Title)
	}
	s.mu.Unlock()
	applyDrain(s)

	if !slices.Contains(titles, "Runtime Config Save Failed") || slices.Contains(titles, "Config Reloaded") {
		t.Fatalf("expected save warning without Config Reloaded toast, got %v", titles)
	}
	if st := s.TUNStatus(); !st.ActualKnown || !st.Active || st.LastError != "" {
		t.Fatalf("expected stale TUN error cleared on recovery despite write error, got %+v", st)
	}
}
