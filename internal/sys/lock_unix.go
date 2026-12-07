//go:build unix

package sys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type unixProxyStore struct {
	dir      string
	fileName string
	lockFile *os.File
}

func newUnixProxyStore(dir, fileName string) *unixProxyStore {
	return &unixProxyStore{dir: dir, fileName: fileName}
}

func (s *unixProxyStore) lock() error {
	if s.dir == "" {
		return errors.New("system proxy journal directory is empty")
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, s.fileName+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return err
	}
	s.lockFile = f
	return nil
}

func (s *unixProxyStore) unlock() error {
	if s.lockFile == nil {
		return nil
	}
	f := s.lockFile
	s.lockFile = nil
	err1 := unix.Flock(int(f.Fd()), unix.LOCK_UN)
	err2 := f.Close()
	return errors.Join(err1, err2)
}

func (s *unixProxyStore) journalPath() string {
	return filepath.Join(s.dir, s.fileName)
}

func (s *unixProxyStore) load() ([]byte, error) {
	return os.ReadFile(s.journalPath())
}

func (s *unixProxyStore) save(b []byte) error {
	return writeFileStaged(s.journalPath(), b, 0o600)
}

func (s *unixProxyStore) remove() error {
	if err := os.Remove(s.journalPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// userPrivateSocketPath returns a user-owned 0700 directory socket path for Unix Socket IPC.
func userPrivateSocketPath(preferredDir string) string {
	dir := preferredDir
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("shine-%d", os.Getuid()))
	}
	_ = os.MkdirAll(dir, 0o700)
	_ = os.Chmod(dir, 0o700)
	return filepath.Join(dir, "mihomo.sock")
}
