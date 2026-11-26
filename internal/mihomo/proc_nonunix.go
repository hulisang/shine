//go:build !windows && !unix

package mihomo

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

func configureSidecarProcess(_ *exec.Cmd) {}

func requestSidecarStop(_ *os.Process) error {
	return fmt.Errorf("SIGTERM is unavailable on %s", runtime.GOOS)
}
