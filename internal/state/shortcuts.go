package state

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/i18n"
	"shine/internal/mihomo"
)

const (
	ShortcutActionToggleSysProxy = "toggle_sys_proxy"
	ShortcutActionCycleMode      = "cycle_mode"
	ShortcutActionToggleWindow   = "toggle_window"
)

// RecommendedShortcuts returns non-intrusive default system-wide shortcut chords.
func RecommendedShortcuts() config.ShortcutSettings {
	return config.ShortcutSettings{
		ToggleSysProxy: "Ctrl+Alt+P",
		CycleMode:      "Ctrl+Alt+M",
		ToggleWindow:   "Ctrl+Alt+S",
	}
}

// ShortcutBindingStatus reports the live registration state of one global shortcut action.
type ShortcutBindingStatus struct {
	Action     string
	Spec       string
	Registered bool
	Conflict   bool
	Error      string

	// cause carries both languages of Error so the window can re-render it after a language switch.
	cause error
}

// ErrorText returns the binding failure in lang, keeping the Simplified Chinese text whenever the
// failure has no translation (for example a raw OS or portal error).
func (st ShortcutBindingStatus) ErrorText(lang config.LanguageMode) string {
	if st.cause != nil {
		return i18n.ErrorText(st.cause, lang)
	}
	return st.Error
}

// ShortcutHandlers binds the callbacks executed when global shortcuts fire.
type ShortcutHandlers struct {
	ToggleSysProxy func()
	CycleMode      func()
	ToggleWindow   func()
}

type shortcutRegistrar func(s app.GlobalShortcut, pressed func()) (stop func(), err error)

// ShortcutManager owns system-wide shortcut registrations and conflict reporting.
type ShortcutManager struct {
	mu       sync.Mutex
	register shortcutRegistrar
	stops    []func()
	statuses map[string]ShortcutBindingStatus
}

// NewShortcutManager creates a ShortcutManager backed by Viva's app.RegisterGlobalShortcut.
func NewShortcutManager(register shortcutRegistrar) *ShortcutManager {
	if register == nil {
		register = app.RegisterGlobalShortcut
	}
	return &ShortcutManager{
		register: register,
		statuses: map[string]ShortcutBindingStatus{},
	}
}

// ParseGlobalShortcut parses a chord string like "Ctrl+Alt+P" into Viva's GlobalShortcut
// and returns a canonical display string. Single keys without modifiers are rejected.
func ParseGlobalShortcut(raw string) (app.GlobalShortcut, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return app.GlobalShortcut{}, "", nil
	}
	parts := strings.Split(trimmed, "+")
	var mods gfx.Modifiers
	var key string
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			return app.GlobalShortcut{}, "", i18n.Errorf("快捷键格式无效：%q", "Invalid shortcut format: %q", raw)
		}
		lower := strings.ToLower(tok)
		switch lower {
		case "ctrl", "control", "primary":
			mods |= gfx.ModifierControl
		case "alt", "option":
			mods |= gfx.ModifierAlt
		case "shift":
			mods |= gfx.ModifierShift
		case "super", "win", "meta", "cmd", "command":
			mods |= gfx.ModifierMeta
		default:
			if key != "" {
				return app.GlobalShortcut{}, "", i18n.Errorf("快捷键包含多个主键：%q", "Shortcut contains more than one main key: %q", raw)
			}
			normKey, ok := normalizeShortcutKey(tok)
			if !ok {
				return app.GlobalShortcut{}, "", i18n.Errorf("不支持的按键：%q", "Unsupported key: %q", tok)
			}
			key = normKey
		}
	}
	if key == "" {
		return app.GlobalShortcut{}, "", i18n.Errorf("缺少主键：%q", "Missing main key: %q", raw)
	}
	if mods == 0 {
		return app.GlobalShortcut{}, "", i18n.Errorf("全局快捷键必须包含修饰键（如 Ctrl / Alt / Shift）：%q", "A global shortcut needs a modifier such as Ctrl / Alt / Shift: %q", raw)
	}
	return app.GlobalShortcut{Modifiers: mods, Key: key}, formatGlobalShortcut(mods, key), nil
}

func normalizeShortcutKey(tok string) (string, bool) {
	lower := strings.ToLower(tok)
	if len(lower) == 1 {
		ch := lower[0]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			return lower, true
		}
		return "", false
	}
	switch lower {
	case "space", "tab", "enter", "escape",
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		return lower, true
	default:
		return "", false
	}
}

func formatGlobalShortcut(mods gfx.Modifiers, key string) string {
	var parts []string
	if mods&gfx.ModifierControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&gfx.ModifierAlt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&gfx.ModifierShift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&gfx.ModifierMeta != 0 {
		parts = append(parts, "Win")
	}
	parts = append(parts, strings.ToUpper(key))
	return strings.Join(parts, "+")
}

// Stop unregisters every currently active global shortcut.
func (m *ShortcutManager) Stop() {
	m.mu.Lock()
	stops := m.stops
	m.stops = nil
	m.statuses = map[string]ShortcutBindingStatus{}
	m.mu.Unlock()
	for _, stop := range stops {
		if stop != nil {
			stop()
		}
	}
}

// Statuses returns a copy of the latest shortcut binding status map.
func (m *ShortcutManager) Statuses() map[string]ShortcutBindingStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]ShortcutBindingStatus, len(m.statuses))
	for k, v := range m.statuses {
		out[k] = v
	}
	return out
}

// Apply replaces all registered global shortcuts according to cfg, reporting internal
// duplicate conflicts and OS registration conflicts without aborting other bindings.
func (m *ShortcutManager) Apply(cfg config.ShortcutSettings, handlers ShortcutHandlers) map[string]ShortcutBindingStatus {
	m.mu.Lock()
	oldStops := m.stops
	m.stops = nil
	m.mu.Unlock()
	for _, stop := range oldStops {
		if stop != nil {
			stop()
		}
	}

	type entry struct {
		action string
		raw    string
		cb     func()
	}
	entries := []entry{
		{ShortcutActionToggleSysProxy, cfg.ToggleSysProxy, handlers.ToggleSysProxy},
		{ShortcutActionCycleMode, cfg.CycleMode, handlers.CycleMode},
		{ShortcutActionToggleWindow, cfg.ToggleWindow, handlers.ToggleWindow},
	}

	statuses := make(map[string]ShortcutBindingStatus, len(entries))
	seenChord := make(map[string]string, len(entries))
	var newStops []func()

	for _, e := range entries {
		raw := strings.TrimSpace(e.raw)
		if raw == "" {
			statuses[e.action] = ShortcutBindingStatus{Action: e.action}
			continue
		}
		parsed, canonical, err := ParseGlobalShortcut(raw)
		if err != nil {
			statuses[e.action] = ShortcutBindingStatus{
				Action: e.action,
				Spec:   raw,
				Error:  err.Error(),
				cause:  err,
			}
			continue
		}
		if prevAction, dup := seenChord[canonical]; dup {
			conflict := i18n.Errorf("快捷键 %s 与另一项操作重复", "Shortcut %s is already used by another action", canonical)
			statuses[e.action] = ShortcutBindingStatus{
				Action:   e.action,
				Spec:     canonical,
				Conflict: true,
				Error:    conflict.Error(),
				cause:    conflict,
			}
			if prev, ok := statuses[prevAction]; ok && !prev.Conflict {
				prev.Conflict = true
				prev.Error = conflict.Error()
				prev.cause = conflict
				statuses[prevAction] = prev
			}
			continue
		}
		seenChord[canonical] = e.action

		cb := e.cb
		if cb == nil {
			cb = func() {}
		}
		stop, regErr := m.register(parsed, cb)
		if regErr != nil {
			isConflict := !errors.Is(regErr, app.ErrUnsupported)
			var cause error
			if isConflict {
				cause = i18n.Errorf("注册冲突（%s 可能已被其他程序占用）：%v", "Registration conflict (%s may be taken by another program): %v", canonical, regErr)
			} else {
				cause = i18n.Errorf("当前平台不支持系统级全局快捷键", "System-wide global shortcuts are not supported on this platform")
			}
			statuses[e.action] = ShortcutBindingStatus{
				Action:   e.action,
				Spec:     canonical,
				Conflict: isConflict,
				Error:    cause.Error(),
				cause:    cause,
			}
			continue
		}
		if stop != nil {
			newStops = append(newStops, stop)
		}
		statuses[e.action] = ShortcutBindingStatus{
			Action:     e.action,
			Spec:       canonical,
			Registered: true,
		}
	}

	m.mu.Lock()
	m.stops = newStops
	m.statuses = statuses
	m.mu.Unlock()

	return m.Statuses()
}

// SetWindowToggleHandler attaches the main window show/hide callback used by global shortcuts.
func (s *AppState) SetWindowToggleHandler(fn func()) {
	s.mu.Lock()
	s.toggleWindowFn = fn
	s.mu.Unlock()
}

func (s *AppState) effectiveCoreModeSnapshot() string {
	cfg := s.Store.Config()
	if cfg.Core.Explicit.Mode != nil && *cfg.Core.Explicit.Mode != "" {
		return *cfg.Core.Explicit.Mode
	}
	status := s.manager.Status()
	if status.State == mihomo.StateRunning || status.State == mihomo.StateExternal {
		s.mu.Lock()
		mode := s.liveCoreMode
		s.mu.Unlock()
		switch mode = strings.ToLower(strings.TrimSpace(mode)); mode {
		case "rule", "global", "direct":
			return mode
		}
	}
	return cfg.Core.Mode
}

// CycleOutboundMode rotates the outbound mode: rule -> global -> direct -> rule.
// Safe to call from off-thread global shortcut callbacks as well as the window thread.
func (s *AppState) CycleOutboundMode() string {
	current := s.effectiveCoreModeSnapshot()
	var next string
	var labelZh, labelEn string
	if err := s.Store.Update(func(c *config.AppConfig) {
		switch current {
		case "global":
			next = "direct"
			labelZh, labelEn = "直连", "Direct"
		case "direct":
			next = "rule"
			labelZh, labelEn = "规则", "Rule"
		default:
			next = "global"
			labelZh, labelEn = "全局", "Global"
		}
		c.Core.SetMode(next)
	}); err != nil {
		s.PushToast(s.T("切换出站模式失败", "Failed to switch outbound mode"), err.Error(), ui.ToastError)
		return s.Store.Config().Core.Mode
	}
	s.mu.Lock()
	s.dirtyCfg = true
	s.liveCoreMode = next
	s.mu.Unlock()
	s.PushToast(s.T("出站模式已切换", "Outbound mode switched"), s.T(labelZh, labelEn), ui.ToastInfo)
	s.wake()

	if session, cli := s.controllerSession(); cli != nil {
		go func() {
			s.corePatchMu.Lock()
			defer s.corePatchMu.Unlock()
			if curSession, _ := s.controllerSession(); curSession != session {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if err := cli.PatchConfig(ctx, map[string]any{"mode": next}); err != nil {
				s.finishControllerOperation(session, ToastMsg{Title: s.T("切换出站模式失败", "Failed to switch outbound mode"), Body: err.Error(), Kind: ui.ToastError}, false, nil)
				return
			}
			s.finishControllerOperation(session, ToastMsg{}, true, nil)
		}()
	}
	return next
}

// ApplyGlobalShortcuts registers the configured global shortcuts and publishes binding/conflict states.
func (s *AppState) ApplyGlobalShortcuts(cfg config.ShortcutSettings) map[string]ShortcutBindingStatus {
	if s.preview {
		return nil
	}
	s.mu.Lock()
	toggleWin := s.toggleWindowFn
	mgr := s.shortcuts
	s.mu.Unlock()
	if mgr == nil {
		return nil
	}

	statuses := mgr.Apply(cfg, ShortcutHandlers{
		ToggleSysProxy: func() {
			s.ToggleSysProxy()
			s.wake()
		},
		CycleMode: func() {
			s.CycleOutboundMode()
			s.wake()
		},
		ToggleWindow: func() {
			if toggleWin != nil {
				toggleWin()
			}
		},
	})
	s.publishShortcutStatuses(statuses)
	return statuses
}

// SaveGlobalShortcuts validates, persists, and registers global shortcuts, showing conflict toasts when any fail.
func (s *AppState) SaveGlobalShortcuts(next config.ShortcutSettings) bool {
	// Canonicalize non-empty valid chords before persisting; surface syntax errors immediately.
	canonical := config.ShortcutSettings{}
	for _, pair := range []struct {
		raw string
		dst *string
	}{
		{next.ToggleSysProxy, &canonical.ToggleSysProxy},
		{next.CycleMode, &canonical.CycleMode},
		{next.ToggleWindow, &canonical.ToggleWindow},
	} {
		trimmed := strings.TrimSpace(pair.raw)
		if trimmed == "" {
			continue
		}
		_, fmtChord, err := ParseGlobalShortcut(trimmed)
		if err != nil {
			s.PushToast(s.T("快捷键格式错误", "Invalid shortcut format"), i18n.ErrorText(err, s.Language()), ui.ToastError)
			return false
		}
		*pair.dst = fmtChord
	}

	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Shortcuts = canonical
	}); err != nil {
		s.PushToast(s.T("保存快捷键失败", "Failed to save shortcuts"), err.Error(), ui.ToastError)
		return false
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++

	statuses := s.ApplyGlobalShortcuts(canonical)
	lang := s.Language()
	var conflicts []string
	for _, st := range statuses {
		if text := st.ErrorText(lang); text != "" {
			conflicts = append(conflicts, text)
		}
	}
	if len(conflicts) > 0 {
		s.PushToast(s.T("部分快捷键注册冲突", "Some shortcuts failed to register"),
			strings.Join(conflicts, s.T("；", "; ")), ui.ToastWarning)
	} else {
		s.PushToast(s.T("全局快捷键已更新", "Global shortcuts updated"), "", ui.ToastSuccess)
	}
	return true
}

// StopGlobalShortcuts releases all registered system-wide shortcuts.
func (s *AppState) StopGlobalShortcuts() {
	s.mu.Lock()
	mgr := s.shortcuts
	s.mu.Unlock()
	if mgr != nil {
		mgr.Stop()
	}
}

func (s *AppState) publishShortcutStatuses(statuses map[string]ShortcutBindingStatus) {
	cp := make(map[string]ShortcutBindingStatus, len(statuses))
	for k, v := range statuses {
		cp[k] = v
	}
	s.mu.Lock()
	s.inShortcutStatuses = cp
	s.mu.Unlock()
	s.wake()
}
