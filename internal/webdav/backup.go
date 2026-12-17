package webdav

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"shine/internal/appupdate"
	"shine/internal/config"
	"shine/internal/i18n"
)

const (
	BackupSchemaVersion = 1
	BackupAppID         = "dev.shine.mihomo"
	manifestFileName    = "manifest.json"
	configFileName      = "config.json"
	maxBackupEntries    = 512
)

// BackupOptions controls how BuildBackup sanitizes sensitive fields.
type BackupOptions struct {
	IncludeSecrets bool
	Now            func() time.Time
}

// ManifestFile records the exact path, byte length, and SHA-256 of one payload entry.
type ManifestFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// BackupManifest is stored as manifest.json inside every Shine WebDAV backup ZIP.
type BackupManifest struct {
	Schema         int            `json:"schema"`
	App            string         `json:"app"`
	ShineVersion   string         `json:"shine_version"`
	CreatedAt      time.Time      `json:"created_at"`
	IncludeSecrets bool           `json:"include_secrets"`
	IncludedScope  []string       `json:"included_scope"`
	ExcludedScope  []string       `json:"excluded_scope"`
	Files          []ManifestFile `json:"files"`
}

// ValidatedBackup holds a completely verified, parsed backup ready to apply atomically.
type ValidatedBackup struct {
	Manifest  BackupManifest
	Config    config.AppConfig
	Profiles  map[string][]byte
	Overrides map[string][]byte
}

// RestoreSummary reports what was restored into the local Store.
type RestoreSummary struct {
	ProfileCount   int
	OverrideCount  int
	IncludeSecrets bool
	CreatedAt      time.Time
}

// DefaultBackupFilename formats a sortable UTC timestamp backup archive name.
func DefaultBackupFilename(now time.Time) string {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return fmt.Sprintf("shine-backup-%s.zip", now.UTC().Format("20060102-150405"))
}

// BuildBackup snapshots Store's config, profiles, and overrides into a self-verifying ZIP archive.
//
// Included files:
//   - manifest.json (schema, app ID, timestamps, file sizes & SHA-256 digests)
//   - config.json (sanitized: strips machine-local binary_path, auto_start, webdav.password;
//     resets sys_proxy.enabled & tun.enable to false; scrubs core.secret & core.authentication
//     unless IncludeSecrets is true)
//   - profiles/<id>.yaml (referenced by config.profiles)
//   - overrides/<id>.yaml (referenced by config.overrides)
//
// Excluded files (machine-local / regenerable):
//   - cores/ (Mihomo binaries)
//   - work/ (generated runtime config.yaml, GeoIP/GeoSite/ASN databases, cache)
//   - updates/ (app update downloads)
//   - sysproxy_journal.json and lock files
func BuildBackup(store *config.Store, opts BackupOptions) ([]byte, BackupManifest, error) {
	if store == nil {
		return nil, BackupManifest{}, errors.New("config store is nil")
	}
	cfg, profiles, overrides, err := store.SnapshotForBackup()
	if err != nil {
		return nil, BackupManifest{}, err
	}

	sanitized := sanitizeForExport(cfg, opts.IncludeSecrets)
	cfgBytes, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return nil, BackupManifest{}, fmt.Errorf("marshal sanitized config: %w", err)
	}

	payload := map[string][]byte{
		configFileName: cfgBytes,
	}
	for id, data := range profiles {
		payload["profiles/"+id+".yaml"] = data
	}
	for id, data := range overrides {
		payload["overrides/"+id+".yaml"] = data
	}

	paths := make([]string, 0, len(payload))
	for p := range payload {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	manifest := BackupManifest{
		Schema:         BackupSchemaVersion,
		App:            BackupAppID,
		ShineVersion:   appupdate.CurrentVersion(),
		CreatedAt:      nowFn().UTC().Truncate(time.Second),
		IncludeSecrets: opts.IncludeSecrets,
		IncludedScope:  []string{"config.json", "profiles/*.yaml", "overrides/*.yaml"},
		ExcludedScope:  []string{"cores/", "work/", "updates/", "webdav.password", "core.binary_path", "auto_start"},
		Files:          make([]ManifestFile, 0, len(paths)),
	}
	for _, p := range paths {
		b := payload[p]
		sum := sha256.Sum256(b)
		manifest.Files = append(manifest.Files, ManifestFile{
			Path:   p,
			Size:   int64(len(b)),
			SHA256: hex.EncodeToString(sum[:]),
		})
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, BackupManifest{}, fmt.Errorf("marshal backup manifest: %w", err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := writeZipEntry(zw, manifestFileName, manifestBytes, manifest.CreatedAt); err != nil {
		return nil, BackupManifest{}, err
	}
	for _, p := range paths {
		if err := writeZipEntry(zw, p, payload[p], manifest.CreatedAt); err != nil {
			return nil, BackupManifest{}, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, BackupManifest{}, fmt.Errorf("finalize backup zip: %w", err)
	}
	return buf.Bytes(), manifest, nil
}

func sanitizeForExport(cfg config.AppConfig, includeSecrets bool) config.AppConfig {
	// Never export machine-local paths, OS startup toggles, live takeover states, or WebDAV password.
	cfg.Core.BinaryPath = ""
	cfg.AutoStart = false
	cfg.SysProxy.Enabled = false
	cfg.TUN.Enable = false
	cfg.WebDAV.Password = ""

	if !includeSecrets {
		cfg.Core.Secret = ""
		cfg.Core.ClearAuthentication()
	}
	return cfg
}

func writeZipEntry(zw *zip.Writer, name string, data []byte, mod time.Time) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: mod,
	}
	hdr.SetMode(0o600)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// ValidateBackup completely parses and verifies a backup ZIP in memory without modifying disk state.
func ValidateBackup(zipBytes []byte) (*ValidatedBackup, error) {
	if len(zipBytes) == 0 {
		return nil, i18n.Errorf("备份文件为空", "the backup file is empty")
	}
	if int64(len(zipBytes)) > MaxBackupBytes {
		return nil, i18n.Errorf("备份文件超过 %d MiB 上限", "the backup exceeds the %d MiB limit", MaxBackupBytes>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, i18n.Errorf("无效的 ZIP 备份包: %w", "invalid ZIP backup archive: %w", err)
	}
	if len(zr.File) == 0 || len(zr.File) > maxBackupEntries {
		return nil, i18n.Errorf("备份包文件数量异常（%d）", "unexpected number of files in the backup archive (%d)", len(zr.File))
	}

	entries := make(map[string][]byte, len(zr.File))
	var totalExtracted int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, i18n.Errorf("备份包包含非法符号链接：%s", "the backup archive contains an illegal symbolic link: %s", f.Name)
		}
		cleanPath, err := sanitizeArchivePath(f.Name)
		if err != nil {
			return nil, err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if !isAllowedArchivePath(cleanPath) {
			return nil, i18n.Errorf("备份包包含未允许的文件路径：%s", "the backup archive contains a disallowed file path: %s", cleanPath)
		}
		if _, dup := entries[cleanPath]; dup {
			return nil, i18n.Errorf("备份包包含重复文件：%s", "the backup archive contains a duplicate file: %s", cleanPath)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, i18n.Errorf("读取备份条目 %s 失败: %w", "failed to read backup entry %s: %w", cleanPath, err)
		}
		remaining := MaxBackupBytes - totalExtracted
		data, readErr := io.ReadAll(io.LimitReader(rc, remaining+1))
		_ = rc.Close()
		if readErr != nil {
			return nil, i18n.Errorf("读取备份条目 %s 失败: %w", "failed to read backup entry %s: %w", cleanPath, readErr)
		}
		totalExtracted += int64(len(data))
		if totalExtracted > MaxBackupBytes {
			return nil, i18n.Errorf("备份解压体积超过上限", "the backup unpacks beyond the size limit")
		}
		entries[cleanPath] = data
	}

	manifestRaw, ok := entries[manifestFileName]
	if !ok {
		return nil, i18n.Errorf("备份缺少 manifest.json（非有效 Shine 备份）", "the backup has no manifest.json (not a valid Shine backup)")
	}
	var manifest BackupManifest
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		return nil, i18n.Errorf("解析 manifest.json 失败: %w", "failed to parse manifest.json: %w", err)
	}
	if manifest.Schema != BackupSchemaVersion {
		return nil, i18n.Errorf("不支持的备份格式版本：%d", "unsupported backup format version: %d", manifest.Schema)
	}
	if manifest.App != BackupAppID {
		return nil, i18n.Errorf("备份不属于 Shine（app=%q）", "the backup does not belong to Shine (app=%q)", manifest.App)
	}
	if len(manifest.Files) == 0 {
		return nil, i18n.Errorf("备份清单未声明任何文件", "the backup manifest declares no files")
	}

	// Verify exact 1:1 file match, size, and SHA-256 against manifest.json.
	expected := make(map[string]bool, len(manifest.Files)+1)
	expected[manifestFileName] = true
	for _, mf := range manifest.Files {
		if !isAllowedArchivePath(mf.Path) || mf.Path == manifestFileName {
			return nil, i18n.Errorf("备份清单包含非法路径：%q", "the backup manifest contains an illegal path: %q", mf.Path)
		}
		data, exists := entries[mf.Path]
		if !exists {
			return nil, i18n.Errorf("备份缺少清单声明的文件：%s", "the backup is missing a file declared in the manifest: %s", mf.Path)
		}
		if int64(len(data)) != mf.Size {
			return nil, i18n.Errorf("文件 %s 大小不匹配（声明 %d，实际 %d）", "file %s size mismatch (declared %d, actual %d)", mf.Path, mf.Size, len(data))
		}
		sum := sha256.Sum256(data)
		gotHex := hex.EncodeToString(sum[:])
		if !strings.EqualFold(gotHex, mf.SHA256) {
			return nil, i18n.Errorf("文件 %s SHA-256 校验失败（备份已损坏）", "SHA-256 check failed for file %s (the backup is corrupted)", mf.Path)
		}
		expected[mf.Path] = true
	}
	for p := range entries {
		if !expected[p] {
			return nil, i18n.Errorf("备份包含未在清单中声明的额外文件：%s", "the backup contains a file the manifest does not declare: %s", p)
		}
	}

	cfgRaw, ok := entries[configFileName]
	if !ok {
		return nil, i18n.Errorf("备份缺少 config.json", "the backup has no config.json")
	}
	cfg := config.DefaultConfig()
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		return nil, i18n.Errorf("备份中的 config.json 解析失败: %w", "failed to parse config.json from the backup: %w", err)
	}

	// Validate every referenced profile and override YAML exists and parses as valid YAML.
	profiles := make(map[string][]byte, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		if !config.IsSafeResourceID(p.ID) {
			return nil, i18n.Errorf("备份包含无效订阅 ID：%q", "the backup contains an invalid profile ID: %q", p.ID)
		}
		data, ok := entries["profiles/"+p.ID+".yaml"]
		if !ok {
			return nil, i18n.Errorf("备份缺少订阅文件 profiles/%s.yaml", "the backup is missing the profile file profiles/%s.yaml", p.ID)
		}
		if err := validateYAMLMapping(data); err != nil {
			return nil, i18n.Errorf("订阅 %s (%s) YAML 格式无效: %w", "invalid YAML for profile %s (%s): %w", p.Name, p.ID, err)
		}
		profiles[p.ID] = data
	}

	overrides := make(map[string][]byte, len(cfg.Overrides))
	for _, ov := range cfg.Overrides {
		if !config.IsSafeResourceID(ov.ID) {
			return nil, i18n.Errorf("备份包含无效覆写 ID：%q", "the backup contains an invalid override ID: %q", ov.ID)
		}
		data, ok := entries["overrides/"+ov.ID+".yaml"]
		if !ok {
			return nil, i18n.Errorf("备份缺少覆写文件 overrides/%s.yaml", "the backup is missing the override file overrides/%s.yaml", ov.ID)
		}
		if err := validateYAMLMapping(data); err != nil {
			return nil, i18n.Errorf("覆写 %s (%s) YAML 格式无效: %w", "invalid YAML for override %s (%s): %w", ov.Name, ov.ID, err)
		}
		overrides[ov.ID] = data
	}

	// Ensure no unreferenced orphan YAML files are smuggled in.
	for p := range entries {
		if strings.HasPrefix(p, "profiles/") {
			id := strings.TrimSuffix(strings.TrimPrefix(p, "profiles/"), ".yaml")
			if _, ok := profiles[id]; !ok {
				return nil, i18n.Errorf("备份包含未被 config.json 引用的订阅文件：%s", "the backup contains a profile file config.json does not reference: %s", p)
			}
		} else if strings.HasPrefix(p, "overrides/") {
			id := strings.TrimSuffix(strings.TrimPrefix(p, "overrides/"), ".yaml")
			if _, ok := overrides[id]; !ok {
				return nil, i18n.Errorf("备份包含未被 config.json 引用的覆写文件：%s", "the backup contains an override file config.json does not reference: %s", p)
			}
		}
	}

	return &ValidatedBackup{
		Manifest:  manifest,
		Config:    cfg,
		Profiles:  profiles,
		Overrides: overrides,
	}, nil
}

// RestoreBackup validates zipBytes completely and atomically applies it into store,
// preserving machine-local runtime settings (core.binary_path, auto_start, webdav credentials)
// and keeping sys_proxy.enabled & tun.enable off for safe restore on new machines.
// If validation fails, no local file is modified.
func RestoreBackup(store *config.Store, zipBytes []byte) (*RestoreSummary, error) {
	if store == nil {
		return nil, errors.New("config store is nil")
	}
	validated, err := ValidateBackup(zipBytes)
	if err != nil {
		return nil, err
	}

	localCfg := store.Config()
	merged := validated.Config

	// Preserve machine-local runtime settings so restoring on a new or existing machine stays safe.
	merged.Core.BinaryPath = localCfg.Core.BinaryPath
	merged.AutoStart = localCfg.AutoStart
	merged.SysProxy.Enabled = false
	merged.TUN.Enable = false
	if localCfg.WebDAV.URL != "" || localCfg.WebDAV.Password != "" {
		merged.WebDAV = localCfg.WebDAV
	}
	if !validated.Manifest.IncludeSecrets && merged.Core.Secret == "" {
		merged.Core.Secret = localCfg.Core.Secret
	}

	if err := store.ReplaceBackupState(merged, validated.Profiles, validated.Overrides); err != nil {
		return nil, err
	}
	return &RestoreSummary{
		ProfileCount:   len(validated.Profiles),
		OverrideCount:  len(validated.Overrides),
		IncludeSecrets: validated.Manifest.IncludeSecrets,
		CreatedAt:      validated.Manifest.CreatedAt,
	}, nil
}

func sanitizeArchivePath(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", i18n.Errorf("备份路径包含非法字符：%q", "the backup path contains an illegal character: %q", name)
	}
	norm := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(norm, "/") {
		return "", i18n.Errorf("备份包含绝对路径：%q", "the backup contains an absolute path: %q", name)
	}
	if len(norm) >= 2 && norm[1] == ':' {
		return "", i18n.Errorf("备份包含盘符路径：%q", "the backup contains a drive-letter path: %q", name)
	}
	parts := strings.Split(norm, "/")
	var clean []string
	for _, p := range parts {
		switch p {
		case "", ".":
			continue
		case "..":
			return "", i18n.Errorf("备份包含路径穿越：%q", "the backup contains a path traversal: %q", name)
		default:
			clean = append(clean, p)
		}
	}
	return path.Join(clean...), nil
}

func isAllowedArchivePath(p string) bool {
	if p == manifestFileName || p == configFileName {
		return true
	}
	if strings.HasPrefix(p, "profiles/") && strings.HasSuffix(p, ".yaml") && strings.Count(p, "/") == 1 {
		id := strings.TrimSuffix(strings.TrimPrefix(p, "profiles/"), ".yaml")
		return config.IsSafeResourceID(id)
	}
	if strings.HasPrefix(p, "overrides/") && strings.HasSuffix(p, ".yaml") && strings.Count(p, "/") == 1 {
		id := strings.TrimSuffix(strings.TrimPrefix(p, "overrides/"), ".yaml")
		return config.IsSafeResourceID(id)
	}
	return false
}

func validateYAMLMapping(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		// Empty override file is valid in Shine (blank override).
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode && root.Kind != yaml.ScalarNode {
		return i18n.Errorf("YAML 根节点必须是映射对象", "the YAML root must be a mapping")
	}
	return nil
}
