package state

import (
	"context"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
)

// IsOverrideBusy reports whether an override (or "__import__") currently has an in-flight download.
func (s *AppState) IsOverrideBusy(id string) bool {
	return s.BusyOverrides[id]
}

// CreateLocalOverride creates a new local YAML override (using DefaultBlankOverrideYAML if content is empty).
func (s *AppState) CreateLocalOverride(name string, content []byte, global bool) (config.OverrideMeta, error) {
	if len(strings.TrimSpace(string(content))) == 0 {
		content = []byte(config.DefaultBlankOverrideYAML)
	}
	meta, err := s.Store.CreateOverride(name, content, global)
	if err != nil {
		return config.OverrideMeta{}, err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if global {
		s.queueProfileApply(false)
	}
	return meta, nil
}

// ImportLocalOverride imports an external YAML file as a local override.
func (s *AppState) ImportLocalOverride(name string, content []byte, global bool) (config.OverrideMeta, error) {
	meta, err := s.Store.CreateOverride(name, content, global)
	if err != nil {
		return config.OverrideMeta{}, err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if global {
		s.queueProfileApply(false)
	}
	return meta, nil
}

// DownloadOverrideAsync imports or refreshes a remote YAML override URL.
// Concurrent requests for the same override ID (or import slot) are deduplicated.
func (s *AppState) DownloadOverrideAsync(rawURL, name, existingID string, global bool) {
	key := existingID
	if key == "" {
		key = "__import__"
	}
	s.mu.Lock()
	if _, busy := s.inFlightOverrides[key]; busy {
		s.mu.Unlock()
		return
	}
	s.inFlightOverrides[key] = struct{}{}
	s.inDirtyOvBusy = true
	s.mu.Unlock()

	s.BusyOverrides[key] = true

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.inFlightOverrides, key)
			s.inDirtyOvBusy = true
			s.dirtyCfg = true
			s.mu.Unlock()
			s.wake()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		meta, err := s.Store.DownloadOverride(ctx, rawURL, name, existingID, global)
		if err != nil {
			title := "导入覆写失败"
			if existingID != "" {
				title = "更新覆写失败"
			}
			s.PushToast(title, err.Error(), ui.ToastError)
			return
		}
		title := "已导入覆写"
		if existingID != "" {
			title = "覆写已更新"
		}
		s.PushToast(title, meta.Name, ui.ToastSuccess)
		cfg := s.Store.Config()
		if meta.Enabled && overrideAffectsActiveProfile(cfg, meta.ID) {
			s.queueProfileApply(false)
		}
	}()
}

// SaveOverrideYAML saves edited override YAML and reloads the managed core when active.
func (s *AppState) SaveOverrideYAML(id, content string) error {
	if err := s.Store.SaveOverrideYAML(id, content); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if overrideEnabled(s.Cfg, id) && overrideAffectsActiveProfile(s.Cfg, id) {
		s.queueProfileApply(false)
	}
	return nil
}

// RenameOverride updates an override's display name.
func (s *AppState) RenameOverride(id, name string) error {
	if err := s.Store.RenameOverride(id, name); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	return nil
}

// DeleteOverride removes an override and reloads the managed core if it was affecting the active profile.
func (s *AppState) DeleteOverride(id string) error {
	prev := s.Store.Config()
	affected := overrideEnabled(prev, id) && overrideAffectsActiveProfile(prev, id)
	if err := s.Store.DeleteOverride(id); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if affected {
		s.queueProfileApply(false)
	}
	return nil
}

// SetOverrideEnabled toggles an override's enabled state and reloads the managed core if active.
func (s *AppState) SetOverrideEnabled(id string, enabled bool) error {
	if err := s.Store.SetOverrideEnabled(id, enabled); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if overrideAffectsActiveProfile(s.Cfg, id) {
		s.queueProfileApply(false)
	}
	return nil
}

// SetOverrideGlobal adds or removes an override from GlobalOverrides and reloads when enabled.
func (s *AppState) SetOverrideGlobal(id string, global bool) error {
	if err := s.Store.SetOverrideGlobal(id, global); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if overrideEnabled(s.Cfg, id) {
		s.queueProfileApply(false)
	}
	return nil
}

// MoveGlobalOverride moves a global override up (-1) or down (+1) and reloads the managed core.
func (s *AppState) MoveGlobalOverride(id string, delta int) error {
	if err := s.Store.MoveGlobalOverride(id, delta); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	s.queueProfileApply(false)
	return nil
}

// SetProfileOverrides replaces a profile's bound override list and reloads if it is the active profile.
func (s *AppState) SetProfileOverrides(profileID string, ids []string) error {
	if err := s.Store.SetProfileOverrides(profileID, ids); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if s.Cfg.ActiveProfile == profileID {
		s.queueProfileApply(false)
	}
	return nil
}

// MoveProfileOverride moves a profile-bound override up (-1) or down (+1) and reloads if active.
func (s *AppState) MoveProfileOverride(profileID, overrideID string, delta int) error {
	if err := s.Store.MoveProfileOverride(profileID, overrideID, delta); err != nil {
		return err
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if s.Cfg.ActiveProfile == profileID {
		s.queueProfileApply(false)
	}
	return nil
}

// EffectiveConfigPreview builds the exact base vs effective runtime YAML for diff preview,
// matching the parameters Shine sends to Mihomo (with credentials redacted when maskSecrets is true).
func (s *AppState) EffectiveConfigPreview(maskSecrets bool) (config.EffectiveConfigPreview, error) {
	cfg := s.Store.Config()
	ipcPath := ""

	s.lifecycleMu.Lock()
	runningManaged := s.managedSession != 0
	ep := s.managedEndpoint
	proxyPort := s.managedProxyPort
	s.lifecycleMu.Unlock()

	if runningManaged {
		cfg.Core.MixedPort = proxyPort
		cfg.Core.ControllerAddr = ep.Addr
		cfg.Core.Secret = ep.Secret
		cfg.Core.UseIPC = ep.IPCPath != ""
		ipcPath = ep.IPCPath
	} else if cfg.Core.UseIPC && s.Platform != nil {
		ipcPath = s.Platform.DefaultIPCPath()
	}

	return s.Store.BuildEffectiveConfigPreview(cfg, ipcPath, maskSecrets)
}

func overrideEnabled(cfg config.AppConfig, id string) bool {
	for _, ov := range cfg.Overrides {
		if ov.ID == id {
			return ov.Enabled
		}
	}
	return false
}

func overrideAffectsActiveProfile(cfg config.AppConfig, id string) bool {
	for _, gid := range cfg.GlobalOverrides {
		if gid == id {
			return true
		}
	}
	if cfg.ActiveProfile == "" {
		return false
	}
	for _, p := range cfg.Profiles {
		if p.ID == cfg.ActiveProfile {
			for _, pid := range p.Overrides {
				if pid == id {
					return true
				}
			}
			break
		}
	}
	return false
}
