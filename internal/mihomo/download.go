package mihomo

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// CoreChannel selects the upstream Mihomo release channel.
// Stable is the default; Alpha must be chosen explicitly.
type CoreChannel string

const (
	ChannelStable CoreChannel = "stable"
	ChannelAlpha  CoreChannel = "alpha"
)

const (
	defaultStableReleaseURL = "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"
	defaultAlphaReleaseURL  = "https://api.github.com/repos/MetaCubeX/mihomo/releases/tags/Prerelease-Alpha"
	maxCoreReleaseSize      = 2 << 20   // 2 MiB metadata limit
	maxCoreArchiveSize      = 128 << 20 // 128 MiB compressed asset limit
	maxCoreBinarySize       = 256 << 20 // 256 MiB extracted binary limit
)

// ReleaseInfo describes a matched and SHA-256-bearing upstream Mihomo release asset.
type ReleaseInfo struct {
	Channel     CoreChannel
	TagName     string
	Version     string
	AssetName   string
	DownloadURL string
	Size        int64
	SHA256      string // lowercase 64-hex SHA-256 from upstream release metadata
	PublishedAt time.Time
	GOOS        string
	GOARCH      string
}

// DownloadProgress reports streaming download progress in bytes.
type DownloadProgress struct {
	Downloaded int64
	Total      int64
}

// InstalledCore describes one Mihomo binary present in the local cores directory.
type InstalledCore struct {
	Path    string
	Name    string
	Channel CoreChannel
	Version string
	Size    int64
	ModTime time.Time
	Active  bool
}

// ReleaseClient fetches release metadata and downloads verified core binaries.
type ReleaseClient struct {
	HTTP      *http.Client
	StableURL string
	AlphaURL  string
	GOOS      string
	GOARCH    string
}

// DefaultReleaseClient returns a ReleaseClient pointed at upstream MetaCubeX/mihomo GitHub Releases.
func DefaultReleaseClient() ReleaseClient {
	return ReleaseClient{
		HTTP:      &http.Client{Timeout: 5 * time.Minute},
		StableURL: defaultStableReleaseURL,
		AlphaURL:  defaultAlphaReleaseURL,
		GOOS:      runtime.GOOS,
		GOARCH:    runtime.GOARCH,
	}
}

func (c ReleaseClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

func (c ReleaseClient) platform() (string, string) {
	goos := c.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := c.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

func (c ReleaseClient) endpoint(channel CoreChannel) (string, error) {
	switch channel {
	case ChannelStable:
		if c.StableURL != "" {
			return c.StableURL, nil
		}
		return defaultStableReleaseURL, nil
	case ChannelAlpha:
		if c.AlphaURL != "" {
			return c.AlphaURL, nil
		}
		return defaultAlphaReleaseURL, nil
	default:
		return "", fmt.Errorf("unsupported release channel %q", channel)
	}
}

type githubReleaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

// FetchRelease queries GitHub Release metadata for channel and matches the current platform asset.
// Fails closed if no asset matches or if upstream SHA-256 metadata is missing or malformed.
func FetchRelease(ctx context.Context, channel CoreChannel) (ReleaseInfo, error) {
	return DefaultReleaseClient().FetchRelease(ctx, channel)
}

// FetchRelease queries GitHub Release metadata for channel and matches the configured platform asset.
func (c ReleaseClient) FetchRelease(ctx context.Context, channel CoreChannel) (ReleaseInfo, error) {
	endpoint, err := c.endpoint(channel)
	if err != nil {
		return ReleaseInfo{}, err
	}
	goos, goarch := c.platform()
	resp, err := releaseGET(ctx, c.httpClient(), endpoint, "application/vnd.github+json")
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("fetch %s release metadata: %w", channel, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCoreReleaseSize+1))
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("read %s release metadata: %w", channel, err)
	}
	if len(raw) > maxCoreReleaseSize {
		return ReleaseInfo{}, fmt.Errorf("release metadata exceeds %d bytes", maxCoreReleaseSize)
	}

	var release struct {
		TagName     string               `json:"tag_name"`
		Prerelease  bool                 `json:"prerelease"`
		PublishedAt time.Time            `json:"published_at"`
		Assets      []githubReleaseAsset `json:"assets"`
	}
	if err := json.Unmarshal(raw, &release); err != nil {
		return ReleaseInfo{}, fmt.Errorf("parse release metadata: %w", err)
	}
	if channel == ChannelStable && release.Prerelease {
		return ReleaseInfo{}, errors.New("stable channel returned a prerelease")
	}

	asset, version, err := matchReleaseAsset(release.Assets, channel, goos, goarch)
	if err != nil {
		return ReleaseInfo{}, err
	}
	if asset.Size <= 0 || asset.Size > maxCoreArchiveSize {
		return ReleaseInfo{}, fmt.Errorf("invalid asset size %d for %s", asset.Size, asset.Name)
	}
	if err := validateDownloadURL(asset.URL); err != nil {
		return ReleaseInfo{}, fmt.Errorf("invalid download URL for %s: %w", asset.Name, err)
	}
	shaHex, err := parseSHA256Digest(asset.Digest)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("missing or invalid SHA-256 digest for %s: %w", asset.Name, err)
	}
	if version == "" {
		version = strings.TrimSpace(release.TagName)
	}
	return ReleaseInfo{
		Channel:     channel,
		TagName:     strings.TrimSpace(release.TagName),
		Version:     version,
		AssetName:   asset.Name,
		DownloadURL: asset.URL,
		Size:        asset.Size,
		SHA256:      shaHex,
		PublishedAt: release.PublishedAt,
		GOOS:        goos,
		GOARCH:      goarch,
	}, nil
}

// DownloadCore downloads rel into a staging directory inside coresDir, verifies its
// size and SHA-256 digest against upstream metadata, extracts the executable, and
// atomically publishes it into coresDir without modifying the active core configuration.
func DownloadCore(ctx context.Context, rel ReleaseInfo, coresDir string, onProgress func(DownloadProgress)) (string, error) {
	return DefaultReleaseClient().DownloadCore(ctx, rel, coresDir, onProgress)
}

// DownloadCore downloads, verifies, extracts, and installs rel into coresDir.
func (c ReleaseClient) DownloadCore(ctx context.Context, rel ReleaseInfo, coresDir string, onProgress func(DownloadProgress)) (string, error) {
	if rel.Channel != ChannelStable && rel.Channel != ChannelAlpha {
		return "", fmt.Errorf("unsupported release channel %q", rel.Channel)
	}
	if rel.Size <= 0 || rel.Size > maxCoreArchiveSize {
		return "", fmt.Errorf("invalid release asset size %d", rel.Size)
	}
	if err := validateDownloadURL(rel.DownloadURL); err != nil {
		return "", fmt.Errorf("invalid download URL: %w", err)
	}
	wantSHA, err := normalizeSHA256Hex(rel.SHA256)
	if err != nil {
		return "", fmt.Errorf("missing or invalid SHA-256 digest: %w", err)
	}
	goos := rel.GOOS
	goarch := rel.GOARCH
	if goos == "" || goarch == "" {
		goos, goarch = c.platform()
	}
	ext, err := archiveExtForOS(goos)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(rel.AssetName), ext) {
		return "", fmt.Errorf("asset %q does not have expected %s extension", rel.AssetName, ext)
	}
	if err := os.MkdirAll(coresDir, 0o755); err != nil {
		return "", fmt.Errorf("prepare cores dir: %w", err)
	}

	stagedDir, err := os.MkdirTemp(coresDir, ".core-download-*")
	if err != nil {
		return "", fmt.Errorf("create staging dir: %w", err)
	}
	defer os.RemoveAll(stagedDir)

	archivePath := filepath.Join(stagedDir, "archive"+ext)
	if err := downloadAndVerifyArchive(ctx, c.httpClient(), rel.DownloadURL, rel.Size, wantSHA, archivePath, onProgress); err != nil {
		return "", err
	}

	stagedBinary := filepath.Join(stagedDir, "mihomo")
	if goos == "windows" {
		stagedBinary += ".exe"
	}
	switch ext {
	case ".zip":
		err = extractZipBinary(archivePath, stagedBinary, goos)
	case ".gz":
		err = extractGzipBinary(archivePath, stagedBinary)
	}
	if err != nil {
		return "", fmt.Errorf("extract %s: %w", rel.AssetName, err)
	}
	if err := os.Chmod(stagedBinary, 0o755); err != nil && goos != "windows" {
		return "", fmt.Errorf("chmod extracted binary: %w", err)
	}

	destName := coreInstallFilename(rel.Channel, rel.Version, rel.TagName, goos, goarch)
	destPath := filepath.Join(coresDir, destName)
	if err := os.Rename(stagedBinary, destPath); err != nil {
		return "", fmt.Errorf("install core binary %s: %w", destName, err)
	}
	return destPath, nil
}

func releaseGET(ctx context.Context, client *http.Client, targetURL, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "shine-mihomo-client")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}
	return resp, nil
}

func downloadAndVerifyArchive(ctx context.Context, client *http.Client, downloadURL string, wantSize int64, wantSHA, archivePath string, onProgress func(DownloadProgress)) error {
	resp, err := releaseGET(ctx, client, downloadURL, "application/octet-stream")
	if err != nil {
		return fmt.Errorf("download archive: %w", err)
	}
	defer resp.Body.Close()

	if resp.ContentLength >= 0 && resp.ContentLength != wantSize {
		return fmt.Errorf("size mismatch: expected %d bytes, HTTP Content-Length is %d", wantSize, resp.ContentLength)
	}

	file, err := os.OpenFile(archivePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create staged archive: %w", err)
	}
	defer file.Close()

	hasher := sha256.New()
	writer := io.MultiWriter(file, hasher)
	if onProgress != nil {
		onProgress(DownloadProgress{Downloaded: 0, Total: wantSize})
	}

	var downloaded int64
	buf := make([]byte, 32<<10)
	limited := io.LimitReader(resp.Body, wantSize+1)
	lastReport := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("download interrupted: %w", err)
		}
		n, readErr := limited.Read(buf)
		if n > 0 {
			if _, writeErr := writer.Write(buf[:n]); writeErr != nil {
				return fmt.Errorf("write staged archive: %w", writeErr)
			}
			downloaded += int64(n)
			if downloaded > wantSize {
				return fmt.Errorf("size mismatch: archive exceeds expected %d bytes", wantSize)
			}
			if onProgress != nil && (time.Since(lastReport) >= 80*time.Millisecond || downloaded == wantSize) {
				onProgress(DownloadProgress{Downloaded: downloaded, Total: wantSize})
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("download interrupted: %w", readErr)
		}
	}
	if downloaded != wantSize {
		return fmt.Errorf("download incomplete: expected %d bytes, got %d", wantSize, downloaded)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("finalize staged archive: %w", err)
	}

	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSHA, wantSHA) {
		return fmt.Errorf("SHA-256 digest mismatch: expected %s, got %s", wantSHA, gotSHA)
	}
	if onProgress != nil {
		onProgress(DownloadProgress{Downloaded: wantSize, Total: wantSize})
	}
	return nil
}

func extractZipBinary(archivePath, destPath, goos string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip archive: %w", err)
	}
	defer zr.Close()

	var match *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(strings.ReplaceAll(f.Name, "\\", "/"))
		lower := strings.ToLower(base)
		if goos == "windows" && !strings.HasSuffix(lower, ".exe") {
			continue
		}
		if !strings.HasPrefix(lower, "mihomo") {
			continue
		}
		if match != nil {
			return fmt.Errorf("zip archive contains multiple mihomo executables (%s and %s)", match.Name, f.Name)
		}
		match = f
	}
	if match == nil {
		return errors.New("zip archive does not contain a mihomo executable")
	}

	rc, err := match.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	return writeBoundedBinary(rc, destPath)
}

func extractGzipBinary(archivePath, destPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip archive: %w", err)
	}
	defer gz.Close()

	return writeBoundedBinary(gz, destPath)
}

func writeBoundedBinary(r io.Reader, destPath string) error {
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer out.Close()

	n, err := io.Copy(out, io.LimitReader(r, maxCoreBinarySize+1))
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("extracted binary is empty")
	}
	if n > maxCoreBinarySize {
		return fmt.Errorf("extracted binary exceeds %d bytes", maxCoreBinarySize)
	}
	return out.Close()
}

func archiveExtForOS(goos string) (string, error) {
	switch goos {
	case "windows":
		return ".zip", nil
	case "darwin", "linux":
		return ".gz", nil
	default:
		return "", fmt.Errorf("unsupported platform OS %q", goos)
	}
}

func matchReleaseAsset(assets []githubReleaseAsset, channel CoreChannel, goos, goarch string) (githubReleaseAsset, string, error) {
	ext, err := archiveExtForOS(goos)
	if err != nil {
		return githubReleaseAsset{}, "", err
	}
	prefix := fmt.Sprintf("mihomo-%s-%s-", goos, goarch)

	var (
		bestTier   = 99
		matched    githubReleaseAsset
		matchedVer string
		matchCount int
	)
	for _, entry := range assets {
		if !strings.HasPrefix(entry.Name, prefix) || !strings.HasSuffix(entry.Name, ext) {
			continue
		}
		rest := strings.TrimSuffix(strings.TrimPrefix(entry.Name, prefix), ext)
		tier, ver, ok := classifyAssetVariant(rest, channel, goarch)
		if !ok {
			continue
		}
		if tier < bestTier {
			bestTier = tier
			matched = entry
			matchedVer = ver
			matchCount = 1
		} else if tier == bestTier {
			matchCount++
		}
	}
	if matchCount == 0 {
		return githubReleaseAsset{}, "", fmt.Errorf("no %s release asset found for %s/%s", channel, goos, goarch)
	}
	if matchCount > 1 {
		return githubReleaseAsset{}, "", fmt.Errorf("duplicate %s release assets matched for %s/%s", channel, goos, goarch)
	}
	return matched, matchedVer, nil
}

func classifyAssetVariant(rest string, channel CoreChannel, goarch string) (int, string, bool) {
	if goarch == "amd64" {
		if ver, ok := strings.CutPrefix(rest, "compatible-"); ok {
			if isValidChannelVersion(ver, channel) {
				return 1, ver, true
			}
			return 0, "", false
		}
	}
	if isValidChannelVersion(rest, channel) {
		return 2, rest, true
	}
	return 0, "", false
}

func isValidChannelVersion(ver string, channel CoreChannel) bool {
	if ver == "" {
		return false
	}
	lower := strings.ToLower(ver)
	switch channel {
	case ChannelStable:
		if !strings.HasPrefix(ver, "v") || len(ver) < 4 {
			return false
		}
		if strings.Contains(lower, "alpha") || strings.Contains(lower, "go1") || strings.Contains(lower, "cgo") {
			return false
		}
		// Require digits directly followed by '.' after 'v' (e.g. v1.19.10),
		// rejecting ISA level variants like v1-v1.19.10, v2-v1.19.10, v3-v1.19.10.
		i := 1
		for i < len(ver) && ver[i] >= '0' && ver[i] <= '9' {
			i++
		}
		return i > 1 && i < len(ver) && ver[i] == '.'
	case ChannelAlpha:
		suffix, ok := strings.CutPrefix(ver, "alpha-")
		if !ok || len(suffix) < 4 {
			return false
		}
		if strings.Contains(lower, "go1") || strings.Contains(lower, "cgo") {
			return false
		}
		for i := 0; i < len(suffix); i++ {
			ch := suffix[i]
			isAlphaNum := (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '.' || ch == '_'
			if !isAlphaNum {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func parseSHA256Digest(digest string) (string, error) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(digest), "sha256:")
	if !ok {
		return "", errors.New("digest must start with sha256:")
	}
	return normalizeSHA256Hex(raw)
}

func normalizeSHA256Hex(raw string) (string, error) {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	decoded, err := hex.DecodeString(cleaned)
	if err != nil || len(decoded) != sha256.Size {
		return "", errors.New("expected 64 hex characters")
	}
	return cleaned, nil
}

func validateDownloadURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return errors.New("malformed URL")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return fmt.Errorf("unsupported scheme %q", parsed.Scheme)
	}
	return nil
}

func coreInstallFilename(channel CoreChannel, version, tagName, goos, _ string) string {
	ver := sanitizeFilenamePart(version)
	if ver == "" {
		ver = sanitizeFilenamePart(tagName)
	}
	if ver == "" {
		ver = "unknown"
	}
	var base string
	if channel == ChannelAlpha {
		if strings.HasPrefix(strings.ToLower(ver), "alpha-") {
			base = fmt.Sprintf("mihomo-%s", ver)
		} else {
			base = fmt.Sprintf("mihomo-alpha-%s", ver)
		}
	} else {
		base = fmt.Sprintf("mihomo-%s", ver)
	}
	if goos == "windows" {
		base += ".exe"
	}
	return base
}

func sanitizeFilenamePart(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '.' || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	return strings.Trim(b.String(), ".-_")
}

// ListInstalledCores returns all Mihomo core executables found in coresDir.
func ListInstalledCores(coresDir, activePath string) []InstalledCore {
	entries, err := os.ReadDir(coresDir)
	if err != nil {
		return nil
	}
	cleanActive := cleanComparablePath(activePath)
	var out []InstalledCore
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !isInstalledCoreFilename(name, runtime.GOOS) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		fullPath := filepath.Join(coresDir, name)
		ch, ver := parseInstalledCoreName(name)
		out = append(out, InstalledCore{
			Path:    fullPath,
			Name:    name,
			Channel: ch,
			Version: ver,
			Size:    info.Size(),
			ModTime: info.ModTime(),
			Active:  cleanActive != "" && cleanComparablePath(fullPath) == cleanActive,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func isInstalledCoreFilename(name, goos string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	lower := strings.ToLower(name)
	for _, badExt := range []string{".zip", ".gz", ".tmp", ".part", ".sha256", ".txt", ".json", ".yaml", ".yml", ".log"} {
		if strings.HasSuffix(lower, badExt) {
			return false
		}
	}
	if goos == "windows" {
		return strings.HasSuffix(lower, ".exe")
	}
	return strings.HasPrefix(lower, "mihomo") || strings.HasPrefix(lower, "clash")
}

func parseInstalledCoreName(name string) (CoreChannel, string) {
	base := strings.TrimSuffix(name, ".exe")
	if rest, ok := strings.CutPrefix(base, "mihomo-stable-"); ok {
		return ChannelStable, trimPlatformSuffix(rest)
	}
	if rest, ok := strings.CutPrefix(base, "mihomo-alpha-"); ok {
		return ChannelAlpha, "alpha-" + trimPlatformSuffix(rest)
	}
	if rest, ok := strings.CutPrefix(base, "mihomo-"); ok && isValidChannelVersion(rest, ChannelStable) {
		return ChannelStable, rest
	}
	return "", ""
}

func trimPlatformSuffix(s string) string {
	for _, osName := range []string{"-windows-", "-darwin-", "-linux-"} {
		if idx := strings.LastIndex(s, osName); idx > 0 {
			return s[:idx]
		}
	}
	return s
}

func cleanComparablePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

// SameBinaryPath reports whether two paths refer to the same binary path.
func SameBinaryPath(a, b string) bool {
	ca, cb := cleanComparablePath(a), cleanComparablePath(b)
	return ca != "" && ca == cb
}
