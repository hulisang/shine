//go:build windows

package mihomo

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func TestWindowsVerifyControllerTCPPeer(t *testing.T) {
	for _, tt := range []struct {
		name, network, listenHost, dialHost string
	}{
		{"IPv4", "tcp4", "127.0.0.1", "127.0.0.1"},
		{"IPv4OnDualStack", "tcp", "::", "127.0.0.1"},
		{"IPv6", "tcp6", "::1", "::1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listener, err := net.Listen(tt.network, net.JoinHostPort(tt.listenHost, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			addr := net.JoinHostPort(tt.dialHost, fmt.Sprint(listener.Addr().(*net.TCPAddr).Port))
			conn, err := net.DialTimeout(tt.network, addr, 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()

			// A controller need not have called Accept by the time its client dials.
			checkWindowsControllerPeerPIDs(t, conn)
		})
	}
}

func TestWindowsVerifyControllerPipePeer(t *testing.T) {
	id, err := windows.GenerateGUID()
	if err != nil {
		t.Fatal(err)
	}
	path := `\\.\pipe\shine-controller-test-` + id.String()
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{MessageMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	accepted := make(chan result)
	go func() {
		conn, err := listener.Accept()
		select {
		case accepted <- result{conn, err}:
		case <-ctx.Done():
			if conn != nil {
				conn.Close()
			}
		}
	}()
	conn, err := dialIPC(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case result := <-accepted:
		if result.err != nil {
			t.Fatal(result.err)
		}
		defer result.conn.Close()
		if err := verifyControllerPeer(result.conn, os.Getpid()); err == nil {
			t.Fatal("server-side pipe endpoint accepted")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkWindowsControllerPeerPIDs(t, conn)
}

func checkWindowsControllerPeerPIDs(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := verifyControllerPeer(conn, os.Getpid()); err != nil {
		t.Fatalf("current process rejected: %v", err)
	}
	if err := verifyControllerPeer(conn, os.Getpid()+1); err == nil {
		t.Fatal("mismatched PID accepted")
	}
}
