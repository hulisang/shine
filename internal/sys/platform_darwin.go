//go:build darwin

package sys

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

type darwinPlatform struct {
	proxy     *darwinSysProxyController
	autostart darwinLaunchAgent
}

func newPlatform() Platform {
	cfgDir, _ := os.UserConfigDir()
	journalDir := ""
	if cfgDir != "" {
		journalDir = filepath.Join(cfgDir, "shine", "sysproxy")
	} else {
		journalDir = filepath.Join(os.TempDir(), "shine-sysproxy")
	}
	home, _ := os.UserHomeDir()
	agentsDir := filepath.Join(home, "Library", "LaunchAgents")
	return &darwinPlatform{
		proxy: newDarwinSysProxyController(execCmdRunner{}, newUnixProxyStore(journalDir, "darwin_sysproxy_journal.json")),
		autostart: darwinLaunchAgent{
			agentsDir: agentsDir,
			exePath:   os.Executable,
		},
	}
}

func (p *darwinPlatform) DefaultIPCPath() string {
	cacheDir, err := os.UserCacheDir()
	if err == nil && cacheDir != "" {
		return userPrivateSocketPath(filepath.Join(cacheDir, "shine"))
	}
	return userPrivateSocketPath("")
}

func (p *darwinPlatform) ApplySysProxy(spec SysProxySpec) error {
	return p.proxy.Apply(spec)
}

func (p *darwinPlatform) RecoverSysProxy() error {
	return p.proxy.Recover()
}

func (p *darwinPlatform) CheckProxyListener(ctx context.Context, pid int, host string, port int) error {
	if pid <= 0 {
		return errors.New("invalid proxy listener PID")
	}
	return checkLoopbackListener(ctx, host, port)
}

// CheckTCPListenerOwner is implemented on Windows via GetExtendedTcpTable; macOS relies on user-private Unix socket IPC.
func CheckTCPListenerOwner(_ string, _, _ int) error { return nil }

func (p *darwinPlatform) SetAutoStart(enabled bool) error {
	return p.autostart.Set(enabled)
}

func (p *darwinPlatform) GetAutoStart() (bool, error) {
	return p.autostart.Get()
}

func (p *darwinPlatform) OpenFolder(path string) error {
	return exec.Command("open", path).Start()
}

func (p *darwinPlatform) IsElevated() bool {
	return os.Geteuid() == 0
}
