//go:build windows

package sys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type windowsProxyBackend struct {
	root registry.Key
	path string
}

func (b windowsProxyBackend) read(name string) (proxyValue, error) {
	k, err := registry.OpenKey(b.root, b.path, registry.QUERY_VALUE)
	if err != nil {
		return proxyValue{}, err
	}
	defer k.Close()
	n, typ, err := k.GetValue(name, nil)
	if errors.Is(err, registry.ErrNotExist) {
		return proxyValue{}, nil
	}
	if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
		return proxyValue{}, err
	}
	for {
		buf := make([]byte, n)
		n, typ, err = k.GetValue(name, buf)
		if errors.Is(err, windows.ERROR_MORE_DATA) || (err == nil && n > len(buf)) {
			continue
		}
		if err != nil {
			return proxyValue{}, err
		}
		return proxyValue{Exists: true, Type: typ, Data: buf[:n]}, nil
	}
}

var regSetValueEx = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegSetValueExW")

func (b windowsProxyBackend) write(name string, v proxyValue) error {
	k, err := registry.OpenKey(b.root, b.path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !v.Exists {
		err = k.DeleteValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var p *byte
	if len(v.Data) > 0 {
		p = &v.Data[0]
	}
	r, _, _ := regSetValueEx.Call(uintptr(k), uintptr(unsafe.Pointer(n)), 0, uintptr(v.Type), uintptr(unsafe.Pointer(p)), uintptr(len(v.Data)))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func (windowsProxyBackend) refresh() error {
	var errs []error
	for _, opt := range []uintptr{internetOptionSettingsChanged, internetOptionRefresh} {
		r, _, err := procInternetSetOptW.Call(0, opt, 0, 0)
		if r == 0 {
			errs = append(errs, fmt.Errorf("InternetSetOption %d: %w", opt, err))
		}
	}
	return errors.Join(errs...)
}

type windowsProxyStore struct {
	dir      string
	lockFile *os.File
}

func defaultSysProxyDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Shine", "sysproxy")
}

func newWindowsProxyController() *proxyController {
	return &proxyController{
		backend: windowsProxyBackend{registry.CURRENT_USER, internetSettingsKey},
		store:   &windowsProxyStore{dir: defaultSysProxyDir()},
	}
}

func (s *windowsProxyStore) lock() error {
	if !filepath.IsAbs(s.dir) {
		return errors.New("cannot locate user configuration directory")
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	var o windows.Overlapped
	if err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &o); err != nil {
		f.Close()
		return fmt.Errorf("system proxy is owned by another process: %w", err)
	}
	s.lockFile = f
	return nil
}

func (s *windowsProxyStore) unlock() error {
	if s.lockFile == nil {
		return nil
	}
	var o windows.Overlapped
	err := windows.UnlockFileEx(windows.Handle(s.lockFile.Fd()), 0, 1, 0, &o)
	err = errors.Join(err, s.lockFile.Close())
	s.lockFile = nil
	return err
}

func (s *windowsProxyStore) journalPath() string {
	return filepath.Join(s.dir, "journal.json")
}

func (s *windowsProxyStore) load() ([]byte, error) {
	return os.ReadFile(s.journalPath())
}

func (s *windowsProxyStore) save(b []byte) error {
	f, err := os.CreateTemp(s.dir, "journal-*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, s.journalPath())
}

func (s *windowsProxyStore) remove() error {
	err := os.Remove(s.journalPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
