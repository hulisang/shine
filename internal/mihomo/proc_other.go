//go:build !windows

package mihomo

import "os/exec"

func configureSidecarProcess(_ *exec.Cmd) {}
