package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DefaultBlankProfileYAML is used when creating an empty local profile or when no profile is active.
const DefaultBlankProfileYAML = `mixed-port: 7890
allow-lan: false
mode: rule
log-level: info
proxies: []
proxy-groups:
  - name: PROXY
    type: select
    proxies:
      - DIRECT
rules:
  - MATCH,PROXY
`

// SubscriptionInfo holds parsed subscription-userinfo HTTP header metrics.
type SubscriptionInfo struct {
	Upload   int64
	Download int64
	Total    int64
	Expire   int64
}

// ParseSubscriptionUserinfo parses Mihomo/Clash standard "upload=...; download=...; total=...; expire=..." headers.
func ParseSubscriptionUserinfo(header string) SubscriptionInfo {
	var info SubscriptionInfo
	for _, part := range strings.Split(header, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		v, err := strconv.ParseInt(strings.TrimSpace(kv[1]), 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "upload":
			info.Upload = v
		case "download":
			info.Download = v
		case "total":
			info.Total = v
		case "expire":
			info.Expire = v
		}
	}
	return info
}

// ValidateYAML verifies that content is a valid non-empty YAML mapping suitable for a Mihomo profile.
func ValidateYAML(content []byte) error {
	_, err := ParseYAMLDocument(content, false)
	return err
}

// ValidateOverrideYAML verifies that content is valid YAML suitable for an override (mapping or empty).
func ValidateOverrideYAML(content []byte) error {
	_, err := ParseYAMLDocument(content, true)
	return err
}

// DownloadProfile fetches a remote subscription URL, validates its YAML, and saves/updates it in Store.
func (s *Store) DownloadProfile(ctx context.Context, rawURL, customName string, existingID string) (ProfileMeta, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ProfileMeta{}, errors.New("subscription URL must start with http:// or https://")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ProfileMeta{}, err
	}
	req.Header.Set("User-Agent", "clash.meta/1.19.0 shine/0.1.0")

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ProfileMeta{}, fmt.Errorf("fetch subscription: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ProfileMeta{}, fmt.Errorf("subscription returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return ProfileMeta{}, fmt.Errorf("read subscription body: %w", err)
	}
	if err := ValidateYAML(body); err != nil {
		return ProfileMeta{}, err
	}

	info := ParseSubscriptionUserinfo(resp.Header.Get("Subscription-Userinfo"))
	name := strings.TrimSpace(customName)
	if name == "" {
		name = extractFilename(resp.Header.Get("Content-Disposition"))
	}
	if name == "" {
		base := path.Base(u.Path)
		if base != "" && base != "/" && base != "." {
			name = strings.TrimSuffix(base, path.Ext(base))
		} else {
			name = u.Host
		}
	}

	id := existingID
	if id == "" {
		id = NewID()
	}
	if err := writeStaged(s.ProfilePath(id), body); err != nil {
		return ProfileMeta{}, fmt.Errorf("write profile yaml: %w", err)
	}

	meta := ProfileMeta{
		ID:        id,
		Name:      name,
		Type:      "remote",
		URL:       u.String(),
		UpdatedAt: time.Now(),
		Upload:    info.Upload,
		Download:  info.Download,
		Total:     info.Total,
		Expire:    info.Expire,
		HomeURL:   resp.Header.Get("Profile-Web-Page-Url"),
	}
	if iv := resp.Header.Get("Profile-Update-Interval"); iv != "" {
		if hrs, err := strconv.Atoi(strings.TrimSpace(iv)); err == nil && hrs > 0 {
			meta.UpdateMinutes = hrs * 60
		}
	}

	err = s.Update(func(cfg *AppConfig) {
		updated := false
		for i := range cfg.Profiles {
			if cfg.Profiles[i].ID == id {
				if customName == "" && cfg.Profiles[i].Name != "" {
					meta.Name = cfg.Profiles[i].Name
				}
				if meta.HomeURL == "" {
					meta.HomeURL = cfg.Profiles[i].HomeURL
				}
				// The response header seeds new subscriptions; refreshes keep the saved schedule, including Off.
				meta.UpdateMinutes = cfg.Profiles[i].UpdateMinutes
				meta.Overrides = append([]string(nil), cfg.Profiles[i].Overrides...)
				cfg.Profiles[i] = meta
				updated = true
				break
			}
		}
		if !updated {
			cfg.Profiles = append(cfg.Profiles, meta)
		}
		if cfg.ActiveProfile == "" {
			cfg.ActiveProfile = id
		}
	})
	return meta, err
}

// CreateLocalProfile saves a local YAML profile (using blank default if content is empty).
func (s *Store) CreateLocalProfile(name string, content []byte) (ProfileMeta, error) {
	if len(strings.TrimSpace(string(content))) == 0 {
		content = []byte(DefaultBlankProfileYAML)
	}
	if err := ValidateYAML(content); err != nil {
		return ProfileMeta{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Local Profile"
	}
	id := NewID()
	if err := writeStaged(s.ProfilePath(id), content); err != nil {
		return ProfileMeta{}, err
	}
	meta := ProfileMeta{
		ID:        id,
		Name:      name,
		Type:      "local",
		UpdatedAt: time.Now(),
	}
	err := s.Update(func(cfg *AppConfig) {
		cfg.Profiles = append(cfg.Profiles, meta)
		if cfg.ActiveProfile == "" {
			cfg.ActiveProfile = id
		}
	})
	return meta, err
}

// ImportLocalProfile validates and saves an imported local YAML file as a profile.
// Unlike CreateLocalProfile, empty content is rejected instead of substituted with a blank template.
func (s *Store) ImportLocalProfile(name string, content []byte) (ProfileMeta, error) {
	if err := ValidateYAML(content); err != nil {
		return ProfileMeta{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Imported Profile"
	}
	id := NewID()
	if err := writeStaged(s.ProfilePath(id), content); err != nil {
		return ProfileMeta{}, err
	}
	meta := ProfileMeta{
		ID:        id,
		Name:      name,
		Type:      "local",
		UpdatedAt: time.Now(),
	}
	err := s.Update(func(cfg *AppConfig) {
		cfg.Profiles = append(cfg.Profiles, meta)
		if cfg.ActiveProfile == "" {
			cfg.ActiveProfile = id
		}
	})
	return meta, err
}

// UpdateProfileSchedule updates a profile's display name and auto-update interval (minutes; 0 disables).
func (s *Store) UpdateProfileSchedule(id, name string, updateMinutes int) error {
	if updateMinutes < 0 {
		updateMinutes = 0
	}
	name = strings.TrimSpace(name)
	var found bool
	err := s.Update(func(cfg *AppConfig) {
		for i := range cfg.Profiles {
			if cfg.Profiles[i].ID == id {
				if name != "" {
					cfg.Profiles[i].Name = name
				}
				cfg.Profiles[i].UpdateMinutes = updateMinutes
				found = true
				break
			}
		}
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("profile %q not found", id)
	}
	return nil
}

// ReadProfileYAML loads the raw YAML text of a profile.
func (s *Store) ReadProfileYAML(id string) (string, error) {
	b, err := os.ReadFile(s.ProfilePath(id))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SaveProfileYAML validates and writes edited YAML text back to a profile.
func (s *Store) SaveProfileYAML(id, content string) error {
	if err := ValidateYAML([]byte(content)); err != nil {
		return err
	}
	if err := writeStaged(s.ProfilePath(id), []byte(content)); err != nil {
		return err
	}
	return s.Update(func(cfg *AppConfig) {
		for i := range cfg.Profiles {
			if cfg.Profiles[i].ID == id {
				cfg.Profiles[i].UpdatedAt = time.Now()
				break
			}
		}
	})
}

// DeleteProfile removes a profile and its YAML file.
func (s *Store) DeleteProfile(id string) error {
	_ = os.Remove(s.ProfilePath(id))
	return s.Update(func(cfg *AppConfig) {
		out := make([]ProfileMeta, 0, len(cfg.Profiles))
		for _, p := range cfg.Profiles {
			if p.ID != id {
				out = append(out, p)
			}
		}
		cfg.Profiles = out
		if cfg.ActiveProfile == id {
			if len(out) > 0 {
				cfg.ActiveProfile = out[0].ID
			} else {
				cfg.ActiveProfile = ""
			}
		}
	})
}

// CreateOverride saves a YAML override file and optionally appends it to GlobalOverrides.
func (s *Store) CreateOverride(name string, content []byte, global bool) (OverrideMeta, error) {
	if err := ValidateOverrideYAML(content); err != nil {
		return OverrideMeta{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Override"
	}
	id := NewID()
	if err := writeStaged(s.OverridePath(id), content); err != nil {
		return OverrideMeta{}, err
	}
	meta := OverrideMeta{
		ID:        id,
		Name:      name,
		Enabled:   true,
		UpdatedAt: time.Now(),
	}
	err := s.Update(func(cfg *AppConfig) {
		cfg.Overrides = append(cfg.Overrides, meta)
		if global {
			cfg.GlobalOverrides = append(cfg.GlobalOverrides, id)
		}
	})
	return meta, err
}

// ReadOverrideYAML loads the raw YAML text of an override.
func (s *Store) ReadOverrideYAML(id string) (string, error) {
	b, err := os.ReadFile(s.OverridePath(id))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SaveOverrideYAML validates and writes edited YAML text back to an override.
func (s *Store) SaveOverrideYAML(id, content string) error {
	if err := ValidateOverrideYAML([]byte(content)); err != nil {
		return err
	}
	if err := writeStaged(s.OverridePath(id), []byte(content)); err != nil {
		return err
	}
	return s.Update(func(cfg *AppConfig) {
		for i := range cfg.Overrides {
			if cfg.Overrides[i].ID == id {
				cfg.Overrides[i].UpdatedAt = time.Now()
				break
			}
		}
	})
}

// DeleteOverride removes an override file, its metadata, and all global/profile bindings.
func (s *Store) DeleteOverride(id string) error {
	_ = os.Remove(s.OverridePath(id))
	return s.Update(func(cfg *AppConfig) {
		overrides := make([]OverrideMeta, 0, len(cfg.Overrides))
		for _, ov := range cfg.Overrides {
			if ov.ID != id {
				overrides = append(overrides, ov)
			}
		}
		cfg.Overrides = overrides
		cfg.GlobalOverrides = removeString(cfg.GlobalOverrides, id)
		for i := range cfg.Profiles {
			cfg.Profiles[i].Overrides = removeString(cfg.Profiles[i].Overrides, id)
		}
	})
}

// SetOverrideEnabled enables or disables an override without removing its order or bindings.
func (s *Store) SetOverrideEnabled(id string, enabled bool) error {
	return s.Update(func(cfg *AppConfig) {
		for i := range cfg.Overrides {
			if cfg.Overrides[i].ID == id {
				cfg.Overrides[i].Enabled = enabled
				break
			}
		}
	})
}

// SetGlobalOverrides replaces the ordered list of global override IDs.
func (s *Store) SetGlobalOverrides(ids []string) error {
	return s.Update(func(cfg *AppConfig) {
		cfg.GlobalOverrides = append([]string(nil), ids...)
	})
}

// SetProfileOverrides replaces the ordered list of override IDs bound to a profile.
func (s *Store) SetProfileOverrides(profileID string, ids []string) error {
	return s.Update(func(cfg *AppConfig) {
		for i := range cfg.Profiles {
			if cfg.Profiles[i].ID == profileID {
				cfg.Profiles[i].Overrides = append([]string(nil), ids...)
				break
			}
		}
	})
}

func removeString(in []string, target string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != target {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// BuildRuntimeConfig merges the five managed layers (profile -> global overrides ->
// active profile overrides -> explicit user settings -> Shine managed fields)
// without writing work/config.yaml.
func (s *Store) BuildRuntimeConfig(cfg AppConfig, ipcPath string) ([]byte, error) {
	baseBytes := []byte(DefaultBlankProfileYAML)
	if cfg.ActiveProfile != "" {
		var err error
		baseBytes, err = os.ReadFile(s.ProfilePath(cfg.ActiveProfile))
		if err != nil {
			return nil, fmt.Errorf("read active profile %q: %w", cfg.ActiveProfile, err)
		}
	}
	baseDoc, err := ParseYAMLDocument(baseBytes, false)
	if err != nil {
		return nil, fmt.Errorf("active profile YAML: %w", err)
	}

	overrideByID := make(map[string]OverrideMeta, len(cfg.Overrides))
	for _, ov := range cfg.Overrides {
		overrideByID[ov.ID] = ov
	}

	appliedOverrideIDs := make(map[string]struct{})
	loadOverrideLayer := func(ids []string, layerName string) ([]map[string]any, error) {
		if len(ids) == 0 {
			return nil, nil
		}
		docs := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, seen := appliedOverrideIDs[id]; seen {
				continue
			}
			meta, ok := overrideByID[id]
			if !ok {
				return nil, fmt.Errorf("%s override %q not found", layerName, id)
			}
			appliedOverrideIDs[id] = struct{}{}
			if !meta.Enabled {
				continue
			}
			raw, err := os.ReadFile(s.OverridePath(id))
			if err != nil {
				return nil, fmt.Errorf("read %s override %q (%s): %w", layerName, meta.Name, id, err)
			}
			doc, err := ParseYAMLDocument(raw, true)
			if err != nil {
				return nil, fmt.Errorf("%s override %q (%s): %w", layerName, meta.Name, id, err)
			}
			docs = append(docs, doc)
		}
		return docs, nil
	}

	globalDocs, err := loadOverrideLayer(cfg.GlobalOverrides, "global")
	if err != nil {
		return nil, err
	}

	var profileOverrideIDs []string
	if cfg.ActiveProfile != "" {
		for _, p := range cfg.Profiles {
			if p.ID == cfg.ActiveProfile {
				profileOverrideIDs = p.Overrides
				break
			}
		}
	}
	profileDocs, err := loadOverrideLayer(profileOverrideIDs, "profile")
	if err != nil {
		return nil, err
	}

	mergedDoc := MergeRuntimeLayers(
		baseDoc,
		globalDocs,
		profileDocs,
		cfg.UserPatchMap(),
		ManagedRuntimeFields{
			ControllerAddr: cfg.Core.ControllerAddr,
			Secret:         cfg.Core.Secret,
			UseIPC:         cfg.Core.UseIPC,
			IPCPath:        ipcPath,
			MixedPort:      cfg.Core.MixedPort,
			TUN:            cfg.TUN.ManagedFields(),
		},
	)

	merged, err := yaml.Marshal(mergedDoc)
	if err != nil {
		return nil, fmt.Errorf("marshal runtime config: %w", err)
	}
	return merged, nil
}

// WriteRuntimeConfig replaces the runtime config only after the complete data is staged.
func (s *Store) WriteRuntimeConfig(data []byte) error {
	if err := writeStaged(s.RuntimeConfigPath(), data); err != nil {
		return fmt.Errorf("write runtime config: %w", err)
	}
	return nil
}

func writeStaged(filename string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(filename), "."+filepath.Base(filename)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filename)
}

func extractFilename(cd string) string {
	if cd == "" {
		return ""
	}
	// Handle filename*=UTF-8''... first, then filename="..."
	for _, part := range strings.Split(cd, ";") {
		p := strings.TrimSpace(part)
		low := strings.ToLower(p)
		if strings.HasPrefix(low, "filename*=") {
			val := p[len("filename*="):]
			if idx := strings.Index(val, "''"); idx >= 0 {
				if decoded, err := url.QueryUnescape(val[idx+2:]); err == nil {
					return strings.TrimSuffix(strings.TrimSpace(decoded), ".yaml")
				}
			}
		}
	}
	for _, part := range strings.Split(cd, ";") {
		p := strings.TrimSpace(part)
		low := strings.ToLower(p)
		if strings.HasPrefix(low, "filename=") {
			val := strings.Trim(p[len("filename="):], `"' `)
			if decoded, err := url.QueryUnescape(val); err == nil {
				val = decoded
			}
			val = strings.TrimSuffix(val, ".yaml")
			val = strings.TrimSuffix(val, ".yml")
			return val
		}
	}
	return ""
}
