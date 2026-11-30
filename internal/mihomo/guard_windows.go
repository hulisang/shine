//go:build windows

package mihomo

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	guardPipePrefix       = `\\.\pipe\shine-tun-guard-`
	guardHandshakeTimeout = 5 * time.Second
	guardLaunchCommit     = 1
	procThreadJobList     = 0x0002000d // PROC_THREAD_ATTRIBUTE_JOB_LIST (Windows 10+)
)

type guardLaunch struct {
	BinaryPath string
	WorkDir    string
	ConfigPath string
	Endpoint   Endpoint
}

type guardReply struct {
	PID     uint32
	Created uint64
	Error   string
}

type guardedSidecarProc struct {
	guard, core windows.Handle
	conn        net.Conn
	pid         int
}

func (p *guardedSidecarProc) Pid() int          { return p.pid }
func (p *guardedSidecarProc) SignalStop() error { return errGracefulStopUnsupported }
func (p *guardedSidecarProc) Kill() error       { return p.conn.Close() } // Closing the control pipe requests stop.

func (p *guardedSidecarProc) Wait() error {
	defer p.conn.Close()
	defer windows.CloseHandle(p.guard)
	defer windows.CloseHandle(p.core)
	if err := waitForGuardProcess(p.guard); err != nil {
		return err
	}
	// The guardian can be killed. Don't allow restart before its job has reaped Mihomo.
	if err := waitForGuardProcess(p.core); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.guard, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("TUN guardian exit status %d", code)
	}
	return nil
}

func startGuardedSidecar(ctx context.Context, request guardLaunch, launch func(string, uint32, uint64) (windows.Handle, error)) (sidecarProcess, error) {
	for _, p := range []*string{&request.BinaryPath, &request.WorkDir, &request.ConfigPath} {
		abs, err := filepath.Abs(*p)
		if err != nil {
			return nil, err
		}
		*p = abs
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	parentCreated, err := guardProcessCreated(windows.CurrentProcess())
	if err != nil {
		return nil, err
	}
	pipe := guardPipePrefix + rand.Text()
	acl := "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;" + user.User.Sid.String() + ")"
	listener, err := winio.ListenPipe(pipe, &winio.PipeConfig{SecurityDescriptor: acl})
	if err != nil {
		return nil, fmt.Errorf("listen for TUN guardian: %w", err)
	}
	defer listener.Close()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	guard, err := launch(pipe, windows.GetCurrentProcessId(), parentCreated)
	if err != nil {
		return nil, err
	}
	proc, err := attachGuardedCore(ctx, listener, guard, request)
	if err != nil {
		windows.CloseHandle(guard)
		return nil, fmt.Errorf("TUN guardian startup: %w", err)
	}
	return proc, nil
}

func attachGuardedCore(ctx context.Context, listener net.Listener, guard windows.Handle, request guardLaunch) (*guardedSidecarProc, error) {
	// The user may leave the UAC dialog open indefinitely. Start this clock after consent.
	ctx, cancel := context.WithTimeout(ctx, guardHandshakeTimeout)
	defer cancel()
	stopAccept := context.AfterFunc(ctx, func() { listener.Close() })
	conn, err := listener.Accept()
	stopAccept()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	var core windows.Handle
	committed := false
	defer func() {
		if !committed {
			conn.Close()
			if core != 0 {
				windows.CloseHandle(core)
			}
		}
	}()
	pid, err := windows.GetProcessId(guard)
	if err != nil {
		return nil, err
	}
	if err := verifyPipePeer(conn, pid, windows.GetNamedPipeClientProcessId); err != nil {
		return nil, err
	}
	stopIO := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopIO()
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return nil, err
	}
	var reply guardReply
	if err := json.NewDecoder(io.LimitReader(conn, 8<<10)).Decode(&reply); err != nil {
		return nil, err
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	core, err = openGuardProcess(reply.PID, reply.Created)
	if err != nil {
		return nil, fmt.Errorf("open managed mihomo: %w", err)
	}
	// Mihomo is still suspended. Don't let it enable TUN until the UI can wait for it.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := conn.Write([]byte{guardLaunchCommit}); err != nil {
		return nil, err
	}
	committed = true
	return &guardedSidecarProc{guard: guard, core: core, conn: conn, pid: int(reply.PID)}, nil
}

func runSidecarGuard(pipe string, parentID uint32, parentCreated uint64) error {
	if !strings.HasPrefix(pipe, guardPipePrefix) {
		return errors.New("invalid TUN guardian pipe")
	}
	parent, err := openGuardProcess(parentID, parentCreated)
	if err != nil {
		return fmt.Errorf("open Shine UI: %w", err)
	}
	defer windows.CloseHandle(parent)
	uiImage, err := guardProcessImage(parent)
	if err != nil {
		return err
	}
	selfImage, err := guardProcessImage(windows.CurrentProcess())
	if err != nil {
		return err
	}
	if !strings.EqualFold(uiImage, selfImage) {
		return errors.New("TUN guardian parent is not this Shine executable")
	}
	deadline := time.Now().Add(guardHandshakeTimeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, pipe)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := verifyPipePeer(conn, parentID, windows.GetNamedPipeServerProcessId); err != nil {
		return err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	var request guardLaunch
	if err := json.NewDecoder(io.LimitReader(conn, 512<<10)).Decode(&request); err != nil {
		return err
	}
	return serveGuardedCore(conn, parent, request)
}

func serveGuardedCore(conn net.Conn, parent windows.Handle, request guardLaunch) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer func() {
		if job != 0 {
			windows.CloseHandle(job)
		}
	}()
	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(stopEvent)
	proc, err := createGuardedCore(job, request)
	if err != nil {
		_ = json.NewEncoder(conn).Encode(guardReply{Error: "create Mihomo in TUN job: " + err.Error()})
		return err
	}
	defer windows.CloseHandle(proc.Process)
	defer windows.CloseHandle(proc.Thread)
	created, err := guardProcessCreated(proc.Process)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(conn).Encode(guardReply{PID: proc.ProcessId, Created: created}); err != nil {
		return err
	}
	var commit [1]byte
	if _, err := io.ReadFull(conn, commit[:]); err != nil || commit[0] != guardLaunchCommit {
		return errors.New("TUN guardian launch was not confirmed")
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	if err := requireGuardProcessAlive(parent); err != nil {
		return err
	}
	if _, err := windows.ResumeThread(proc.Thread); err != nil {
		return err
	}
	stop, err := waitForGuardStop(conn, parent, proc.Process, stopEvent)
	if stop {
		ctx, cancel := context.WithTimeout(context.Background(), tunOffTimeout)
		client := guardedControllerClient(request.Endpoint, int(proc.ProcessId))
		_ = client.PatchConfig(ctx, map[string]any{"tun": map[string]any{"enable": false}})
		client.close()
		cancel()
	}
	if closeErr := windows.CloseHandle(job); closeErr != nil {
		return errors.Join(err, closeErr)
	}
	job = 0
	return errors.Join(err, waitForGuardProcess(proc.Process))
}

func createGuardedCore(job windows.Handle, request guardLaunch) (windows.ProcessInformation, error) {
	var proc windows.ProcessInformation
	for _, p := range []string{request.BinaryPath, request.WorkDir, request.ConfigPath} {
		if !filepath.IsAbs(p) {
			return proc, errors.New("managed Mihomo requires absolute paths")
		}
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return proc, err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return proc, err
	}
	defer attrs.Delete()
	if err := attrs.Update(procThreadJobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return proc, err
	}
	exe, err := windows.UTF16PtrFromString(request.BinaryPath)
	if err != nil {
		return proc, err
	}
	dir, err := windows.UTF16PtrFromString(request.WorkDir)
	if err != nil {
		return proc, err
	}
	args := []string{request.BinaryPath, "-d", request.WorkDir, "-f", request.ConfigPath}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return proc, err
	}
	var info windows.StartupInfoEx
	info.Cb = uint32(unsafe.Sizeof(info))
	info.ProcThreadAttributeList = attrs.List()
	flags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED | windows.EXTENDED_STARTUPINFO_PRESENT)
	err = windows.CreateProcess(exe, command, nil, nil, false, flags, nil, dir, &info.StartupInfo, &proc)
	return proc, err
}

func waitForGuardStop(conn net.Conn, parent, core, stop windows.Handle) (bool, error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		var b [1]byte
		// A closed control pipe is STOP; UI death is also observed independently.
		_, _ = conn.Read(b[:])
		_ = windows.SetEvent(stop)
	}()
	defer func() { conn.Close(); <-done }()
	event, err := windows.WaitForMultipleObjects([]windows.Handle{core, parent, stop}, false, windows.INFINITE)
	if err != nil {
		return false, err
	}
	return event != windows.WAIT_OBJECT_0, nil
}

func openGuardProcess(pid uint32, created uint64) (windows.Handle, error) {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, err
	}
	when, err := guardProcessCreated(handle)
	if err == nil && when != created {
		err = errors.New("process creation time does not match")
	}
	if err == nil {
		err = requireGuardProcessAlive(handle)
	}
	if err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func guardProcessCreated(process windows.Handle) (uint64, error) {
	var created, exited, kernel, user windows.Filetime
	err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user)
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), err
}

func guardProcessImage(process windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(process, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

func requireGuardProcessAlive(process windows.Handle) error {
	event, err := windows.WaitForSingleObject(process, 0)
	if err != nil {
		return err
	}
	if event != uint32(windows.WAIT_TIMEOUT) {
		return errors.New("process already exited")
	}
	return nil
}

func waitForGuardProcess(process windows.Handle) error {
	event, err := windows.WaitForSingleObject(process, windows.INFINITE)
	if err != nil {
		return err
	}
	if event != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("unexpected process wait result %d", event)
	}
	return nil
}

func verifyPipePeer(conn net.Conn, want uint32, getPID func(windows.Handle, *uint32) error) error {
	// go-winio exposes the native handle on both ends of a pipe.
	handle := windows.Handle(conn.(interface{ Fd() uintptr }).Fd())
	var got uint32
	if err := getPID(handle, &got); err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("pipe peer PID %d is not the expected process %d", got, want)
	}
	return nil
}

func guardedControllerClient(ep Endpoint, pid int) *Client {
	return newClient(ep, func(ctx context.Context, network, addr string) (net.Conn, error) {
		if ep.IPCPath != "" {
			if !strings.HasPrefix(ep.IPCPath, `\\.\pipe\`) {
				return nil, errors.New("managed Mihomo controller pipe must be local")
			}
			conn, err := dialIPC(ctx, ep.IPCPath)
			if err != nil {
				return nil, err
			}
			if err := verifyPipePeer(conn, uint32(pid), windows.GetNamedPipeServerProcessId); err != nil {
				conn.Close()
				return nil, err
			}
			return conn, nil
		}
		if err := verifyTCPControllerOwner(addr, pid); err != nil {
			return nil, err
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if err := verifyTCPControllerOwner(conn.RemoteAddr().String(), pid); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	})
}
