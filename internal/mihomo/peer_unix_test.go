//go:build (linux && !android) || (darwin && !ios)

package mihomo

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestVerifyControllerPeerUnix(t *testing.T) {
	// Unix-domain addresses have a short path limit, especially on macOS.
	dir, err := os.MkdirTemp("/tmp", "shine-peer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "controller.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if err := verifyControllerPeer(conn, os.Getpid()); err != nil {
		t.Fatalf("correct Unix peer: %v", err)
	}
	want := "does not match expected PID " + strconv.Itoa(os.Getpid()+1)
	if err := verifyControllerPeer(conn, os.Getpid()+1); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("wrong Unix peer: got %v, want %q", err, want)
	}
}

func TestVerifyControllerPeerUnsupportedTransport(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	if err := verifyControllerPeer(conn, os.Getpid()); err == nil || !strings.Contains(err.Error(), "Unix-domain") {
		t.Fatalf("unsupported transport: got %v, want error suggesting Unix-domain sockets", err)
	}
}
