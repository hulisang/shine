package mihomo

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeZipArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeGzipArchive(t *testing.T, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Digest(b []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
}

func TestFetchReleasePlatformAndChannelMatching(t *testing.T) {
	winCompat := makeZipArchive(t, map[string][]byte{"mihomo-windows-amd64-compatible.exe": []byte("win-compat")})
	winStd := makeZipArchive(t, map[string][]byte{"mihomo-windows-amd64.exe": []byte("win-std")})
	winArm := makeZipArchive(t, map[string][]byte{"mihomo-windows-arm64.exe": []byte("win-arm")})
	macArm := makeGzipArchive(t, []byte("darwin-arm64-bin"))
	linuxCompat := makeGzipArchive(t, []byte("linux-amd64-compat-bin"))
	alphaCompat := makeZipArchive(t, map[string][]byte{"mihomo-windows-amd64-compatible.exe": []byte("alpha-bin")})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stable":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v1.19.10",
				"prerelease":   false,
				"published_at": "2026-05-01T10:00:00Z",
				"assets": []githubReleaseAsset{
					{Name: "mihomo-windows-amd64-v3-v1.19.10.zip", URL: "http://" + r.Host + "/a/v3", Size: int64(len(winStd)), Digest: sha256Digest(winStd)},
					{Name: "mihomo-windows-amd64-go120-v1.19.10.zip", URL: "http://" + r.Host + "/a/go120", Size: int64(len(winStd)), Digest: sha256Digest(winStd)},
					{Name: "mihomo-windows-amd64-v1.19.10.zip", URL: "http://" + r.Host + "/a/std", Size: int64(len(winStd)), Digest: sha256Digest(winStd)},
					{Name: "mihomo-windows-amd64-compatible-v1.19.10.zip", URL: "http://" + r.Host + "/a/compat", Size: int64(len(winCompat)), Digest: sha256Digest(winCompat)},
					{Name: "mihomo-windows-arm64-v1.19.10.zip", URL: "http://" + r.Host + "/a/arm", Size: int64(len(winArm)), Digest: sha256Digest(winArm)},
					{Name: "mihomo-darwin-arm64-v1.19.10.gz", URL: "http://" + r.Host + "/a/mac", Size: int64(len(macArm)), Digest: sha256Digest(macArm)},
					{Name: "mihomo-linux-amd64-compatible-v1.19.10.gz", URL: "http://" + r.Host + "/a/linux", Size: int64(len(linuxCompat)), Digest: sha256Digest(linuxCompat)},
				},
			})
		case "/stable-no-compat":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":   "v1.19.10",
				"prerelease": false,
				"assets": []githubReleaseAsset{
					{Name: "mihomo-windows-amd64-v1-v1.19.10.zip", URL: "http://" + r.Host + "/a/v1", Size: int64(len(winStd)), Digest: sha256Digest(winStd)},
					{Name: "mihomo-windows-amd64-v1.19.10.zip", URL: "http://" + r.Host + "/a/std", Size: int64(len(winStd)), Digest: sha256Digest(winStd)},
				},
			})
		case "/alpha":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "Prerelease-Alpha",
				"prerelease":   true,
				"published_at": "2026-05-02T12:30:00Z",
				"assets": []githubReleaseAsset{
					{Name: "mihomo-windows-amd64-v3-alpha-8b7c9d0.zip", URL: "http://" + r.Host + "/a/av3", Size: int64(len(alphaCompat)), Digest: sha256Digest(alphaCompat)},
					{Name: "mihomo-windows-amd64-compatible-alpha-8b7c9d0.zip", URL: "http://" + r.Host + "/a/ac", Size: int64(len(alphaCompat)), Digest: sha256Digest(alphaCompat)},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tests := []struct {
		name      string
		stableURL string
		channel   CoreChannel
		goos      string
		goarch    string
		wantAsset string
		wantVer   string
	}{
		{"win amd64 prefers compatible", srv.URL + "/stable", ChannelStable, "windows", "amd64", "mihomo-windows-amd64-compatible-v1.19.10.zip", "v1.19.10"},
		{"win amd64 falls back to standard", srv.URL + "/stable-no-compat", ChannelStable, "windows", "amd64", "mihomo-windows-amd64-v1.19.10.zip", "v1.19.10"},
		{"win arm64", srv.URL + "/stable", ChannelStable, "windows", "arm64", "mihomo-windows-arm64-v1.19.10.zip", "v1.19.10"},
		{"darwin arm64", srv.URL + "/stable", ChannelStable, "darwin", "arm64", "mihomo-darwin-arm64-v1.19.10.gz", "v1.19.10"},
		{"linux amd64", srv.URL + "/stable", ChannelStable, "linux", "amd64", "mihomo-linux-amd64-compatible-v1.19.10.gz", "v1.19.10"},
		{"explicit alpha win amd64", srv.URL + "/stable", ChannelAlpha, "windows", "amd64", "mihomo-windows-amd64-compatible-alpha-8b7c9d0.zip", "alpha-8b7c9d0"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := ReleaseClient{
				HTTP:      srv.Client(),
				StableURL: tc.stableURL,
				AlphaURL:  srv.URL + "/alpha",
				GOOS:      tc.goos,
				GOARCH:    tc.goarch,
			}
			got, err := client.FetchRelease(t.Context(), tc.channel)
			if err != nil {
				t.Fatalf("FetchRelease: %v", err)
			}
			if got.AssetName != tc.wantAsset || got.Version != tc.wantVer {
				t.Fatalf("got (%s, %s), want (%s, %s)", got.AssetName, got.Version, tc.wantAsset, tc.wantVer)
			}
			if len(got.SHA256) != 64 {
				t.Fatalf("expected 64-char sha256, got %q", got.SHA256)
			}
		})
	}
}

func TestFetchReleaseRejectsMissingOrInvalidSHA256AndPrereleaseOnStable(t *testing.T) {
	payload := makeZipArchive(t, map[string][]byte{"mihomo.exe": []byte("bin")})
	cases := []struct {
		name      string
		body      map[string]any
		wantError string
	}{
		{
			name: "missing digest",
			body: map[string]any{
				"tag_name": "v1.19.10",
				"assets": []githubReleaseAsset{
					{Name: "mihomo-windows-amd64-v1.19.10.zip", URL: "https://example.invalid/a.zip", Size: int64(len(payload)), Digest: ""},
				},
			},
			wantError: "missing or invalid SHA-256 digest",
		},
		{
			name: "malformed digest",
			body: map[string]any{
				"tag_name": "v1.19.10",
				"assets": []githubReleaseAsset{
					{Name: "mihomo-windows-amd64-v1.19.10.zip", URL: "https://example.invalid/a.zip", Size: int64(len(payload)), Digest: "md5:deadbeef"},
				},
			},
			wantError: "missing or invalid SHA-256 digest",
		},
		{
			name: "prerelease on stable channel",
			body: map[string]any{
				"tag_name":   "v1.19.10",
				"prerelease": true,
				"assets": []githubReleaseAsset{
					{Name: "mihomo-windows-amd64-v1.19.10.zip", URL: "https://example.invalid/a.zip", Size: int64(len(payload)), Digest: sha256Digest(payload)},
				},
			},
			wantError: "prerelease",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(tc.body)
			}))
			defer srv.Close()

			client := ReleaseClient{HTTP: srv.Client(), StableURL: srv.URL, GOOS: "windows", GOARCH: "amd64"}
			_, err := client.FetchRelease(t.Context(), ChannelStable)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got err %v, want error containing %q", err, tc.wantError)
			}
		})
	}
}

func TestDownloadCoreZipAndGzipSuccessAndProgress(t *testing.T) {
	t.Run("zip windows", func(t *testing.T) {
		binaryContent := []byte("MZ-fake-mihomo-windows-binary")
		archive := makeZipArchive(t, map[string][]byte{
			"nested/../../mihomo-windows-amd64.exe": binaryContent,
		})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archive)))
			_, _ = w.Write(archive)
		}))
		defer srv.Close()

		coresDir := t.TempDir()
		existing := filepath.Join(coresDir, "mihomo-old.exe")
		if err := os.WriteFile(existing, []byte("keep-old"), 0o644); err != nil {
			t.Fatal(err)
		}

		client := ReleaseClient{HTTP: srv.Client(), GOOS: "windows", GOARCH: "amd64"}
		rel := ReleaseInfo{
			Channel:     ChannelStable,
			TagName:     "v1.19.10",
			Version:     "v1.19.10",
			AssetName:   "mihomo-windows-amd64-compatible-v1.19.10.zip",
			DownloadURL: srv.URL + "/asset.zip",
			Size:        int64(len(archive)),
			SHA256:      strings.TrimPrefix(sha256Digest(archive), "sha256:"),
			GOOS:        "windows",
			GOARCH:      "amd64",
		}
		var progress []DownloadProgress
		dest, err := client.DownloadCore(t.Context(), rel, coresDir, func(p DownloadProgress) {
			progress = append(progress, p)
		})
		if err != nil {
			t.Fatalf("DownloadCore: %v", err)
		}
		if filepath.Dir(dest) != coresDir {
			t.Fatalf("installed outside coresDir: %s", dest)
		}
		if filepath.Base(dest) != "mihomo-v1.19.10.exe" {
			t.Fatalf("unexpected filename: %s", filepath.Base(dest))
		}
		gotBytes, err := os.ReadFile(dest)
		if err != nil || !bytes.Equal(gotBytes, binaryContent) {
			t.Fatalf("binary mismatch: got %q, err %v", gotBytes, err)
		}
		if len(progress) == 0 || progress[len(progress)-1].Downloaded != int64(len(archive)) {
			t.Fatalf("expected final progress == %d, got %+v", len(archive), progress)
		}
		entries, err := os.ReadDir(coresDir)
		if err != nil || len(entries) != 2 {
			t.Fatalf("expected only old + installed binary (no leftover staging), got %d entries (err=%v)", len(entries), err)
		}
	})

	t.Run("gzip linux", func(t *testing.T) {
		binaryContent := []byte("#!/bin/sh\necho mihomo\n")
		archive := makeGzipArchive(t, binaryContent)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(archive)
		}))
		defer srv.Close()

		coresDir := t.TempDir()
		client := ReleaseClient{HTTP: srv.Client(), GOOS: "linux", GOARCH: "amd64"}
		rel := ReleaseInfo{
			Channel:     ChannelAlpha,
			TagName:     "Prerelease-Alpha",
			Version:     "alpha-8b7c9d0",
			AssetName:   "mihomo-linux-amd64-compatible-alpha-8b7c9d0.gz",
			DownloadURL: srv.URL + "/asset.gz",
			Size:        int64(len(archive)),
			SHA256:      strings.TrimPrefix(sha256Digest(archive), "sha256:"),
			GOOS:        "linux",
			GOARCH:      "amd64",
		}
		dest, err := client.DownloadCore(t.Context(), rel, coresDir, nil)
		if err != nil {
			t.Fatalf("DownloadCore gzip: %v", err)
		}
		if filepath.Base(dest) != "mihomo-alpha-8b7c9d0" {
			t.Fatalf("unexpected filename: %s", filepath.Base(dest))
		}
		gotBytes, err := os.ReadFile(dest)
		if err != nil || !bytes.Equal(gotBytes, binaryContent) {
			t.Fatalf("binary mismatch: got %q, err %v", gotBytes, err)
		}
	})
}

func TestDownloadCoreFailureCleansStagingOnChecksumMismatchAndInterruption(t *testing.T) {
	validArchive := makeZipArchive(t, map[string][]byte{"mihomo.exe": []byte("payload-bytes-123456")})

	t.Run("checksum mismatch", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(validArchive)
		}))
		defer srv.Close()

		coresDir := t.TempDir()
		existing := filepath.Join(coresDir, "mihomo.exe")
		if err := os.WriteFile(existing, []byte("old-core"), 0o644); err != nil {
			t.Fatal(err)
		}

		client := ReleaseClient{HTTP: srv.Client(), GOOS: "windows", GOARCH: "amd64"}
		rel := ReleaseInfo{
			Channel:     ChannelStable,
			TagName:     "v1.19.10",
			Version:     "v1.19.10",
			AssetName:   "mihomo-windows-amd64-v1.19.10.zip",
			DownloadURL: srv.URL + "/asset.zip",
			Size:        int64(len(validArchive)),
			SHA256:      strings.Repeat("0", 64), // wrong digest
			GOOS:        "windows",
			GOARCH:      "amd64",
		}
		if _, err := client.DownloadCore(t.Context(), rel, coresDir, nil); err == nil || !strings.Contains(err.Error(), "SHA-256 digest mismatch") {
			t.Fatalf("expected SHA-256 digest mismatch error, got %v", err)
		}
		assertCoresDirUnchanged(t, coresDir, existing, "old-core")
	})

	t.Run("missing sha256 refused", func(t *testing.T) {
		coresDir := t.TempDir()
		client := ReleaseClient{GOOS: "windows", GOARCH: "amd64"}
		rel := ReleaseInfo{
			Channel:     ChannelStable,
			Version:     "v1.19.10",
			AssetName:   "mihomo-windows-amd64-v1.19.10.zip",
			DownloadURL: "https://example.invalid/a.zip",
			Size:        100,
			SHA256:      "",
			GOOS:        "windows",
			GOARCH:      "amd64",
		}
		if _, err := client.DownloadCore(t.Context(), rel, coresDir, nil); err == nil || !strings.Contains(err.Error(), "SHA-256") {
			t.Fatalf("expected missing SHA-256 error, got %v", err)
		}
		entries, _ := os.ReadDir(coresDir)
		if len(entries) != 0 {
			t.Fatalf("expected empty coresDir, got %v", entries)
		}
	})

	t.Run("server drops connection mid-download", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(validArchive)))
			// Write only half of the archive and abruptly close via Hijack.
			hj, ok := w.(http.Hijacker)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			conn, buf, err := hj.Hijack()
			if err != nil {
				return
			}
			_, _ = fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", len(validArchive))
			_, _ = buf.Write(validArchive[:len(validArchive)/2])
			_ = buf.Flush()
			_ = conn.Close()
		}))
		defer srv.Close()

		coresDir := t.TempDir()
		existing := filepath.Join(coresDir, "mihomo.exe")
		if err := os.WriteFile(existing, []byte("old-core"), 0o644); err != nil {
			t.Fatal(err)
		}

		client := ReleaseClient{HTTP: srv.Client(), GOOS: "windows", GOARCH: "amd64"}
		rel := ReleaseInfo{
			Channel:     ChannelStable,
			Version:     "v1.19.10",
			AssetName:   "mihomo-windows-amd64-v1.19.10.zip",
			DownloadURL: srv.URL + "/asset.zip",
			Size:        int64(len(validArchive)),
			SHA256:      strings.TrimPrefix(sha256Digest(validArchive), "sha256:"),
			GOOS:        "windows",
			GOARCH:      "amd64",
		}
		if _, err := client.DownloadCore(t.Context(), rel, coresDir, nil); err == nil {
			t.Fatal("expected error on truncated/interrupted download")
		}
		assertCoresDirUnchanged(t, coresDir, existing, "old-core")
	})

	t.Run("context canceled mid-download", func(t *testing.T) {
		started := make(chan struct{})
		releaseHandler := make(chan struct{})
		var once sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(validArchive)))
			_, _ = w.Write(validArchive[:16])
			w.(http.Flusher).Flush()
			once.Do(func() { close(started) })
			select {
			case <-r.Context().Done():
			case <-releaseHandler:
			}
		}))
		defer func() {
			close(releaseHandler)
			srv.Close()
		}()

		coresDir := t.TempDir()
		existing := filepath.Join(coresDir, "mihomo.exe")
		if err := os.WriteFile(existing, []byte("old-core"), 0o644); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			<-started
			cancel()
		}()

		client := ReleaseClient{HTTP: srv.Client(), GOOS: "windows", GOARCH: "amd64"}
		rel := ReleaseInfo{
			Channel:     ChannelStable,
			Version:     "v1.19.10",
			AssetName:   "mihomo-windows-amd64-v1.19.10.zip",
			DownloadURL: srv.URL + "/asset.zip",
			Size:        int64(len(validArchive)),
			SHA256:      strings.TrimPrefix(sha256Digest(validArchive), "sha256:"),
			GOOS:        "windows",
			GOARCH:      "amd64",
		}
		_, err := client.DownloadCore(ctx, rel, coresDir, nil)
		if err == nil || (!errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "canceled")) {
			t.Fatalf("expected context canceled error, got %v", err)
		}
		assertCoresDirUnchanged(t, coresDir, existing, "old-core")
	})
}

func assertCoresDirUnchanged(t *testing.T, coresDir, existingPath, wantContent string) {
	t.Helper()
	entries, err := os.ReadDir(coresDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(existingPath) {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("failed download left unexpected files in coresDir: %v", names)
	}
	got, err := os.ReadFile(existingPath)
	if err != nil || string(got) != wantContent {
		t.Fatalf("existing binary modified: got %q, err %v", got, err)
	}
}

func TestListInstalledCoresSortingAndFiltering(t *testing.T) {
	coresDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	oldPath := filepath.Join(coresDir, "mihomo-v1.19.9"+ext)
	newPath := filepath.Join(coresDir, "mihomo-alpha-8b7c9d0"+ext)
	ignoredZip := filepath.Join(coresDir, "mihomo.zip")
	ignoredTmp := filepath.Join(coresDir, ".core-download-tmp")

	for _, f := range []string{oldPath, newPath, ignoredZip} {
		if err := os.WriteFile(f, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(ignoredTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(oldPath, now.Add(-time.Hour), now.Add(-time.Hour))
	_ = os.Chtimes(newPath, now, now)

	list := ListInstalledCores(coresDir, oldPath)
	if len(list) != 2 {
		t.Fatalf("expected 2 installed cores, got %+v", list)
	}
	if !list[0].Active || !SameBinaryPath(list[0].Path, oldPath) || list[0].Channel != ChannelStable || list[0].Version != "v1.19.9" {
		t.Fatalf("first entry should be active stable core, got %+v", list[0])
	}
	if list[1].Active || !SameBinaryPath(list[1].Path, newPath) || list[1].Channel != ChannelAlpha || list[1].Version != "alpha-8b7c9d0" {
		t.Fatalf("second entry should be inactive alpha core, got %+v", list[1])
	}
	_ = io.EOF
}
