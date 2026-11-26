//go:build unix

package mihomo

import (
	"os"
	"os/exec"
	"syscall"
)

func configureSidecarProcess(_ *exec.Cmd) {}

func requestSidecarStop(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}
