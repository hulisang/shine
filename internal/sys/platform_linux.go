//go:build linux

package sys

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type linuxPlatform struct {
	proxy     *linuxSysProxyController
	autostart linuxXDGAutostart
}

func newPlatform() Platform {
	cfgBase := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgBase == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cfgBase = filepath.Join(home, ".config")
		}
	}
	journalDir := filepath.Join(os.TempDir(), "shine-sysproxy")
	autostartDir := ""
	if cfgBase != "" {
		journalDir = filepath.Join(cfgBase, "shine", "sysproxy")
		autostartDir = filepath.Join(cfgBase, "autostart")
	}
	return &linuxPlatform{
		proxy: newLinuxSysProxyController(
			execCmdRunner{},
			newUnixProxyStore(journalDir, "linux_sysproxy_journal.json"),
			os.Getenv,
			exec.LookPath,
		),
		autostart: linuxXDGAutostart{
			autostartDir: autostartDir,
			exePath:      os.Executable,
		},
	}
}

func (p *linuxPlatform) DefaultIPCPath() string {
	if runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); runtimeDir != "" {
		return userPrivateSocketPath(filepath.Join(runtimeDir, "shine"))
	}
	return userPrivateSocketPath("")
}

func (p *linuxPlatform) ApplySysProxy(spec SysProxySpec) error {
	return p.proxy.Apply(spec)
}

func (p *linuxPlatform) RecoverSysProxy() error {
	return p.proxy.Recover()
}

func (p *linuxPlatform) CheckProxyListener(ctx context.Context, pid int, host string, port int) error {
	if pid <= 0 {
		return errors.New("invalid proxy listener PID")
	}
	return checkLoopbackListener(ctx, host, port)
}

// CheckTCPListenerOwner is implemented on Windows via GetExtendedTcpTable; Linux relies on user-private Unix socket IPC.
func CheckTCPListenerOwner(_ string, _, _ int) error { return nil }

func (p *linuxPlatform) SetAutoStart(enabled bool) error {
	return p.autostart.Set(enabled)
}

func (p *linuxPlatform) GetAutoStart() (bool, error) {
	return p.autostart.Get()
}

func (p *linuxPlatform) OpenFolder(path string) error {
	return exec.Command("xdg-open", path).Start()
}

func (p *linuxPlatform) IsElevated() bool {
	return os.Geteuid() == 0
}
