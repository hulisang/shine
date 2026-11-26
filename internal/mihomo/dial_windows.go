//go:build windows

package mihomo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"shine/internal/sys"
)

func dialIPC(ctx context.Context, ipcPath string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, ipcPath)
}

func verifyControllerPeer(conn net.Conn, pid int) error {
	if pid <= 0 || uint64(pid) > math.MaxUint32 {
		return errors.New("invalid controller PID")
	}
	switch conn := conn.(type) {
	case *net.TCPConn:
		return sys.CheckTCPPeerOwner(conn, uint32(pid))
	case interface {
		net.Conn
		Fd() uintptr
	}:
		addr := conn.RemoteAddr()
		if addr == nil || addr.Network() != "pipe" || !strings.HasPrefix(strings.ToLower(addr.String()), `\\.\pipe\`) {
			return errors.New("controller peer must use a local named pipe")
		}
		handle := windows.Handle(conn.Fd())
		var flags, owner uint32
		if err := windows.GetNamedPipeInfo(handle, &flags, nil, nil, nil); err != nil {
			return fmt.Errorf("identify controller pipe endpoint: %w", err)
		}
		if flags&windows.PIPE_SERVER_END != 0 {
			return errors.New("controller pipe connection is not a client endpoint")
		}
		if err := windows.GetNamedPipeServerProcessId(handle, &owner); err != nil {
			return fmt.Errorf("query controller pipe server PID: %w", err)
		}
		if owner != uint32(pid) {
			return fmt.Errorf("controller pipe server PID %d does not match expected PID %d", owner, pid)
		}
		return nil
	default:
		return errors.New("unsupported controller connection")
	}
}
