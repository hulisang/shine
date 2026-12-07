package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// cmdRunner abstracts external OS CLI invocations (networksetup, gsettings, kwriteconfig, etc.)
// so every platform integration is thoroughly unit-tested without touching the host OS.
type cmdRunner interface {
	run(ctx context.Context, name string, args ...string) (string, error)
}

type execCmdRunner struct{}

func (execCmdRunner) run(ctx context.Context, name string, args ...string) (string, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := string(bytes.TrimSpace(stderr.Bytes()))
		if msg == "" {
			msg = string(bytes.TrimSpace(stdout.Bytes()))
		}
		if msg != "" {
			return stdout.String(), fmt.Errorf("%s %v: %w (%s)", name, args, err, msg)
		}
		return stdout.String(), fmt.Errorf("%s %v: %w", name, args, err)
	}
	return stdout.String(), nil
}

func writeFileStaged(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmpPath, path); err2 != nil {
			return err2
		}
	}
	cleanup = false
	return nil
}

// memProxyStore is an in-memory proxyStore for cross-platform unit tests.
type memProxyStore struct {
	data []byte
}

func (m *memProxyStore) lock() error   { return nil }
func (m *memProxyStore) unlock() error { return nil }
func (m *memProxyStore) load() ([]byte, error) {
	if m.data == nil {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), m.data...), nil
}
func (m *memProxyStore) save(b []byte) error {
	m.data = append([]byte(nil), b...)
	return nil
}
func (m *memProxyStore) remove() error {
	m.data = nil
	return nil
}

// fileProxyStore is a plain filesystem store used when unix flock is unavailable or in temp-dir tests.
type fileProxyStore struct {
	path string
}

func (f *fileProxyStore) lock() error   { return nil }
func (f *fileProxyStore) unlock() error { return nil }
func (f *fileProxyStore) load() ([]byte, error) {
	b, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	return b, err
}
func (f *fileProxyStore) save(b []byte) error {
	return writeFileStaged(f.path, b, 0o600)
}
func (f *fileProxyStore) remove() error {
	if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
