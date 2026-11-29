//go:build !windows

package geodata

import "os"

func publishMissing(src, dst string) error {
	return os.Link(src, dst)
}
