//go:build windows

package sys

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	runKey              = `Software\Microsoft\Windows\CurrentVersion\Run`
	appRunName          = "Shine"

	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37
)

var (
	modWininet          = windows.NewLazySystemDLL("wininet.dll")
	procInternetSetOptW = modWininet.NewProc("InternetSetOptionW")
)

type windowsPlatform struct{ proxy *proxyController }

func newPlatform() Platform {
	return &windowsPlatform{proxy: newWindowsProxyController()}
}

func (*windowsPlatform) DefaultIPCPath() string                  { return `\\.\pipe\shine-mihomo` }
func (p *windowsPlatform) ApplySysProxy(spec SysProxySpec) error { return p.proxy.apply(spec) }
func (p *windowsPlatform) RecoverSysProxy() error                { return p.proxy.recover() }

func (*windowsPlatform) SetAutoStart(enabled bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open Run registry key: %w", err)
	}
	defer k.Close()

	if !enabled {
		err := k.DeleteValue(appRunName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(appRunName, `"`+exe+`"`)
}

func (*windowsPlatform) GetAutoStart() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	val, _, err := k.GetStringValue(appRunName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return val != "", err
}

func (*windowsPlatform) OpenFolder(path string) error {
	return exec.Command("explorer.exe", path).Start()
}

func (*windowsPlatform) IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
