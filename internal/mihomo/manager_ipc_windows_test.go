package mihomo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func fixtureIPCPath(t *testing.T) string {
	t.Helper()
	id, err := windows.GenerateGUID()
	if err != nil {
		t.Fatal(err)
	}
	return `\\.\pipe\shine-manager-test-` + id.String()
}

func listenFixtureIPC(path string) (net.Listener, error) {
	return winio.ListenPipe(path, &winio.PipeConfig{MessageMode: true})
}

func TestManagerRejectsOccupiedNamedPipeAndRetries(t *testing.T) {
	ep := Endpoint{IPCPath: fixtureIPCPath(t), Secret: "test-secret"}
	occupied, err := listenFixtureIPC(ep.IPCPath)
	if err != nil {
		t.Fatal(err)
	}
	// The pipe belongs to the test process, not the sidecar child.
	var accepts, requests atomic.Int32
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, `{"version":"foreign"}`)
		}),
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				accepts.Add(1)
			}
		},
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(occupied) }()
	t.Cleanup(func() {
		srv.Close()
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("foreign pipe server: %v", err)
		}
	})

	exe := fixtureExe(t, "idle")
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	cli, ver, err := m.StartSidecar(ctx, exe, "", "", ep)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) || cli != nil || ver.Version != "" || accepts.Load() == 0 || requests.Load() != 0 {
		t.Fatalf("occupied pipe: client=%t version=%q err=%v accepts=%d requests=%d", cli != nil, ver.Version, err, accepts.Load(), requests.Load())
	}
	failed := m.Status()
	if failed.State != StateStopped || failed.PID != 0 || failed.Session == 0 || failed.Version != "" || m.Client() != nil {
		t.Fatalf("leaked child or client: %+v", failed)
	}

	foreign := NewClient(ep)
	ver, err = foreign.Version(t.Context())
	foreign.close()
	if err != nil || ver.Version != "foreign" {
		t.Fatalf("occupying server did not survive: version=%q err=%v", ver.Version, err)
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SHINE_MANAGER_HELPER", "serve-both")
	t.Setenv("SHINE_MANAGER_ADDR", "127.0.0.1:0")
	t.Setenv("SHINE_MANAGER_IPC", ep.IPCPath)
	cli, ver, err = m.StartSidecar(t.Context(), exe, "", "", ep)
	if st := m.Status(); err != nil || st.State != StateRunning || st.PID == 0 || st.Session <= failed.Session || cli == nil || m.Client() != cli || st.Endpoint.IPCPath != ep.IPCPath || ver.Version != "fixture-ipc" {
		t.Fatalf("retry on released pipe: status=%+v version=%q err=%v", st, ver.Version, err)
	}
}
