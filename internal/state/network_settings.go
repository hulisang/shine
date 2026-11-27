package state

import (
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

// TUNStatusSnapshot separates desired TUN preference from actual core runtime state.
type TUNStatusSnapshot struct {
	Desired        bool
	Active         bool
	Elevated       bool
	NeedsElevation bool
	CoreRunning    bool
	ExternalMode   bool
	LastError      string
}

func (s *AppState) setTUNLastError(msg string) {
	s.mu.Lock()
	s.tunLastError = msg
	s.mu.Unlock()
	s.wake()
}

// TUNStatus reports desired vs actual TUN status for the UI and sidebar card.
func (s *AppState) TUNStatus() TUNStatusSnapshot {
	s.mu.Lock()
	lastErr := s.tunLastError
	s.mu.Unlock()

	running := s.CoreStatus.State == mihomo.StateRunning || s.CoreStatus.State == mihomo.StateExternal
	elevated := s.CoreStatus.Elevated || (s.Platform != nil && s.Platform.IsElevated())
	return TUNStatusSnapshot{
		Desired:        s.Cfg.TUN.Enable,
		Active:         running && s.CoreConfig.TUNEnabled(),
		Elevated:       elevated,
		NeedsElevation: !elevated && !s.Cfg.Core.ExternalMode,
		CoreRunning:    running,
		ExternalMode:   s.Cfg.Core.ExternalMode,
		LastError:      lastErr,
	}
}

// SaveDNSSettings persists DNS & hosts overrides and reloads the managed core if running.
func (s *AppState) SaveDNSSettings(dns config.DNSSettings) error {
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.DNS = dns
	}); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.queueProfileApply(false)
	return nil
}

// SaveSnifferSettings persists Sniffer overrides and reloads the managed core if running.
func (s *AppState) SaveSnifferSettings(sniffer config.SnifferSettings) error {
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Sniffer = sniffer
	}); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.queueProfileApply(false)
	return nil
}

// SetTUNEnabled toggles desired TUN state and applies or restarts the managed sidecar as needed.
func (s *AppState) SetTUNEnabled(enabled bool) {
	tun := s.Store.Config().TUN
	tun.Enable = enabled
	if err := s.SaveTUNSettings(tun); err != nil {
		s.PushToast("TUN Settings Failed", err.Error(), ui.ToastError)
	}
}

// SaveTUNSettings persists TUN parameters and reloads or restarts the managed sidecar with elevation.
func (s *AppState) SaveTUNSettings(tun config.TUNSettings) error {
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.TUN = tun
	}); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.setTUNLastError("")

	if s.Cfg.Core.ExternalMode {
		s.PushToast("TUN Saved", "Managed TUN applies to sidecar cores only (external controller active).", ui.ToastInfo)
		return nil
	}

	s.lifecycleMu.Lock()
	runningManaged := s.managedSession != 0 && s.coreTask == nil
	st := s.manager.Status()
	s.lifecycleMu.Unlock()

	if !runningManaged {
		return nil
	}
	if tun.Enable && !st.Elevated && (s.Platform == nil || !s.Platform.IsElevated()) {
		// Elevating the managed sidecar requires launching an elevated mihomo child (UAC on Windows).
		s.StartCoreAsync()
		return nil
	}
	s.queueProfileApply(false)
	return nil
}
