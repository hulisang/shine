package mihomo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"shine/internal/sys"
)

// CoreState describes the lifecycle state of the Mihomo core.
type CoreState string

const (
	StateStopped  CoreState = "stopped"
	StateStarting CoreState = "starting"
	StateStopping CoreState = "stopping"
	StateRunning  CoreState = "running"
	StateExternal CoreState = "external"
	StateError    CoreState = "error"
)

type StopMethod string

const (
	StopSignaled           StopMethod = "Signal"
	StopForced             StopMethod = "Forced"
	StopForcedAfterTimeout StopMethod = "Forced after timeout"
)

var (
	errGracefulStopUnsupported = errors.New("graceful sidecar stop is unsupported")
	// ErrElevationDenied reports that the user declined the OS elevation prompt (UAC).
	ErrElevationDenied = errors.New("elevation canceled by user")
	// ErrElevationUnsupported reports that elevated sidecar launch is unsupported on this OS.
	ErrElevationUnsupported = errors.New("elevated sidecar launch is unsupported on this OS")
)

type sidecarProcess interface {
	Pid() int
	Wait() error
	SignalStop() error
	Kill() error
}

type execSidecarProc struct {
	cmd *exec.Cmd
}

func (p *execSidecarProc) Pid() int          { return p.cmd.Process.Pid }
func (p *execSidecarProc) Wait() error       { return p.cmd.Wait() }
func (p *execSidecarProc) SignalStop() error { return requestSidecarStop(p.cmd.Process) }
func (p *execSidecarProc) Kill() error       { return p.cmd.Process.Kill() }

// StatusSnapshot summarizes the current state of the managed or external Mihomo core.
type StatusSnapshot struct {
	State      CoreState
	BinaryPath string
	Endpoint   Endpoint
	Version    string
	LastError  string
	PID        int
	Elevated   bool
	StopMethod StopMethod
	// Session identifies a manager lifecycle; zero means no lifecycle has started.
	Session uint64
}

// Manager supervises a sidecar Mihomo process or attaches to an external controller.
type Manager struct {
	ops      sync.Mutex
	mu       sync.Mutex
	child    *sidecar
	status   StatusSnapshot
	client   *Client
	onOutput func(line string)
	onExit   func(StatusSnapshot)
}

type sidecar struct {
	proc       sidecarProcess
	elevated   bool
	guarded    bool
	done       chan struct{}
	probeErr   error // published by closing done
	stopFailed bool  // protected by Manager.mu
}

// NewManager creates a manager. onExit is called outside the lock for an
// unexpected exit or when a previously unconfirmed stop finally completes.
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
	m.ops.Lock()
	defer m.ops.Unlock()
	if err := m.stop(); err != nil {
		return nil, VersionInfo{}, err
	}
	ep.IPCPath = "" // External mode always uses HTTP/WS TCP address.
	m.mu.Lock()
	session := m.status.Session + 1
	m.mu.Unlock()
	cli := NewClient(ep)
	ver, err := cli.Version(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		cli.close()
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
	return m.startSidecar(ctx, binaryPath, workDir, configPath, ep, false)
}

// StartSidecarElevated spawns an elevated mihomo sidecar (via Windows UAC when not already elevated)
// without elevating the Shine UI process itself.
func (m *Manager) StartSidecarElevated(ctx context.Context, binaryPath, workDir, configPath string, ep Endpoint) (*Client, VersionInfo, error) {
	return m.startSidecar(ctx, binaryPath, workDir, configPath, ep, true)
}

func (m *Manager) startSidecar(ctx context.Context, binaryPath, workDir, configPath string, ep Endpoint, elevate bool) (*Client, VersionInfo, error) {
	m.ops.Lock()
	defer m.ops.Unlock()
	if err := m.stop(); err != nil {
		return nil, VersionInfo{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, VersionInfo{}, err
	}
	alreadyElevated := isCurrentProcessElevated()
	useRunAs := elevate && !alreadyElevated
	m.mu.Lock()
	st := StatusSnapshot{
		State:      StateStarting,
		Session:    m.status.Session + 1,
		BinaryPath: binaryPath,
		Endpoint:   ep,
		Elevated:   elevate || alreadyElevated,
	}
	m.status = st
	m.mu.Unlock()

	if binaryPath == "" {
		err := errors.New("mihomo binary not found; place mihomo.exe in the cores folder or set Binary Path")
		m.mu.Lock()
		st.State, st.LastError, st.Elevated = StateError, err.Error(), false
		m.status = st
		m.mu.Unlock()
		return nil, VersionInfo{}, err
	}
	if ep.IPCPath == "" && ep.Addr != "" && controllerPortOccupied(ep.Addr) {
		err := fmt.Errorf("controller address %s is already in use", ep.Addr)
		m.mu.Lock()
		st.State, st.LastError, st.Elevated = StateError, err.Error(), false
		m.status = st
		m.mu.Unlock()
		return nil, VersionInfo{}, err
	}

	var (
		proc   sidecarProcess
		output *sidecarOutput
	)
	if useRunAs {
		var err error
		proc, err = startElevatedSidecarProcess(ctx, binaryPath, workDir, configPath, ep)
		if err != nil {
			m.mu.Lock()
			st.State, st.LastError, st.Elevated = StateError, err.Error(), false
			m.status = st
			m.mu.Unlock()
			return nil, VersionInfo{}, err
		}
	} else {
		cmd := exec.Command(binaryPath, "-d", workDir, "-f", configPath)
		configureSidecarProcess(cmd)
		output = &sidecarOutput{onOutput: m.onOutput}
		cmd.Stdout, cmd.Stderr = output, output
		// Descendants can inherit the output handle. Do not wait indefinitely for them.
		cmd.WaitDelay = 500 * time.Millisecond

		if err := cmd.Start(); err != nil {
			err = fmt.Errorf("start mihomo: %w", err)
			m.mu.Lock()
			st.State, st.LastError, st.Elevated = StateError, err.Error(), false
			m.status = st
			m.mu.Unlock()
			return nil, VersionInfo{}, err
		}
		proc = &execSidecarProc{cmd: cmd}
	}

	child := &sidecar{proc: proc, elevated: elevate || alreadyElevated, guarded: useRunAs, done: make(chan struct{})}
	readyCtx, cancelReady := context.WithTimeout(ctx, 8*time.Second)
	defer cancelReady()
	m.mu.Lock()
	m.child = child
	m.status.PID = proc.Pid()
	m.mu.Unlock()
	go m.wait(child, output, cancelReady)

	var cli *Client
	if child.guarded {
		cli = guardedControllerClient(ep, proc.Pid())
	} else {
		cli = NewClient(ep)
	}
	attached := false
	defer func() {
		if !attached {
			cli.close()
		}
	}()
	ticker := time.NewTicker(180 * time.Millisecond)
	defer ticker.Stop()
	var probeErr error
	for readyCtx.Err() == nil {
		probeCtx, pCancel := context.WithTimeout(readyCtx, 800*time.Millisecond)
		var ver VersionInfo
		var err error
		if ep.IPCPath == "" && !child.guarded {
			// Guarded clients check ownership in the dialer. Verify other TCP
			// listeners here, before sending the Bearer secret.
			err = verifyTCPControllerOwner(ep.Addr, child.proc.Pid())
		}
		if err == nil {
			ver, err = cli.Version(probeCtx)
		}
		if err == nil && strings.TrimSpace(ver.Version) == "" {
			err = errors.New("mihomo controller returned no version")
		}
		if err == nil && ep.IPCPath == "" && ep.Secret != "" {
			err = controllerRequiresAuth(probeCtx, cli)
		}
		pCancel()
		if err == nil {
			m.mu.Lock()
			if m.child == child && readyCtx.Err() == nil {
				attached, m.client = true, cli
				m.status.State, m.status.Endpoint, m.status.Version = StateRunning, cli.Endpoint(), ver.Version
				m.mu.Unlock()
				return cli, ver, nil
			}
			m.mu.Unlock()
			break
		}
		if readyCtx.Err() == nil {
			probeErr = err
		}
		select {
		case <-readyCtx.Done():
		case <-ticker.C:
		}
	}
	select {
	case <-child.done:
		return nil, VersionInfo{}, child.probeErr
	default:
	}
	stopErr := m.stop()
	if err := ctx.Err(); err != nil {
		return nil, VersionInfo{}, errors.Join(err, stopErr)
	}
	err := errors.New("timed out waiting for the managed mihomo controller")
	if probeErr != nil {
		err = fmt.Errorf("%w: %v", err, strings.ReplaceAll(probeErr.Error(), "\n", "; "))
	}
	if stopErr == nil {
		m.mu.Lock()
		m.status.State, m.status.LastError = StateError, err.Error()
		m.mu.Unlock()
	}
	return nil, VersionInfo{}, errors.Join(err, stopErr)
}

func (m *Manager) wait(child *sidecar, output *sidecarOutput, cancelReady context.CancelFunc) {
	err := child.proc.Wait()
	if output != nil {
		output.flush()
	}
	m.mu.Lock()
	notify := m.status.State != StateStopping || child.stopFailed
	switch m.status.State {
	case StateStarting:
		msg := "mihomo exited before its controller was ready"
		if err != nil {
			msg += ": " + err.Error()
		}
		if output != nil && len(output.lines) != 0 {
			msg += " (" + strings.Join(output.lines, " | ") + ")"
		}
		child.probeErr = errors.New(msg)
		m.status.State, m.status.LastError = StateError, msg
	case StateRunning:
		m.status.State, m.status.LastError = StateStopped, "mihomo exited unexpectedly"
		if err != nil {
			m.status.LastError += ": " + err.Error()
		}
	case StateStopping:
		m.status.State, m.status.LastError = StateStopped, ""
	}
	m.dropClient()
	m.child = nil
	ipcPath := m.status.Endpoint.IPCPath
	m.status.PID = 0
	m.status.Elevated = false
	m.status.Version = ""
	st := m.status
	close(child.done)
	m.mu.Unlock()
	if ipcPath != "" && !strings.HasPrefix(ipcPath, `\\.\pipe\`) {
		_ = os.Remove(ipcPath)
	}
	cancelReady()
	if notify && m.onExit != nil {
		m.onExit(st)
	}
}

func (m *Manager) dropClient() {
	if m.client != nil {
		m.client.close()
		m.client = nil
	}
}

// Stop disconnects the controller and waits for the owned child to exit.
func (m *Manager) Stop() error {
	m.ops.Lock()
	defer m.ops.Unlock()
	return m.stop()
}

const tunOffTimeout = 1500 * time.Millisecond

func (m *Manager) stop() error {
	m.mu.Lock()
	cli := m.client
	child := m.child
	if child != nil && child.elevated && !child.guarded && cli != nil {
		// Guarded children disable TUN themselves before closing their job.
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), tunOffTimeout)
		_ = cli.PatchConfig(ctx, map[string]any{"tun": map[string]any{"enable": false}})
		cancel()
		m.mu.Lock()
	}
	m.dropClient()
	child = m.child
	if child == nil {
		m.status.State, m.status.LastError, m.status.Version, m.status.Elevated = StateStopped, "", "", false
		m.mu.Unlock()
		return nil
	}
	first := m.status.State != StateStopping
	m.status.State = StateStopping
	if first {
		m.status.StopMethod = StopSignaled
	}
	m.mu.Unlock()

	method := StopForced
	if first {
		err := child.proc.SignalStop()
		if err == nil || errors.Is(err, os.ErrProcessDone) {
			if waitForExit(child.done, 2*time.Second) {
				return nil
			}
			method = StopForcedAfterTimeout
		}
	}
	m.mu.Lock()
	if m.child != child {
		m.mu.Unlock()
		return nil
	}
	if first {
		m.status.StopMethod = method
	}
	m.mu.Unlock()
	err := child.proc.Kill()
	if err == nil || errors.Is(err, os.ErrProcessDone) {
		timeout := 2 * time.Second
		if child.guarded {
			timeout += tunOffTimeout
		}
		if waitForExit(child.done, timeout) {
			return nil
		}
		err = errors.New("timed out waiting for process exit after forced termination")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.child != child {
		return nil
	}
	err = fmt.Errorf("stop mihomo (PID %d): %w", child.proc.Pid(), err)
	child.stopFailed = true
	m.status.LastError = err.Error()
	return err
}

func verifyTCPControllerOwner(addr string, pid int) error {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("invalid controller address %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return fmt.Errorf("invalid controller port %q: %w", portStr, err)
	}
	return sys.CheckTCPListenerOwner(host, port, pid)
}

func controllerRequiresAuth(ctx context.Context, cli *Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cli.baseHTTP()+"/version", nil)
	if err != nil {
		return err
	}
	resp, err := cli.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil
	}
	return fmt.Errorf("controller endpoint did not enforce secret (HTTP %d without auth)", resp.StatusCode)
}

func controllerPortOccupied(addr string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || port == "" || port == "0" {
		return false
	}
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	} else if host == "::" {
		host = "::1"
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 50*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func waitForExit(done <-chan struct{}, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

type sidecarOutput struct {
	mu       sync.Mutex
	onOutput func(string)
	pending  []byte
	lines    []string
}

func (o *sidecarOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			o.flushLocked()
		} else if len(o.pending) < 64<<10 {
			o.pending = append(o.pending, b)
		}
	}
	return len(p), nil
}

func (o *sidecarOutput) flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.flushLocked()
}

func (o *sidecarOutput) flushLocked() {
	line := strings.TrimSpace(string(o.pending))
	o.pending = o.pending[:0]
	if line == "" {
		return
	}
	if len(o.lines) == 8 {
		o.lines = o.lines[1:]
	}
	o.lines = append(o.lines, line)
	if o.onOutput != nil {
		o.onOutput(line)
	}
}
