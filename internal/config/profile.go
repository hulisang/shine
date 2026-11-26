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

// ValidateYAML verifies that content is a valid YAML mapping suitable for Mihomo.
func ValidateYAML(content []byte) error {
	_, err := parseProfileYAML(content)
	return err
}

func parseProfileYAML(content []byte) (map[string]any, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("invalid YAML: %w", err)
	}
	if len(doc) == 0 {
		return nil, errors.New("profile YAML is empty or not a mapping")
	}
	return doc, nil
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

// BuildRuntimeConfig merges the selected profile with Shine's core settings without writing it.
func (s *Store) BuildRuntimeConfig(cfg AppConfig, ipcPath string) ([]byte, error) {
	baseBytes := []byte(DefaultBlankProfileYAML)
	if cfg.ActiveProfile != "" {
		var err error
		baseBytes, err = os.ReadFile(s.ProfilePath(cfg.ActiveProfile))
		if err != nil {
			return nil, fmt.Errorf("read active profile %q: %w", cfg.ActiveProfile, err)
		}
	}
	doc, err := parseProfileYAML(baseBytes)
	if err != nil {
		return nil, fmt.Errorf("active profile YAML: %w", err)
	}

	doc["mixed-port"] = cfg.Core.MixedPort
	doc["allow-lan"] = cfg.Core.AllowLAN
	doc["ipv6"] = cfg.Core.IPv6
	doc["mode"] = cfg.Core.Mode
	doc["log-level"] = cfg.Core.LogLevel
	doc["external-controller"] = cfg.Core.ControllerAddr
	if cfg.Core.Secret != "" {
		doc["secret"] = cfg.Core.Secret
	} else {
		delete(doc, "secret")
	}
	delete(doc, "external-controller-pipe")
	delete(doc, "external-controller-unix")
	if cfg.Core.UseIPC && ipcPath != "" {
		if strings.HasPrefix(ipcPath, `\\.\pipe\`) {
			doc["external-controller-pipe"] = ipcPath
		} else {
			doc["external-controller-unix"] = ipcPath
		}
	}

	merged, err := yaml.Marshal(doc)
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
