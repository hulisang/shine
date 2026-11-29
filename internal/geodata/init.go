package geodata

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// InitFiles seeds Mihomo's work directory with missing files from the release bundle.
func InitFiles(workDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return initFiles(filepath.Join(filepath.Dir(exe), BundleDir), workDir)
}

func initFiles(bundleDir, workDir string) error {
	var errs []error
	for _, asset := range assets {
		src := filepath.Join(bundleDir, asset.name)
		dst := filepath.Join(workDir, asset.name)
		if err := copyMissing(src, dst); err != nil {
			errs = append(errs, fmt.Errorf("copy %s: %w", asset.name, err))
		}
	}
	return errors.Join(errs...)
}

func copyMissing(src, dst string) error {
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	info, err := os.Stat(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("bundled resource is not a regular file")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.CreateTemp(filepath.Dir(dst), ".geodata-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := publishMissing(out.Name(), dst); !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
