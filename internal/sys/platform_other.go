//go:build !windows && !darwin && !linux

package sys

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

type otherPlatform struct{}

func newPlatform() Platform {
	return otherPlatform{}
}

func (otherPlatform) DefaultIPCPath() string {
	return filepath.Join(os.TempDir(), "shine-mihomo.sock")
}

func (otherPlatform) ApplySysProxy(_ SysProxySpec) error {
	return errors.New("system proxy is not yet implemented on " + runtime.GOOS)
}

func (otherPlatform) RecoverSysProxy() error { return nil }

func (otherPlatform) CheckProxyListener(ctx context.Context, pid int, host string, port int) error {
	if pid <= 0 {
		return errors.New("invalid proxy listener PID")
	}
	return checkLoopbackListener(ctx, host, port)
}

// CheckTCPListenerOwner is implemented on Windows via GetExtendedTcpTable; non-Windows relies on IPC isolation.
func CheckTCPListenerOwner(_ string, _, _ int) error { return nil }

func (otherPlatform) SetAutoStart(_ bool) error {
	return errors.New("auto-start is not yet implemented on " + runtime.GOOS)
}

func (otherPlatform) GetAutoStart() (bool, error) {
	return false, nil
}

func (otherPlatform) OpenFolder(path string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", path).Start()
	}
	return exec.Command("xdg-open", path).Start()
}

func (otherPlatform) IsElevated() bool {
	return os.Geteuid() == 0
}
