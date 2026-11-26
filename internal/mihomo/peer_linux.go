//go:build !android

package mihomo

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func verifyControllerPeer(conn net.Conn, pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid expected controller PID %d", pid)
	}
	switch c := conn.(type) {
	case *net.UnixConn:
		return verifyUnixControllerPeer(c, pid)
	case *net.TCPConn:
		return verifyTCPControllerPeer(c, pid)
	default:
		return fmt.Errorf("cannot verify controller peer over %T on Linux; use a Unix-domain socket or loopback TCP", conn)
	}
}

func verifyUnixControllerPeer(conn *net.UnixConn, pid int) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("get Unix controller socket: %w", err)
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return fmt.Errorf("access Unix controller socket: %w", err)
	}
	if credErr != nil {
		return fmt.Errorf("read Unix controller peer PID (SO_PEERCRED): %w", credErr)
	}
	if int(cred.Pid) != pid {
		return fmt.Errorf("Unix controller peer PID %d does not match expected PID %d", cred.Pid, pid)
	}
	return nil
}

func verifyTCPControllerPeer(conn *net.TCPConn, pid int) error {
	local, remote := conn.LocalAddr().(*net.TCPAddr).AddrPort(), conn.RemoteAddr().(*net.TCPAddr).AddrPort()
	local = netip.AddrPortFrom(local.Addr().Unmap(), local.Port())
	remote = netip.AddrPortFrom(remote.Addr().Unmap(), remote.Port())
	if !local.Addr().IsLoopback() || !remote.Addr().IsLoopback() || local.Addr().Is4() != remote.Addr().Is4() {
		return errors.New("cannot verify a non-loopback TCP controller; use a Unix-domain socket or loopback TCP")
	}

	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("get TCP controller socket: %w", err)
	}
	var st unix.Stat_t
	var statErr error
	if err := raw.Control(func(fd uintptr) {
		statErr = unix.Fstat(int(fd), &st)
	}); err != nil {
		return fmt.Errorf("access TCP controller socket: %w", err)
	}
	if statErr != nil {
		return fmt.Errorf("read TCP controller socket inode: %w", statErr)
	}
	clientInode := strconv.FormatUint(st.Ino, 10)

	self, err := os.Readlink("/proc/self")
	if err != nil {
		return fmt.Errorf("read /proc/self for TCP controller verification (use a Unix-domain socket): %w", err)
	}
	if self != strconv.Itoa(os.Getpid()) {
		return errors.New("/proc does not use the current PID namespace; use a Unix-domain controller socket")
	}
	// Hold the proc directory so the table and descriptor lookups cannot use
	// different processes if the numeric PID is recycled during verification.
	proc, err := os.OpenRoot("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return fmt.Errorf("open procfs for TCP controller PID %d (use a Unix-domain socket): %w", pid, err)
	}
	defer proc.Close()

	// connect can complete before accept gives the peer socket an inode and fd.
	// Wait briefly on this same connection without writing any controller data.
	deadline := time.Now().Add(75 * time.Millisecond)
	for {
		owned, err := ownsTCPControllerPeer(proc, local, remote, clientInode)
		if err != nil {
			return fmt.Errorf("verify TCP controller PID %d via procfs (use a Unix-domain socket): %w", pid, err)
		}
		if owned {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("could not verify an established TCP controller connection owned by PID %d; check the controller address or use a Unix-domain socket", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func ownsTCPControllerPeer(proc *os.Root, local, remote netip.AddrPort, clientInode string) (bool, error) {
	// An IPv4 connection can have an AF_INET6 peer via a dual-stack listener.
	// The client's own inode must also be present to rule out a matching tuple
	// in another network namespace.
	var clientFound bool
	var peerInode string
	for _, v6 := range []bool{false, true} {
		if !v6 && local.Addr().Is6() {
			continue
		}
		name := "net/tcp"
		if v6 {
			name = "net/tcp6"
		}
		f, err := proc.Open(name)
		if err != nil {
			if v6 && local.Addr().Is4() && errors.Is(err, os.ErrNotExist) {
				continue // IPv6 may be disabled in the kernel.
			}
			return false, err
		}
		clientAddr := procTCPEndpoint(local, v6)
		peerAddr := procTCPEndpoint(remote, v6)
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			// The kernel emits TCP_ESTABLISHED as 01 and inode in column 10.
			fields := strings.Fields(scan.Text())
			if len(fields) < 10 || fields[3] != "01" || fields[9] == "0" {
				continue
			}
			switch {
			case fields[1] == clientAddr && fields[2] == peerAddr && fields[9] == clientInode:
				clientFound = true
			case fields[1] == peerAddr && fields[2] == clientAddr:
				if peerInode != "" && peerInode != fields[9] {
					f.Close()
					return false, errors.New("multiple sockets match the connected peer tuple")
				}
				peerInode = fields[9]
			}
		}
		f.Close()
		if err := scan.Err(); err != nil {
			return false, err
		}
	}
	if !clientFound || peerInode == "" {
		return false, nil
	}

	fds, err := proc.Open("fd")
	if err != nil {
		return false, err
	}
	defer fds.Close()
	names, err := fds.Readdirnames(-1)
	if err != nil {
		return false, err
	}
	want := "socket:[" + peerInode + "]"
	for _, name := range names {
		target, err := proc.Readlink("fd/" + name)
		if errors.Is(err, os.ErrNotExist) {
			continue // The process may have closed an unrelated fd meanwhile.
		}
		if err != nil {
			return false, err
		}
		if target == want {
			return true, nil
		}
	}
	return false, nil
}

func procTCPEndpoint(addr netip.AddrPort, v6 bool) string {
	// procfs prints each 32-bit word in native byte order.
	if v6 {
		ip := addr.Addr().As16()
		return fmt.Sprintf("%08X%08X%08X%08X:%04X", binary.NativeEndian.Uint32(ip[:4]), binary.NativeEndian.Uint32(ip[4:8]), binary.NativeEndian.Uint32(ip[8:12]), binary.NativeEndian.Uint32(ip[12:]), addr.Port())
	}
	ip := addr.Addr().As4()
	return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32(ip[:]), addr.Port())
}
