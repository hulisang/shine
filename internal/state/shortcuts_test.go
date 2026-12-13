package state

import (
	"errors"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"shine/internal/config"
)

func TestParseGlobalShortcut(t *testing.T) {
	sc, canon, err := ParseGlobalShortcut(" ctrl + alt + p ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sc.Modifiers != (gfx.ModifierControl|gfx.ModifierAlt) || sc.Key != "p" || canon != "Ctrl+Alt+P" {
		t.Fatalf("got (%+v, %q), want Ctrl+Alt+P", sc, canon)
	}

	sc, canon, err = ParseGlobalShortcut("win+shift+f5")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sc.Modifiers != (gfx.ModifierMeta|gfx.ModifierShift) || sc.Key != "f5" || canon != "Shift+Win+F5" {
		t.Fatalf("got (%+v, %q), want Shift+Win+F5", sc, canon)
	}

	sc, canon, err = ParseGlobalShortcut("")
	if err != nil || sc.Key != "" || canon != "" {
		t.Fatalf("empty shortcut should disable cleanly: got (%+v, %q, %v)", sc, canon, err)
	}

	for _, bad := range []string{"P", "Ctrl+A+B", "Ctrl+", "Ctrl+UnknownKey", "Ctrl+Shift"} {
		if _, _, err := ParseGlobalShortcut(bad); err == nil {
			t.Errorf("expected error for invalid chord %q", bad)
		}
	}
}

func TestShortcutManagerApplyConflictsAndTrigger(t *testing.T) {
	type regEntry struct {
		cb      func()
		stopped bool
	}
	registered := map[app.GlobalShortcut]*regEntry{}
	var osBlocked app.GlobalShortcut

	mgr := NewShortcutManager(func(s app.GlobalShortcut, pressed func()) (func(), error) {
		if s == osBlocked {
			return nil, errors.New("hotkey already registered by another application")
		}
		if _, exists := registered[s]; exists {
			return nil, errors.New("duplicate hotkey")
		}
		e := &regEntry{cb: pressed}
		registered[s] = e
		return func() {
			e.stopped = true
			delete(registered, s)
		}, nil
	})
	defer mgr.Stop()

	var proxyCount, modeCount, winCount int
	osBlocked = app.GlobalShortcut{Modifiers: gfx.ModifierControl | gfx.ModifierAlt, Key: "m"}

	statuses := mgr.Apply(config.ShortcutSettings{
		ToggleSysProxy: "Ctrl+Alt+P",
		CycleMode:      "Ctrl+Alt+M", // OS conflict
		ToggleWindow:   "Ctrl+Alt+P", // Internal duplicate with ToggleSysProxy
	}, ShortcutHandlers{
		ToggleSysProxy: func() { proxyCount++ },
		CycleMode:      func() { modeCount++ },
		ToggleWindow:   func() { winCount++ },
	})

	if st := statuses[ShortcutActionToggleSysProxy]; !st.Registered || !st.Conflict || st.Spec != "Ctrl+Alt+P" {
		t.Fatalf("expected ToggleSysProxy registered-with-duplicate-conflict, got %+v", st)
	}
	if st := statuses[ShortcutActionCycleMode]; st.Registered || !st.Conflict || !strings.Contains(st.Error, "冲突") {
		t.Fatalf("expected CycleMode OS conflict, got %+v", st)
	}
	if st := statuses[ShortcutActionToggleWindow]; st.Registered || !st.Conflict || !strings.Contains(st.Error, "重复") {
		t.Fatalf("expected ToggleWindow internal duplicate conflict, got %+v", st)
	}

	// Trigger the registered shortcut and confirm callback runs.
	proxyKey := app.GlobalShortcut{Modifiers: gfx.ModifierControl | gfx.ModifierAlt, Key: "p"}
	entry := registered[proxyKey]
	if entry == nil {
		t.Fatalf("expected %+v to be registered", proxyKey)
	}
	entry.cb()
	if proxyCount != 1 || modeCount != 0 || winCount != 0 {
		t.Fatalf("unexpected callback counts: proxy=%d mode=%d win=%d", proxyCount, modeCount, winCount)
	}

	// Re-applying clears previous registration and registers the new set cleanly.
	osBlocked = app.GlobalShortcut{}
	statuses = mgr.Apply(RecommendedShortcuts(), ShortcutHandlers{
		ToggleSysProxy: func() { proxyCount++ },
		CycleMode:      func() { modeCount++ },
		ToggleWindow:   func() { winCount++ },
	})
	if !entry.stopped {
		t.Fatal("expected previous shortcut registration to be stopped on re-apply")
	}
	for _, action := range []string{ShortcutActionToggleSysProxy, ShortcutActionCycleMode, ShortcutActionToggleWindow} {
		if st := statuses[action]; !st.Registered || st.Conflict {
			t.Fatalf("expected %s active after clean re-apply, got %+v", action, st)
		}
	}
	for _, e := range registered {
		e.cb()
	}
	if proxyCount != 2 || modeCount != 1 || winCount != 1 {
		t.Fatalf("unexpected callback counts after re-apply: proxy=%d mode=%d win=%d", proxyCount, modeCount, winCount)
	}
}

func TestGlobalShortcutBackendUnavailable(t *testing.T) {
	// A Wayland session may lack the GlobalShortcuts portal.
	mgr := NewShortcutManager(func(app.GlobalShortcut, func()) (func(), error) {
		return nil, app.ErrUnsupported
	})
	statuses := mgr.Apply(config.ShortcutSettings{ToggleWindow: "Ctrl+Alt+S"}, ShortcutHandlers{})
	if st := statuses[ShortcutActionToggleWindow]; st.Registered || st.Conflict || st.Error == "" {
		t.Fatalf("expected unsupported shortcut without a conflict, got %+v", st)
	}
}

func TestAppStateCycleOutboundModeAndSaveShortcuts(t *testing.T) {
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(store, &proxyTestPlatform{}, &app.Invalidator{})
	defer s.StopGlobalShortcuts()

	// Replace registrar with an in-memory stub so no OS hotkey is touched.
	s.shortcuts = NewShortcutManager(func(sc app.GlobalShortcut, pressed func()) (func(), error) {
		return func() {}, nil
	})

	if got := s.Cfg.Core.Mode; got != "rule" {
		t.Fatalf("default mode = %q, want rule", got)
	}
	if next := s.CycleOutboundMode(); next != "global" {
		t.Fatalf("first cycle = %q, want global", next)
	}
	if next := s.CycleOutboundMode(); next != "direct" {
		t.Fatalf("second cycle = %q, want direct", next)
	}
	if next := s.CycleOutboundMode(); next != "rule" {
		t.Fatalf("third cycle = %q, want rule", next)
	}

	// Invalid shortcut syntax should be rejected without overwriting saved config.
	if ok := s.SaveGlobalShortcuts(config.ShortcutSettings{ToggleSysProxy: "P"}); ok {
		t.Fatal("expected SaveGlobalShortcuts to reject modifier-less shortcut")
	}
	if ok := s.SaveGlobalShortcuts(config.ShortcutSettings{
		ToggleSysProxy: "ctrl+alt+p",
		CycleMode:      "ctrl+alt+m",
		ToggleWindow:   "ctrl+alt+s",
	}); !ok {
		t.Fatal("expected valid shortcuts to save")
	}
	saved := store.Config().Shortcuts
	if saved.ToggleSysProxy != "Ctrl+Alt+P" || saved.CycleMode != "Ctrl+Alt+M" || saved.ToggleWindow != "Ctrl+Alt+S" {
		t.Fatalf("expected canonical saved shortcuts, got %+v", saved)
	}
}
