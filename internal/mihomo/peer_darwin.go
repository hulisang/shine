//go:build !ios

package mihomo

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

func verifyControllerPeer(conn net.Conn, pid int) error {
	c, ok := conn.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("cannot verify controller peer over %T on macOS; configure a Unix-domain controller socket", conn)
	}
	if pid <= 0 {
		return fmt.Errorf("invalid expected controller PID %d", pid)
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return fmt.Errorf("get Unix controller socket: %w", err)
	}
	var peerPID int
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		peerPID, credErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return fmt.Errorf("access Unix controller socket: %w", err)
	}
	if credErr != nil {
		return fmt.Errorf("read Unix controller peer PID (LOCAL_PEERPID): %w", credErr)
	}
	if peerPID != pid {
		return fmt.Errorf("Unix controller peer PID %d does not match expected PID %d", peerPID, pid)
	}
	return nil
}
