//go:build !windows

package mihomo

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func fixtureIPCPath(t *testing.T) string {
	t.Helper()
	// Keep the path short enough for a Unix-domain socket.
	dir, err := os.MkdirTemp("/tmp", "shine-manager-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return filepath.Join(dir, "controller.sock")
}

func listenFixtureIPC(path string) (net.Listener, error) {
	return net.Listen("unix", path)
}
