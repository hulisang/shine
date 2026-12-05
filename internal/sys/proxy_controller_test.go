package sys

import (
	"errors"
	"os"
	"testing"
)

type fakeBackend struct {
	values       map[string]proxyValue
	failWrite    string
	failRefresh  bool
	refreshCalls int
	onWrite      func(name string, v proxyValue)
}

func (b *fakeBackend) read(n string) (proxyValue, error) { return b.values[n], nil }
func (b *fakeBackend) write(n string, v proxyValue) error {
	if b.failWrite == n {
		b.failWrite = ""
		return errors.New("write failed")
	}
	b.values[n] = v
	if b.onWrite != nil {
		b.onWrite(n, v)
	}
	return nil
}
func (b *fakeBackend) refresh() error {
	b.refreshCalls++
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
	b := &fakeBackend{values: map[string]proxyValue{
		"ProxyServer":   {Exists: true, Type: 99, Data: []byte{0, 1, 2}},
		"ProxyEnable":   dwordProxyValue(0),
		"ProxyOverride": {Exists: true, Type: 1, Data: []byte{}},
	}}
	s := &fakeStore{}
	return &proxyController{backend: b, store: s}, b, s
}

func TestProxyRoundTripAndLock(t *testing.T) {
	c, b, s := setup()
	original := b.values["ProxyServer"]
	spec := SysProxySpec{Enabled: true, Port: 7890}
	if err := c.apply(spec); err != nil {
		t.Fatal(err)
	}
	spec.Port = 7891
	if err := c.apply(spec); err != nil {
		t.Fatal(err)
	}
	other := &proxyController{backend: b, store: s}
	if err := other.apply(spec); err == nil {
		t.Fatal("second instance acquired ownership")
	}
	if err := c.apply(SysProxySpec{}); err != nil {
		t.Fatal(err)
	}
	if !sameValue(b.values["ProxyServer"], original) || s.data != nil {
		t.Fatal("original not restored")
	}
	if err := c.apply(SysProxySpec{}); err != nil {
		t.Fatal(err)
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

func TestRecoveryAndExternalConflict(t *testing.T) {
	c, b, s := setup()
	if err := c.apply(SysProxySpec{Enabled: true, Port: 7890}); err != nil {
		t.Fatal(err)
	}
	b.values["ProxyServer"] = stringProxyValue("external:1")
	_ = c.end()
	other := &proxyController{backend: b, store: s}
	err := other.recover()
	if !errors.Is(err, ErrSysProxyChanged) {
		t.Fatalf("expected conflict: %v", err)
	}
	if !sameValue(b.values["ProxyServer"], stringProxyValue("external:1")) || !sameValue(b.values["ProxyEnable"], dwordProxyValue(1)) {
		t.Fatal("external settings overwritten")
	}
	if s.data != nil {
		t.Fatal("snapshot not removed")
	}
}

func TestWriteFailureRollsBackAndRetries(t *testing.T) {
	c, b, s := setup()
	b.failWrite = "ProxyOverride"
	if err := c.apply(SysProxySpec{Enabled: true, Port: 7890}); err == nil {
		t.Fatal("expected write failure")
	}
	if s.data != nil {
		t.Fatal("rollback not completed")
	}
	if err := c.apply(SysProxySpec{Enabled: true, Port: 7890}); err != nil {
		t.Fatal(err)
	}
	b.failRefresh = true
	if err := c.apply(SysProxySpec{}); err == nil {
		t.Fatal("expected refresh failure")
	}
	if s.data == nil || !c.owned {
		t.Fatal("failed restore not retained")
	}
	refreshesBeforeRetry := b.refreshCalls
	b.failRefresh = false
	if err := c.apply(SysProxySpec{}); err != nil {
		t.Fatal(err)
	}
	if b.refreshCalls <= refreshesBeforeRetry {
		t.Fatal("retry after refresh failure did not call refresh again")
	}
}

func TestMidApplyCrashAndLegacyJournalRecover(t *testing.T) {
	c, b, s := setup()
	originalServer := b.values["ProxyServer"]
	originalEnable := b.values["ProxyEnable"]

	// Simulate a crash after pre-write journal save + registry writes, before post-apply commit.
	pendingServer := stringProxyValue("127.0.0.1:7890")
	pendingEnable := dwordProxyValue(1)
	j := &proxyJournal{
		Version: 1,
		Refresh: true,
		Fields: map[string]*proxyField{
			"ProxyServer":   {Original: originalServer, Current: originalServer, Pending: &pendingServer},
			"ProxyOverride": {Original: b.values["ProxyOverride"], Current: b.values["ProxyOverride"]},
			"ProxyEnable":   {Original: originalEnable, Current: originalEnable, Pending: &pendingEnable},
		},
	}
	if err := c.save(j); err != nil {
		t.Fatal(err)
	}
	b.values["ProxyServer"] = pendingServer
	b.values["ProxyEnable"] = pendingEnable

	if err := (&proxyController{backend: b, store: s}).recover(); err != nil {
		t.Fatalf("mid-apply crash recovery failed: %v", err)
	}
	if !sameValue(b.values["ProxyServer"], originalServer) || !sameValue(b.values["ProxyEnable"], originalEnable) {
		t.Fatal("mid-apply crash did not restore original values")
	}
	if s.data != nil {
		t.Fatal("recovered journal was not removed")
	}
}

func TestMidRestoreCrashRecoversCleanly(t *testing.T) {
	for _, externalAfterCrash := range []bool{false, true} {
		name := "clean"
		if externalAfterCrash {
			name = "external-after-crash"
		}
		t.Run(name, func(t *testing.T) {
			c, b, s := setup()
			originalServer := b.values["ProxyServer"]
			originalOverride := b.values["ProxyOverride"]
			originalEnable := b.values["ProxyEnable"]
			if err := c.apply(SysProxySpec{Enabled: true, Port: 7890, Bypass: []string{"localhost"}}); err != nil {
				t.Fatal(err)
			}

			// Snapshot registry + journal right after ProxyServer is restored, before ProxyEnable is cleared.
			var crashedValues map[string]proxyValue
			var crashedJournal []byte
			b.onWrite = func(name string, _ proxyValue) {
				if name != "ProxyServer" || crashedJournal != nil {
					return
				}
				crashedValues = make(map[string]proxyValue, len(b.values))
				for k, v := range b.values {
					crashedValues[k] = v
				}
				crashedJournal = append([]byte(nil), s.data...)
			}
			if err := c.apply(SysProxySpec{}); err != nil {
				t.Fatal(err)
			}
			if crashedJournal == nil {
				t.Fatal("restore did not write ProxyServer")
			}
			if !sameValue(crashedValues["ProxyServer"], originalServer) || !sameValue(crashedValues["ProxyEnable"], dwordProxyValue(1)) {
				t.Fatalf("unexpected mid-restore snapshot: %+v", crashedValues)
			}

			if externalAfterCrash {
				crashedValues["ProxyServer"] = stringProxyValue("external:9999")
			}
			crashedBackend := &fakeBackend{values: crashedValues}
			crashedStore := &fakeStore{data: crashedJournal}
			err := (&proxyController{backend: crashedBackend, store: crashedStore}).recover()
			if externalAfterCrash {
				if !errors.Is(err, ErrSysProxyChanged) {
					t.Fatalf("expected ErrSysProxyChanged after external change, got %v", err)
				}
				if !sameValue(crashedBackend.values["ProxyServer"], stringProxyValue("external:9999")) || !sameValue(crashedBackend.values["ProxyEnable"], dwordProxyValue(1)) {
					t.Fatal("external change after mid-restore crash was overwritten")
				}
				return
			}
			if err != nil {
				t.Fatalf("mid-restore crash recovery failed: %v", err)
			}
			if !sameValue(crashedBackend.values["ProxyServer"], originalServer) ||
				!sameValue(crashedBackend.values["ProxyOverride"], originalOverride) ||
				!sameValue(crashedBackend.values["ProxyEnable"], originalEnable) {
				t.Fatalf("mid-restore crash did not restore originals: %+v", crashedBackend.values)
			}
			if crashedStore.data != nil {
				t.Fatal("recovered journal was not removed")
			}
			if crashedBackend.refreshCalls == 0 {
				t.Fatal("recovered restore did not refresh system proxy")
			}
		})
	}
}

func TestReapplyExternalConflictRollbackWriteFailureRetries(t *testing.T) {
	t.Run("owned-field-conflict", func(t *testing.T) {
		c, b, s := setup()
		originalOverride := b.values["ProxyOverride"]
		if err := c.apply(SysProxySpec{Enabled: true, Port: 7890, Bypass: []string{"localhost"}}); err != nil {
			t.Fatal(err)
		}
		b.values["ProxyServer"] = stringProxyValue("external:9999")
		b.failWrite = "ProxyOverride"

		err := c.apply(SysProxySpec{Enabled: true, Port: 7890, Bypass: []string{"10.*"}})
		if err == nil {
			t.Fatal("expected rollback write error")
		}
		if errors.Is(err, ErrSysProxyChanged) {
			t.Fatalf("failed conflict rollback must not report completed ErrSysProxyChanged: %v", err)
		}
		if !c.owned || !s.locked || s.data == nil {
			t.Fatalf("failed conflict rollback lost ownership/journal: owned=%v locked=%v hasJournal=%v", c.owned, s.locked, s.data != nil)
		}

		err = c.apply(SysProxySpec{})
		if !errors.Is(err, ErrSysProxyChanged) {
			t.Fatalf("retry after rollback failure should finish with ErrSysProxyChanged, got %v", err)
		}
		if c.owned || s.locked || s.data != nil {
			t.Fatalf("completed retry retained ownership/journal: owned=%v locked=%v hasJournal=%v", c.owned, s.locked, s.data != nil)
		}
		if !sameValue(b.values["ProxyOverride"], originalOverride) {
			t.Fatal("remaining owned ProxyOverride was not restored on retry")
		}
		if !sameValue(b.values["ProxyServer"], stringProxyValue("external:9999")) || !sameValue(b.values["ProxyEnable"], dwordProxyValue(1)) {
			t.Fatal("external proxy values were overwritten")
		}
	})

	t.Run("unowned-field-conflict-persists-across-retry", func(t *testing.T) {
		c, b, s := setup()
		// ProxyOverride matches original (empty string), so ProxyOverride is not owned by Shine.
		b.values["ProxyOverride"] = stringProxyValue("")
		originalServer := b.values["ProxyServer"]
		originalEnable := b.values["ProxyEnable"]
		if err := c.apply(SysProxySpec{Enabled: true, Port: 7890}); err != nil {
			t.Fatal(err)
		}
		// External actor changes unowned ProxyOverride; rollback fails writing ProxyServer.
		b.values["ProxyOverride"] = stringProxyValue("corp.local")
		b.failWrite = "ProxyServer"

		err := c.apply(SysProxySpec{Enabled: true, Port: 7891})
		if err == nil || errors.Is(err, ErrSysProxyChanged) {
			t.Fatalf("expected non-conflict rollback error, got %v", err)
		}
		if !c.owned || !s.locked || s.data == nil {
			t.Fatalf("failed conflict rollback lost ownership/journal: owned=%v locked=%v hasJournal=%v", c.owned, s.locked, s.data != nil)
		}

		// Retry must restore remaining owned fields AND still report ErrSysProxyChanged.
		err = c.apply(SysProxySpec{})
		if !errors.Is(err, ErrSysProxyChanged) {
			t.Fatalf("retry forgot persisted conflict: got %v, want ErrSysProxyChanged", err)
		}
		if c.owned || s.locked || s.data != nil {
			t.Fatalf("completed retry retained ownership/journal: owned=%v locked=%v hasJournal=%v", c.owned, s.locked, s.data != nil)
		}
		if !sameValue(b.values["ProxyServer"], originalServer) || !sameValue(b.values["ProxyEnable"], originalEnable) {
			t.Fatal("owned fields were not restored on retry")
		}
		if !sameValue(b.values["ProxyOverride"], stringProxyValue("corp.local")) {
			t.Fatal("external ProxyOverride was overwritten")
		}
	})
}

func TestCorruptSnapshotRejected(t *testing.T) {
	c, _, s := setup()
	s.data = []byte(`{"version":1}`)
	if err := c.recover(); err == nil {
		t.Fatal("accepted corrupt snapshot")
	}
	if s.data == nil {
		t.Fatal("discarded corrupt snapshot")
	}
}

func TestProxyPACModeSwitchRestoreAndConflict(t *testing.T) {
	t.Run("manual <-> pac roundtrip preserves pre-existing corporate PAC URL", func(t *testing.T) {
		c, b, s := setup()
		origServer := b.values["ProxyServer"]
		origOverride := b.values["ProxyOverride"]
		origEnable := b.values["ProxyEnable"]
		corpPAC := stringProxyValue("http://corp.internal/wpad.dat")
		b.values["AutoConfigURL"] = corpPAC

		// 1. Enable Manual mode: sets ProxyEnable=1 and clears AutoConfigURL.
		if err := c.apply(SysProxySpec{Enabled: true, Mode: SysProxyManual, Port: 7890, Bypass: []string{"localhost"}}); err != nil {
			t.Fatalf("apply manual: %v", err)
		}
		if !sameValue(b.values["ProxyEnable"], dwordProxyValue(1)) || b.values["AutoConfigURL"].Exists {
			t.Fatalf("manual mode registry unexpected: enable=%+v pac=%+v", b.values["ProxyEnable"], b.values["AutoConfigURL"])
		}

		// 2. Switch Manual -> PAC: disables manual ProxyEnable, restores ProxyServer, sets AutoConfigURL.
		pacURL := "http://127.0.0.1:51234/proxy.pac?v=1"
		if err := c.apply(SysProxySpec{Enabled: true, Mode: SysProxyPAC, PACURL: pacURL}); err != nil {
			t.Fatalf("switch to PAC: %v", err)
		}
		if !sameValue(b.values["ProxyEnable"], dwordProxyValue(0)) ||
			!sameValue(b.values["ProxyServer"], origServer) ||
			!sameValue(b.values["AutoConfigURL"], stringProxyValue(pacURL)) {
			t.Fatalf("PAC mode registry unexpected: %+v", b.values)
		}

		// 3. Switch PAC -> Manual: clears AutoConfigURL, enables ProxyEnable=1.
		if err := c.apply(SysProxySpec{Enabled: true, Mode: SysProxyManual, Port: 7890, Bypass: []string{"localhost"}}); err != nil {
			t.Fatalf("switch back to manual: %v", err)
		}
		if !sameValue(b.values["ProxyEnable"], dwordProxyValue(1)) || b.values["AutoConfigURL"].Exists {
			t.Fatalf("manual switch-back unexpected: %+v", b.values)
		}

		// 4. Release: restores ALL 4 keys including pre-existing corporate AutoConfigURL.
		if err := c.apply(SysProxySpec{Enabled: false}); err != nil {
			t.Fatalf("release: %v", err)
		}
		if !sameValue(b.values["ProxyServer"], origServer) ||
			!sameValue(b.values["ProxyOverride"], origOverride) ||
			!sameValue(b.values["ProxyEnable"], origEnable) ||
			!sameValue(b.values["AutoConfigURL"], corpPAC) ||
			s.data != nil || s.locked {
			t.Fatalf("restore did not match original state: values=%+v journal=%v locked=%v", b.values, s.data != nil, s.locked)
		}
	})

	t.Run("PAC external conflict and crash recovery", func(t *testing.T) {
		c, b, s := setup()
		pacURL := "http://127.0.0.1:51234/proxy.pac?v=1"
		if err := c.apply(SysProxySpec{Enabled: true, Mode: SysProxyPAC, PACURL: pacURL}); err != nil {
			t.Fatal(err)
		}
		// Simulate crash (new controller with unlocked store & journal left on disk).
		s.locked = false
		restarted := &proxyController{backend: b, store: s}
		if err := restarted.recover(); err != nil {
			t.Fatalf("PAC crash recovery failed: %v", err)
		}
		if b.values["AutoConfigURL"].Exists || s.data != nil {
			t.Fatalf("PAC crash recovery left AutoConfigURL=%+v journal=%v", b.values["AutoConfigURL"], s.data != nil)
		}

		// External modification of AutoConfigURL is detected and not clobbered.
		c2 := &proxyController{backend: b, store: s}
		if err := c2.apply(SysProxySpec{Enabled: true, Mode: SysProxyPAC, PACURL: pacURL}); err != nil {
			t.Fatal(err)
		}
		thirdParty := stringProxyValue("http://127.0.0.1:9999/other.pac")
		b.values["AutoConfigURL"] = thirdParty
		if err := c2.apply(SysProxySpec{Enabled: false}); !errors.Is(err, ErrSysProxyChanged) {
			t.Fatalf("expected ErrSysProxyChanged, got %v", err)
		}
		if !sameValue(b.values["AutoConfigURL"], thirdParty) {
			t.Fatal("overwrote externally modified AutoConfigURL")
		}
	})

	t.Run("rejects non-loopback PAC URL", func(t *testing.T) {
		c, _, _ := setup()
		if err := c.apply(SysProxySpec{Enabled: true, Mode: SysProxyPAC, PACURL: "http://evil.example/proxy.pac"}); err == nil {
			t.Fatal("accepted non-loopback PAC URL")
		}
	})
}
