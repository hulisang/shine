//go:build !windows

package mihomo

import (
	"context"
	"os"
)

func isCurrentProcessElevated() bool {
	return os.Geteuid() == 0
}

func startElevatedSidecarProcess(_ context.Context, _, _, _ string, _ Endpoint) (sidecarProcess, error) {
	return nil, ErrElevationUnsupported
}

func guardedControllerClient(ep Endpoint, _ int) *Client { return NewClient(ep) }

func RunSidecarGuard([]string) (bool, error) { return false, nil }
