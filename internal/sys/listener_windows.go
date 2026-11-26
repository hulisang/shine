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
	tcpTableOwnerPIDListener    = 3
	tcpTableOwnerPIDConnections = 4
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func listenerOwned(ip net.IP, port, pid int) error {
	family := uintptr(windows.AF_INET)
	if ip.To4() == nil {
		family = windows.AF_INET6
	}
	buf, err := queryTCPTable(family, tcpTableOwnerPIDListener)
	if err != nil {
		return err
	}
	return checkListenerTable(buf, family, ip, port, pid)
}

func queryTCPTable(family, class uintptr) ([]byte, error) {
	var size uint32
	r, _, _ := getExtendedTCPTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
	if r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
		return nil, fmt.Errorf("query TCP table size: %w", windows.Errno(r))
	}
	for attempts := 0; attempts < 4; attempts++ {
		if size < 4 || size > 32<<20 {
			return nil, errors.New("invalid TCP table size")
		}
		buf := make([]byte, size)
		r, _, _ = getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		if r == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if r != 0 {
			return nil, fmt.Errorf("query TCP table: %w", windows.Errno(r))
		}
		return buf, nil
	}
	return nil, errors.New("TCP table changed repeatedly")
}

func checkListenerTable(buf []byte, family uintptr, ip net.IP, port, pid int) error {
	rowSize := 24
	if family == windows.AF_INET6 {
		rowSize = 56
	}
	if len(buf) < 4 {
		return errors.New("invalid TCP table")
	}
	count := int(binary.LittleEndian.Uint32(buf))
	if count > (len(buf)-4)/rowSize {
		return errors.New("invalid TCP table")
	}
	found := false
	for i := 0; i < count; i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		var addr net.IP
		var state, owner uint32
		var p int
		if family == windows.AF_INET {
			state = binary.LittleEndian.Uint32(row)
			addr = net.IP(row[4:8])
			p = int(binary.BigEndian.Uint16(row[8:10]))
			owner = binary.LittleEndian.Uint32(row[20:24])
		} else {
			addr = net.IP(row[:16])
			p = int(binary.BigEndian.Uint16(row[20:22]))
			state = binary.LittleEndian.Uint32(row[48:52])
			owner = binary.LittleEndian.Uint32(row[52:56])
		}
		if state == 2 && p == port && (addr.Equal(ip) || addr.IsUnspecified()) {
			if int(owner) != pid {
				return errors.New("proxy listener has an ambiguous or unexpected owner")
			}
			found = true
		}
	}
	if found {
		return nil
	}
	return errors.New("proxy listener is not owned by the expected process")
}
func (*windowsPlatform) CheckProxyListener(ctx context.Context, pid int, host string, port int) error {
	if pid <= 0 || port < 1 || port > 65535 {
		return errors.New("invalid proxy listener PID or port")
	}
	host = strings.TrimSpace(host)
	if strings.EqualFold(host, "localhost") {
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
