package mihomo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	mode := os.Getenv("SHINE_MANAGER_HELPER")
	switch mode {
	case "early-exit":
		fmt.Fprint(os.Stderr, "fixture config rejected")
		os.Exit(3)
	case "idle":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "serve", "serve-ipc", "serve-both", "ignore-stop", "gated-output":
		if mode == "gated-output" {
			fmt.Println("manager-gated-marker")
		}
		if mode == "ignore-stop" {
			signal.Ignore(syscall.SIGTERM)
		} else {
			sig := make(chan os.Signal, 1)
			signal.Notify(sig, syscall.SIGTERM)
			go func() { <-sig; os.Exit(0) }()
		}
		if mode == "serve-ipc" {
			ipc, err := listenFixtureIPC(os.Getenv("SHINE_MANAGER_IPC"))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			serveFixtureController(ipc, "fixture-ipc")
			return
		}
		tcp, err := net.Listen("tcp4", os.Getenv("SHINE_MANAGER_ADDR"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if mode == "serve-both" {
			// TCP is already listening before IPC can answer readiness probes.
			go serveFixtureController(tcp, "fixture")
			ipc, err := listenFixtureIPC(os.Getenv("SHINE_MANAGER_IPC"))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			serveFixtureController(ipc, "fixture-ipc")
		} else {
			serveFixtureController(tcp, "fixture")
		}
	}
	os.Exit(m.Run())
}

func serveFixtureController(ln net.Listener, version string) {
	secret := os.Getenv("SHINE_MANAGER_SECRET")
	err := http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret != "" && r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"version":%q}`, version)
	}))
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func fixtureExe(t *testing.T, mode string) string {
	t.Helper()
	t.Setenv("SHINE_MANAGER_HELPER", mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func servingFixture(t *testing.T, mode string) (string, Endpoint) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	t.Setenv("SHINE_MANAGER_ADDR", addr)
	return fixtureExe(t, mode), Endpoint{Addr: addr}
}

func newTestManager(t *testing.T, onExit func(StatusSnapshot)) *Manager {
	t.Helper()
	m := NewManager(nil, onExit)
	t.Cleanup(func() {
		if err := m.Stop(); err != nil {
			t.Error(err)
		}
	})
	return m
}

func TestManagerExitAndStop(t *testing.T) {
	exe, ep := servingFixture(t, "serve")
	exits := make(chan StatusSnapshot, 2)
	m := newTestManager(t, func(s StatusSnapshot) { exits <- s })
	cli, _, err := m.StartSidecar(t.Context(), exe, "", "", ep)
	if err != nil {
		t.Fatal(err)
	}
	running := m.Status()
	if running.State != StateRunning || running.PID == 0 || running.Session == 0 || m.Client() != cli {
		t.Fatalf("running: %+v", running)
	}
	m.mu.Lock()
	p := m.child.proc
	m.mu.Unlock()
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-exits:
		if got.Session != running.Session || got.PID != 0 || got.State != StateStopped || m.Client() != nil {
			t.Fatalf("exit: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing exit")
	}
	if _, err := cli.Version(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale client error = %v", err)
	}
	if _, _, err := m.StartSidecar(t.Context(), exe, "", "", ep); err != nil {
		t.Fatal(err)
	}
	next := m.Status()
	if next.Session <= running.Session {
		t.Fatalf("session did not increase: %+v", next)
	}
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	wantMethod := StopSignaled
	if runtime.GOOS == "windows" {
		wantMethod = StopForced
	}
	if st := m.Status(); st.PID != 0 || st.State != StateStopped || st.StopMethod != wantMethod || m.Client() != nil {
		t.Fatalf("stop: %+v", st)
	}
	if _, _, err := m.StartSidecar(t.Context(), exe, "", "", ep); err != nil {
		t.Fatalf("immediate restart on same address: %v", err)
	}
	select {
	case st := <-exits:
		t.Fatalf("unexpected stop notification: %+v", st)
	default:
	}
}

func TestManagerFailedStopKeepsSessionUntilExit(t *testing.T) {
	exe, ep := servingFixture(t, "gated-output")
	entered := make(chan struct{})
	gate := make(chan struct{})
	var unblock sync.Once
	release := func() { unblock.Do(func() { close(gate) }) }
	exits := make(chan StatusSnapshot, 2)
	m := NewManager(func(line string) {
		if line == "manager-gated-marker" {
			select {
			case <-entered:
			default:
				close(entered)
			}
			<-gate
		}
	}, func(st StatusSnapshot) { exits <- st })
	t.Cleanup(func() {
		release()
		if err := m.Stop(); err != nil {
			t.Error(err)
		}
	})

	cli, _, err := m.StartSidecar(t.Context(), exe, "", "", ep)
	if err != nil {
		t.Fatal(err)
	}
	running := m.Status()
	if running.State != StateRunning || running.PID == 0 || running.Session == 0 || m.Client() != cli {
		t.Fatalf("running: %+v", running)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("missing gated output")
	}
	if err := m.Stop(); err == nil {
		t.Fatal("Stop succeeded while completion was gated")
	}
	st := m.Status()
	if st.State != StateStopping || st.PID != running.PID || st.Session != running.Session || m.Client() != nil {
		t.Fatalf("failed stop: %+v", st)
	}
	if _, err := cli.Version(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale client error = %v", err)
	}
	if _, _, err := m.StartSidecar(t.Context(), exe, "", "", ep); err == nil {
		t.Fatal("StartSidecar replaced a sidecar whose stop was unconfirmed")
	}
	st = m.Status()
	if st.State != StateStopping || st.PID != running.PID || st.Session != running.Session || m.Client() != nil {
		t.Fatalf("replacement attempt changed session: %+v", st)
	}
	select {
	case got := <-exits:
		t.Fatalf("exit before gate released: %+v", got)
	default:
	}
	release()
	select {
	case got := <-exits:
		if got.State != StateStopped || got.PID != 0 || got.Session != running.Session || m.Client() != nil {
			t.Fatalf("late exit: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing late exit")
	}
	if _, _, err := m.StartSidecar(t.Context(), exe, "", "", ep); err != nil {
		t.Fatalf("restart on same endpoint: %v", err)
	}
	if next := m.Status(); next.State != StateRunning || next.Session <= running.Session || next.PID == 0 {
		t.Fatalf("restart: %+v", next)
	}
	select {
	case got := <-exits:
		t.Fatalf("duplicate exit: %+v", got)
	default:
	}
}

func TestManagerSelectsSidecarController(t *testing.T) {
	t.Run("PrefersIPC", func(t *testing.T) {
		exe, ep := servingFixture(t, "serve-both")
		ep.IPCPath = fixtureIPCPath(t)
		ep.Secret = "test-secret"
		t.Setenv("SHINE_MANAGER_IPC", ep.IPCPath)
		m := newTestManager(t, nil)
		cli, ver, err := m.StartSidecar(t.Context(), exe, "", "", ep)
		if err != nil {
			t.Fatal(err)
		}
		if ver.Version != "fixture-ipc" || cli == nil || m.Client() != cli {
			t.Fatalf("unexpected controller: version=%q, active client=%t", ver.Version, cli != nil && m.Client() == cli)
		}
		if got := cli.Endpoint(); got != ep {
			t.Fatalf("client endpoint = %+v, want %+v", got, ep)
		}
		if st := m.Status(); st.State != StateRunning || st.PID == 0 || st.Version != "fixture-ipc" || st.Endpoint != ep {
			t.Fatalf("running: %+v, want version %q at %+v", st, "fixture-ipc", ep)
		}
	})

	t.Run("IPCModeDoesNotFallBackToTCP", func(t *testing.T) {
		exe, ep := servingFixture(t, "serve")
		ep.IPCPath = fixtureIPCPath(t)
		ep.Secret = "test-secret"
		m := newTestManager(t, nil)
		ctx, cancel := context.WithTimeout(t.Context(), 1200*time.Millisecond)
		defer cancel()
		cli, _, err := m.StartSidecar(ctx, exe, "", "", ep)
		if err == nil || cli != nil || m.Client() != nil {
			t.Fatalf("IPC mode must not fall back to TCP: cli=%v err=%v", cli != nil, err)
		}
	})

	t.Run("IPCModeIgnoresOccupiedTCPPort", func(t *testing.T) {
		foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"version":"foreign"}`)
		}))
		t.Cleanup(foreign.Close)
		ep := Endpoint{
			Addr:    foreign.Listener.Addr().String(),
			IPCPath: fixtureIPCPath(t),
			Secret:  "test-secret",
		}
		t.Setenv("SHINE_MANAGER_IPC", ep.IPCPath)
		exe := fixtureExe(t, "serve-ipc")
		m := newTestManager(t, nil)
		cli, ver, err := m.StartSidecar(t.Context(), exe, "", "", ep)
		if err != nil {
			t.Fatalf("IPC mode failed with occupied TCP port: %v", err)
		}
		if ver.Version != "fixture-ipc" || cli == nil || cli.Endpoint().IPCPath != ep.IPCPath {
			t.Fatalf("expected IPC controller, got version=%q endpoint=%+v", ver.Version, cli.Endpoint())
		}
	})

	t.Run("TCPModeRejectsUnauthenticatedResponderWhenSecretSet", func(t *testing.T) {
		exe, ep := servingFixture(t, "serve")
		ep.Secret = "session-secret"
		// SHINE_MANAGER_SECRET is unset, so the responder ignores Authorization and returns 200 without auth.
		m := newTestManager(t, nil)
		ctx, cancel := context.WithTimeout(t.Context(), 1200*time.Millisecond)
		defer cancel()
		cli, _, err := m.StartSidecar(ctx, exe, "", "", ep)
		if err == nil || cli != nil || m.Client() != nil {
			t.Fatalf("unauthenticated TCP responder should be rejected when secret is configured: cli=%v err=%v", cli != nil, err)
		}
	})

	t.Run("TCPModeRejectsForeignSameSecretControllerOnWindows", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("TCP controller PID verification is implemented on Windows")
		}
		exe, ep := servingFixture(t, "idle")
		ep.Secret = "shared-secret"
		m := newTestManager(t, nil)
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()

		done := make(chan struct{})
		var (
			cli *Client
			err error
		)
		go func() {
			defer close(done)
			cli, _, err = m.StartSidecar(ctx, exe, "", "", ep)
		}()

		// Wait until pre-check passed and the idle child is spawned, then hijack ep.Addr from this test process.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if st := m.Status(); st.State == StateStarting && st.PID != 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		ln, listenErr := net.Listen("tcp4", ep.Addr)
		if listenErr != nil {
			t.Fatalf("failed to bind foreign controller after spawn: %v", listenErr)
		}
		var foreignHits int
		var hitsMu sync.Mutex
		foreign := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hitsMu.Lock()
			foreignHits++
			hitsMu.Unlock()
			if r.Header.Get("Authorization") != "Bearer "+ep.Secret {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"version":"foreign-same-secret"}`)
		}))
		foreign.Listener = ln
		foreign.Start()
		defer foreign.Close()

		<-done
		hitsMu.Lock()
		hits := foreignHits
		hitsMu.Unlock()
		if err == nil || cli != nil || m.Client() != nil || hits != 0 {
			t.Fatalf("foreign same-secret TCP controller must be rejected before HTTP probe: cli=%v hits=%d err=%v", cli != nil, hits, err)
		}
	})
}

func TestManagerRejectsOccupiedUnauthenticatedController(t *testing.T) {
	exe := fixtureExe(t, "idle")
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		fmt.Fprint(w, `{"version":"foreign"}`)
	}))
	t.Cleanup(srv.Close)
	ep := Endpoint{Addr: srv.Listener.Addr().String(), Secret: "session-secret"}
	m := newTestManager(t, nil)
	cli, _, err := m.StartSidecar(t.Context(), exe, "", "", ep)
	if err == nil || !strings.Contains(err.Error(), "already in use") || cli != nil || hits != 0 {
		t.Fatalf("occupied controller should fail before start: cli=%v hits=%d err=%v", cli != nil, hits, err)
	}
	if st := m.Status(); st.State != StateError || st.PID != 0 || m.Client() != nil {
		t.Fatalf("leaked child or client: %+v", st)
	}
}

func TestManagerReportsEarlyExitOutput(t *testing.T) {
	exe := fixtureExe(t, "early-exit")
	m := newTestManager(t, nil)
	_, _, err := m.StartSidecar(t.Context(), exe, "", "", Endpoint{})
	if err == nil || !strings.Contains(err.Error(), "fixture config rejected") {
		t.Fatalf("missing early exit diagnostics: %v", err)
	}
	if st := m.Status(); st.State != StateError || st.PID != 0 || m.Client() != nil {
		t.Fatalf("early exit: %+v", st)
	}
}

func TestManagerRestartsAfterControllerBindFailure(t *testing.T) {
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	ep := Endpoint{Addr: occupied.Addr().String()}
	t.Setenv("SHINE_MANAGER_ADDR", ep.Addr)
	exe := fixtureExe(t, "serve")
	m := newTestManager(t, nil)

	cli, ver, err := m.StartSidecar(t.Context(), exe, "", "", ep)
	if err == nil || !strings.Contains(err.Error(), "already in use") || cli != nil || ver.Version != "" {
		t.Fatalf("expected occupied controller error, got client=%v version=%q err=%v", cli != nil, ver.Version, err)
	}
	failed := m.Status()
	if failed.State != StateError || failed.PID != 0 || failed.Session == 0 || failed.Version != "" || failed.LastError != err.Error() || m.Client() != nil {
		t.Fatalf("bind failure: %+v", failed)
	}
	conn, err := net.DialTimeout("tcp4", ep.Addr, time.Second)
	if err != nil {
		t.Fatalf("the occupying listener stopped accepting connections: %v", err)
	}
	conn.Close()
	if err := occupied.Close(); err != nil {
		t.Fatal(err)
	}

	cli, ver, err = m.StartSidecar(t.Context(), exe, "", "", ep)
	if st := m.Status(); err != nil || st.State != StateRunning || st.PID == 0 || st.Session <= failed.Session || st.LastError != "" || cli == nil || m.Client() != cli || ver.Version != "fixture" {
		t.Fatalf("retry on the released endpoint: status=%+v version=%q err=%v", st, ver.Version, err)
	}
}

func TestManagerRestartsAfterCanceledStartup(t *testing.T) {
	exe, ep := servingFixture(t, "idle")
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	var cli *Client
	var ver VersionInfo
	var err error
	go func() {
		defer close(done)
		cli, ver, err = m.StartSidecar(ctx, exe, "", "", ep)
	}()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	starting := m.Status()
	for starting.State != StateStarting || starting.PID == 0 {
		select {
		case <-done:
			t.Fatalf("startup returned before cancellation: %v", err)
		case <-ctx.Done():
			t.Fatalf("child did not enter startup: %+v", m.Status())
		case <-ticker.C:
			starting = m.Status()
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not return after cancellation")
	}
	if !errors.Is(err, context.Canceled) || cli != nil || ver.Version != "" {
		t.Fatalf("canceled startup: client=%v version=%q err=%v", cli != nil, ver.Version, err)
	}
	if st := m.Status(); st.State != StateStopped || st.PID != 0 || st.Session != starting.Session || st.Version != "" || m.Client() != nil {
		t.Fatalf("canceled startup left an active session: %+v", st)
	}

	t.Setenv("SHINE_MANAGER_HELPER", "serve")
	cli, ver, err = m.StartSidecar(t.Context(), exe, "", "", ep)
	if st := m.Status(); err != nil || st.State != StateRunning || st.PID == 0 || st.Session <= starting.Session || cli == nil || m.Client() != cli || ver.Version != "fixture" {
		t.Fatalf("restart after cancellation: status=%+v version=%q err=%v", st, ver.Version, err)
	}
}

func TestManagerEscalatesAfterSignalTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix SIGTERM support")
	}
	exe, ep := servingFixture(t, "ignore-stop")
	m := newTestManager(t, nil)
	if _, _, err := m.StartSidecar(t.Context(), exe, "", "", ep); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(); st.State != StateStopped || st.PID != 0 || st.StopMethod != StopForcedAfterTimeout {
		t.Fatalf("escalation: %+v", st)
	}
}

func TestManagerExternalStop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"version":"external"}`)
	}))
	t.Cleanup(srv.Close)
	ep := Endpoint{Addr: srv.Listener.Addr().String()}
	m := newTestManager(t, nil)
	cli, _, err := m.ConnectExternal(t.Context(), ep)
	if err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.State != StateExternal || s.Session == 0 || m.Client() != cli {
		t.Fatalf("external: %+v", s)
	}
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	if m.Client() != nil || m.Status().State != StateStopped {
		t.Fatal("external client not cleared")
	}
	if _, err := cli.Version(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale external client error = %v", err)
	}
	if _, err := NewClient(ep).Version(t.Context()); err != nil {
		t.Fatalf("external controller should still be running: %v", err)
	}
}
