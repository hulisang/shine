//go:build windows

package sys

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestListenerTableAmbiguousOwners(t *testing.T) {
	for _, state := range []uint32{mibTCPStateListen, 0, 1, 6} {
		buf := make([]byte, 4+2*24)
		binary.LittleEndian.PutUint32(buf, 2)
		for i, pid := range []uint32{100, 101} {
			row := buf[4+i*24 : 4+(i+1)*24]
			binary.LittleEndian.PutUint32(row, state)
			copy(row[4:8], []byte{127, 0, 0, 1})
			binary.BigEndian.PutUint16(row[8:10], 7890)
			binary.LittleEndian.PutUint32(row[20:24], pid)
		}
		if _, err := checkListenerTable(buf, windows.AF_INET, net.ParseIP("127.0.0.1"), 7890, 100, false); err == nil {
			t.Fatalf("state=%d: ambiguous listener accepted", state)
		}
		binary.LittleEndian.PutUint32(buf[4+24+20:], 100)
		found, err := checkListenerTable(buf, windows.AF_INET, net.ParseIP("127.0.0.1"), 7890, 100, false)
		if err != nil || !found {
			t.Fatalf("state=%d: owned listener rejected: found=%v err=%v", state, found, err)
		}
	}

	// Non-listener rows with a connected remote endpoint must be ignored.
	buf := make([]byte, 4+24)
	binary.LittleEndian.PutUint32(buf, 1)
	row := buf[4 : 4+24]
	binary.LittleEndian.PutUint32(row, mibTCPStateListen)
	copy(row[4:8], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(row[8:10], 7890)
	copy(row[12:16], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(row[16:18], 51234)
	binary.LittleEndian.PutUint32(row[20:24], 100)
	if found, err := checkListenerTable(buf, windows.AF_INET, net.ParseIP("127.0.0.1"), 7890, 100, false); err != nil || found {
		t.Fatalf("connected row treated as listener: found=%v err=%v", found, err)
	}
}

func TestWindowsCheckProxyListener(t *testing.T) {
	pid := os.Getpid()
	platform := &windowsPlatform{}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := platform.CheckProxyListener(context.Background(), pid, "127.0.0.1", port); err != nil {
		listener.Close()
		t.Fatalf("own IPv4 listener rejected: %v", err)
	}
	if err := platform.CheckProxyListener(context.Background(), pid, "localhost", port); err != nil {
		listener.Close()
		t.Fatalf("localhost listener rejected: %v", err)
	}
	if err := platform.CheckProxyListener(context.Background(), pid+1, "127.0.0.1", port); err == nil {
		listener.Close()
		t.Fatal("wrong PID accepted on IPv4 listener")
	}
	if err := platform.CheckProxyListener(context.Background(), pid, "::1", port); err == nil {
		listener.Close()
		t.Fatal("IPv6 check passed when only IPv4 loopback is listening")
	}
	if err := platform.CheckProxyListener(context.Background(), pid, "8.8.8.8", port); err == nil {
		listener.Close()
		t.Fatal("non-loopback host accepted")
	}
	listener.Close()
	if err := platform.CheckProxyListener(context.Background(), pid, "127.0.0.1", port); err == nil {
		t.Fatal("closed listener accepted")
	}

	// Dual-stack wildcard listener (e.g. Mihomo with Allow LAN enabled).
	wild, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer wild.Close()
	wildPort := wild.Addr().(*net.TCPAddr).Port
	if err := platform.CheckProxyListener(context.Background(), pid, "127.0.0.1", wildPort); err != nil {
		t.Fatalf("own dual-stack wildcard listener rejected: %v", err)
	}
	if err := platform.CheckProxyListener(context.Background(), pid+1, "127.0.0.1", wildPort); err == nil {
		t.Fatal("wrong PID accepted on dual-stack wildcard listener")
	}

	// IPv6 loopback listener must match owner PID independently of IPv4.
	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		defer ln6.Close()
		port6 := ln6.Addr().(*net.TCPAddr).Port
		if err := platform.CheckProxyListener(context.Background(), pid, "::1", port6); err != nil {
			t.Fatalf("own IPv6 listener rejected: %v", err)
		}
		if err := platform.CheckProxyListener(context.Background(), pid+1, "::1", port6); err == nil {
			t.Fatal("wrong PID accepted on IPv6 listener")
		}
	}
}

func TestWindowsRegistryRawValues(t *testing.T) {
	path := fmt.Sprintf(`Software\Shine-Test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	k.Close()
	defer registry.DeleteKey(registry.CURRENT_USER, path)
	b := windowsProxyBackend{registry.CURRENT_USER, path}
	values := []proxyValue{{true, registry.BINARY, []byte{0, 255, 1}}, {true, registry.SZ, []byte{}}, {}}
	for _, want := range values {
		if err = b.write("ProxyServer", want); err != nil {
			t.Fatal(err)
		}
		got, err := b.read("ProxyServer")
		if err != nil || !sameValue(got, want) {
			t.Fatalf("got %#v, want %#v: %v", got, want, err)
		}
	}
}

func TestWindowsSnapshotLock(t *testing.T) {
	dir := t.TempDir()
	a := &windowsProxyStore{dir: dir}
	b := &windowsProxyStore{dir: dir}
	if err := a.lock(); err != nil {
		t.Fatal(err)
	}
	if err := b.lock(); err == nil {
		b.unlock()
		t.Fatal("second lock succeeded")
	}
	if err := a.unlock(); err != nil {
		t.Fatal(err)
	}
	if err := b.lock(); err != nil {
		t.Fatal(err)
	}
	b.unlock()
}
