package geodata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	latestReleaseURL = "https://api.github.com/repos/MetaCubeX/meta-rules-dat/releases/tags/latest"
	maxReleaseSize   = 2 << 20
	maxAssetSize     = 512 << 20
)

type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

// DownloadLatest downloads and validates the complete bundle in a fresh directory
// under parent. The caller owns the directory on success. On failure no files
// from that attempt are retained.
func DownloadLatest(ctx context.Context, parent string) ([]string, error) {
	return downloadLatest(ctx, &http.Client{Timeout: 5 * time.Minute}, latestReleaseURL, parent)
}

func downloadLatest(ctx context.Context, client *http.Client, endpoint, parent string) ([]string, error) {
	release, err := fetchRelease(ctx, client, endpoint)
	if err != nil {
		return nil, fmt.Errorf("read latest geodata release: %w", err)
	}
	staged, err := os.MkdirTemp(parent, "geodata-")
	if err != nil {
		return nil, fmt.Errorf("stage geodata: %w", err)
	}
	complete := false
	defer func() {
		if !complete {
			os.RemoveAll(staged)
		}
	}()
	files := make([]string, 0, len(assets))
	for _, asset := range assets {
		path := filepath.Join(staged, asset.name)
		if err := downloadAsset(ctx, client, release[asset.upstream], path); err != nil {
			return nil, fmt.Errorf("download %s: %w", asset.upstream, err)
		}
		files = append(files, path)
	}
	complete = true
	return files, nil
}

func fetchRelease(ctx context.Context, client *http.Client, endpoint string) (map[string]releaseAsset, error) {
	resp, err := get(ctx, client, endpoint, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxReleaseSize {
		return nil, fmt.Errorf("release metadata exceeds %d bytes", maxReleaseSize)
	}
	var release struct {
		Assets []releaseAsset `json:"assets"`
	}
	if err := json.Unmarshal(data, &release); err != nil {
		return nil, err
	}
	byName := make(map[string]releaseAsset, len(assets))
	for _, asset := range assets {
		for _, entry := range release.Assets {
			if entry.Name != asset.upstream {
				continue
			}
			if _, exists := byName[asset.upstream]; exists {
				return nil, fmt.Errorf("duplicate asset %s", asset.upstream)
			}
			if entry.Size <= 0 || entry.Size > maxAssetSize {
				return nil, fmt.Errorf("invalid size %d for %s", entry.Size, asset.upstream)
			}
			digest, ok := strings.CutPrefix(entry.Digest, "sha256:")
			if decoded, err := hex.DecodeString(digest); !ok || err != nil || len(decoded) != sha256.Size {
				return nil, fmt.Errorf("missing or invalid SHA-256 digest for %s", asset.upstream)
			}
			if entry.URL == "" {
				return nil, fmt.Errorf("missing download URL for %s", asset.upstream)
			}
			byName[asset.upstream] = entry
		}
		if _, exists := byName[asset.upstream]; !exists {
			return nil, fmt.Errorf("missing asset %s", asset.upstream)
		}
	}
	return byName, nil
}

func get(ctx context.Context, client *http.Client, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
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

func downloadAsset(ctx context.Context, client *http.Client, asset releaseAsset, path string) error {
	resp, err := get(ctx, client, asset.URL, "application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.ContentLength >= 0 && resp.ContentLength != asset.Size {
		return fmt.Errorf("size mismatch: expected %d bytes, HTTP Content-Length is %d", asset.Size, resp.ContentLength)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest), io.LimitReader(resp.Body, asset.Size+1))
	if err != nil {
		return err
	}
	if size != asset.Size {
		return fmt.Errorf("size mismatch: expected %d bytes, got %d", asset.Size, size)
	}
	if !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), strings.TrimPrefix(asset.Digest, "sha256:")) {
		return fmt.Errorf("SHA-256 digest mismatch")
	}
	return file.Close()
}
