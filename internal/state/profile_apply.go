package state

import (
	"context"
	"errors"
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
	Uncertain bool
}

// ActivateProfile saves the selection separately from the running configuration.
func (s *AppState) ActivateProfile(id string) {
	if err := s.Store.Update(func(c *config.AppConfig) { c.ActiveProfile = id }); err != nil {
		s.PushToast("Select Profile Failed", err.Error(), ui.ToastError)
		return
	}
	s.Cfg = s.Store.Config()
	s.queueProfileApply(false)
}

func (s *AppState) CreateLocalProfile(name string) (config.ProfileMeta, error) {
	meta, err := s.Store.CreateLocalProfile(name, nil)
	if err != nil {
		return config.ProfileMeta{}, err
	}
	s.Cfg = s.Store.Config()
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
		if st.State != mihomo.StateRunning || st.Session != s.managedSession || cli == nil || s.profileApply.Uncertain {
			if s.profileApply.Uncertain {
				s.PushToast("Profile Not Reloaded", s.profileApply.LastError, ui.ToastWarning)
			} else {
				s.reportUnavailableApply(manual, st.State)
			}
			s.profileApply.Pending = false
			s.postProfileApplyLocked()
			s.lifecycleMu.Unlock()
			continue
		}

		// Read the latest saved selection after acquiring runtimeMu. Pending requests
		// coalesce; no goroutine keeps an older selection to apply out of order.
		cfg := s.Store.Config()
		ep := s.managedEndpoint
		cfg.Core.MixedPort = s.managedProxyPort
		cfg.Core.ControllerAddr, cfg.Core.Secret, cfg.Core.UseIPC = ep.Addr, ep.Secret, ep.IPCPath != ""
		s.lifecycleMu.Unlock()

		data, err := s.Store.BuildRuntimeConfig(cfg, ep.IPCPath)
		uncertain := false
		var checkedConfig *mihomo.CoreConfig
		var tunCheckErr error
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			err = cli.ReloadConfig(ctx, data)
			cancel()
			uncertain = err != nil && !errors.Is(err, mihomo.ErrConfigRejected)
			if err == nil && cfg.TUN.Enable {
				checkCtx, cancelCheck := context.WithTimeout(context.Background(), 2*time.Second)
				actual, checkErr := cli.GetConfig(checkCtx)
				cancelCheck()
				if checkErr != nil {
					actual = mihomo.CoreConfig{}
				}
				checkedConfig, tunCheckErr = &actual, checkErr
			}
		}

		s.lifecycleMu.Lock()
		if live := s.manager.Status(); s.shutdownDone == nil && live.State == mihomo.StateRunning && live.Session == st.Session && s.managedSession == st.Session {
			if err == nil {
				err = s.Store.WriteRuntimeConfig(data)
				uncertain = err != nil
			}
			if err != nil {
				if uncertain {
					// A canceled request can still finish in Mihomo. Do not send another
					// configuration to this process until it is restarted.
					s.profileApply = ProfileApplySnapshot{Uncertain: true, LastError: "Restart the managed core before applying another profile. " + err.Error()}
				} else {
					s.profileApply.LastError = err.Error()
				}
				s.PushToast("Reload Failed", s.profileApply.LastError, ui.ToastError)
			} else {
				s.profileApply = appliedProfile(cfg)
				s.refreshAllAsync(checkedConfig)
				if !s.profilePending && (checkedConfig == nil || (s.Store.Config().TUN.Enable && s.reportTUNActivation(*checkedConfig, tunCheckErr))) {
					s.PushToast("Config Reloaded", s.profileApply.Name, ui.ToastSuccess)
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
	msg := "Start the managed core to apply the selected profile."
	if coreState == mihomo.StateExternal {
		msg = "Local profiles are not applied to external controllers."
	}
	s.PushToast("Profile Not Reloaded", msg, ui.ToastWarning)
}

func appliedProfile(cfg config.AppConfig) ProfileApplySnapshot {
	for _, p := range cfg.Profiles {
		if p.ID == cfg.ActiveProfile {
			return ProfileApplySnapshot{Applied: true, ID: p.ID, Name: p.Name, UpdatedAt: p.UpdatedAt}
		}
	}
	if cfg.ActiveProfile == "" {
		return ProfileApplySnapshot{Applied: true, Name: "Built-in blank profile"}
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
