//go:build windows

package mihomo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
	guardArg              = "--shine-tun-guardian"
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

func startElevatedSidecarProcess(ctx context.Context, binaryPath, workDir, configPath string, ep Endpoint) (sidecarProcess, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	request := guardLaunch{BinaryPath: binaryPath, WorkDir: workDir, ConfigPath: configPath, Endpoint: ep}
	return startGuardedSidecar(ctx, request, func(pipe string, pid uint32, created uint64) (windows.Handle, error) {
		args := []string{guardArg, pipe, strconv.FormatUint(uint64(pid), 10), strconv.FormatUint(created, 10)}
		return runAsGuardian(exe, args)
	})
}

func runAsGuardian(exe string, args []string) (windows.Handle, error) {
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return 0, err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	params, _ := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		lpDirectory:  dir,
		nShow:        swHide,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return 0, ErrElevationDenied
		}
		return 0, fmt.Errorf("elevated start TUN guardian: %w", callErr)
	}
	if sei.hProcess == 0 {
		return 0, errors.New("elevated start TUN guardian: OS did not return a process handle")
	}
	return sei.hProcess, nil
}

// RunSidecarGuard handles the private Windows entry point before the UI starts.
func RunSidecarGuard(args []string) (bool, error) {
	if len(args) == 0 || args[0] != guardArg {
		return false, nil
	}
	if !isCurrentProcessElevated() {
		return true, errors.New("TUN guardian requires elevation")
	}
	if len(args) != 4 {
		return true, errors.New("invalid TUN guardian arguments")
	}
	pid, pidErr := strconv.ParseUint(args[2], 10, 32)
	created, createdErr := strconv.ParseUint(args[3], 10, 64)
	if pidErr != nil || createdErr != nil || pid == 0 || created == 0 {
		return true, errors.New("invalid TUN guardian parent identity")
	}
	return true, runSidecarGuard(args[1], uint32(pid), created)
}
