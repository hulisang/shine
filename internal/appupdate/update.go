package appupdate

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/update"

	"shine/internal/config"
	"shine/internal/i18n"
)

//go:embed public_keys.txt
var embeddedPublicKeysText string

//go:embed feed_url.txt
var embeddedFeedURLText string

// Optional build-time overrides via -ldflags "-X shine/internal/appupdate.override...=...".
// Runtime environment variables are intentionally NOT consulted for trust anchors.
var (
	overrideVersion   string
	overrideAppID     string
	overrideChannel   string
	overrideFeedURL   string
	overridePublicKey string
)

// InstallKind distinguishes an NSIS-installed copy from a portable ZIP copy.
type InstallKind string

const (
	InstallKindInstalled InstallKind = "installed"
	InstallKindPortable  InstallKind = "portable"
)

const (
	defaultVersion       = "0.1.0"
	defaultAppID         = "dev.shine.mihomo"
	defaultChannel       = "stable"
	maxPortableExtract   = 512 << 20 // 512 MiB cap against zip bombs
	maxPortableFileCount = 2048
)

// StepUnpackingPortable is the progress step reported before a portable ZIP payload is extracted;
// it is a stable token so the UI can translate it.
const StepUnpackingPortable = "unpacking portable archive"

var (
	runtimeMu      sync.RWMutex
	runtimeVersion = defaultVersion
	runtimeAppID   = defaultAppID
	runtimeChannel = defaultChannel
)

// InitRuntimeMetadata sets the running version and app ID read from embedded viva.toml.
func InitRuntimeMetadata(version, appID, channel string) {
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	if v := strings.TrimSpace(version); v != "" {
		runtimeVersion = strings.TrimPrefix(v, "v")
	}
	if id := strings.TrimSpace(appID); id != "" {
		runtimeAppID = id
	}
	if ch := strings.TrimSpace(channel); ch != "" {
		runtimeChannel = ch
	}
}

// CurrentVersion returns the running Shine application version (semver without leading "v").
func CurrentVersion() string {
	if v := strings.TrimSpace(overrideVersion); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	runtimeMu.RLock()
	defer runtimeMu.RUnlock()
	return runtimeVersion
}

// AppID returns the reverse-DNS application identifier matching viva.toml and update feeds.
func AppID() string {
	if id := strings.TrimSpace(overrideAppID); id != "" {
		return id
	}
	runtimeMu.RLock()
	defer runtimeMu.RUnlock()
	return runtimeAppID
}

// Channel returns the update channel (default "stable").
func Channel() string {
	if ch := strings.TrimSpace(overrideChannel); ch != "" {
		return ch
	}
	runtimeMu.RLock()
	defer runtimeMu.RUnlock()
	return runtimeChannel
}

// FeedURL returns the configured HTTPS update feed URL (empty in unconfigured dev builds).
func FeedURL() string {
	if u := strings.TrimSpace(overrideFeedURL); u != "" {
		return u
	}
	return firstNonCommentLine(embeddedFeedURLText)
}

// PublicKeys parses all embedded Ed25519 public keys trusted to verify latest.json.sig.
func PublicKeys() ([]ed25519.PublicKey, error) {
	raw := embeddedPublicKeysText
	if k := strings.TrimSpace(overridePublicKey); k != "" {
		raw = k
	}
	return ParsePublicKeyList(raw)
}

// ParsePublicKeyList parses newline-separated base64 Ed25519 public keys, ignoring comments.
func ParsePublicKeyList(text string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, err := update.ParsePublicKey(trimmed)
		if err != nil {
			return nil, fmt.Errorf("invalid embedded update public key: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func firstNonCommentLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		return trimmed
	}
	return ""
}

// Configured reports whether both an HTTPS feed URL and at least one valid Ed25519 public key are embedded.
func Configured() (bool, string) {
	if err := ConfigureError(); err != nil {
		return false, err.Error()
	}
	return true, ""
}

// ConfigureError reports whether the embedded feed URL and Ed25519 public keys allow self-update.
// The returned reason carries both languages so callers can re-render it after a language switch.
func ConfigureError() error {
	if FeedURL() == "" {
		return i18n.Errorf("未配置更新源地址", "Update feed URL is not configured")
	}
	keys, err := PublicKeys()
	if err != nil {
		return i18n.Errorf("更新签名公钥无效：%w", "Invalid update signature public key: %w", err)
	}
	if len(keys) == 0 {
		return i18n.Errorf("未配置更新签名公钥（开发构建）", "Update signing public key is not configured (development build)")
	}
	return nil
}

// DetectInstallKind reports whether the running Shine executable is an NSIS installation or a portable ZIP copy.
func DetectInstallKind(exePath string) InstallKind {
	if strings.TrimSpace(exePath) == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return InstallKindPortable
		}
	}
	abs, err := filepath.Abs(exePath)
	if err == nil {
		exePath = abs
	}
	return detectInstallKindOS(exePath, AppID())
}

// Config configures a Service backed by viva/update.
type Config struct {
	FeedURL        string
	PublicKeys     []ed25519.PublicKey
	AppID          string
	Channel        string
	CurrentVersion string
	InstallKind    InstallKind
	GOOS           string
	GOARCH         string
	HTTP           *http.Client
	Now            func() time.Time
	InstallFunc    func(options update.InstallOptions, quit func()) error
}

// CheckResult describes a verified available release for the running platform and install kind.
type CheckResult struct {
	Feed      *update.Feed
	Release   update.Release
	Asset     update.Asset
	Available bool
}

// Service verifies signed update feeds, downloads verified archives, and hands off updates
// according to whether Shine is running as an NSIS installation or a portable ZIP.
type Service struct {
	cfg    Config
	client *update.Client
}

// NewDefaultService creates a Service from embedded release metadata and public keys.
func NewDefaultService() (*Service, error) {
	keys, err := PublicKeys()
	if err != nil {
		return nil, err
	}
	return NewService(Config{
		FeedURL:        FeedURL(),
		PublicKeys:     keys,
		AppID:          AppID(),
		Channel:        Channel(),
		CurrentVersion: CurrentVersion(),
		InstallKind:    DetectInstallKind(""),
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
	})
}

// NewService constructs a Service with explicit settings (used by both production and tests).
func NewService(cfg Config) (*Service, error) {
	if cfg.GOOS == "" {
		cfg.GOOS = runtime.GOOS
	}
	if cfg.GOARCH == "" {
		cfg.GOARCH = runtime.GOARCH
	}
	if cfg.InstallKind == "" {
		cfg.InstallKind = InstallKindPortable
	}
	if cfg.InstallFunc == nil {
		cfg.InstallFunc = update.Install
	}
	if len(cfg.PublicKeys) == 0 {
		return nil, errors.New("appupdate: at least one Ed25519 public key is required")
	}
	client, err := update.New(update.Config{
		FeedURL:    cfg.FeedURL,
		PublicKeys: cfg.PublicKeys,
		App:        cfg.AppID,
		Channel:    cfg.Channel,
		Current:    cfg.CurrentVersion,
		HTTP:       cfg.HTTP,
		Now:        cfg.Now,
	})
	if err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, client: client}, nil
}

// Check fetches latest.json + latest.json.sig, verifies the Ed25519 signature, expiry, app ID,
// channel, and selects the matching asset for the running install kind (NSIS vs portable ZIP).
func (s *Service) Check(ctx context.Context) (*CheckResult, error) {
	feed, err := s.client.Check(ctx)
	if err != nil {
		return nil, err
	}
	if feed == nil {
		return &CheckResult{Available: false}, nil
	}
	asset, err := SelectAsset(feed, s.cfg.GOOS, s.cfg.GOARCH, s.cfg.InstallKind)
	if err != nil {
		return nil, err
	}
	return &CheckResult{
		Feed:      feed,
		Release:   feed.Latest,
		Asset:     asset,
		Available: true,
	}, nil
}

// Download fetches the asset into dir, strictly verifying exact byte size and SHA-256 against the signed feed.
// Any corrupted or truncated download is refused and never returned as ready.
func (s *Service) Download(ctx context.Context, asset update.Asset, dir string, progress func(done, total int64)) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create update download dir: %w", err)
	}
	path, err := s.client.Download(ctx, asset, dir, progress)
	if err != nil {
		return "", err
	}
	return path, nil
}

// Install hands off a previously verified artifact for either installed (NSIS) or portable (ZIP) mode.
func (s *Service) Install(artifactPath string, asset update.Asset, version string, quit func(), progress func(step string)) error {
	if strings.TrimSpace(artifactPath) == "" {
		return errors.New("appupdate: artifact path is empty")
	}
	if quit == nil {
		return errors.New("appupdate: quit callback is required")
	}

	// Installed Windows copy: run signed/verified NSIS installer silently via viva/update.Install.
	if s.cfg.GOOS == "windows" && s.cfg.InstallKind == InstallKindInstalled {
		if asset.Format != update.FormatNSIS {
			return fmt.Errorf("%w: installed Windows copy requires an nsis asset, got %q", update.ErrManifest, asset.Format)
		}
		return s.cfg.InstallFunc(update.InstallOptions{
			Artifact: artifactPath,
			Asset:    asset,
			Version:  version,
			App:      "shine.exe",
			Progress: progress,
		}, quit)
	}

	// Portable Windows copy: safely unpack the verified ZIP into a temporary payload directory
	// and hand it to viva/update.Install's Payload replacement helper (atomic swap with rollback,
	// without running the NSIS installer or touching user data/shortcuts).
	if s.cfg.GOOS == "windows" && s.cfg.InstallKind == InstallKindPortable {
		if asset.Format != update.FormatZIP {
			return fmt.Errorf("%w: portable Windows copy requires a zip asset, got %q", update.ErrManifest, asset.Format)
		}
		if progress != nil {
			progress(StepUnpackingPortable)
		}
		payloadDir, err := os.MkdirTemp("", "shine-portable-payload-")
		if err != nil {
			return fmt.Errorf("appupdate: create staging dir: %w", err)
		}
		defer os.RemoveAll(payloadDir)

		if err := ExtractPortablePayload(artifactPath, payloadDir, "shine.exe"); err != nil {
			return err
		}
		return s.cfg.InstallFunc(update.InstallOptions{
			Payload:  payloadDir,
			Asset:    asset,
			Version:  version,
			App:      "shine.exe",
			Progress: progress,
		}, quit)
	}

	return s.cfg.InstallFunc(update.InstallOptions{
		Artifact: artifactPath,
		Asset:    asset,
		Version:  version,
		App:      "shine",
		Progress: progress,
	}, quit)
}

// SelectAsset picks the right asset from feed for the target platform and Windows install kind.
func SelectAsset(feed *update.Feed, goos, goarch string, kind InstallKind) (update.Asset, error) {
	if feed == nil {
		return update.Asset{}, update.ErrManifest
	}
	if goos == "windows" {
		wantFormat := update.FormatZIP
		if kind == InstallKindInstalled {
			wantFormat = update.FormatNSIS
		}
		for _, a := range feed.Latest.Assets {
			if a.OS == goos && a.Arch == goarch && a.Format == wantFormat {
				return a, nil
			}
		}
		return update.Asset{}, fmt.Errorf("%w: no %s/%s %s asset for %s install", update.ErrNoAsset, goos, goarch, wantFormat, kind)
	}
	return feed.Asset(goos, goarch)
}

// ExtractPortablePayload unpacks a verified Windows portable ZIP into destDir, rejecting
// zip-slip paths, symlinks, excessive sizes, or archives missing the expected executable.
func ExtractPortablePayload(zipPath, destDir, expectedExe string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("%w: open portable zip: %v", update.ErrManifest, err)
	}
	defer zr.Close()

	if len(zr.File) == 0 {
		return fmt.Errorf("%w: portable zip is empty", update.ErrManifest)
	}
	if len(zr.File) > maxPortableFileCount {
		return fmt.Errorf("%w: portable zip contains too many files (%d)", update.ErrManifest, len(zr.File))
	}

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	destPrefix := absDest + string(os.PathSeparator)

	var totalBytes int64
	foundExe := false

	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: portable zip must not contain symlinks (%s)", update.ErrManifest, f.Name)
		}
		cleanRel, err := sanitizeZipEntryPath(f.Name)
		if err != nil {
			return fmt.Errorf("%w: %v", update.ErrManifest, err)
		}
		if cleanRel == "" {
			continue
		}
		targetPath := filepath.Join(absDest, cleanRel)
		if !strings.HasPrefix(targetPath, destPrefix) {
			return fmt.Errorf("%w: zip entry escapes destination: %s", update.ErrManifest, f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			_ = rc.Close()
			return err
		}
		remaining := maxPortableExtract - totalBytes
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		closeOut := out.Close()
		closeRC := rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOut != nil {
			return closeOut
		}
		if closeRC != nil {
			return closeRC
		}
		totalBytes += n
		if totalBytes > maxPortableExtract {
			return fmt.Errorf("%w: portable zip exceeds extracted size limit", update.ErrManifest)
		}
		if expectedExe != "" && strings.EqualFold(cleanRel, expectedExe) {
			foundExe = true
		}
	}

	if expectedExe != "" && !foundExe {
		return fmt.Errorf("%w: portable zip does not contain %s at archive root", update.ErrManifest, expectedExe)
	}
	return nil
}

func sanitizeZipEntryPath(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("invalid null byte in zip path %q", name)
	}
	normalized := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("absolute path in zip: %q", name)
	}
	if len(normalized) >= 2 && normalized[1] == ':' {
		return "", fmt.Errorf("drive-prefixed path in zip: %q", name)
	}
	parts := strings.Split(normalized, "/")
	var clean []string
	for _, p := range parts {
		switch p {
		case "", ".":
			continue
		case "..":
			return "", fmt.Errorf("path traversal in zip: %q", name)
		default:
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return "", nil
	}
	return filepath.Join(clean...), nil
}

// DescribeError maps viva/update sentinel errors into a concise message in the requested language.
func DescribeError(err error, lang config.LanguageMode) string {
	return i18n.ErrorText(LocalizeError(err), lang)
}

// LocalizeError maps viva/update sentinel errors into a message carrying both languages, keeping the
// original error chain so callers can re-render the same failure after a language switch.
func LocalizeError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, update.ErrSignature):
		return i18n.Errorf("更新清单 Ed25519 签名验证失败（已拒绝不受信任或被篡改的清单）", "Signature verification failed (untrusted or tampered update feed)")
	case errors.Is(err, update.ErrExpired):
		return i18n.Errorf("更新清单已过期（拒绝重放旧清单）", "Update feed has expired")
	case errors.Is(err, update.ErrChecksum):
		return i18n.Errorf("安装包 SHA-256 校验失败（坏包已自动拒绝）", "SHA-256 checksum mismatch (corrupted download discarded)")
	case errors.Is(err, update.ErrSize):
		return i18n.Errorf("安装包文件大小与签名清单不符（已拒绝）", "Downloaded file size mismatch (corrupted download discarded)")
	case errors.Is(err, update.ErrUntrusted):
		return i18n.Errorf("安装程序签名校验未通过（已拒绝执行）", "Installer Authenticode signature check failed")
	case errors.Is(err, update.ErrManagedExternally):
		return i18n.Errorf("当前版本由系统包管理器（dpkg/rpm）安装，请使用新版安装包升级", "Managed by system package manager (dpkg/rpm); please upgrade via package")
	case errors.Is(err, update.ErrNotWritable):
		return i18n.Errorf("安装目录不可写，无法原地自动替换更新", "Install directory is not writable for self-update")
	case errors.Is(err, update.ErrUnsupported):
		return i18n.Errorf("当前运行形态不支持原地自动更新", "In-place self-update is not supported for this package format")
	case errors.Is(err, update.ErrNoAsset):
		return i18n.Errorf("更新清单中缺少匹配当前安装形态（安装版/便携版）的产物", "No matching update package found for this install type")
	case errors.Is(err, update.ErrInterrupted):
		return i18n.Errorf("下载中断，重新点击可断点续传", "Download interrupted (retry will resume)")
	case errors.Is(err, update.ErrManifest):
		return i18n.Errorf("更新清单或安装包格式无效：%w", "Invalid update manifest: %w", err)
	default:
		return err
	}
}
