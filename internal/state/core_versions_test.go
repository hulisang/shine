package state

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

func TestMain(m *testing.M) {
	if os.Getenv("SHINE_STATE_CORE_HELPER") == "serve" {
		runStateCoreHelper()
		return
	}
	os.Exit(m.Run())
}

func runStateCoreHelper() {
	addr := os.Getenv("SHINE_STATE_CORE_ADDR")
	secret := os.Getenv("SHINE_STATE_CORE_SECRET")
	ver := os.Getenv("SHINE_STATE_CORE_VERSION")
	if ver == "" {
		ver = "v1.19.9-old"
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret != "" && r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/version":
			_, _ = fmt.Fprintf(w, `{"version":%q}`, ver)
		case "/configs":
			_, _ = w.Write([]byte(`{"mixed-port":7890,"mode":"rule","log-level":"info"}`))
		case "/proxies":
			_, _ = w.Write([]byte(`{"proxies":{}}`))
		case "/rules":
			_, _ = w.Write([]byte(`{"rules":[]}`))
		case "/providers/proxies", "/providers/rules":
			_, _ = w.Write([]byte(`{"providers":{}}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	os.Exit(1)
}

func testCoreExt() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func makePlatformCoreArchive(t *testing.T, payload []byte) (assetName string, archive []byte) {
	t.Helper()
	if runtime.GOOS == "windows" {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("mihomo.exe")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("mihomo-%s-%s-v1.19.10.zip", runtime.GOOS, runtime.GOARCH), buf.Bytes()
	}
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("mihomo-%s-%s-v1.19.10.gz", runtime.GOOS, runtime.GOARCH), buf.Bytes()
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestCoreDownloadDoesNotAutoSwitch(t *testing.T) {
	assetName, archive := makePlatformCoreArchive(t, []byte("new-mihomo-binary-bytes"))
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(archive))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stable":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.19.10",
				"assets": []map[string]any{{
					"name":                 assetName,
					"browser_download_url": "http://" + r.Host + "/download",
					"size":                 len(archive),
					"digest":               digest,
				}},
			})
		case "/download":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archive)))
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s, _, _, _ := newProxyTestApp(t)
	oldBin := filepath.Join(s.Store.CoresDir(), "mihomo-old"+testCoreExt())
	if err := os.WriteFile(oldBin, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Update(func(c *config.AppConfig) { c.Core.BinaryPath = oldBin }); err != nil {
		t.Fatal(err)
	}
	s.Cfg = s.Store.Config()
	s.coreReleaseClient = mihomo.ReleaseClient{
		HTTP:      srv.Client(),
		StableURL: srv.URL + "/stable",
		AlphaURL:  srv.URL + "/alpha",
		GOOS:      runtime.GOOS,
		GOARCH:    runtime.GOARCH,
	}

	s.FetchCoreReleaseAsync(mihomo.ChannelStable)
	waitUntil(t, 5*time.Second, "release fetched", func() bool {
		s.Drain(nil)
		return s.CoreReleases[mihomo.ChannelStable] != nil && !s.CheckingCoreRelease[mihomo.ChannelStable]
	})

	rel := *s.CoreReleases[mihomo.ChannelStable]
	s.DownloadCoreAsync(rel)
	waitUntil(t, 5*time.Second, "core download done", func() bool {
		s.Drain(nil)
		return !s.DownloadingCore && len(s.InstalledCores) == 2
	})

	// Download and activation must be strictly separated: active BinaryPath stays oldBin!
	if got := s.Store.Config().Core.BinaryPath; !mihomo.SameBinaryPath(got, oldBin) {
		t.Fatalf("download unexpectedly changed BinaryPath: got %q, want %q", got, oldBin)
	}
	var foundNew bool
	for _, core := range s.InstalledCores {
		if mihomo.SameBinaryPath(core.Path, oldBin) && !core.Active {
			t.Fatalf("old core should remain active, got %+v", core)
		}
		if !mihomo.SameBinaryPath(core.Path, oldBin) {
			foundNew = true
			if core.Active {
				t.Fatalf("downloaded core should not be active before switching: %+v", core)
			}
		}
	}
	if !foundNew {
		t.Fatalf("expected downloaded core in InstalledCores, got %+v", s.InstalledCores)
	}
}

func TestCoreDownloadCancelAndChecksumFailure(t *testing.T) {
	assetName, archive := makePlatformCoreArchive(t, []byte("payload-for-cancel"))
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archive)))
			_, _ = w.Write(archive[:8])
			w.(http.Flusher).Flush()
			once.Do(func() { close(started) })
			select {
			case <-r.Context().Done():
			case <-release:
			}
		case "/bad":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archive)))
			_, _ = w.Write(archive)
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	s, _, _, _ := newProxyTestApp(t)
	s.coreReleaseClient = mihomo.ReleaseClient{
		HTTP:   srv.Client(),
		GOOS:   runtime.GOOS,
		GOARCH: runtime.GOARCH,
	}

	// 1. Cancel mid-download
	s.DownloadCoreAsync(mihomo.ReleaseInfo{
		Channel:     mihomo.ChannelStable,
		Version:     "v1.19.10",
		AssetName:   assetName,
		DownloadURL: srv.URL + "/slow",
		Size:        int64(len(archive)),
		SHA256:      fmt.Sprintf("%x", sha256.Sum256(archive)),
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
	})
	<-started
	s.CancelCoreDownload()
	waitUntil(t, 5*time.Second, "canceled download cleanup", func() bool {
		s.Drain(nil)
		s.coreDownloadMu.Lock()
		done := s.coreDownloadTask == nil
		s.coreDownloadMu.Unlock()
		return done && !s.DownloadingCore
	})
	entries, _ := os.ReadDir(s.Store.CoresDir())
	if len(entries) != 0 {
		t.Fatalf("canceled download left files in cores/: %v", entries)
	}

	// 2. SHA-256 mismatch
	var toaster ui.Toaster
	s.DownloadCoreAsync(mihomo.ReleaseInfo{
		Channel:     mihomo.ChannelStable,
		Version:     "v1.19.10",
		AssetName:   assetName,
		DownloadURL: srv.URL + "/bad",
		Size:        int64(len(archive)),
		SHA256:      strings.Repeat("a", 64),
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
	})
	waitUntil(t, 5*time.Second, "bad sha256 download finished", func() bool {
		s.Drain(&toaster)
		s.coreDownloadMu.Lock()
		done := s.coreDownloadTask == nil
		s.coreDownloadMu.Unlock()
		return done && !s.DownloadingCore
	})
	entries, _ = os.ReadDir(s.Store.CoresDir())
	if len(entries) != 0 {
		t.Fatalf("checksum mismatch left files in cores/: %v", entries)
	}
}

type switchTestCore struct {
	mu      sync.Mutex
	st      mihomo.StatusSnapshot
	started []string
	failFor map[string]error
	onStart func(bin string)
}

func (m *switchTestCore) Status() mihomo.StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

func (m *switchTestCore) Client() *mihomo.Client { return nil }

func (m *switchTestCore) StartSidecar(_ context.Context, bin, _, _ string, _ mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	if m.onStart != nil {
		m.onStart(bin)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.started = append(m.started, bin)
	if err, bad := m.failFor[bin]; bad {
		m.st = mihomo.StatusSnapshot{
			State:      mihomo.StateError,
			BinaryPath: bin,
			LastError:  err.Error(),
			Session:    m.st.Session + 1,
		}
		return nil, mihomo.VersionInfo{}, err
	}
	m.st = mihomo.StatusSnapshot{
		State:      mihomo.StateRunning,
		BinaryPath: bin,
		Version:    filepath.Base(bin),
		PID:        2048,
		Session:    m.st.Session + 1,
	}
	return nil, mihomo.VersionInfo{Version: filepath.Base(bin)}, nil
}

func (m *switchTestCore) StartSidecarElevated(ctx context.Context, bin, wd, cfg string, ep mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	return m.StartSidecar(ctx, bin, wd, cfg, ep)
}

func (m *switchTestCore) ConnectExternal(context.Context, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error) {
	return nil, mihomo.VersionInfo{}, errors.New("unused")
}

func (m *switchTestCore) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.State = mihomo.StateStopped
	m.st.PID = 0
	return nil
}

func TestSwitchCoreCommitsOnlyAfterReadinessCheck(t *testing.T) {
	s, _, _, calls := newProxyTestApp(t)
	oldBin := filepath.Join(s.Store.CoresDir(), "mihomo-stable-v1.19.9"+testCoreExt())
	newBin := filepath.Join(s.Store.CoresDir(), "mihomo-stable-v1.19.10"+testCoreExt())
	for _, p := range []string{oldBin, newBin} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Core.BinaryPath = oldBin
		c.SysProxy.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}

	var pathDuringCandidateStart string
	core := &switchTestCore{
		st: mihomo.StatusSnapshot{State: mihomo.StateStopped},
		onStart: func(bin string) {
			if mihomo.SameBinaryPath(bin, newBin) {
				pathDuringCandidateStart = s.Store.Config().Core.BinaryPath
			}
		},
	}
	s.manager = core

	// Start old core first so it's running with system proxy held.
	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")

	// Switch to newBin.
	s.SwitchCoreAsync(newBin)
	waitCoreTask(t, s)
	s.Drain(nil)

	if !mihomo.SameBinaryPath(pathDuringCandidateStart, oldBin) {
		t.Fatalf("BinaryPath was committed BEFORE readiness check finished: got %q, want %q", pathDuringCandidateStart, oldBin)
	}
	if got := s.Store.Config().Core.BinaryPath; !mihomo.SameBinaryPath(got, newBin) {
		t.Fatalf("BinaryPath not committed after successful switch: got %q, want %q", got, newBin)
	}
	if s.CoreStatus.State != mihomo.StateRunning || !mihomo.SameBinaryPath(s.CoreStatus.BinaryPath, newBin) {
		t.Fatalf("unexpected CoreStatus after switch: %+v", s.CoreStatus)
	}
	// Proxy must have been released before stopping old core and re-applied after new core came up.
	calls.want(t, "restore", "check:127.0.0.1:7890", "apply:7890")
}

func TestSwitchCoreFailureRollsBackRunningCore(t *testing.T) {
	s, _, _, calls := newProxyTestApp(t)
	oldBin := filepath.Join(s.Store.CoresDir(), "mihomo-stable-v1.19.9"+testCoreExt())
	badBin := filepath.Join(s.Store.CoresDir(), "mihomo-alpha-broken"+testCoreExt())
	for _, p := range []string{oldBin, badBin} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Core.BinaryPath = oldBin
		c.SysProxy.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}

	core := &switchTestCore{
		st: mihomo.StatusSnapshot{State: mihomo.StateStopped},
		failFor: map[string]error{
			badBin: errors.New("mihomo exited before its controller was ready: exit status 1"),
		},
	}
	s.manager = core

	// Start old core first.
	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")

	// Attempt to switch to badBin -> must fail and roll back to oldBin!
	s.SwitchCoreAsync(badBin)
	waitCoreTask(t, s)
	s.Drain(nil)

	if got := s.Store.Config().Core.BinaryPath; !mihomo.SameBinaryPath(got, oldBin) {
		t.Fatalf("BinaryPath changed despite failed switch: got %q, want %q", got, oldBin)
	}
	if s.CoreStatus.State != mihomo.StateRunning || !mihomo.SameBinaryPath(s.CoreStatus.BinaryPath, oldBin) {
		t.Fatalf("expected rollback to running old core, got %+v", s.CoreStatus)
	}
	if len(core.started) != 3 || !mihomo.SameBinaryPath(core.started[0], oldBin) || !mihomo.SameBinaryPath(core.started[1], badBin) || !mihomo.SameBinaryPath(core.started[2], oldBin) {
		t.Fatalf("unexpected start sequence: %v", core.started)
	}
	calls.want(t, "restore", "check:127.0.0.1:7890", "apply:7890")
}

func TestSwitchCoreFailurePreservesStoppedCoreAndRuntimeConfig(t *testing.T) {
	s, _, _, _ := newProxyTestApp(t)
	oldBin := filepath.Join(s.Store.CoresDir(), "mihomo-stable-v1.19.9"+testCoreExt())
	badBin := filepath.Join(s.Store.CoresDir(), "mihomo-alpha-broken"+testCoreExt())
	for _, p := range []string{oldBin, badBin} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Store.Update(func(c *config.AppConfig) { c.Core.BinaryPath = oldBin }); err != nil {
		t.Fatal(err)
	}
	origRuntime := []byte("# preserved-runtime-config\nmixed-port: 7890\n")
	if err := s.Store.WriteRuntimeConfig(origRuntime); err != nil {
		t.Fatal(err)
	}

	core := &switchTestCore{
		st:      mihomo.StatusSnapshot{State: mihomo.StateStopped},
		failFor: map[string]error{badBin: errors.New("candidate crashed")},
	}
	s.manager = core

	s.SwitchCoreAsync(badBin)
	waitCoreTask(t, s)
	s.Drain(nil)

	if got := s.Store.Config().Core.BinaryPath; !mihomo.SameBinaryPath(got, oldBin) {
		t.Fatalf("BinaryPath changed despite failed switch: got %q, want %q", got, oldBin)
	}
	gotRuntime, err := os.ReadFile(s.Store.RuntimeConfigPath())
	if err != nil || !bytes.Equal(gotRuntime, origRuntime) {
		t.Fatalf("runtime config was not preserved: got %q (err=%v), want %q", gotRuntime, err, origRuntime)
	}
	if len(core.started) != 1 {
		t.Fatalf("should not restart old core when it was stopped before switch, started=%v", core.started)
	}
}

func TestSwitchCoreRealManagerReadinessAndRollback(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	secret := "switch-test-secret"
	t.Setenv("SHINE_STATE_CORE_HELPER", "serve")
	t.Setenv("SHINE_STATE_CORE_ADDR", addr)
	t.Setenv("SHINE_STATE_CORE_SECRET", secret)
	t.Setenv("SHINE_STATE_CORE_VERSION", "v1.19.9-real")

	selfExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.AppConfig) {
		c.Core.BinaryPath = selfExe
		c.Core.ControllerAddr = addr
		c.Core.Secret = secret
		c.Core.UseIPC = false
	}); err != nil {
		t.Fatal(err)
	}
	calls := &proxyTestLog{}
	platform := &proxyTestPlatform{calls: calls}
	s := New(store, platform, nil)
	t.Cleanup(s.Shutdown)

	// Start the real helper sidecar and verify real controller readiness check passes.
	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	if s.CoreStatus.State != mihomo.StateRunning || s.CoreStatus.Version != "v1.19.9-real" {
		t.Fatalf("real old core failed to start: %+v", s.CoreStatus)
	}

	// Create an unstartable broken binary in cores/ and attempt to switch to it.
	badBin := filepath.Join(store.CoresDir(), "mihomo-broken"+testCoreExt())
	if err := os.WriteFile(badBin, []byte("not-a-valid-executable"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.SwitchCoreAsync(badBin)
	waitCoreTask(t, s)
	s.Drain(nil)

	// Old BinaryPath must be preserved and the real old sidecar must be running again!
	if got := store.Config().Core.BinaryPath; !mihomo.SameBinaryPath(got, selfExe) {
		t.Fatalf("BinaryPath changed after broken core switch: got %q, want %q", got, selfExe)
	}
	if s.CoreStatus.State != mihomo.StateRunning || s.CoreStatus.Version != "v1.19.9-real" || s.CoreStatus.PID == 0 {
		t.Fatalf("expected rollback to running real old sidecar, got %+v", s.CoreStatus)
	}
}

func TestDeleteInstalledCoreGuardsActiveAndOutsidePaths(t *testing.T) {
	s, _, _, _ := newProxyTestApp(t)
	activeBin := filepath.Join(s.Store.CoresDir(), "mihomo-stable-v1.19.9"+testCoreExt())
	unusedBin := filepath.Join(s.Store.CoresDir(), "mihomo-alpha-1234567"+testCoreExt())
	outsideBin := filepath.Join(t.TempDir(), "outside"+testCoreExt())
	for _, p := range []string{activeBin, unusedBin, outsideBin} {
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Store.Update(func(c *config.AppConfig) { c.Core.BinaryPath = activeBin }); err != nil {
		t.Fatal(err)
	}
	s.RefreshInstalledCores()
	s.Drain(nil)

	if s.DeleteInstalledCore(activeBin) {
		t.Fatal("must refuse to delete active configured core")
	}
	if s.DeleteInstalledCore(outsideBin) {
		t.Fatal("must refuse to delete file outside cores directory")
	}
	if !s.DeleteInstalledCore(unusedBin) {
		t.Fatal("expected deleting unused core to succeed")
	}
	s.Drain(nil)
	if _, err := os.Stat(unusedBin); !os.IsNotExist(err) {
		t.Fatalf("unused core still exists after delete: err=%v", err)
	}
	if _, err := os.Stat(activeBin); err != nil {
		t.Fatalf("active core should still exist: %v", err)
	}
	if _, err := os.Stat(outsideBin); err != nil {
		t.Fatalf("outside file should still exist: %v", err)
	}
}
