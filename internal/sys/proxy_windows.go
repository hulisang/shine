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
	k, e := registry.OpenKey(b.root, b.path, registry.QUERY_VALUE)
	if e != nil {
		return proxyValue{}, e
	}
	defer k.Close()
	n, t, e := k.GetValue(name, nil)
	if errors.Is(e, registry.ErrNotExist) {
		return proxyValue{}, nil
	}
	if e != nil && !errors.Is(e, windows.ERROR_MORE_DATA) {
		return proxyValue{}, e
	}
	for {
		buf := make([]byte, n)
		n, t, e = k.GetValue(name, buf)
		if errors.Is(e, windows.ERROR_MORE_DATA) || e == nil && n > len(buf) {
			continue
		}
		if e != nil {
			return proxyValue{}, e
		}
		return proxyValue{true, t, buf[:n]}, nil
	}
}

var regSetValueEx = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegSetValueExW")

func (b windowsProxyBackend) write(name string, v proxyValue) error {
	k, e := registry.OpenKey(b.root, b.path, registry.SET_VALUE)
	if e != nil {
		return e
	}
	defer k.Close()
	if !v.Exists {
		e = k.DeleteValue(name)
		if errors.Is(e, registry.ErrNotExist) {
			return nil
		}
		return e
	}
	n, e := windows.UTF16PtrFromString(name)
	if e != nil {
		return e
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
		r, _, e := procInternetSetOptW.Call(0, opt, 0, 0)
		if r == 0 {
			errs = append(errs, fmt.Errorf("InternetSetOption %d: %w", opt, e))
		}
	}
	return errors.Join(errs...)
}

type windowsProxyStore struct {
	dir      string
	lockFile *os.File
}

func newWindowsProxyController() *proxyController {
	dir, e := os.UserConfigDir()
	if e != nil {
		dir = ""
	}
	return &proxyController{backend: windowsProxyBackend{registry.CURRENT_USER, internetSettingsKey}, store: &windowsProxyStore{dir: filepath.Join(dir, "Shine", "sysproxy")}}
}
func (s *windowsProxyStore) lock() error {
	if !filepath.IsAbs(s.dir) {
		return errors.New("cannot locate user configuration directory")
	}
	if e := os.MkdirAll(s.dir, 0700); e != nil {
		return e
	}
	f, e := os.OpenFile(filepath.Join(s.dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	var o windows.Overlapped
	if e = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &o); e != nil {
		f.Close()
		return fmt.Errorf("system proxy is owned by another process: %w", e)
	}
	s.lockFile = f
	return nil
}
func (s *windowsProxyStore) unlock() error {
	if s.lockFile == nil {
		return nil
	}
	var o windows.Overlapped
	e := windows.UnlockFileEx(windows.Handle(s.lockFile.Fd()), 0, 1, 0, &o)
	e = errors.Join(e, s.lockFile.Close())
	s.lockFile = nil
	return e
}
func (s *windowsProxyStore) load() ([]byte, error) {
	return os.ReadFile(filepath.Join(s.dir, "journal.json"))
}
func (s *windowsProxyStore) save(b []byte) error {
	f, e := os.CreateTemp(s.dir, "journal-*.tmp")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return e
	}
	from, e := windows.UTF16PtrFromString(name)
	if e != nil {
		return e
	}
	to, e := windows.UTF16PtrFromString(filepath.Join(s.dir, "journal.json"))
	if e != nil {
		return e
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
func (s *windowsProxyStore) remove() error {
	e := os.Remove(filepath.Join(s.dir, "journal.json"))
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}
