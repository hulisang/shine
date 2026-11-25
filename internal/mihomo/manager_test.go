package mihomo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The test executable acts as a sidecar; stdin is not used by the manager.
func TestManagerHelper(t *testing.T) {
	if os.Getenv("SHINE_MANAGER_HELPER") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func managerFixture(t *testing.T, handler http.HandlerFunc) (string, Endpoint) {
	t.Helper()
	t.Setenv("SHINE_MANAGER_HELPER", "1")
	// The manager passes fixed mihomo flags, so a small wrapper isn't portable.
	// Instead the test binary's TestMain dispatches before flag parsing.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return exe, Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://")}
}

func TestMain(m *testing.M) {
	if os.Getenv("SHINE_MANAGER_HELPER") == "1" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestManagerExitAndStop(t *testing.T) {
	exe, ep := managerFixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"version":"fixture"}`) })
	exits := make(chan StatusSnapshot, 4)
	var m *Manager
	m = NewManager(nil, func(s StatusSnapshot) { _ = m.Status(); exits <- s })
	if _, _, err := m.StartSidecar(context.Background(), exe, "", "", ep); err != nil {
		t.Fatal(err)
	}
	running := m.Status()
	if running.State != StateRunning || running.PID == 0 || running.Session == 0 || m.Client() == nil {
		t.Fatalf("running: %+v", running)
	}
	m.mu.Lock()
	p := m.cmd.Process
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
	if _, _, err := m.StartSidecar(context.Background(), exe, "", "", ep); err != nil {
		t.Fatal(err)
	}
	next := m.Status()
	if next.Session <= running.Session {
		t.Fatalf("session did not increase: %+v", next)
	}
	m.Stop()
	if s := m.Status(); s.PID != 0 || s.State != StateStopped || m.Client() != nil {
		t.Fatalf("stop: %+v", s)
	}
	select {
	case s := <-exits:
		t.Fatalf("unexpected stop notification: %+v", s)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestManagerExitDuringVersion(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	exe, ep := managerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		fmt.Fprint(w, `{"version":"fixture"}`)
	})
	exits := make(chan StatusSnapshot, 1)
	m := NewManager(nil, func(s StatusSnapshot) { exits <- s })
	result := make(chan error, 1)
	go func() { _, _, err := m.StartSidecar(context.Background(), exe, "", "", ep); result <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no probe")
	}
	m.mu.Lock()
	p := m.cmd.Process
	m.mu.Unlock()
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-exits:
		if s.PID != 0 || s.Session == 0 {
			t.Fatalf("exit: %+v", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing exit")
	}
	close(release)
	if err := <-result; err == nil {
		t.Fatal("readiness revived exited process")
	}
	if m.Client() != nil || m.Status().State == StateRunning {
		t.Fatal("exited process revived")
	}
}

func TestManagerExternalStop(t *testing.T) {
	_, ep := managerFixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"version":"fixture"}`) })
	exits := make(chan StatusSnapshot, 1)
	m := NewManager(nil, func(s StatusSnapshot) { exits <- s })
	if _, _, err := m.ConnectExternal(context.Background(), ep); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.State != StateExternal || s.Session == 0 || m.Client() == nil {
		t.Fatalf("external: %+v", s)
	}
	m.Stop()
	if m.Client() != nil || m.Status().State != StateStopped {
		t.Fatal("external client not cleared")
	}
	select {
	case s := <-exits:
		t.Fatalf("external exit: %+v", s)
	default:
	}
}
