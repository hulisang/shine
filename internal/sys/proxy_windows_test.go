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
	buf := make([]byte, 4+2*24)
	binary.LittleEndian.PutUint32(buf, 2)
	for i, pid := range []uint32{100, 101} {
		row := buf[4+i*24 : 4+(i+1)*24]
		binary.LittleEndian.PutUint32(row, 2)
		copy(row[4:8], []byte{127, 0, 0, 1})
		binary.BigEndian.PutUint16(row[8:10], 7890)
		binary.LittleEndian.PutUint32(row[20:24], pid)
	}
	if err := checkListenerTable(buf, windows.AF_INET, net.ParseIP("127.0.0.1"), 7890, 100); err == nil {
		t.Fatal("ambiguous listener accepted")
	}
	binary.LittleEndian.PutUint32(buf[4+24+20:], 100)
	if err := checkListenerTable(buf, windows.AF_INET, net.ParseIP("127.0.0.1"), 7890, 100); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsCheckProxyListener(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	platform := &windowsPlatform{}
	if err := platform.CheckProxyListener(context.Background(), os.Getpid(), "127.0.0.1", port); err != nil {
		t.Fatalf("own listener rejected: %v", err)
	}
	if err := platform.CheckProxyListener(context.Background(), os.Getpid()+1, "127.0.0.1", port); err == nil {
		t.Fatal("wrong PID accepted")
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
func TestWindowsJournalLock(t *testing.T) {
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
