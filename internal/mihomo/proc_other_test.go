//go:build (linux && !android) || (darwin && !ios)

package mihomo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestRequestSidecarStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSidecarSignalHelper$")
	cmd.Env = append(os.Environ(), "SHINE_TEST_SIDECAR_SIGNAL=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	sent := true
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		t.Errorf("signal helper readiness: %q, %v", line, err)
		sent = false
	} else if err := requestSidecarStop(cmd.Process); err != nil {
		t.Errorf("request sidecar stop: %v", err)
		sent = false
	}
	if !sent {
		cancel()
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 37 {
		t.Fatalf("wait for SIGTERM handler: %v, want exit status 37", err)
	}
}

func TestSidecarSignalHelper(t *testing.T) {
	if os.Getenv("SHINE_TEST_SIDECAR_SIGNAL") != "1" {
		return
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM)
	fmt.Println("ready")
	<-ch
	os.Exit(37)
}
