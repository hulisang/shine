//go:build !windows

package mihomo

import "os"

func isCurrentProcessElevated() bool {
	return os.Geteuid() == 0
}

func startElevatedSidecarProcess(_, _, _ string) (sidecarProcess, error) {
	return nil, ErrElevationUnsupported
}
