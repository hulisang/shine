package sys

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// ErrSysProxyChanged indicates that another actor changed a value Shine owned.
var ErrSysProxyChanged = errors.New("system proxy changed externally")

// SysProxyMode selects how the operating system routes traffic to Shine's proxy.
type SysProxyMode string

const (
	SysProxyManual SysProxyMode = "manual"
	SysProxyPAC    SysProxyMode = "pac"
)

// SysProxySpec defines the desired operating system HTTP/HTTPS or PAC proxy state.
type SysProxySpec struct {
	Enabled bool
	Mode    SysProxyMode
	Host    string
	Port    int
	Bypass  []string
	PACURL  string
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

func checkLoopbackListener(ctx context.Context, host string, port int) error {
	if port < 1 || port > 65535 {
		return errors.New("invalid proxy listener port")
	}
	host = strings.TrimSpace(host)
	if host == "" || strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("proxy listener must use a loopback IP or localhost")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	network := "tcp4"
	if ip.To4() == nil {
		network = "tcp6"
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("connect proxy listener: %w", err)
	}
	conn.Close()
	return nil
}
