//go:build !windows

package mihomo

import (
	"context"
	"net"
)

func dialIPC(ctx context.Context, ipcPath string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", ipcPath)
}
