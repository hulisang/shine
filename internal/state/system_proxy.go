package state

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/sys"
)

// SysProxyStatus reports actual takeover, not the saved preference.
type SysProxyStatus struct {
	Port            int
	Mode            config.SysProxyMode
	PACURL          string
	RecoveryPending bool
}

func (s *AppState) SystemProxyStatus() SysProxyStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proxyStatus
}

func (s *AppState) publishProxyStatus(port int, mode config.SysProxyMode, pacURL string, recoveryPending bool) {
	s.mu.Lock()
	s.proxyStatus = SysProxyStatus{
		Port:            port,
		Mode:            mode,
		PACURL:          pacURL,
		RecoveryPending: recoveryPending,
	}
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
	s.publishProxyStatus(0, "", "", s.proxyRecovery)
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
				s.PushToast(s.T("系统代理", "System Proxy"), saveErr.Error(), ui.ToastError)
			}
		}
		s.PushToast(s.T("系统代理", "System Proxy"), s.T("检测到系统代理在 Shine 外部被修改，已自动停用接管。", "The system proxy was changed outside Shine. Proxy management has been disabled."), ui.ToastWarning)
		return
	}
	s.PushToast(s.T("系统代理", "System Proxy"), err.Error(), ui.ToastError)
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
		s.PushToast(s.T("保存系统代理失败", "Failed to save system proxy settings"), err.Error(), ui.ToastError)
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

// SaveSysProxySettings saves host and bypass rules and reapplies to a verified managed listener.
func (s *AppState) SaveSysProxySettings(host string, bypass []string) bool {
	cfg := s.Store.Config().SysProxy
	return s.SaveSysProxyConfig(cfg.Mode, host, bypass, cfg.PACPort, cfg.PACScript)
}

// SetSysProxyMode persists the Manual/PAC mode selection and reapplies live without spamming a toast on success.
func (s *AppState) SetSysProxyMode(mode config.SysProxyMode) bool {
	if mode != config.SysProxyModePAC {
		mode = config.SysProxyModeManual
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil {
		return false
	}
	if err := s.saveProxyPreferencesLocked(func(c *config.SysProxyConfig) {
		c.Mode = mode
	}); err != nil {
		s.PushToast(s.T("保存系统代理失败", "Failed to save system proxy settings"), err.Error(), ui.ToastError)
		return false
	}
	if s.coreTask == nil {
		s.applyRequestedProxyLocked()
	}
	return true
}

// SaveSysProxyConfig saves full Manual/PAC system proxy settings and reapplies live if enabled.
func (s *AppState) SaveSysProxyConfig(mode config.SysProxyMode, host string, bypass []string, pacPort int, pacScript string) bool {
	if mode != config.SysProxyModePAC {
		mode = config.SysProxyModeManual
	}
	if pacPort < 0 || pacPort > 65535 {
		s.PushToast(s.T("无效 PAC 端口", "Invalid PAC port"), s.T("PAC 监听端口必须在 0 到 65535 之间（0 表示自动分配）。", "PAC port must be between 0 and 65535 (0 assigns a port automatically)."), ui.ToastError)
		return false
	}

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil {
		return false
	}
	if err := s.saveProxyPreferencesLocked(func(c *config.SysProxyConfig) {
		c.Mode = mode
		c.Host = host
		c.Bypass = bypass
		c.PACPort = pacPort
		c.PACScript = pacScript
	}); err != nil {
		s.PushToast(s.T("保存系统代理失败", "Failed to save system proxy settings"), err.Error(), ui.ToastError)
		return false
	}
	s.PushToast(s.T("系统代理", "System Proxy"), s.T("设置已保存。", "Settings saved."), ui.ToastSuccess)
	if s.coreTask == nil {
		s.applyRequestedProxyLocked()
	}
	return true
}

func (s *AppState) ensurePACServerLocked(desiredPort int, script string) (string, error) {
	if s.pacServer != nil && s.pacServer.desiredPort == desiredPort {
		return s.pacServer.updateScript(script), nil
	}
	if s.pacServer != nil {
		s.stopPACServerLocked()
	}
	s.pacServerGen++
	gen := s.pacServerGen
	srv, err := startLocalPACServer(desiredPort, script, func(serveErr error) {
		s.onPACServerUnexpectedStop(gen, serveErr)
	})
	if err != nil {
		return "", err
	}
	s.pacServer = srv
	return srv.url(), nil
}

func (s *AppState) stopPACServerLocked() {
	s.pacServerGen++
	if s.pacServer == nil {
		return
	}
	srv := s.pacServer
	s.pacServer = nil
	srv.stop()
}

func (s *AppState) onPACServerUnexpectedStop(gen uint64, serveErr error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil || s.pacServerGen != gen || s.pacServer == nil {
		return
	}
	s.pacServer = nil
	_ = s.releaseSysProxyLocked()
	msg := s.T("本地 PAC 服务意外停止，已自动恢复系统代理设置。", "The local PAC server stopped unexpectedly. The previous system proxy settings were restored.")
	if serveErr != nil {
		msg = fmt.Sprintf(s.T("本地 PAC 服务意外停止（%v），已自动恢复系统代理设置。", "The local PAC server stopped unexpectedly (%v). The previous system proxy settings were restored."), serveErr)
	}
	s.PushToast(s.T("系统代理", "System Proxy"), msg, ui.ToastWarning)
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

	mode := cfg.Mode
	if mode != config.SysProxyModePAC {
		mode = config.SysProxyModeManual
	}

	if mode == config.SysProxyModePAC {
		script := RenderPACScript(cfg.PACScript, cfg.Host, port, cfg.Bypass)
		pacURL, pacErr := s.ensurePACServerLocked(cfg.PACPort, script)
		if pacErr != nil {
			s.PushToast(s.T("系统代理", "System Proxy"), pacErr.Error(), ui.ToastError)
			return
		}
		err = s.Platform.ApplySysProxy(sys.SysProxySpec{
			Enabled: true,
			Mode:    sys.SysProxyPAC,
			Host:    cfg.Host,
			Port:    port,
			Bypass:  cfg.Bypass,
			PACURL:  pacURL,
		})
		if err != nil {
			s.proxyHold = !errors.Is(err, sys.ErrSysProxyChanged)
			if !s.proxyHold {
				s.stopPACServerLocked()
			}
			s.publishProxyStatus(0, "", "", s.proxyHold)
			s.reportProxyErrorLocked(err)
			return
		}
		s.proxyHold = true
		s.publishProxyStatus(port, config.SysProxyModePAC, pacURL, false)
		return
	}

	err = s.Platform.ApplySysProxy(sys.SysProxySpec{
		Enabled: true,
		Mode:    sys.SysProxyManual,
		Host:    cfg.Host,
		Port:    port,
		Bypass:  cfg.Bypass,
	})
	if err != nil {
		// Other failures may have left a journal for the owning instance to retry.
		s.proxyHold = !errors.Is(err, sys.ErrSysProxyChanged)
		if !s.proxyHold {
			s.stopPACServerLocked()
		}
		s.publishProxyStatus(0, "", "", s.proxyHold)
		s.reportProxyErrorLocked(err)
		return
	}
	s.stopPACServerLocked()
	s.proxyHold = true
	s.publishProxyStatus(port, config.SysProxyModeManual, "", false)
}

func (s *AppState) releaseSysProxyLocked() error {
	if !s.proxyHold {
		s.stopPACServerLocked()
		return nil
	}
	err := s.Platform.ApplySysProxy(sys.SysProxySpec{})
	s.stopPACServerLocked()
	s.proxyHold = err != nil && !errors.Is(err, sys.ErrSysProxyChanged)
	s.publishProxyStatus(0, "", "", s.proxyHold)
	s.reportProxyErrorLocked(err)
	return err
}
