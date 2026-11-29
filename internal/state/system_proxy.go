package state

import (
	"context"
	"errors"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/sys"
)

// SysProxyStatus reports actual takeover, not the saved preference.
type SysProxyStatus struct {
	Port            int
	RecoveryPending bool
}

func (s *AppState) SystemProxyStatus() SysProxyStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proxyStatus
}

func (s *AppState) publishProxyStatus(port int, recoveryPending bool) {
	s.mu.Lock()
	s.proxyStatus = SysProxyStatus{Port: port, RecoveryPending: recoveryPending}
	s.mu.Unlock()
	s.wake()
}

// ReportSysProxyRecovery handles the startup recovery that precedes opening the app config.
func (s *AppState) ReportSysProxyRecovery(err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.recordStartupRecoveryLocked(err)
}

func (s *AppState) recordStartupRecoveryLocked(err error) {
	s.proxyRecovery = err != nil && !errors.Is(err, sys.ErrSysProxyChanged)
	s.publishProxyStatus(0, s.proxyRecovery)
	s.reportProxyErrorLocked(err)
}

func (s *AppState) reportProxyErrorLocked(err error) {
	if err == nil {
		return
	}
	if errors.Is(err, sys.ErrSysProxyChanged) {
		s.proxySuppressed = true
		if s.Store.Config().SysProxy.Enabled {
			if saveErr := s.saveProxyPreferencesLocked(func(c *config.SysProxyConfig) { c.Enabled = false }); saveErr != nil {
				s.PushToast("System Proxy", saveErr.Error(), ui.ToastError)
			}
		}
		s.PushToast("System Proxy", "Windows proxy settings changed outside Shine; automatic takeover was disabled.", ui.ToastWarning)
		return
	}
	s.PushToast("System Proxy", err.Error(), ui.ToastError)
}

func (s *AppState) saveProxyPreferencesLocked(update func(*config.SysProxyConfig)) error {
	if err := s.Store.Update(func(c *config.AppConfig) { update(&c.SysProxy) }); err != nil {
		return err
	}
	s.mu.Lock()
	s.dirtyCfg = true
	s.mu.Unlock()
	s.wake()
	return nil
}

// ToggleSysProxy changes the saved preference at the time of the action, even if the tray menu is stale.
func (s *AppState) ToggleSysProxy() {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil {
		return
	}
	enabled := !s.Store.Config().SysProxy.Enabled || s.proxySuppressed
	if err := s.saveProxyPreferencesLocked(func(c *config.SysProxyConfig) { c.Enabled = enabled }); err != nil {
		s.PushToast("Save System Proxy", err.Error(), ui.ToastError)
		// The user asked to release the proxy; do not keep it active because saving failed.
		if !enabled {
			s.proxySuppressed = true
			_ = s.releaseSysProxyLocked()
		}
		return
	}
	if s.proxyRecovery {
		err := s.Platform.RecoverSysProxy()
		s.recordStartupRecoveryLocked(err)
		if err != nil {
			return
		}
	}
	if !enabled {
		_ = s.releaseSysProxyLocked()
		return
	}
	if s.SystemProxyStatus().RecoveryPending && s.releaseSysProxyLocked() != nil {
		return
	}
	s.proxySuppressed = false
	if s.coreTask == nil {
		s.applyRequestedProxyLocked()
	}
}

// SaveSysProxySettings saves the draft and reapplies it only to a verified managed listener.
func (s *AppState) SaveSysProxySettings(host string, bypass []string) bool {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil {
		return false
	}
	if err := s.saveProxyPreferencesLocked(func(c *config.SysProxyConfig) {
		c.Host, c.Bypass = host, bypass
	}); err != nil {
		s.PushToast("Save System Proxy", err.Error(), ui.ToastError)
		return false
	}
	s.PushToast("System Proxy", "Settings saved.", ui.ToastSuccess)
	if s.coreTask == nil {
		s.applyRequestedProxyLocked()
	}
	return true
}

func (s *AppState) applyRequestedProxyLocked() {
	cfg := s.Store.Config().SysProxy
	if !cfg.Enabled || s.proxySuppressed || s.SystemProxyStatus().RecoveryPending {
		return
	}
	st := s.manager.Status()
	if s.managedSession == 0 || st.State != mihomo.StateRunning || st.Session != s.managedSession || st.PID <= 0 {
		return
	}
	port := s.managedProxyPort
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	err := s.Platform.CheckProxyListener(ctx, st.PID, cfg.Host, port)
	cancel()
	if err != nil {
		s.reportProxyErrorLocked(err)
		return
	}
	live := s.manager.Status()
	if live.State != mihomo.StateRunning || live.Session != st.Session {
		return
	}
	err = s.Platform.ApplySysProxy(sys.SysProxySpec{Enabled: true, Host: cfg.Host, Port: port, Bypass: cfg.Bypass})
	if err != nil {
		// Other failures may have left a journal for the owning instance to retry.
		s.proxyHold = !errors.Is(err, sys.ErrSysProxyChanged)
		s.publishProxyStatus(0, s.proxyHold)
		s.reportProxyErrorLocked(err)
		return
	}
	s.proxyHold = true
	s.publishProxyStatus(port, false)
}

func (s *AppState) releaseSysProxyLocked() error {
	if !s.proxyHold {
		return nil
	}
	err := s.Platform.ApplySysProxy(sys.SysProxySpec{})
	s.proxyHold = err != nil && !errors.Is(err, sys.ErrSysProxyChanged)
	s.publishProxyStatus(0, s.proxyHold)
	s.reportProxyErrorLocked(err)
	return err
}
