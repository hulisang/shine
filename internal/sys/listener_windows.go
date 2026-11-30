//go:build windows

package sys

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	tcpTableOwnerPIDListener = 3
	mibTCPStateListen        = 2
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func (*windowsPlatform) CheckProxyListener(ctx context.Context, pid int, host string, port int) error {
	if pid <= 0 || port < 1 || port > 65535 {
		return errors.New("invalid proxy listener PID or port")
	}
	host = strings.TrimSpace(host)
	if host == "" || strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("proxy listener must use a loopback IP or localhost")
	}
	if err := listenerOwned(ip, port, pid); err != nil {
		return err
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
	return listenerOwned(ip, port, pid)
}

// CheckTCPListenerOwner verifies that the given IP:port is actively listened on by pid (and no other PID).
func CheckTCPListenerOwner(host string, port, pid int) error {
	if pid <= 0 || port < 1 || port > 65535 {
		return errors.New("invalid listener PID or port")
	}
	host = strings.TrimSpace(host)
	if host == "" || host == "0.0.0.0" || strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	} else if host == "::" {
		host = "::1"
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("invalid listener host %q", host)
	}
	return listenerOwned(ip, port, pid)
}

func listenerOwned(ip net.IP, port, pid int) error {
	if ip.To4() == nil {
		buf, err := queryListenerTable(windows.AF_INET6)
		if err != nil {
			return err
		}
		found, err := checkListenerTable(buf, windows.AF_INET6, ip, port, pid, false)
		if err != nil {
			return err
		}
		if !found {
			return errors.New("proxy listener is not owned by the expected process")
		}
		return nil
	}

	buf, err := queryListenerTable(windows.AF_INET)
	if err != nil {
		return err
	}
	found, err := checkListenerTable(buf, windows.AF_INET, ip, port, pid, false)
	if err != nil {
		return err
	}
	if found {
		return nil
	}
	// On Windows, a Go dual-stack wildcard socket (e.g. ":7890" with Allow LAN)
	// accepts IPv4 loopback traffic while appearing only in the AF_INET6 listener table.
	buf6, err := queryListenerTable(windows.AF_INET6)
	if err != nil {
		return err
	}
	found6, err := checkListenerTable(buf6, windows.AF_INET6, nil, port, pid, true)
	if err != nil {
		return err
	}
	if !found6 {
		return errors.New("proxy listener is not owned by the expected process")
	}
	return nil
}

func queryListenerTable(family uintptr) ([]byte, error) {
	var size uint32
	r, _, _ := getExtendedTCPTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, family, tcpTableOwnerPIDListener, 0)
	if r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
		return nil, fmt.Errorf("query TCP listener table size: %w", windows.Errno(r))
	}
	for range 4 {
		if size < 4 || size > 32<<20 {
			return nil, errors.New("invalid TCP listener table size")
		}
		buf := make([]byte, size)
		r, _, _ = getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, family, tcpTableOwnerPIDListener, 0)
		if r == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if r != 0 {
			return nil, fmt.Errorf("query TCP listener table: %w", windows.Errno(r))
		}
		return buf, nil
	}
	return nil, errors.New("TCP listener table changed repeatedly")
}

func checkListenerTable(buf []byte, family uintptr, ip net.IP, port, pid int, unspecifiedOnly bool) (bool, error) {
	rowSize := 24
	if family == windows.AF_INET6 {
		rowSize = 56
	}
	if len(buf) < 4 {
		return false, errors.New("invalid TCP listener table")
	}
	count := int(binary.LittleEndian.Uint32(buf))
	if count > (len(buf)-4)/rowSize {
		return false, errors.New("invalid TCP listener table")
	}
	found := false
	for i := range count {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		var addr, remoteAddr net.IP
		var owner uint32
		var p, remotePort int
		if family == windows.AF_INET {
			addr = net.IP(row[4:8])
			p = int(binary.BigEndian.Uint16(row[8:10]))
			remoteAddr = net.IP(row[12:16])
			remotePort = int(binary.BigEndian.Uint16(row[16:18]))
			owner = binary.LittleEndian.Uint32(row[20:24])
		} else {
			addr = net.IP(row[:16])
			p = int(binary.BigEndian.Uint16(row[20:22]))
			remoteAddr = net.IP(row[24:40])
			remotePort = int(binary.BigEndian.Uint16(row[44:46]))
			owner = binary.LittleEndian.Uint32(row[52:56])
		}
		// TCP_TABLE_OWNER_PID_LISTENER returns only listener rows; newer Windows builds
		// (e.g. 26300) may populate dwState with values other than 2 or 0, so guard on
		// an unspecified remote endpoint instead of dwState.
		if !remoteAddr.IsUnspecified() || remotePort != 0 {
			continue
		}
		if p != port {
			continue
		}
		addrMatch := addr.IsUnspecified() || (!unspecifiedOnly && ip != nil && addr.Equal(ip))
		if !addrMatch {
			continue
		}
		if int(owner) != pid {
			return false, errors.New("proxy listener has an ambiguous or unexpected owner")
		}
		found = true
	}
	return found, nil
}
