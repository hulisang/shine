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
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DefaultBlankOverrideYAML provides a commented Clash Party / Sparkle-compatible YAML override template.
const DefaultBlankOverrideYAML = `# Shine YAML 覆写（兼容 Clash Party / Sparkle 语法）
# - 映射字段默认递归深度合并；键名后加 ! 强制整体覆盖（如 dns!:）
# - 列表字段默认整体替换；+key 前置插入，key+ 后置追加（如 +rules: / rules+:）
# - 含 + 或 ! 的字面键名可用 <> 包裹（如 <+.google.cn>: / +<+.google.cn>:）
# - 字段值设为 null 可删除非托管键
#
# +rules:
#   - DOMAIN,example.com,DIRECT
`

const redactedPlaceholder = "***"

// EffectiveConfigPreview holds the normalized base profile YAML and the final merged runtime YAML
// that Shine sends to Mihomo, along with the ordered override chain that actually took effect.
type EffectiveConfigPreview struct {
	BaseName       string
	BaseYAML       string
	EffectiveYAML  string
	AppliedGlobal  []string
	AppliedProfile []string
	Masked         bool
}

type builtRuntimeDocs struct {
	baseName       string
	baseDoc        map[string]any
	mergedDoc      map[string]any
	appliedGlobal  []string
	appliedProfile []string
}

func (s *Store) buildRuntimeDocuments(cfg AppConfig, ipcPath string) (builtRuntimeDocs, error) {
	baseBytes := []byte(DefaultBlankProfileYAML)
	baseName := "内置空白配置"
	if cfg.ActiveProfile != "" {
		var err error
		baseBytes, err = os.ReadFile(s.ProfilePath(cfg.ActiveProfile))
		if err != nil {
			return builtRuntimeDocs{}, fmt.Errorf("read active profile %q: %w", cfg.ActiveProfile, err)
		}
		baseName = cfg.ActiveProfile
		for _, p := range cfg.Profiles {
			if p.ID == cfg.ActiveProfile {
				baseName = p.Name
				break
			}
		}
	}
	baseDoc, err := ParseYAMLDocument(baseBytes, false)
	if err != nil {
		return builtRuntimeDocs{}, fmt.Errorf("active profile YAML: %w", err)
	}

	overrideByID := make(map[string]OverrideMeta, len(cfg.Overrides))
	for _, ov := range cfg.Overrides {
		overrideByID[ov.ID] = ov
	}

	appliedOverrideIDs := make(map[string]struct{})
	loadOverrideLayer := func(ids []string, layerName string) ([]map[string]any, []string, error) {
		if len(ids) == 0 {
			return nil, nil, nil
		}
		docs := make([]map[string]any, 0, len(ids))
		names := make([]string, 0, len(ids))
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, seen := appliedOverrideIDs[id]; seen {
				continue
			}
			meta, ok := overrideByID[id]
			if !ok {
				return nil, nil, fmt.Errorf("%s override %q not found", layerName, id)
			}
			appliedOverrideIDs[id] = struct{}{}
			if !meta.Enabled {
				continue
			}
			raw, err := os.ReadFile(s.OverridePath(id))
			if err != nil {
				return nil, nil, fmt.Errorf("read %s override %q (%s): %w", layerName, meta.Name, id, err)
			}
			doc, err := ParseYAMLDocument(raw, true)
			if err != nil {
				return nil, nil, fmt.Errorf("%s override %q (%s): %w", layerName, meta.Name, id, err)
			}
			docs = append(docs, doc)
			names = append(names, meta.Name)
		}
		return docs, names, nil
	}

	globalDocs, appliedGlobal, err := loadOverrideLayer(cfg.GlobalOverrides, "global")
	if err != nil {
		return builtRuntimeDocs{}, err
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
	profileDocs, appliedProfile, err := loadOverrideLayer(profileOverrideIDs, "profile")
	if err != nil {
		return builtRuntimeDocs{}, err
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

	return builtRuntimeDocs{
		baseName:       baseName,
		baseDoc:        baseDoc,
		mergedDoc:      mergedDoc,
		appliedGlobal:  appliedGlobal,
		appliedProfile: appliedProfile,
	}, nil
}

// BuildEffectiveConfigPreview produces canonically formatted Base vs Effective YAML documents
// for diff inspection, redacting controller secrets and proxy/provider credentials by default.
func (s *Store) BuildEffectiveConfigPreview(cfg AppConfig, ipcPath string, maskSecrets bool) (EffectiveConfigPreview, error) {
	built, err := s.buildRuntimeDocuments(cfg, ipcPath)
	if err != nil {
		return EffectiveConfigPreview{}, err
	}
	baseView := built.baseDoc
	effectiveView := built.mergedDoc
	if maskSecrets {
		baseView = RedactConfigMap(baseView)
		effectiveView = RedactConfigMap(effectiveView)
	}
	baseYAML, err := yaml.Marshal(baseView)
	if err != nil {
		return EffectiveConfigPreview{}, fmt.Errorf("marshal base config: %w", err)
	}
	effectiveYAML, err := yaml.Marshal(effectiveView)
	if err != nil {
		return EffectiveConfigPreview{}, fmt.Errorf("marshal effective config: %w", err)
	}
	return EffectiveConfigPreview{
		BaseName:       built.baseName,
		BaseYAML:       string(baseYAML),
		EffectiveYAML:  string(effectiveYAML),
		AppliedGlobal:  built.appliedGlobal,
		AppliedProfile: built.appliedProfile,
		Masked:         maskSecrets,
	}, nil
}

// RedactConfigMap returns a deep copy of doc with controller secrets, authentication entries,
// proxy credentials, and provider tokens/URL query parameters masked.
func RedactConfigMap(doc map[string]any) map[string]any {
	if doc == nil {
		return nil
	}
	cloned := cloneMap(doc)
	redactMap(cloned, "")
	return cloned
}

func redactMap(m map[string]any, parentSection string) {
	for k, v := range m {
		lower := strings.ToLower(strings.TrimSpace(k))
		if isSensitiveKey(lower) {
			m[k] = redactValue(v)
			continue
		}
		if (parentSection == "proxy-providers" || parentSection == "rule-providers") && lower == "url" {
			if s, ok := v.(string); ok {
				m[k] = redactURL(s)
				continue
			}
		}
		nextSection := parentSection
		if parentSection == "" && (lower == "proxies" || lower == "proxy-providers" || lower == "rule-providers") {
			nextSection = lower
		}
		switch x := v.(type) {
		case map[string]any:
			redactMap(x, nextSection)
		case []any:
			redactSlice(x, nextSection)
		}
	}
}

func redactSlice(items []any, section string) {
	for i, item := range items {
		switch x := item.(type) {
		case map[string]any:
			redactMap(x, section)
		case []any:
			redactSlice(x, section)
		default:
			items[i] = item
		}
	}
}

func isSensitiveKey(lower string) bool {
	switch lower {
	case "secret",
		"password",
		"passwd",
		"uuid",
		"token",
		"auth",
		"auth-str",
		"authentication",
		"username",
		"user",
		"private-key",
		"preshared-key",
		"pre-shared-key",
		"obfs-password",
		"short-id",
		"public-key",
		"authorization",
		"cookie",
		"x-api-key",
		"api-key",
		"access-token":
		return true
	default:
		return false
	}
}

func redactValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if x == "" {
			return ""
		}
		return redactedPlaceholder
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = redactValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = redactValue(val)
		}
		return out
	default:
		return redactedPlaceholder
	}
}

func redactURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return redactedPlaceholder
	}
	if u.User != nil {
		u.User = url.User(redactedPlaceholder)
	}
	if u.RawQuery != "" {
		u.RawQuery = redactedPlaceholder
	}
	if u.Fragment != "" {
		u.Fragment = redactedPlaceholder
	}
	return u.String()
}

// DownloadOverride fetches a remote YAML override URL, validates it, and saves/updates it in Store.
func (s *Store) DownloadOverride(ctx context.Context, rawURL, customName, existingID string, global bool) (OverrideMeta, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return OverrideMeta{}, errors.New("override URL must start with http:// or https://")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return OverrideMeta{}, err
	}
	req.Header.Set("User-Agent", "clash.meta/1.19.0 shine/0.1.0")

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return OverrideMeta{}, fmt.Errorf("fetch override: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return OverrideMeta{}, fmt.Errorf("override returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return OverrideMeta{}, fmt.Errorf("read override body: %w", err)
	}
	if err := ValidateOverrideYAML(body); err != nil {
		return OverrideMeta{}, err
	}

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
	if err := writeStaged(s.OverridePath(id), body); err != nil {
		return OverrideMeta{}, fmt.Errorf("write override yaml: %w", err)
	}

	meta := OverrideMeta{
		ID:        id,
		Name:      name,
		Type:      "remote",
		URL:       u.String(),
		Enabled:   true,
		UpdatedAt: time.Now(),
	}
	err = s.Update(func(cfg *AppConfig) {
		updated := false
		for i := range cfg.Overrides {
			if cfg.Overrides[i].ID == id {
				if customName == "" && cfg.Overrides[i].Name != "" {
					meta.Name = cfg.Overrides[i].Name
				}
				meta.Enabled = cfg.Overrides[i].Enabled
				cfg.Overrides[i] = meta
				updated = true
				break
			}
		}
		if !updated {
			cfg.Overrides = append(cfg.Overrides, meta)
			if global {
				cfg.GlobalOverrides = append(cfg.GlobalOverrides, id)
			}
		}
	})
	return meta, err
}

// RenameOverride updates an override's display name.
func (s *Store) RenameOverride(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("override name cannot be empty")
	}
	var found bool
	err := s.Update(func(cfg *AppConfig) {
		for i := range cfg.Overrides {
			if cfg.Overrides[i].ID == id {
				cfg.Overrides[i].Name = name
				found = true
				break
			}
		}
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("override %q not found", id)
	}
	return nil
}

// SetOverrideGlobal adds or removes an override from GlobalOverrides.
func (s *Store) SetOverrideGlobal(id string, global bool) error {
	var found bool
	err := s.Update(func(cfg *AppConfig) {
		for _, ov := range cfg.Overrides {
			if ov.ID == id {
				found = true
				break
			}
		}
		if !found {
			return
		}
		if global {
			for _, gid := range cfg.GlobalOverrides {
				if gid == id {
					return
				}
			}
			cfg.GlobalOverrides = append(cfg.GlobalOverrides, id)
		} else {
			cfg.GlobalOverrides = removeString(cfg.GlobalOverrides, id)
		}
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("override %q not found", id)
	}
	return nil
}

// MoveGlobalOverride moves an override within GlobalOverrides by delta (-1 up, +1 down).
func (s *Store) MoveGlobalOverride(id string, delta int) error {
	return s.Update(func(cfg *AppConfig) {
		cfg.GlobalOverrides = moveStringByDelta(cfg.GlobalOverrides, id, delta)
	})
}

// MoveProfileOverride moves an override within a profile's bound Overrides by delta (-1 up, +1 down).
func (s *Store) MoveProfileOverride(profileID, overrideID string, delta int) error {
	return s.Update(func(cfg *AppConfig) {
		for i := range cfg.Profiles {
			if cfg.Profiles[i].ID == profileID {
				cfg.Profiles[i].Overrides = moveStringByDelta(cfg.Profiles[i].Overrides, overrideID, delta)
				break
			}
		}
	})
}

func moveStringByDelta(items []string, target string, delta int) []string {
	if delta == 0 || len(items) < 2 {
		return items
	}
	idx := -1
	for i, s := range items {
		if s == target {
			idx = i
			break
		}
	}
	if idx < 0 {
		return items
	}
	next := idx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(items) {
		next = len(items) - 1
	}
	if next == idx {
		return items
	}
	out := append([]string(nil), items...)
	out[idx], out[next] = out[next], out[idx]
	return out
}
