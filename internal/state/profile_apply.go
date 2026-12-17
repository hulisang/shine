package state

import (
	"context"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

// ProfileApplySnapshot describes the profile confirmed by the current managed session.
type ProfileApplySnapshot struct {
	Applied   bool
	ID        string
	Name      string
	UpdatedAt time.Time
	Pending   bool
	LastError string
}

// ActivateProfile saves the selection separately from the running configuration.
func (s *AppState) ActivateProfile(id string) {
	if err := s.Store.Update(func(c *config.AppConfig) { c.ActiveProfile = id }); err != nil {
		s.PushToast(s.T("切换订阅失败", "Failed to switch profiles"), err.Error(), ui.ToastError)
		return
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	s.queueProfileApply(false)
}

func (s *AppState) CreateLocalProfile(name string) (config.ProfileMeta, error) {
	meta, err := s.Store.CreateLocalProfile(name, nil)
	if err != nil {
		return config.ProfileMeta{}, err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if s.Cfg.ActiveProfile == meta.ID {
		s.queueProfileApply(false)
	}
	return meta, nil
}

// ImportLocalProfile imports an external local YAML file as a new local profile.
func (s *AppState) ImportLocalProfile(name string, content []byte) (config.ProfileMeta, error) {
	meta, err := s.Store.ImportLocalProfile(name, content)
	if err != nil {
		return config.ProfileMeta{}, err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if s.Cfg.ActiveProfile == meta.ID {
		s.queueProfileApply(false)
	}
	return meta, nil
}

// UpdateProfileSchedule updates a profile's display name and scheduled auto-update interval.
func (s *AppState) UpdateProfileSchedule(id, name string, updateMinutes int) error {
	if err := s.Store.UpdateProfileSchedule(id, name, updateMinutes); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	return nil
}

func (s *AppState) SaveProfileYAML(id, content string) error {
	if err := s.Store.SaveProfileYAML(id, content); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if s.Cfg.ActiveProfile == id {
		s.queueProfileApply(false)
	}
	return nil
}

func (s *AppState) DeleteProfile(id string) error {
	selected := s.Store.Config().ActiveProfile
	if err := s.Store.DeleteProfile(id); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if s.Cfg.ActiveProfile != selected {
		s.queueProfileApply(false)
	}
	return nil
}

// ReloadActiveProfileAsync queues an explicit apply to a managed core.
func (s *AppState) ReloadActiveProfileAsync() {
	s.queueProfileApply(true)
}

func (s *AppState) queueProfileApply(manual bool) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil {
		return
	}
	if s.coreTask == nil && s.managedSession == 0 {
		s.reportUnavailableApply(manual, s.manager.Status().State)
		return
	}
	s.profilePending = true
	s.profileManual = s.profileManual || manual
	s.profileApply.Pending = true
	s.postProfileApplyLocked()
	s.startProfileTaskLocked()
}

func (s *AppState) startProfileTaskLocked() {
	if s.profilePending && s.profileTask == nil && s.coreTask == nil && s.shutdownDone == nil {
		s.profileTask = make(chan struct{})
		go s.applyProfiles()
	}
}

func (s *AppState) applyProfiles() {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	for {
		s.lifecycleMu.Lock()
		if !s.profilePending || s.coreTask != nil || s.shutdownDone != nil {
			close(s.profileTask)
			s.profileTask = nil
			s.lifecycleMu.Unlock()
			return
		}
		manual := s.profileManual
		s.profilePending, s.profileManual = false, false
		st, cli := s.manager.Status(), s.manager.Client()
		if st.State != mihomo.StateRunning || st.Session != s.managedSession || cli == nil {
			s.reportUnavailableApply(manual, st.State)
			s.profileApply.Pending = false
			s.postProfileApplyLocked()
			s.lifecycleMu.Unlock()
			continue
		}

		ep := s.managedEndpoint
		proxyPort := s.managedProxyPort
		s.lifecycleMu.Unlock()

		// Hold corePatchMu while reading Store.Config() and issuing PUT /configs so full
		// reloads and interactive PATCH updates (e.g. Allow LAN) share one total order.
		s.corePatchMu.Lock()
		cfg := s.Store.Config()
		cfg.Core.MixedPort = proxyPort
		cfg.Core.ControllerAddr, cfg.Core.Secret, cfg.Core.UseIPC = ep.Addr, ep.Secret, ep.IPCPath != ""
		data, err := s.Store.BuildRuntimeConfig(cfg, ep.IPCPath)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			err = cli.ReloadConfig(ctx, data)
			cancel()
		}
		s.corePatchMu.Unlock()

		var checkedConfig *mihomo.CoreConfig
		var tunCheckErr error
		if err == nil && cfg.TUN.Enable {
			checkCtx, cancelCheck := context.WithTimeout(context.Background(), 2*time.Second)
			actual, checkErr := cli.GetConfig(checkCtx)
			cancelCheck()
			if checkErr != nil {
				actual = mihomo.CoreConfig{}
			}
			checkedConfig, tunCheckErr = &actual, checkErr
		}

		s.lifecycleMu.Lock()
		if live := s.manager.Status(); s.shutdownDone == nil && live.State == mihomo.StateRunning && live.Session == st.Session && s.managedSession == st.Session {
			if err != nil {
				s.profileApply.LastError = err.Error()
				s.PushToast(s.T("重载配置失败", "Failed to reload the configuration"), s.profileApply.LastError, ui.ToastError)
			} else {
				s.profileApply = appliedProfile(cfg)
				s.refreshAllAsync(checkedConfig)
				writeErr := s.Store.WriteRuntimeConfig(data)
				if writeErr != nil {
					s.profileApply.LastError = writeErr.Error()
					s.PushToast(s.T("保存运行时配置失败", "Failed to save the runtime configuration"), writeErr.Error(), ui.ToastWarning)
				}
				tunOK := true
				if !s.profilePending && checkedConfig != nil {
					tunOK = s.Store.Config().TUN.Enable && s.reportTUNActivation(*checkedConfig, tunCheckErr)
				}
				if writeErr == nil && !s.profilePending && tunOK {
					s.PushToast(s.T("配置已重载", "Configuration reloaded"), s.profileApply.Name, ui.ToastSuccess)
				}
			}
		}
		s.profileApply.Pending = s.profilePending
		s.postProfileApplyLocked()
		s.lifecycleMu.Unlock()
	}
}

func (s *AppState) reportUnavailableApply(manual bool, coreState mihomo.CoreState) {
	if !manual {
		return
	}
	msg := s.T("请先启动内置内核以应用当前订阅。", "Start the bundled core to apply this profile.")
	if coreState == mihomo.StateExternal {
		msg = s.T("外部控制器模式下不会应用本地订阅配置。", "Local profiles are not applied in external controller mode.")
	}
	s.PushToast(s.T("未重载订阅配置", "Profile was not applied"), msg, ui.ToastWarning)
}

func appliedProfile(cfg config.AppConfig) ProfileApplySnapshot {
	for _, p := range cfg.Profiles {
		if p.ID == cfg.ActiveProfile {
			return ProfileApplySnapshot{Applied: true, ID: p.ID, Name: p.Name, UpdatedAt: p.UpdatedAt}
		}
	}
	if cfg.ActiveProfile == "" {
		return ProfileApplySnapshot{Applied: true, Name: "内置空白配置"}
	}
	return ProfileApplySnapshot{Applied: true, ID: cfg.ActiveProfile, Name: cfg.ActiveProfile}
}

func (s *AppState) postProfileApplyLocked() {
	snapshot := s.profileApply
	s.mu.Lock()
	s.inProfileApply = &snapshot
	s.mu.Unlock()
	s.wake()
}
