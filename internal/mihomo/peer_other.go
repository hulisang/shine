//go:build !windows && ((!linux && !darwin) || android || ios)

package mihomo

import (
	"fmt"
	"net"
	"runtime"
)

func verifyControllerPeer(conn net.Conn, _ int) error {
	return fmt.Errorf("cannot verify controller peer over %T on %s; use external controller mode or run the managed sidecar on a supported OS", conn, runtime.GOOS)
}
