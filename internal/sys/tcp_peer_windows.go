//go:build windows

package sys

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"golang.org/x/sys/windows"
)

// CheckTCPPeerOwner checks the server-side row of a connected loopback socket.
func CheckTCPPeerOwner(conn *net.TCPConn, pid uint32) error {
	if conn == nil || pid == 0 {
		return errors.New("invalid controller socket or PID")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("get controller socket: %w", err)
	}
	var checkErr error
	if err := raw.Control(func(fd uintptr) {
		checkErr = checkTCPPeerSocket(windows.Handle(fd), pid)
	}); err != nil {
		return fmt.Errorf("access controller socket: %w", err)
	}
	return checkErr
}

func checkTCPPeerSocket(handle windows.Handle, pid uint32) error {
	local, err := windows.Getsockname(handle)
	if err != nil {
		return fmt.Errorf("get controller socket local endpoint: %w", err)
	}
	remote, err := windows.Getpeername(handle)
	if err != nil {
		return fmt.Errorf("get controller socket peer endpoint: %w", err)
	}
	client, server := tcpSocketEndpoint(local), tcpSocketEndpoint(remote)
	if !client.addr.IsLoopback() || !server.addr.IsLoopback() || client.addr.Is4() != server.addr.Is4() {
		return errors.New("controller TCP connection must use local loopback endpoints")
	}

	// A dual-stack socket carrying IPv4 can be represented by a mapped IPv6
	// row. Check both tables for IPv4 and reject any conflicting exact match.
	families := []uintptr{windows.AF_INET6}
	if server.addr.Is4() {
		families = append(families, windows.AF_INET)
	}
	found := false
	for _, family := range families {
		buf, err := queryTCPTable(family, tcpTableOwnerPIDConnections)
		if err != nil {
			return err
		}
		match, err := checkTCPPeerTable(buf, family, server, client, pid)
		if err != nil {
			return err
		}
		found = found || match
	}
	if !found {
		return errors.New("controller TCP peer has no established server-side connection in the TCP table")
	}
	return nil
}

type tcpEndpoint struct {
	addr  netip.Addr
	port  uint16
	scope uint32
}

func tcpSocketEndpoint(addr windows.Sockaddr) tcpEndpoint {
	switch addr := addr.(type) {
	case *windows.SockaddrInet4:
		return tcpEndpoint{addr: netip.AddrFrom4(addr.Addr), port: uint16(addr.Port)}
	case *windows.SockaddrInet6:
		return tcp6Endpoint(addr.Addr, uint16(addr.Port), addr.ZoneId)
	default:
		return tcpEndpoint{}
	}
}

func tcp6Endpoint(addr [16]byte, port uint16, scope uint32) tcpEndpoint {
	ip := netip.AddrFrom16(addr).Unmap()
	if ip.Is4() {
		scope = 0
	}
	return tcpEndpoint{addr: ip, port: port, scope: scope}
}

func checkTCPPeerTable(buf []byte, family uintptr, server, client tcpEndpoint, pid uint32) (bool, error) {
	const mibTCPStateEstablished = 5
	rowSize, stateOffset := 24, 0
	if family == windows.AF_INET6 {
		rowSize, stateOffset = 56, 48
	}
	if len(buf) < 4 || binary.LittleEndian.Uint32(buf) > uint32((len(buf)-4)/rowSize) {
		return false, errors.New("invalid TCP connection table")
	}

	found := false
	count := int(binary.LittleEndian.Uint32(buf))
	for i := 0; i < count; i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		if binary.LittleEndian.Uint32(row[stateOffset:]) != mibTCPStateEstablished {
			continue
		}
		var local, remote tcpEndpoint
		if family == windows.AF_INET6 {
			local = tcp6Endpoint([16]byte(row[:16]), binary.BigEndian.Uint16(row[20:]), binary.BigEndian.Uint32(row[16:]))
			remote = tcp6Endpoint([16]byte(row[24:40]), binary.BigEndian.Uint16(row[44:]), binary.BigEndian.Uint32(row[40:]))
		} else {
			local = tcpEndpoint{addr: netip.AddrFrom4([4]byte(row[4:8])), port: binary.BigEndian.Uint16(row[8:])}
			remote = tcpEndpoint{addr: netip.AddrFrom4([4]byte(row[12:16])), port: binary.BigEndian.Uint16(row[16:])}
		}
		if local != server || remote != client {
			continue
		}
		if owner := binary.LittleEndian.Uint32(row[rowSize-4:]); owner != pid {
			return false, fmt.Errorf("controller TCP peer PID %d does not match expected PID %d", owner, pid)
		}
		found = true
	}
	return found, nil
}
