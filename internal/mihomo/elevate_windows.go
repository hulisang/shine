//go:build windows

package mihomo

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskFlagNoUI       = 0x00000400
	seeMaskNoAsync        = 0x00000100
	swHide                = 0
)

type shellExecuteInfoW struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

func isCurrentProcessElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

type elevatedSidecarProc struct {
	handle windows.Handle
	pid    int
}

func startElevatedSidecarProcess(binaryPath, workDir, configPath string) (sidecarProcess, error) {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return nil, err
	}
	file, err := windows.UTF16PtrFromString(binaryPath)
	if err != nil {
		return nil, err
	}
	params := fmt.Sprintf("-d %s -f %s", quoteWindowsArg(workDir), quoteWindowsArg(configPath))
	paramsPtr, err := windows.UTF16PtrFromString(params)
	if err != nil {
		return nil, err
	}
	dirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return nil, err
	}

	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: paramsPtr,
		lpDirectory:  dirPtr,
		nShow:        swHide,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return nil, ErrElevationDenied
		}
		return nil, fmt.Errorf("elevated start mihomo: %w", callErr)
	}
	if sei.hProcess == 0 {
		return nil, errors.New("elevated start mihomo: OS did not return a process handle")
	}
	pid, err := windows.GetProcessId(sei.hProcess)
	if err != nil || pid == 0 {
		_ = windows.CloseHandle(sei.hProcess)
		if err == nil {
			err = errors.New("missing PID")
		}
		return nil, fmt.Errorf("elevated start mihomo: resolve PID: %w", err)
	}
	return &elevatedSidecarProc{handle: sei.hProcess, pid: int(pid)}, nil
}

func quoteWindowsArg(s string) string {
	// Quote paths for CreateProcess / ShellExecuteEx parameter parsing.
	if s == "" {
		return `""`
	}
	escaped := strings.ReplaceAll(s, `"`, `\"`)
	if strings.HasSuffix(escaped, `\`) {
		escaped += `\`
	}
	return `"` + escaped + `"`
}

func (p *elevatedSidecarProc) Pid() int { return p.pid }

func (p *elevatedSidecarProc) Wait() error {
	defer func() { _ = windows.CloseHandle(p.handle) }()
	event, err := windows.WaitForSingleObject(p.handle, windows.INFINITE)
	if err != nil {
		return err
	}
	if event != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("wait elevated mihomo: unexpected wait result %d", event)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.handle, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}

func (p *elevatedSidecarProc) SignalStop() error {
	return errGracefulStopUnsupported
}

func (p *elevatedSidecarProc) Kill() error {
	if err := windows.TerminateProcess(p.handle, 1); err == nil {
		return nil
	} else if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, syscall.EACCES) {
		var code uint32
		if getErr := windows.GetExitCodeProcess(p.handle, &code); getErr == nil && code != 259 {
			return os.ErrProcessDone
		}
		return err
	}

	// A non-elevated UI cannot call TerminateProcess on an elevated sidecar directly.
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString("taskkill.exe")
	params, _ := windows.UTF16PtrFromString(fmt.Sprintf("/PID %d /T /F", p.pid))
	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		nShow:        swHide,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return ErrElevationDenied
		}
		return fmt.Errorf("elevated stop mihomo: %w", callErr)
	}
	if sei.hProcess != 0 {
		_, _ = windows.WaitForSingleObject(sei.hProcess, 5000)
		_ = windows.CloseHandle(sei.hProcess)
	}
	return nil
}
