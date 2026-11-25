package sys

import (
	"errors"
	"os"
	"testing"
)

type fakeBackend struct {
	values      map[string]proxyValue
	failWrite   string
	failRefresh bool
}

func (b *fakeBackend) read(n string) (proxyValue, error) { return b.values[n], nil }
func (b *fakeBackend) write(n string, v proxyValue) error {
	if b.failWrite == n {
		b.failWrite = ""
		return errors.New("write failed")
	}
	b.values[n] = v
	return nil
}
func (b *fakeBackend) refresh() error {
	if b.failRefresh {
		return errors.New("refresh failed")
	}
	return nil
}

type fakeStore struct {
	data      []byte
	locked    bool
	unlockErr error
}

func (s *fakeStore) lock() error {
	if s.locked {
		return errors.New("locked")
	}
	s.locked = true
	return nil
}
func (s *fakeStore) unlock() error { s.locked = false; return s.unlockErr }
func (s *fakeStore) load() ([]byte, error) {
	if s.data == nil {
		return nil, os.ErrNotExist
	}
	return s.data, nil
}
func (s *fakeStore) save(b []byte) error { s.data = append([]byte(nil), b...); return nil }
func (s *fakeStore) remove() error       { s.data = nil; return nil }
func setup() (*proxyController, *fakeBackend, *fakeStore) {
	b := &fakeBackend{values: map[string]proxyValue{"ProxyServer": {Exists: true, Type: 99, Data: []byte{0, 1, 2}}, "ProxyEnable": dwordProxyValue(0), "ProxyOverride": {Exists: true, Type: 1, Data: []byte{}}}}
	s := &fakeStore{}
	return &proxyController{backend: b, store: s}, b, s
}
func TestApplyRecoversCrashedOwnerBeforeTakeover(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "clean", true: "conflict"}[conflict], func(t *testing.T) {
			old, b, s := setup()
			original := b.values["ProxyServer"]
			if err := old.apply(SysProxySpec{Enabled: true, Port: 7890}); err != nil {
				t.Fatal(err)
			}
			if conflict {
				b.values["ProxyServer"] = stringProxyValue("external:9")
			}
			if err := old.end(); err != nil {
				t.Fatal(err)
			}
			next := &proxyController{backend: b, store: s}
			err := next.apply(SysProxySpec{Enabled: true, Port: 7891})
			if conflict {
				if !errors.Is(err, ErrSysProxyChanged) || next.owned || !sameValue(b.values["ProxyServer"], stringProxyValue("external:9")) {
					t.Fatalf("conflict takeover: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = next.apply(SysProxySpec{}); err != nil {
				t.Fatal(err)
			}
			if !sameValue(b.values["ProxyServer"], original) {
				t.Fatal("takeover did not retain pre-crash original")
			}
		})
	}
}

func TestProxyLocalhostCanonicalization(t *testing.T) {
	for _, host := range []string{"", "localhost", " LOCALHOST "} {
		t.Run(host, func(t *testing.T) {
			c, b, _ := setup()
			if err := c.apply(SysProxySpec{Enabled: true, Host: host, Port: 7890}); err != nil {
				t.Fatal(err)
			}
			if !sameValue(b.values["ProxyServer"], stringProxyValue("127.0.0.1:7890")) {
				t.Fatal("proxy host was not canonicalized")
			}
		})
	}
}

func TestUnownedExternalChangePersistsThroughRetry(t *testing.T) {
	c, b, s := setup()
	b.values["ProxyEnable"] = dwordProxyValue(1)
	if e := c.apply(SysProxySpec{Enabled: true, Port: 7890}); e != nil {
		t.Fatal(e)
	}
	b.values["ProxyEnable"] = dwordProxyValue(0)
	b.failRefresh = true
	if e := c.apply(SysProxySpec{}); e == nil || errors.Is(e, ErrSysProxyChanged) {
		t.Fatalf("expected only refresh failure, got %v", e)
	}
	if s.data == nil {
		t.Fatal("conflict journal lost")
	}
	b.failRefresh = false
	if e := c.apply(SysProxySpec{}); !errors.Is(e, ErrSysProxyChanged) {
		t.Fatalf("expected retained conflict, got %v", e)
	}
	if !sameValue(b.values["ProxyEnable"], dwordProxyValue(0)) {
		t.Fatal("external enable overwritten")
	}
}
func TestConflictDoesNotMaskUnlockFailure(t *testing.T) {
	for _, recovering := range []bool{false, true} {
		t.Run(map[bool]string{false: "release", true: "recover"}[recovering], func(t *testing.T) {
			c, b, s := setup()
			if e := c.apply(SysProxySpec{Enabled: true, Port: 7890}); e != nil {
				t.Fatal(e)
			}
			b.values["ProxyEnable"] = dwordProxyValue(0)
			if recovering {
				if e := c.end(); e != nil {
					t.Fatal(e)
				}
				c = &proxyController{backend: b, store: s}
			}
			sentinel := errors.New("unlock failure")
			s.unlockErr = sentinel
			var e error
			if recovering {
				e = c.recover()
			} else {
				e = c.apply(SysProxySpec{})
			}
			if !errors.Is(e, sentinel) || errors.Is(e, ErrSysProxyChanged) {
				t.Fatalf("wrong error: %v", e)
			}
		})
	}
}
func TestProxyRoundTrip(t *testing.T) {
	c, b, s := setup()
	original := b.values["ProxyServer"]
	spec := SysProxySpec{Enabled: true, Port: 7890}
	if e := c.apply(spec); e != nil {
		t.Fatal(e)
	}
	spec.Port = 7891
	if e := c.apply(spec); e != nil {
		t.Fatal(e)
	}
	other := &proxyController{backend: b, store: s}
	if e := other.apply(spec); e == nil {
		t.Fatal("second instance acquired ownership")
	}
	if e := c.apply(SysProxySpec{}); e != nil {
		t.Fatal(e)
	}
	if !sameValue(b.values["ProxyServer"], original) || s.data != nil {
		t.Fatal("original not restored")
	}
	if e := c.apply(SysProxySpec{}); e != nil {
		t.Fatal(e)
	}
}
func TestRecoveryAndConflict(t *testing.T) {
	c, b, s := setup()
	if e := c.apply(SysProxySpec{Enabled: true, Port: 7890}); e != nil {
		t.Fatal(e)
	}
	b.values["ProxyServer"] = stringProxyValue("external:1")
	_ = c.end()
	other := &proxyController{backend: b, store: s}
	e := other.recover()
	if !errors.Is(e, ErrSysProxyChanged) {
		t.Fatalf("expected conflict: %v", e)
	}
	if !sameValue(b.values["ProxyServer"], stringProxyValue("external:1")) || !sameValue(b.values["ProxyEnable"], dwordProxyValue(1)) {
		t.Fatal("external settings overwritten")
	}
	if s.data != nil {
		t.Fatal("journal not removed")
	}
}
func TestWriteFailureAndRetryRefresh(t *testing.T) {
	c, b, s := setup()
	b.failWrite = "ProxyOverride"
	if e := c.apply(SysProxySpec{Enabled: true, Port: 7890}); e == nil {
		t.Fatal("expected write failure")
	}
	if s.data != nil {
		t.Fatal("rollback not completed")
	}
	if e := c.apply(SysProxySpec{Enabled: true, Port: 7890}); e != nil {
		t.Fatal(e)
	}
	b.failRefresh = true
	if e := c.apply(SysProxySpec{}); e == nil {
		t.Fatal("expected refresh failure")
	}
	if s.data == nil || !c.owned {
		t.Fatal("failed restore not retained")
	}
	b.failRefresh = false
	if e := c.apply(SysProxySpec{}); e != nil {
		t.Fatal(e)
	}
}
func TestCorruptJournal(t *testing.T) {
	c, _, s := setup()
	s.data = []byte(`{"version":1}`)
	if e := c.recover(); e == nil {
		t.Fatal("accepted corrupt journal")
	}
	if s.data == nil {
		t.Fatal("discarded corrupt journal")
	}
}
