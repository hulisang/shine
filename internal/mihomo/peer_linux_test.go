//go:build !android

package mihomo

import (
	"errors"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestVerifyControllerPeerTCP(t *testing.T) {
	for _, tt := range []struct {
		name, listenNetwork, listenAddr, dialNetwork, dialHost string
	}{
		{"IPv4", "tcp4", "127.0.0.1:0", "tcp4", "127.0.0.1"},
		{"IPv6", "tcp6", "[::1]:0", "tcp6", "::1"},
		{"MappedIPv4", "tcp", "[::]:0", "tcp4", "127.0.0.1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := net.Listen(tt.listenNetwork, tt.listenAddr)
			if tt.name != "IPv4" && (errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL)) {
				t.Skipf("IPv6 unavailable: %v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			_, port, err := net.SplitHostPort(ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			conn, err := net.Dial(tt.dialNetwork, net.JoinHostPort(tt.dialHost, port))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()

			// The TCP handshake can finish while the peer is still only in
			// the listen backlog; owning the listener must not authenticate it.
			if err := verifyControllerPeer(conn, os.Getpid()); err == nil || !strings.Contains(err.Error(), "established TCP controller connection") {
				t.Fatalf("before accept: got %v, want unowned connection error", err)
			}
			accepted := make(chan error, 1)
			go func() {
				time.Sleep(10 * time.Millisecond)
				peer, err := ln.Accept()
				if err == nil {
					t.Cleanup(func() { _ = peer.Close() })
				}
				accepted <- err
			}()
			err = verifyControllerPeer(conn, os.Getpid())
			if acceptErr := <-accepted; acceptErr != nil {
				t.Fatal(acceptErr)
			}
			if err != nil {
				t.Fatalf("correct TCP peer: %v", err)
			}

			// The parent can see the same TCP table but does not own this socket.
			if err := verifyControllerPeer(conn, os.Getppid()); err == nil {
				t.Fatal("wrong PID was accepted")
			}
		})
	}
}
