//go:build windows

package mihomo

import (
	"context"
	"net"

	"github.com/Microsoft/go-winio"
)

func dialIPC(ctx context.Context, ipcPath string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, ipcPath)
}
