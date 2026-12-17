package state

import (
	"context"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

// TUNStatusSnapshot separates desired TUN preference from actual core runtime state.
type TUNStatusSnapshot struct {
	Desired        bool
	Active         bool
	ActualKnown    bool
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
	elevated := s.CoreStatus.Elevated || s.Platform.IsElevated()
	return TUNStatusSnapshot{
		Desired:        s.Cfg.TUN.Enable,
		Active:         running && s.CoreConfig.TUNEnabled(),
		ActualKnown:    !running || s.CoreConfig.Tun.Enable != nil,
		Elevated:       elevated,
		NeedsElevation: !elevated && !s.Cfg.Core.ExternalMode,
		CoreRunning:    running,
		ExternalMode:   s.Cfg.Core.ExternalMode,
		LastError:      lastErr,
	}
}

// Mihomo starts its controller before applying the TUN configuration.
func waitForTUNActivation(ctx context.Context, cli *mihomo.Client) (mihomo.CoreConfig, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var last mihomo.CoreConfig
	var lastErr error
	for {
		actual, err := cli.GetConfig(ctx)
		if err == nil {
			if actual.TUNEnabled() {
				return actual, nil
			}
			last = actual
		}
		lastErr = err
		select {
		case <-ctx.Done():
			if last.Tun.Enable != nil {
				return last, nil
			}
			return last, lastErr
		case <-ticker.C:
		}
	}
}

// reportTUNActivation reports the activation outcome separately from the core or profile outcome.
func (s *AppState) reportTUNActivation(actual mihomo.CoreConfig, err error) bool {
	if err != nil || actual.Tun.Enable == nil {
		s.setTUNLastError("")
		msg := s.T("Mihomo 未返回虚拟网卡启用状态。", "Mihomo did not report whether TUN is enabled.")
		if err != nil {
			msg = s.T("无法验证虚拟网卡状态：", "Could not verify the TUN status: ") + err.Error()
		}
		s.PushToast(s.T("虚拟网卡状态未验证", "TUN status not verified"), msg, ui.ToastWarning)
		return false
	}
	if !actual.TUNEnabled() {
		msg := s.T("Mihomo 未能启用虚拟网卡，请检查内核日志和虚拟网卡配置。", "Mihomo could not enable TUN; check the core log and the TUN settings.")
		s.setTUNLastError(msg)
		s.PushToast(s.T("启用虚拟网卡失败", "Failed to enable TUN"), msg, ui.ToastError)
		return false
	}
	s.setTUNLastError("")
	return true
}

// SaveDNSSettings persists DNS & hosts overrides and reloads the managed core if running.
func (s *AppState) SaveDNSSettings(dns config.DNSSettings) error {
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.DNS = dns
	}); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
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
	s.ConfigRev++
	s.queueProfileApply(false)
	return nil
}

// SetTUNEnabled toggles desired TUN state and applies or restarts the managed sidecar as needed.
func (s *AppState) SetTUNEnabled(enabled bool) {
	tun := s.Store.Config().TUN
	tun.Enable = enabled
	if err := s.SaveTUNSettings(tun); err != nil {
		s.PushToast(s.T("保存虚拟网卡设置失败", "Failed to save TUN settings"), err.Error(), ui.ToastError)
	}
}

// SaveTUNSettings persists TUN parameters and reloads or restarts the managed sidecar with elevation.
func (s *AppState) SaveTUNSettings(tun config.TUNSettings) error {
	s.lifecycleMu.Lock()
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.TUN = tun
	}); err != nil {
		s.lifecycleMu.Unlock()
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	s.setTUNLastError("")
	runningManaged := s.managedSession != 0 && s.coreTask == nil
	st := s.manager.Status()
	s.lifecycleMu.Unlock()

	if s.Cfg.Core.ExternalMode {
		s.PushToast(s.T("虚拟网卡设置已保存", "TUN settings saved"), s.T("虚拟网卡托管设置仅对内置内核生效（当前为外部控制器模式）。", "Managed TUN settings only apply to the bundled core (external controller mode is on)."), ui.ToastInfo)
		return nil
	}

	if !runningManaged {
		return nil
	}
	if tun.Enable && !st.Elevated && !s.Platform.IsElevated() {
		// Elevating the managed sidecar requires launching an elevated mihomo child (UAC on Windows).
		s.StartCoreAsync()
		return nil
	}
	s.queueProfileApply(false)
	return nil
}
