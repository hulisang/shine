package mihomo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// CoreState describes the lifecycle state of the Mihomo core.
type CoreState string

const (
	StateStopped  CoreState = "stopped"
	StateStarting CoreState = "starting"
	StateRunning  CoreState = "running"
	StateExternal CoreState = "external"
	StateError    CoreState = "error"
)

// StatusSnapshot summarizes the current state of the managed or external Mihomo core.
type StatusSnapshot struct {
	State      CoreState
	BinaryPath string
	Endpoint   Endpoint
	Version    string
	LastError  string
	PID        int
	// Session identifies a manager lifecycle; zero means no lifecycle has started.
	Session uint64
}

// Manager supervises a sidecar Mihomo process or attaches to an external controller.
type Manager struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	status   StatusSnapshot
	client   *Client
	onOutput func(line string)
	onExit   func(StatusSnapshot)
	done     chan struct{}
	session  uint64
}

// NewManager creates a manager. onExit is called outside the lock for an
// unexpected exit of the active child, including while it is starting.
func NewManager(onOutput func(line string), onExit func(StatusSnapshot)) *Manager {
	return &Manager{
		status:   StatusSnapshot{State: StateStopped},
		onOutput: onOutput,
		onExit:   onExit,
	}
}

// DetectBinary searches common locations (override path, coresDir, beside exe, PATH) for a mihomo executable.
func DetectBinary(override, coresDir string) string {
	if override != "" {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override
		}
	}
	candidates := []string{"mihomo", "clash-meta", "clash"}
	if runtime.GOOS == "windows" {
		candidates = []string{"mihomo.exe", "mihomo-windows-amd64.exe", "mihomo-alpha.exe", "clash-meta.exe"}
	}

	var searchDirs []string
	if coresDir != "" {
		searchDirs = append(searchDirs, coresDir)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		searchDirs = append(searchDirs, exeDir, filepath.Join(exeDir, "cores"), filepath.Join(exeDir, "resources", "sidecar"))
	}
	if wd, err := os.Getwd(); err == nil {
		searchDirs = append(searchDirs, wd, filepath.Join(wd, "cores"))
	}

	for _, dir := range searchDirs {
		for _, name := range candidates {
			p := filepath.Join(dir, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
	}
	for _, name := range candidates {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// Status returns a snapshot of the core's status.
func (m *Manager) Status() StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Client returns the active Mihomo API client (may be nil when stopped).
func (m *Manager) Client() *Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.client
}

// ConnectExternal attaches to an already-running Mihomo External Controller without spawning a process.
func (m *Manager) ConnectExternal(ctx context.Context, ep Endpoint) (*Client, VersionInfo, error) {
	m.Stop()
	m.mu.Lock()
	m.session++
	session := m.session
	m.status.Session = session
	m.mu.Unlock()
	ep.IPCPath = "" // External mode always uses HTTP/WS TCP address.
	cli := NewClient(ep)
	ver, err := cli.Version(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.status = StatusSnapshot{
			State:     StateError,
			Session:   session,
			Endpoint:  ep,
			LastError: err.Error(),
		}
		m.client = nil
		return nil, VersionInfo{}, err
	}
	m.client = cli
	m.status = StatusSnapshot{
		State:    StateExternal,
		Session:  session,
		Endpoint: ep,
		Version:  ver.Version,
	}
	return cli, ver, nil
}

// StartSidecar spawns mihomo with workDir and configPath, waits until its API responds, and returns the Client.
func (m *Manager) StartSidecar(ctx context.Context, binaryPath, workDir, configPath string, ep Endpoint) (*Client, VersionInfo, error) {
	m.Stop()
	m.mu.Lock()
	m.session++
	session := m.session
	m.status.Session = session
	m.mu.Unlock()

	if binaryPath == "" {
		err := errors.New("mihomo binary not found; place mihomo.exe in the cores folder or set Binary Path")
		m.mu.Lock()
		m.status = StatusSnapshot{State: StateStopped, Session: session, Endpoint: ep, LastError: err.Error()}
		m.mu.Unlock()
		return nil, VersionInfo{}, err
	}

	procCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, binaryPath, "-d", workDir, "-f", configPath)
	configureSidecarProcess(cmd)

	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()

	m.mu.Lock()
	m.status = StatusSnapshot{
		State:      StateStarting,
		Session:    session,
		BinaryPath: binaryPath,
		Endpoint:   ep,
	}
	m.mu.Unlock()

	if err := cmd.Start(); err != nil {
		cancel()
		m.mu.Lock()
		m.status = StatusSnapshot{State: StateError, Session: session, BinaryPath: binaryPath, Endpoint: ep, LastError: err.Error()}
		m.mu.Unlock()
		return nil, VersionInfo{}, fmt.Errorf("start mihomo: %w", err)
	}

	done := make(chan struct{})
	m.mu.Lock()
	m.cmd = cmd
	m.cancel = cancel
	m.done = done
	m.status.PID = cmd.Process.Pid
	m.mu.Unlock()

	var lastLines []string
	var lineMu sync.Mutex
	pipeReader := func(r *bufio.Scanner) {
		for r.Scan() {
			line := strings.TrimSpace(r.Text())
			if line == "" {
				continue
			}
			lineMu.Lock()
			if len(lastLines) >= 8 {
				lastLines = lastLines[1:]
			}
			lastLines = append(lastLines, line)
			lineMu.Unlock()
			if m.onOutput != nil {
				m.onOutput(line)
			}
		}
	}
	if stdout != nil {
		go pipeReader(bufio.NewScanner(stdout))
	}
	if stderr != nil {
		go pipeReader(bufio.NewScanner(stderr))
	}

	exited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		var snapshot StatusSnapshot
		notify := false
		if m.cmd == cmd {
			m.cmd = nil
			m.cancel = nil
			m.done = nil
			m.client = nil
			if m.status.State == StateRunning || m.status.State == StateStarting {
				m.status.State = StateStopped
				m.status.PID = 0
				if err != nil {
					m.status.LastError = err.Error()
				}
				snapshot = m.status
				notify = true
			}
		}
		close(done)
		m.mu.Unlock()
		exited <- err
		cancel()
		if notify && m.onExit != nil {
			m.onExit(snapshot)
		}
	}()

	// Poll controller until ready (try IPC first if configured, fallback to TCP addr).
	candidates := []Endpoint{ep}
	if ep.IPCPath != "" && ep.Addr != "" {
		tcpFallback := ep
		tcpFallback.IPCPath = ""
		candidates = append(candidates, tcpFallback)
	}

	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(180 * time.Millisecond)
	defer ticker.Stop()

	for {
		for _, cand := range candidates {
			cli := NewClient(cand)
			probeCtx, pCancel := context.WithTimeout(ctx, 800*time.Millisecond)
			ver, err := cli.Version(probeCtx)
			pCancel()
			if err == nil {
				m.mu.Lock()
				if m.cmd != cmd || m.status.Session != session || m.status.State != StateStarting {
					m.mu.Unlock()
					return nil, VersionInfo{}, errors.New("mihomo exited or was stopped while waiting for readiness")
				}
				m.client = cli
				m.status = StatusSnapshot{
					State:      StateRunning,
					Session:    session,
					BinaryPath: binaryPath,
					Endpoint:   cand,
					Version:    ver.Version,
					PID:        cmd.Process.Pid,
				}
				m.mu.Unlock()
				return cli, ver, nil
			}
		}

		select {
		case err := <-exited:
			cancel()
			lineMu.Lock()
			tail := strings.Join(lastLines, " | ")
			lineMu.Unlock()
			msg := fmt.Sprintf("mihomo exited early: %v", err)
			if tail != "" {
				msg += " (" + tail + ")"
			}
			return nil, VersionInfo{}, errors.New(msg)
		case <-ctx.Done():
			m.Stop()
			return nil, VersionInfo{}, ctx.Err()
		case <-deadline.C:
			m.Stop()
			err := errors.New("timed out waiting for mihomo controller API")
			m.mu.Lock()
			m.status = StatusSnapshot{State: StateError, Session: session, BinaryPath: binaryPath, Endpoint: ep, LastError: err.Error()}
			m.mu.Unlock()
			return nil, VersionInfo{}, err
		case <-ticker.C:
		}
	}
}

// Stop terminates any running sidecar process and clears the active client.
func (m *Manager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	cmd := m.cmd
	done := m.done
	m.done = nil
	m.cancel = nil
	m.cmd = nil
	m.client = nil
	m.status.State = StateStopped
	m.status.PID = 0
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}
