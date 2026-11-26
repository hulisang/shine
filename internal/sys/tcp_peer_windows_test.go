//go:build windows

package sys

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsTCPPeerTableMatchesOnlyEstablishedReverseTuple(t *testing.T) {
	const pid uint32 = 100
	server := tcpEndpoint{addr: netip.MustParseAddr("127.0.0.1"), port: 9090}
	client := tcpEndpoint{addr: netip.MustParseAddr("127.0.0.2"), port: 49152}
	otherClient := tcpEndpoint{addr: client.addr, port: client.port + 1}
	otherServer := tcpEndpoint{addr: netip.MustParseAddr("127.0.0.3"), port: server.port}
	buf := make([]byte, 4+5*24)
	binary.LittleEndian.PutUint32(buf, 4)
	putRow := func(i int, local, remote tcpEndpoint, state, owner uint32) {
		row := buf[4+i*24 : 4+(i+1)*24]
		binary.LittleEndian.PutUint32(row, state)
		copy(row[4:8], local.addr.AsSlice())
		binary.BigEndian.PutUint16(row[8:], local.port)
		copy(row[12:16], remote.addr.AsSlice())
		binary.BigEndian.PutUint16(row[16:], remote.port)
		binary.LittleEndian.PutUint32(row[20:], owner)
	}
	putRow(0, client, server, 5, pid)      // Client side of the exact connection.
	putRow(1, server, otherClient, 5, pid) // Wrong peer port.
	putRow(2, otherServer, client, 5, pid) // Wrong local IP.
	putRow(3, server, client, 11, pid)     // TIME_WAIT for the exact connection.
	if found, err := checkTCPPeerTable(buf, windows.AF_INET, server, client, pid); found || err != nil {
		t.Fatalf("unrelated rows matched: found=%v, err=%v", found, err)
	}

	binary.LittleEndian.PutUint32(buf, 5)
	putRow(4, server, client, 5, pid+1)
	if found, err := checkTCPPeerTable(buf, windows.AF_INET, server, client, pid); found || err == nil {
		t.Fatalf("wrong server PID accepted: found=%v, err=%v", found, err)
	}
	putRow(4, server, client, 5, pid)
	if found, err := checkTCPPeerTable(buf, windows.AF_INET, server, client, pid); !found || err != nil {
		t.Fatalf("correct server PID rejected: found=%v, err=%v", found, err)
	}
}
