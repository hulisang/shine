package state

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

type applyRequest struct {
	method, target string
	body           map[string]any
}

type applyServer struct {
	mu       sync.Mutex
	requests []applyRequest
	status   int
	block    chan struct{}
	entered  chan struct{}
	patch    chan struct{}
}

func (h *applyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/configs" || (r.Method != http.MethodPut && r.Method != http.MethodPatch) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	h.mu.Lock()
	h.requests = append(h.requests, applyRequest{r.Method, r.URL.RequestURI(), body})
	if r.Method == http.MethodPatch && h.patch != nil {
		close(h.patch)
		h.patch = nil
	}
	status, block, entered := h.status, h.block, h.entered
	if r.Method == http.MethodPut && block != nil {
		h.block, h.entered = nil, nil
	} else {
		block, entered = nil, nil
	}
	h.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if block != nil {
		select {
		case <-block:
		case <-r.Context().Done():
			return
		}
	}
	if status == 0 {
		status = http.StatusNoContent
	}
	w.WriteHeader(status)
}

func (h *applyServer) puts() []applyRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []applyRequest
	for _, r := range h.requests {
		if r.method == http.MethodPut {
			out = append(out, r)
		}
	}
	return out
}

func (h *applyServer) setStatus(status int) { h.mu.Lock(); h.status = status; h.mu.Unlock() }
func (h *applyServer) blockNext() (chan struct{}, chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.block, h.entered = make(chan struct{}), make(chan struct{})
	return h.entered, h.block
}

type applyCore struct {
	mu           sync.Mutex
	status       mihomo.StatusSnapshot
	client       *mihomo.Client
	startEntered chan struct{}
	startRelease chan struct{}
	startErr     error
}

func (m *applyCore) Status() mihomo.StatusSnapshot { m.mu.Lock(); defer m.mu.Unlock(); return m.status }
func (m *applyCore) Client() *mihomo.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.State == mihomo.StateRunning || m.status.State == mihomo.StateExternal {
		return m.client
	}
	return nil
}
func (m *applyCore) StartSidecar(ctx context.Context, _, _, _ string, _ mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	if m.startEntered != nil {
		close(m.startEntered)
		select {
		case <-m.startRelease:
		case <-ctx.Done():
			return nil, mihomo.VersionInfo{}, ctx.Err()
		}
	}
	if m.startErr != nil {
		return nil, mihomo.VersionInfo{}, m.startErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status = mihomo.StatusSnapshot{State: mihomo.StateRunning, PID: 1024, Session: m.status.Session + 1}
	return m.client, mihomo.VersionInfo{}, nil
}
func (m *applyCore) ConnectExternal(context.Context, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status = mihomo.StatusSnapshot{State: mihomo.StateExternal, Session: m.status.Session + 1}
	return m.client, mihomo.VersionInfo{}, nil
}
func (m *applyCore) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.State, m.status.PID = mihomo.StateStopped, 0
	return nil
}

func newApplyTest(t *testing.T) (*AppState, *applyCore, *applyServer) {
	t.Helper()
	h := &applyServer{}
	server := httptest.NewServer(h)
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	platform := &proxyTestPlatform{calls: &proxyTestLog{}}
	s := New(store, platform, nil)
	core := &applyCore{status: mihomo.StatusSnapshot{State: mihomo.StateStopped}, client: mihomo.NewClient(mihomo.Endpoint{Addr: server.URL})}
	s.manager = core
	t.Cleanup(func() { s.Shutdown(); server.Close() })
	return s, core, h
}

func waitApply(t *testing.T, s *AppState) {
	t.Helper()
	for {
		s.lifecycleMu.Lock()
		done := s.profileTask
		s.lifecycleMu.Unlock()
		if done == nil {
			return
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("profile task did not finish")
		}
	}
}
func waitSignal(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event")
	}
}
func applyDrain(s *AppState) { s.Drain(&ui.Toaster{}) }
func makeProfile(t *testing.T, s *AppState, name string) config.ProfileMeta {
	t.Helper()
	p, err := s.CreateLocalProfile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProfileYAML(p.ID, "proxies: []\nrules:\n  - MATCH,"+name+"\n"); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	return p
}
func readRuntime(t *testing.T, s *AppState) string {
	t.Helper()
	b, err := os.ReadFile(s.Store.RuntimeConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func startApplyCore(t *testing.T, s *AppState) {
	t.Helper()
	s.StartCoreAsync()
	waitCoreTask(t, s)
	waitApply(t, s)
	applyDrain(s)
}
func assertApplied(t *testing.T, s *AppState, p config.ProfileMeta) {
	t.Helper()
	applyDrain(s)
	got := s.ProfileApply
	if !got.Applied || got.ID != p.ID || got.Name != p.Name || got.UpdatedAt.IsZero() || got.Pending || got.Uncertain {
		t.Fatalf("applied snapshot = %+v, want %s", got, p.ID)
	}
}

func TestProfileApplyRapidSwitchSkipsSuperseded(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	c := makeProfile(t, s, "charlie")
	startApplyCore(t, s)
	entered, release := h.blockNext()
	s.ActivateProfile(a.ID)
	waitSignal(t, entered)
	s.ActivateProfile(b.ID)
	s.ActivateProfile(c.ID)
	close(release)
	waitApply(t, s)
	assertApplied(t, s, c)
	puts := h.puts()
	if len(puts) != 2 {
		t.Fatalf("PUTs = %+v; want first and final only", puts)
	}
	for _, req := range puts {
		if req.target != "/configs?force=true" || req.body["path"] != nil || req.body["payload"] == nil {
			t.Fatalf("bad reload request: %+v", req)
		}
	}
	if !strings.Contains(readRuntime(t, s), "MATCH,charlie") {
		t.Fatal("runtime does not contain winning profile")
	}
}

func TestProfileApplySwitchDuringStartup(t *testing.T) {
	s, core, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	s.ActivateProfile(a.ID)
	waitApply(t, s)
	core.startEntered, core.startRelease = make(chan struct{}), make(chan struct{})
	s.StartCoreAsync()
	waitSignal(t, core.startEntered)
	s.ActivateProfile(b.ID)
	close(core.startRelease)
	waitCoreTask(t, s)
	waitApply(t, s)
	assertApplied(t, s, b)
	if !strings.Contains(readRuntime(t, s), "MATCH,bravo") {
		t.Fatal("startup switch was lost")
	}
	if len(h.puts()) != 1 {
		t.Fatalf("startup switch PUTs = %d, want 1", len(h.puts()))
	}
}

func TestProfileApplyRejectionPreservesAppliedAndRuntime(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	startApplyCore(t, s)
	s.ActivateProfile(a.ID)
	waitApply(t, s)
	assertApplied(t, s, a)
	before := readRuntime(t, s)
	old := s.ProfileApply
	h.setStatus(http.StatusBadRequest)
	if err := s.SaveProfileYAML(a.ID, "proxies: []\nrules:\n  - MATCH,changed\n"); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	applyDrain(s)
	if got := s.ProfileApply; !got.Applied || got.ID != old.ID || !got.UpdatedAt.Equal(old.UpdatedAt) || got.LastError == "" || got.Uncertain {
		t.Fatalf("same-ID rejection snapshot = %+v", got)
	}
	if readRuntime(t, s) != before {
		t.Fatal("rejection changed runtime file")
	}
	s.ActivateProfile(b.ID)
	waitApply(t, s)
	applyDrain(s)
	if got := s.ProfileApply; !got.Applied || got.ID != a.ID || got.LastError == "" || got.Uncertain {
		t.Fatalf("stale applied snapshot = %+v", got)
	}
	if readRuntime(t, s) != before {
		t.Fatal("rejected switch changed runtime file")
	}
}

func TestDeleteActiveProfileKeepsAppliedWhenFallbackRejected(t *testing.T) {
	s, core, h := newApplyTest(t)
	active := makeProfile(t, s, "alpha")
	fallback := makeProfile(t, s, "bravo")
	startApplyCore(t, s)
	assertApplied(t, s, active)
	before := readRuntime(t, s)
	if !strings.Contains(before, "MATCH,alpha") {
		t.Fatal("initial runtime did not contain the active profile's rule")
	}
	applied, running := s.ProfileApply, core.Status()

	h.setStatus(http.StatusBadRequest)
	if err := s.DeleteProfile(active.ID); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	applyDrain(s)

	if _, err := os.Stat(s.Store.ProfilePath(active.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted profile YAML must be absent: stat error = %v", err)
	}
	if cfg := s.Store.Config(); cfg.ActiveProfile != fallback.ID || len(cfg.Profiles) != 1 || cfg.Profiles[0].ID != fallback.ID {
		t.Fatalf("deletion did not leave just the selected fallback: active=%q profiles=%+v", cfg.ActiveProfile, cfg.Profiles)
	}
	if s.Cfg.ActiveProfile != fallback.ID {
		t.Fatalf("displayed selection = %q, want fallback %q", s.Cfg.ActiveProfile, fallback.ID)
	}
	puts := h.puts()
	if len(puts) != 1 {
		t.Fatalf("fallback reload PUTs = %d, want 1", len(puts))
	}
	payload, _ := puts[0].body["payload"].(string)
	if puts[0].target != "/configs?force=true" || !strings.Contains(payload, "MATCH,bravo") || strings.Contains(payload, "MATCH,alpha") {
		t.Fatalf("reload did not send the fallback rule: target=%q payload=%q", puts[0].target, payload)
	}
	got := s.ProfileApply
	if !strings.Contains(got.LastError, "HTTP 400") {
		t.Fatalf("fallback rejection was not reported: %+v", got)
	}
	applied.LastError = got.LastError
	if got != applied {
		t.Fatalf("applied snapshot = %+v, want previous application with error %+v", got, applied)
	}
	if core.Status() != running || s.CoreStatus != running || readRuntime(t, s) != before {
		t.Fatal("fallback rejection changed the running session or runtime file")
	}
}

func TestProfileApplyAmbiguousBlocksUntilRestart(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	startApplyCore(t, s)
	s.ActivateProfile(a.ID)
	waitApply(t, s)
	assertApplied(t, s, a)
	h.setStatus(http.StatusInternalServerError)
	s.ActivateProfile(b.ID)
	waitApply(t, s)
	applyDrain(s)
	if got := s.ProfileApply; got.Applied || !got.Uncertain || got.LastError == "" {
		t.Fatalf("ambiguous snapshot = %+v", got)
	}
	n := len(h.puts())
	h.setStatus(http.StatusNoContent)
	s.ActivateProfile(a.ID)
	waitApply(t, s)
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	if len(h.puts()) != n {
		t.Fatal("ambiguous session issued another PUT")
	}
	startApplyCore(t, s)
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	assertApplied(t, s, a)
	if len(h.puts()) != n+1 {
		t.Fatal("restart did not unblock PUT")
	}
}

func TestProfileApplyExternalBoundary(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	if err := s.Store.Update(func(c *config.AppConfig) { c.Core.ExternalMode = true }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Store.RuntimeConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("runtime should initially be absent: %v", err)
	}
	startApplyCore(t, s)
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	if _, err := os.Stat(s.Store.RuntimeConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("external reload created runtime: %v", err)
	}
	if err := os.WriteFile(s.Store.RuntimeConfigPath(), []byte("external sentinel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Configured mode is not proof of the actual connection's ownership.
	if err := s.Store.Update(func(c *config.AppConfig) { c.Core.ExternalMode = false }); err != nil {
		t.Fatal(err)
	}
	s.ActivateProfile(a.ID)
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	if len(h.puts()) != 0 {
		t.Fatal("external controller received config PUT")
	}
	if got := readRuntime(t, s); got != "external sentinel\n" {
		t.Fatalf("external reload changed runtime: %q", got)
	}
	h.mu.Lock()
	h.patch = make(chan struct{})
	patched := h.patch
	h.mu.Unlock()
	s.SetOutboundMode("direct")
	waitSignal(t, patched)
	h.mu.Lock()
	found := false
	for _, r := range h.requests {
		if r.method == http.MethodPatch && r.body["mode"] == "direct" {
			found = true
		}
	}
	h.mu.Unlock()
	if !found {
		t.Fatal("external mode PATCH missing expected payload")
	}
	s.StopCoreAsync()
	waitCoreTask(t, s)
	applyDrain(s)
	if s.ProfileApply.Applied {
		t.Fatalf("external disconnect claims an applied profile: %+v", s.ProfileApply)
	}
}

func TestProfileApplyStopWaitsForInflight(t *testing.T) {
	s, core, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	startApplyCore(t, s)
	entered, release := h.blockNext()
	s.ActivateProfile(a.ID)
	waitSignal(t, entered)
	s.ActivateProfile(b.ID)
	s.StopCoreAsync()
	if core.Status().State != mihomo.StateRunning {
		t.Fatal("stop passed in-flight apply")
	}
	close(release)
	waitCoreTask(t, s)
	waitApply(t, s)
	applyDrain(s)
	if got := len(h.puts()); got != 1 {
		t.Fatalf("PUT count = %d, want only in-flight request", got)
	}
	if core.Status().State != mihomo.StateStopped || s.ProfileApply.Applied || s.ProfileApply.Pending {
		t.Fatalf("after stop: status=%+v apply=%+v", core.Status(), s.ProfileApply)
	}
}

func TestProfileApplyShutdownFencesInflightAndQueued(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	startApplyCore(t, s)
	before := readRuntime(t, s)
	entered, release := h.blockNext()
	s.ActivateProfile(a.ID)
	waitSignal(t, entered)
	s.ActivateProfile(b.ID)
	done := make(chan struct{})
	go func() { s.Shutdown(); close(done) }()
	// Wait for shutdown's fence, not a timer or a scheduling assumption.
	deadline := time.After(3 * time.Second)
	for {
		s.lifecycleMu.Lock()
		fenced := s.shutdownDone != nil
		s.lifecycleMu.Unlock()
		if fenced {
			break
		}
		select {
		case <-deadline:
			t.Fatal("shutdown did not establish fence")
		default:
			runtime.Gosched()
		}
	}
	select {
	case <-done:
		t.Fatal("shutdown did not wait for in-flight request")
	default:
	}
	close(release)
	waitSignal(t, done)
	applyDrain(s)
	if got := len(h.puts()); got != 1 {
		t.Fatalf("PUT count = %d, want only in-flight request", got)
	}
	if got := readRuntime(t, s); got != before {
		t.Fatal("shutdown allowed stale runtime commit")
	}
	if s.ProfileApply.Applied || s.ProfileApply.Pending {
		t.Fatalf("shutdown snapshot = %+v", s.ProfileApply)
	}
}

func TestProfileApplyInvalidRestartKeepsRunningConfig(t *testing.T) {
	s, core, _ := newApplyTest(t)
	p := makeProfile(t, s, "alpha")
	startApplyCore(t, s)
	session := core.Status().Session
	before := readRuntime(t, s)
	if err := os.WriteFile(s.Store.ProfilePath(p.ID), []byte("rules: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	s.StartCoreAsync()
	waitCoreTask(t, s)
	assertApplied(t, s, p)
	if got := core.Status(); got.State != mihomo.StateRunning || got.Session != session {
		t.Fatalf("invalid profile interrupted current session: %+v", got)
	}
	if s.CoreStatus.LastError == "" || readRuntime(t, s) != before {
		t.Fatal("invalid restart was not reported or changed the working config")
	}
}

func TestProfileApplyFailedStartupKeepsRuntime(t *testing.T) {
	s, core, _ := newApplyTest(t)
	makeProfile(t, s, "alpha")
	if err := os.WriteFile(s.Store.RuntimeConfigPath(), []byte("old runtime\n"), 0600); err != nil {
		t.Fatal(err)
	}
	core.startErr = errors.New("start failed")
	s.StartCoreAsync()
	waitCoreTask(t, s)
	waitApply(t, s)
	b, err := os.ReadFile(s.Store.RuntimeConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "old runtime\n" {
		t.Fatalf("failed startup replaced runtime: %q", b)
	}
}
