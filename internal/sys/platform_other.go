//go:build !windows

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

func (otherPlatform) CheckProxyListener(context.Context, int, string, int) error {
	return errors.New("proxy listener ownership is not implemented on " + runtime.GOOS)
}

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
