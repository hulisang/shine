//go:build windows

package mihomo

import (
	"os"
	"os/exec"
	"syscall"
)

func configureSidecarProcess(cmd *exec.Cmd) {
	// Hide the console window when spawning mihomo.exe on Windows.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

func requestSidecarStop(*os.Process) error {
	// A CREATE_NO_WINDOW child has no console to receive Ctrl+C, and Mihomo
	// exposes no stop API. Report this explicitly instead of calling Kill graceful.
	return errGracefulStopUnsupported
}
