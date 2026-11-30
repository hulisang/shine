//go:build windows

package mihomo

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const guardTestMode = "SHINE_GUARD_TEST_MODE"

// These modes run before TestMain, including when the guardian starts the test
// executable with Mihomo's normal command-line arguments. No production
// elevation checks are changed or bypassed.
func init() {
	if len(os.Args) >= 2 && os.Args[1] == "--shine-test-guardian" {
		if len(os.Args) != 5 {
			os.Exit(90)
		}
		pid, e1 := strconv.ParseUint(os.Args[3], 10, 32)
		created, e2 := strconv.ParseUint(os.Args[4], 10, 64)
		if e1 != nil || e2 != nil {
			os.Exit(91)
		}
		if err := runSidecarGuard(os.Args[2], uint32(pid), created); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(92)
		}
		os.Exit(0)
	}
	if len(os.Args) >= 2 && os.Args[1] == "--shine-test-parent" {
		exe, err := os.Executable()
		if err != nil {
			os.Exit(93)
		}
		p, err := startGuardedSidecar(context.Background(), guardLaunch{BinaryPath: exe, WorkDir: os.TempDir(), ConfigPath: "fixture.yaml"}, launchTestGuardian)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(94)
		}
		if err := json.NewEncoder(os.Stdout).Encode(p.Pid()); err != nil {
			_ = p.Kill()
			os.Exit(95)
		}
		for {
			time.Sleep(time.Hour)
		}
	}
	if os.Getenv(guardTestMode) == "controller" {
		ln, err := winio.ListenPipe(os.Getenv("SHINE_GUARD_TEST_PIPE"), nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(96)
		}
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPatch || r.URL.Path != "/configs" || r.Header.Get("Authorization") != "Bearer fixture-secret" {
				http.Error(w, "unexpected request", http.StatusBadRequest)
				return
			}
			var body map[string]map[string]bool
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["tun"] == nil {
				http.Error(w, "unexpected body", http.StatusBadRequest)
				return
			}
			if enabled, ok := body["tun"]["enable"]; !ok || enabled {
				http.Error(w, "unexpected body", http.StatusBadRequest)
				return
			}
			_ = os.WriteFile(os.Getenv("SHINE_GUARD_TEST_MARKER"), []byte("patch"), 0600)
			w.WriteHeader(http.StatusNoContent)
		}))
		os.Exit(97)
	}
	if os.Getenv(guardTestMode) == "core" {
		// A sleeping child is enough to test Job Object lifetime; it never
		// opens a controller or touches TUN, sysproxy, or the network.
		for {
			time.Sleep(time.Hour)
		}
	}
}

func launchTestGuardian(pipe string, parentID uint32, parentCreated uint64) (windows.Handle, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(exe, "--shine-test-guardian", pipe, strconv.FormatUint(uint64(parentID), 10), strconv.FormatUint(parentCreated, 10))
	cmd.Env = os.Environ()
	if os.Getenv(guardTestMode) == "" {
		cmd.Env = append(cmd.Env, guardTestMode+"=core")
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return 0, err
	}
	_ = cmd.Process.Release()
	return h, nil
}

func guardTestProcess(t *testing.T, pid int) windows.Handle {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("open process %d: %v", pid, err)
	}
	t.Cleanup(func() { _ = windows.TerminateProcess(h, 1); _ = windows.CloseHandle(h) })
	return h
}

func guardTestWaitExited(t *testing.T, h windows.Handle) {
	t.Helper()
	state, err := windows.WaitForSingleObject(h, 10000)
	if err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("process did not exit within 10 seconds: state=%#x err=%v", state, err)
	}
}

func TestGuardedSidecarParentDeathKillsCore(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "--shine-test-parent")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	pidCh := make(chan struct {
		pid int
		err error
	}, 1)
	go func() {
		var pid int
		err := json.NewDecoder(bufio.NewReader(stdout)).Decode(&pid)
		pidCh <- struct {
			pid int
			err error
		}{pid, err}
	}()
	var pid int
	select {
	case result := <-pidCh:
		if result.err != nil || result.pid <= 0 {
			t.Fatalf("parent did not report core PID: pid=%d err=%v", result.pid, result.err)
		}
		pid = result.pid
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for guardian handshake")
	}
	core := guardTestProcess(t, pid)
	if state, err := windows.WaitForSingleObject(core, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("core not alive before parent termination: state=%#x err=%v", state, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill fake UI parent: %v", err)
	}
	guardTestWaitExited(t, core)
}

func TestGuardedControllerOwnedPipe(t *testing.T) {
	pipe := `\\.\pipe\shine-test-controller-` + rand.Text()
	marker := filepath.Join(t.TempDir(), "patch")
	t.Setenv(guardTestMode, "controller")
	t.Setenv("SHINE_GUARD_TEST_PIPE", pipe)
	t.Setenv("SHINE_GUARD_TEST_MARKER", marker)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := startGuardedSidecar(context.Background(), guardLaunch{BinaryPath: exe, WorkDir: t.TempDir(), ConfigPath: "fixture.yaml", Endpoint: Endpoint{IPCPath: pipe, Secret: "fixture-secret"}}, launchTestGuardian)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Kill() })
	core := guardTestProcess(t, p.Pid())
	// A successful connection verifies readiness without issuing a controller request.
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := winio.DialPipe(pipe, nil)
		if err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("controller not ready: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	wrong := guardedControllerClient(Endpoint{IPCPath: pipe, Secret: "fixture-secret"}, os.Getpid())
	err = wrong.PatchConfig(context.Background(), map[string]any{"tun": map[string]any{"enable": false}})
	wrong.close()
	if err == nil {
		t.Fatal("wrong controller PID accepted")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("wrong PID sent a request: %v", err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("guardian wait: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("guardian did not stop")
	}
	guardTestWaitExited(t, core)
	if b, err := os.ReadFile(marker); err != nil || string(b) != "patch" {
		t.Fatalf("owned controller did not receive TUN-off PATCH: %q, %v", b, err)
	}
}

func TestGuardedSidecarGuardianDeathKillsCore(t *testing.T) {
	t.Setenv(guardTestMode, "core")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p, err := startGuardedSidecar(ctx, guardLaunch{BinaryPath: exe, WorkDir: t.TempDir(), ConfigPath: "fixture.yaml"}, launchTestGuardian)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Kill() })
	gp, ok := p.(*guardedSidecarProc)
	if !ok {
		t.Fatalf("unexpected process type %T", p)
	}
	core := guardTestProcess(t, p.Pid())
	guardPID, err := windows.GetProcessId(gp.guard)
	if err != nil {
		t.Fatal(err)
	}
	guard := guardTestProcess(t, int(guardPID))
	originalCreated, err := guardProcessCreated(gp.guard)
	if err != nil {
		t.Fatal(err)
	}
	openedCreated, err := guardProcessCreated(guard)
	if err != nil || openedCreated != originalCreated {
		t.Fatalf("guardian handle identity mismatch: got %d, want %d: %v", openedCreated, originalCreated, err)
	}
	if err := windows.TerminateProcess(guard, 1); err != nil {
		t.Fatalf("terminate guardian: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Wait succeeded after guardian was terminated")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Wait did not finish after guardian termination")
	}
	guardTestWaitExited(t, guard)
	guardTestWaitExited(t, core)
}

func TestGuardedSidecarStopWaitsForGuardianAndCore(t *testing.T) {
	t.Setenv(guardTestMode, "core")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p, err := startGuardedSidecar(ctx, guardLaunch{BinaryPath: exe, WorkDir: t.TempDir(), ConfigPath: "fixture.yaml"}, launchTestGuardian)
	if err != nil {
		t.Fatalf("start guarded sidecar: %v", err)
	}
	t.Cleanup(func() { _ = p.Kill() })
	gp, ok := p.(*guardedSidecarProc)
	if !ok {
		t.Fatalf("unexpected process type %T", p)
	}
	core := guardTestProcess(t, p.Pid())
	// Duplicate the guardian handle because Wait may close the process's copy.
	var guard windows.Handle
	self := windows.CurrentProcess()
	if err := windows.DuplicateHandle(self, gp.guard, self, &guard, windows.SYNCHRONIZE, false, 0); err != nil {
		t.Fatalf("duplicate guardian handle: %v", err)
	}
	defer windows.CloseHandle(guard)
	if err := p.Kill(); err != nil {
		t.Fatalf("stop guarded sidecar: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Wait() }()
	select {
	case <-done: // A terminated core may make Wait return a non-nil exit error.
	case <-time.After(15 * time.Second):
		t.Fatal("Wait did not finish after stop")
	}
	guardTestWaitExited(t, core)
	guardTestWaitExited(t, guard)
}
