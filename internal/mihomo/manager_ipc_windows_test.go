package mihomo

import (
	"net"
	"testing"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func fixtureIPCPath(t *testing.T) string {
	t.Helper()
	id, err := windows.GenerateGUID()
	if err != nil {
		t.Fatal(err)
	}
	return `\\.\pipe\shine-manager-test-` + id.String()
}

func listenFixtureIPC(path string) (net.Listener, error) {
	return winio.ListenPipe(path, &winio.PipeConfig{MessageMode: true})
}
