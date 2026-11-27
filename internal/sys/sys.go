package sys

import (
	"context"
	"errors"
)

// ErrSysProxyChanged indicates that another actor changed a value Shine owned.
var ErrSysProxyChanged = errors.New("system proxy changed externally")

// SysProxySpec defines the desired operating system HTTP/HTTPS proxy state.
type SysProxySpec struct {
	Enabled bool
	Host    string
	Port    int
	Bypass  []string
}

// Platform abstracts OS-specific integrations (Windows implemented first; macOS/Linux ready to extend).
type Platform interface {
	ApplySysProxy(spec SysProxySpec) error
	RecoverSysProxy() error
	CheckProxyListener(ctx context.Context, pid int, host string, port int) error
	SetAutoStart(enabled bool) error
	GetAutoStart() (bool, error)
	OpenFolder(path string) error
	DefaultIPCPath() string
	IsElevated() bool
}

// Default returns the native Platform implementation for the current OS.
func Default() Platform {
	return newPlatform()
}
