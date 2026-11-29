package state

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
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
	configs  []string
}

func (h *applyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/configs" && r.Method == http.MethodGet {
		h.mu.Lock()
		var body string
		if len(h.configs) > 0 {
			body = h.configs[0]
			if len(h.configs) > 1 {
				h.configs = h.configs[1:]
			}
		}
		h.mu.Unlock()
		if body == "" {
			http.NotFound(w, r)
		} else {
			_, _ = io.WriteString(w, body)
		}
		return
	}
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
func (h *applyServer) setConfigs(bodies ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.configs = bodies
}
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
	return m.startSidecar(ctx, false)
}
func (m *applyCore) StartSidecarElevated(ctx context.Context, _, _, _ string, _ mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	return m.startSidecar(ctx, true)
}
func (m *applyCore) startSidecar(ctx context.Context, elevated bool) (*mihomo.Client, mihomo.VersionInfo, error) {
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
	m.status = mihomo.StatusSnapshot{State: mihomo.StateRunning, PID: 1024, Elevated: elevated, Session: m.status.Session + 1}
	return m.client, mihomo.VersionInfo{}, nil
}
func (m *applyCore) ConnectExternal(ctx context.Context, _ mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	if m.startEntered != nil {
		close(m.startEntered)
		select {
		case <-m.startRelease:
		case <-ctx.Done():
			return nil, mihomo.VersionInfo{}, ctx.Err()
		}
	}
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
	if !got.Applied || got.ID != p.ID || got.Name != p.Name || got.UpdatedAt.IsZero() || got.Pending {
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
	if got := s.ProfileApply; !got.Applied || got.ID != old.ID || !got.UpdatedAt.Equal(old.UpdatedAt) || got.LastError == "" {
		t.Fatalf("same-ID rejection snapshot = %+v", got)
	}
	if readRuntime(t, s) != before {
		t.Fatal("rejection changed runtime file")
	}
	s.ActivateProfile(b.ID)
	waitApply(t, s)
	applyDrain(s)
	if got := s.ProfileApply; !got.Applied || got.ID != a.ID || got.LastError == "" {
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

func TestSubscriptionUpdateRetriesAfterDownloadFailure(t *testing.T) {
	const oldYAML = "proxies: []\nrules:\n  - MATCH,DIRECT\n"
	const newYAML = "proxies: []\nrules:\n  - MATCH,REJECT\n"
	var requests atomic.Int32
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Subscription-Userinfo", "upload=10; download=20; total=100; expire=1900000000")
			io.WriteString(w, oldYAML)
		case 2:
			http.Error(w, "try again later", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Subscription-Userinfo", "upload=30; download=40; total=200; expire=1950000000")
			io.WriteString(w, newYAML)
		}
	}))
	t.Cleanup(sub.Close)

	s, _, h := newApplyTest(t)
	p, err := s.Store.DownloadProfile(t.Context(), sub.URL, "Fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Cfg = s.Store.Config()
	startApplyCore(t, s)
	assertApplied(t, s, p)
	before, applied, putsBefore := readRuntime(t, s), s.ProfileApply, len(h.puts())
	if !strings.Contains(before, "MATCH,DIRECT") {
		t.Fatalf("initial runtime missing old rule: %s", before)
	}

	update := func(want ToastMsg, wantRequests int32) {
		t.Helper()
		s.DownloadProfileAsync(p.URL, p.Name, p.ID)
		if s.BusyProfileID != p.ID {
			t.Fatalf("busy profile = %q, want %q", s.BusyProfileID, p.ID)
		}
		// A download can enqueue an apply just before notifying the UI it is done.
		deadline := time.Now().Add(3 * time.Second)
		for {
			s.mu.Lock()
			done := s.inClearBusy
			s.mu.Unlock()
			if done {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("subscription update did not finish")
			}
			time.Sleep(5 * time.Millisecond)
		}
		waitApply(t, s)
		s.mu.Lock()
		notified := slices.Contains(s.inToasts, want)
		s.mu.Unlock()
		applyDrain(s)
		if got := requests.Load(); got != wantRequests || s.BusyProfileID != "" || !notified {
			t.Fatalf("update completion: requests=%d (want %d), busy=%q, reported %q=%v", got, wantRequests, s.BusyProfileID, want.Title, notified)
		}
	}
	checkYAML := func(want string) {
		t.Helper()
		if got, err := s.Store.ReadProfileYAML(p.ID); err != nil || got != want {
			t.Fatalf("saved YAML = %q, want %q (err=%v)", got, want, err)
		}
	}

	update(ToastMsg{Title: "Subscription Failed", Body: "subscription returned HTTP 503", Kind: ui.ToastError}, 2)
	checkYAML(oldYAML)
	if cfg := s.Store.Config(); cfg.ActiveProfile != p.ID || !reflect.DeepEqual(cfg.Profiles, []config.ProfileMeta{p}) {
		t.Fatalf("failed update changed saved profile: active=%q profiles=%+v", cfg.ActiveProfile, cfg.Profiles)
	}
	if n := len(h.puts()); n != putsBefore || s.ProfileApply != applied || readRuntime(t, s) != before {
		t.Fatalf("failed download changed active configuration: PUTs=%d (want %d), applied=%+v", n, putsBefore, s.ProfileApply)
	}

	update(ToastMsg{Title: "Profile Updated", Body: p.Name, Kind: ui.ToastSuccess}, 3)
	checkYAML(newYAML)
	got, ok := s.ActiveProfileMeta()
	want := p
	want.UpdatedAt = got.UpdatedAt
	want.Upload, want.Download, want.Total, want.Expire = 30, 40, 200, 1950000000
	if !ok || !reflect.DeepEqual(got, want) || len(s.Cfg.Profiles) != 1 {
		t.Fatalf("retry did not update the same active profile: %+v, want %+v", s.Cfg.Profiles, want)
	}
	assertApplied(t, s, want)
	if !s.ProfileApply.UpdatedAt.Equal(got.UpdatedAt) || s.ProfileApply.LastError != "" {
		t.Fatalf("retry did not confirm the new revision: %+v", s.ProfileApply)
	}
	puts := h.puts()
	if len(puts) != putsBefore+1 {
		t.Fatalf("retry sent %d config PUTs, want 1", len(puts)-putsBefore)
	}
	request := puts[putsBefore]
	runtime := readRuntime(t, s)
	if request.target != "/configs?force=true" || request.body["payload"] != runtime || !strings.Contains(runtime, "MATCH,REJECT") || strings.Contains(runtime, "MATCH,DIRECT") {
		t.Fatalf("retry did not reload and persist the new rule: request=%+v, runtime=%s", request, runtime)
	}
}

func runSubscriptionUpdate(t *testing.T, s *AppState, p config.ProfileMeta) []ToastMsg {
	t.Helper()
	s.DownloadProfileAsync(p.URL, p.Name, p.ID)
	if s.BusyProfileID != p.ID {
		t.Fatalf("busy profile = %q, want %q", s.BusyProfileID, p.ID)
	}
	// A download can enqueue an apply just before notifying the UI it is done.
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		done := s.inClearBusy
		s.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("subscription update did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitApply(t, s)
	s.mu.Lock()
	toasts := append([]ToastMsg(nil), s.inToasts...)
	s.mu.Unlock()
	applyDrain(s)
	if s.BusyProfileID != "" {
		t.Fatalf("busy profile after completion = %q, want empty", s.BusyProfileID)
	}
	return toasts
}

func TestSubscriptionUpdateRejectsInvalidYAML(t *testing.T) {
	const oldYAML = "proxies: []\nrules:\n  - MATCH,DIRECT\n"
	const newYAML = "proxies: []\nrules:\n  - MATCH,REJECT\n"
	var requests atomic.Int32
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Subscription-Userinfo", "upload=10; download=20; total=100; expire=1900000000")
			io.WriteString(w, oldYAML)
		case 2:
			w.Header().Set("Subscription-Userinfo", "upload=99; download=99; total=999; expire=2000000000")
			io.WriteString(w, "proxies: [\n")
		case 3:
			w.Header().Set("Subscription-Userinfo", "upload=88; download=88; total=888; expire=2000000000")
			io.WriteString(w, "{}\n")
		default:
			w.Header().Set("Subscription-Userinfo", "upload=30; download=40; total=200; expire=1950000000")
			io.WriteString(w, newYAML)
		}
	}))
	t.Cleanup(sub.Close)

	s, _, h := newApplyTest(t)
	p, err := s.Store.DownloadProfile(t.Context(), sub.URL, "Fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Cfg = s.Store.Config()
	startApplyCore(t, s)
	assertApplied(t, s, p)
	before, applied, putsBefore := readRuntime(t, s), s.ProfileApply, len(h.puts())
	if !strings.Contains(before, "MATCH,DIRECT") {
		t.Fatalf("initial runtime missing old rule: %s", before)
	}

	checkYAML := func(want string) {
		t.Helper()
		if got, err := s.Store.ReadProfileYAML(p.ID); err != nil || got != want {
			t.Fatalf("saved YAML = %q, want %q (err=%v)", got, want, err)
		}
	}
	checkRejected := func(wantRequests int32, wantErrPart string) {
		t.Helper()
		toasts := runSubscriptionUpdate(t, s, p)
		if got := requests.Load(); got != wantRequests {
			t.Fatalf("requests = %d, want %d", got, wantRequests)
		}
		reported := false
		for _, toast := range toasts {
			if toast.Title == "Profile Updated" {
				t.Fatalf("invalid YAML reported success toast: %+v", toasts)
			}
			if toast.Title == "Subscription Failed" && toast.Kind == ui.ToastError && strings.Contains(toast.Body, wantErrPart) {
				reported = true
			}
		}
		if !reported {
			t.Fatalf("toasts = %+v, want Subscription Failed containing %q", toasts, wantErrPart)
		}
		checkYAML(oldYAML)
		if cfg := s.Store.Config(); cfg.ActiveProfile != p.ID || !reflect.DeepEqual(cfg.Profiles, []config.ProfileMeta{p}) {
			t.Fatalf("invalid YAML changed saved profile: active=%q profiles=%+v", cfg.ActiveProfile, cfg.Profiles)
		}
		if n := len(h.puts()); n != putsBefore || s.ProfileApply != applied || readRuntime(t, s) != before {
			t.Fatalf("invalid YAML changed active configuration: PUTs=%d (want %d), applied=%+v", n, putsBefore, s.ProfileApply)
		}
	}

	checkRejected(2, "invalid YAML")
	checkRejected(3, "empty or not a mapping")

	toasts := runSubscriptionUpdate(t, s, p)
	if got := requests.Load(); got != 4 {
		t.Fatalf("requests = %d, want 4", got)
	}
	wantToast := ToastMsg{Title: "Profile Updated", Body: p.Name, Kind: ui.ToastSuccess}
	if !slices.Contains(toasts, wantToast) {
		t.Fatalf("retry toasts = %+v, want %+v", toasts, wantToast)
	}
	checkYAML(newYAML)
	got, ok := s.ActiveProfileMeta()
	want := p
	want.UpdatedAt = got.UpdatedAt
	want.Upload, want.Download, want.Total, want.Expire = 30, 40, 200, 1950000000
	if !ok || !reflect.DeepEqual(got, want) || len(s.Cfg.Profiles) != 1 {
		t.Fatalf("retry did not update the active profile: %+v, want %+v", s.Cfg.Profiles, want)
	}
	assertApplied(t, s, want)
	if !s.ProfileApply.UpdatedAt.Equal(got.UpdatedAt) || s.ProfileApply.LastError != "" {
		t.Fatalf("retry did not confirm the new revision: %+v", s.ProfileApply)
	}
	puts := h.puts()
	if len(puts) != putsBefore+1 {
		t.Fatalf("retry sent %d config PUTs, want 1", len(puts)-putsBefore)
	}
	request := puts[putsBefore]
	runtime := readRuntime(t, s)
	if request.target != "/configs?force=true" || request.body["payload"] != runtime || !strings.Contains(runtime, "MATCH,REJECT") || strings.Contains(runtime, "MATCH,DIRECT") {
		t.Fatalf("retry did not reload and persist the new rule: request=%+v, runtime=%s", request, runtime)
	}
}

func TestSubscriptionUpdateInactiveProfileDoesNotReloadCore(t *testing.T) {
	const oldInactiveYAML = "proxies: []\nrules:\n  - MATCH,OLD_INACTIVE\n"
	const newInactiveYAML = "proxies: []\nrules:\n  - MATCH,NEW_INACTIVE\n"
	var requests atomic.Int32
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Subscription-Userinfo", "upload=10; download=20; total=100; expire=1900000000")
			io.WriteString(w, oldInactiveYAML)
		case 2:
			http.Error(w, "try again later", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Subscription-Userinfo", "upload=30; download=40; total=200; expire=1950000000")
			io.WriteString(w, newInactiveYAML)
		}
	}))
	t.Cleanup(sub.Close)

	s, _, h := newApplyTest(t)
	makeProfile(t, s, "active")
	inactive, err := s.Store.DownloadProfile(t.Context(), sub.URL, "Secondary", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Cfg = s.Store.Config()
	active, ok := s.ActiveProfileMeta()
	if !ok || active.ID == inactive.ID {
		t.Fatalf("active profile = %+v (ok=%v), want distinct from inactive %q", active, ok, inactive.ID)
	}
	activeYAML, err := s.Store.ReadProfileYAML(active.ID)
	if err != nil {
		t.Fatal(err)
	}
	startApplyCore(t, s)
	assertApplied(t, s, active)
	before, applied, putsBefore := readRuntime(t, s), s.ProfileApply, len(h.puts())
	if !strings.Contains(before, "MATCH,active") || strings.Contains(before, "INACTIVE") {
		t.Fatalf("unexpected initial runtime: %s", before)
	}

	checkInactiveYAML := func(want string) {
		t.Helper()
		if got, err := s.Store.ReadProfileYAML(inactive.ID); err != nil || got != want {
			t.Fatalf("inactive YAML = %q, want %q (err=%v)", got, want, err)
		}
	}

	failToasts := runSubscriptionUpdate(t, s, inactive)
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d, want 2", got)
	}
	wantFail := ToastMsg{Title: "Subscription Failed", Body: "subscription returned HTTP 503", Kind: ui.ToastError}
	if !slices.Contains(failToasts, wantFail) {
		t.Fatalf("failed update toasts = %+v, want %+v", failToasts, wantFail)
	}
	checkInactiveYAML(oldInactiveYAML)
	if cfg := s.Store.Config(); cfg.ActiveProfile != active.ID || !reflect.DeepEqual(cfg.Profiles, []config.ProfileMeta{active, inactive}) {
		t.Fatalf("failed inactive update changed profiles: active=%q profiles=%+v", cfg.ActiveProfile, cfg.Profiles)
	}
	if n := len(h.puts()); n != putsBefore || s.ProfileApply != applied || readRuntime(t, s) != before {
		t.Fatalf("failed inactive update affected active core: PUTs=%d (want %d), applied=%+v", n, putsBefore, s.ProfileApply)
	}

	okToasts := runSubscriptionUpdate(t, s, inactive)
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests = %d, want 3", got)
	}
	wantOK := []ToastMsg{{Title: "Profile Updated", Body: inactive.Name, Kind: ui.ToastSuccess}}
	if !slices.Equal(okToasts, wantOK) {
		t.Fatalf("inactive retry toasts = %+v, want %+v", okToasts, wantOK)
	}
	checkInactiveYAML(newInactiveYAML)
	if got, err := s.Store.ReadProfileYAML(active.ID); err != nil || got != activeYAML {
		t.Fatalf("active YAML changed: %q, want %q (err=%v)", got, activeYAML, err)
	}
	cfg := s.Store.Config()
	if cfg.ActiveProfile != active.ID || s.Cfg.ActiveProfile != active.ID || len(cfg.Profiles) != 2 || len(s.Cfg.Profiles) != 2 {
		t.Fatalf("inactive retry changed selection or profile count: store=(%q,%d) ui=(%q,%d)", cfg.ActiveProfile, len(cfg.Profiles), s.Cfg.ActiveProfile, len(s.Cfg.Profiles))
	}
	if !reflect.DeepEqual(cfg.Profiles[0], active) || !reflect.DeepEqual(s.Cfg.Profiles[0], active) {
		t.Fatalf("active metadata changed: store=%+v ui=%+v want=%+v", cfg.Profiles[0], s.Cfg.Profiles[0], active)
	}
	gotInactive := cfg.Profiles[1]
	wantInactive := inactive
	wantInactive.UpdatedAt = gotInactive.UpdatedAt
	wantInactive.Upload, wantInactive.Download, wantInactive.Total, wantInactive.Expire = 30, 40, 200, 1950000000
	if !reflect.DeepEqual(gotInactive, wantInactive) || !reflect.DeepEqual(s.Cfg.Profiles[1], wantInactive) || gotInactive.UpdatedAt.Before(inactive.UpdatedAt) {
		t.Fatalf("inactive metadata = store:%+v ui:%+v, want %+v", gotInactive, s.Cfg.Profiles[1], wantInactive)
	}
	if n := len(h.puts()); n != putsBefore || s.ProfileApply != applied || readRuntime(t, s) != before {
		t.Fatalf("inactive retry triggered core reload: PUTs=%d (want %d), applied=%+v", n, putsBefore, s.ProfileApply)
	}
}

func TestProfileApplyTransientErrorAllowsRetry(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	startApplyCore(t, s)
	s.ActivateProfile(a.ID)
	waitApply(t, s)
	assertApplied(t, s, a)
	before := readRuntime(t, s)

	h.setStatus(http.StatusInternalServerError)
	s.ActivateProfile(b.ID)
	waitApply(t, s)
	applyDrain(s)
	if got := s.ProfileApply; !got.Applied || got.ID != a.ID || got.LastError == "" {
		t.Fatalf("transient failure snapshot = %+v, want previous applied %q with LastError", got, a.ID)
	}
	if readRuntime(t, s) != before {
		t.Fatal("failed reload overwrote runtime file")
	}

	h.setStatus(http.StatusNoContent)
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	assertApplied(t, s, b)
	if !strings.Contains(readRuntime(t, s), "MATCH,bravo") {
		t.Fatal("retry did not apply bravo without restarting core")
	}
}

func TestProfileApplyWriteErrorStillUpdatesAppliedState(t *testing.T) {
	s, _, _ := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	startApplyCore(t, s)
	assertApplied(t, s, a)

	// Force WriteRuntimeConfig to fail after core ReloadConfig succeeds.
	rt := s.Store.RuntimeConfigPath()
	if err := os.Remove(rt); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(rt, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rt) })

	s.ActivateProfile(b.ID)
	waitApply(t, s)
	applyDrain(s)
	if !s.ProfileApply.Applied || s.ProfileApply.ID != b.ID || s.ProfileApply.LastError == "" {
		t.Fatalf("expected applied profile %q with disk write warning, got %+v", b.ID, s.ProfileApply)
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

func TestOverrideMergedConfigRejectedKeepsPreviousApplied(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	ov, err := s.Store.CreateOverride("RejectRule", []byte("+rules:\n  - INVALID_RULE,reject.example,PROXY\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetProfileOverrides(b.ID, []string{ov.ID}); err != nil {
		t.Fatal(err)
	}

	startApplyCore(t, s)
	assertApplied(t, s, a)
	beforeRuntime := readRuntime(t, s)

	h.setStatus(http.StatusBadRequest)
	s.ActivateProfile(b.ID)
	waitApply(t, s)
	applyDrain(s)

	if s.Cfg.ActiveProfile != b.ID {
		t.Fatalf("selected = %q, want %q", s.Cfg.ActiveProfile, b.ID)
	}
	if !s.ProfileApply.Applied || s.ProfileApply.ID != a.ID || s.ProfileApply.LastError == "" {
		t.Fatalf("expected previous applied %q with LastError, got %+v", a.ID, s.ProfileApply)
	}
	if got := readRuntime(t, s); got != beforeRuntime {
		t.Fatalf("rejected merged config overwrote runtime:\ngot:\n%s\nwant:\n%s", got, beforeRuntime)
	}
	puts := h.puts()
	payload, _ := puts[0].body["payload"].(string)
	if len(puts) != 1 || !strings.Contains(payload, "INVALID_RULE,reject.example,PROXY") {
		t.Fatalf("expected merged override payload sent to core, got %+v", puts)
	}
}

func TestFastSwitchProfilesAppliesBoundOverridesForFinalSelection(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	b := makeProfile(t, s, "bravo")
	c := makeProfile(t, s, "charlie")

	globalOv, err := s.Store.CreateOverride("Global", []byte("rules+:\n  - DOMAIN,global.example,DIRECT\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	ovB, err := s.Store.CreateOverride("OvB", []byte("+rules:\n  - DOMAIN,bravo-ov.example,PROXY\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	ovC, err := s.Store.CreateOverride("OvC", []byte("+rules:\n  - DOMAIN,charlie-ov.example,PROXY\nlog-level: debug\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetProfileOverrides(b.ID, []string{ovB.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetProfileOverrides(c.ID, []string{ovC.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Update(func(cfg *config.AppConfig) {
		cfg.Core.SetMode("global")
	}); err != nil {
		t.Fatal(err)
	}
	_ = globalOv

	startApplyCore(t, s)
	assertApplied(t, s, a)

	entered, release := h.blockNext()
	s.ActivateProfile(b.ID)
	waitSignal(t, entered)
	// Switch rapidly while B is in flight; final applied config must reflect C + global + OvC + explicit mode.
	s.ActivateProfile(c.ID)
	close(release)
	waitApply(t, s)
	assertApplied(t, s, c)

	runtimeText := readRuntime(t, s)
	for _, want := range []string{"MATCH,charlie", "charlie-ov.example", "global.example", "mode: global", "log-level: debug"} {
		if !strings.Contains(runtimeText, want) {
			t.Fatalf("final runtime missing %q:\n%s", want, runtimeText)
		}
	}
	if strings.Contains(runtimeText, "bravo-ov.example") || strings.Contains(runtimeText, "MATCH,bravo") {
		t.Fatalf("final runtime contains stale bravo override/profile:\n%s", runtimeText)
	}
}

func TestBadOverrideBlocksReloadAndKeepsPreviousApplied(t *testing.T) {
	s, _, h := newApplyTest(t)
	a := makeProfile(t, s, "alpha")
	ov, err := s.Store.CreateOverride("Corrupt", []byte("ipv6: true\n"), true)
	if err != nil {
		t.Fatal(err)
	}

	startApplyCore(t, s)
	assertApplied(t, s, a)
	beforeRuntime := readRuntime(t, s)

	// Corrupt the global override on disk, then trigger manual reload.
	if err := os.WriteFile(s.Store.OverridePath(ov.ID), []byte("dns: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	s.ReloadActiveProfileAsync()
	waitApply(t, s)
	applyDrain(s)

	if len(h.puts()) != 0 {
		t.Fatalf("expected no PUT when override YAML is invalid, got %d", len(h.puts()))
	}
	if !s.ProfileApply.Applied || s.ProfileApply.ID != a.ID || s.ProfileApply.LastError == "" {
		t.Fatalf("expected previous applied %q with LastError, got %+v", a.ID, s.ProfileApply)
	}
	if got := readRuntime(t, s); got != beforeRuntime {
		t.Fatalf("bad override modified runtime config")
	}
}
