package appupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/update"
)

func genKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func makeZipBytes(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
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

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestRejectsBadSignatureMissingSigTamperedAndExpiredFeed(t *testing.T) {
	pubA, privA := genKeyPair(t)
	pubB, privB := genKeyPair(t)
	_, privRogue := genKeyPair(t)

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	var feedBytes []byte
	var sigText string
	var omitSig bool

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write(feedBytes)
		case "/latest.json.sig":
			if omitSig {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(sigText))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	makeFeed := func(appID, channel, ver string, expires time.Time) []byte {
		f := update.Feed{
			Schema:  update.SchemaVersion,
			App:     appID,
			Channel: channel,
			Expires: expires,
			Latest: update.Release{
				Version: ver,
				Date:    now.Add(-time.Hour),
				Assets: []update.Asset{
					{
						OS:     "windows",
						Arch:   "amd64",
						Format: update.FormatNSIS,
						URL:    srv.URL + "/shine-0.2.0-windows-amd64-setup.exe",
						Size:   16,
						SHA256: sha256Hex([]byte("0123456789abcdef")),
					},
				},
			},
		}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	newSvc := func(keys ...ed25519.PublicKey) *Service {
		svc, err := NewService(Config{
			FeedURL:        srv.URL + "/latest.json",
			PublicKeys:     keys,
			AppID:          "dev.shine.mihomo",
			Channel:        "stable",
			CurrentVersion: "0.1.0",
			InstallKind:    InstallKindInstalled,
			GOOS:           "windows",
			GOARCH:         "amd64",
			HTTP:           srv.Client(),
			Now:            func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}

	// 1. Missing signature file (404) and empty/malformed signature must both be rejected.
	feedBytes = makeFeed("dev.shine.mihomo", "stable", "0.2.0", now.Add(24*time.Hour))
	omitSig = true
	if _, err := newSvc(pubA).Check(context.Background()); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("missing .sig: got %v, want 404 error", err)
	}
	omitSig = false
	sigText = "not-a-valid-signature"
	if _, err := newSvc(pubA).Check(context.Background()); !errors.Is(err, update.ErrSignature) {
		t.Fatalf("malformed .sig: got %v, want ErrSignature", err)
	}

	// 2. Signature produced by untrusted rogue key must be rejected.
	var err error
	sigText, err = update.Sign(feedBytes, privRogue)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newSvc(pubA).Check(context.Background()); !errors.Is(err, update.ErrSignature) {
		t.Fatalf("wrong signing key: got %v, want ErrSignature", err)
	}

	// 3. Tampering with feed bytes after valid signing must be rejected.
	sigText, err = update.Sign(feedBytes, privA)
	if err != nil {
		t.Fatal(err)
	}
	feedBytes = bytes.Replace(feedBytes, []byte("0.2.0"), []byte("0.9.9"), 1)
	if _, err := newSvc(pubA).Check(context.Background()); !errors.Is(err, update.ErrSignature) {
		t.Fatalf("tampered feed: got %v, want ErrSignature", err)
	}

	// 4. Expired feed must be rejected even with a valid signature.
	feedBytes = makeFeed("dev.shine.mihomo", "stable", "0.2.0", now.Add(-time.Minute))
	sigText, _ = update.Sign(feedBytes, privA)
	if _, err := newSvc(pubA).Check(context.Background()); !errors.Is(err, update.ErrExpired) {
		t.Fatalf("expired feed: got %v, want ErrExpired", err)
	}

	// 5. Wrong app ID must be rejected even with a valid signature.
	feedBytes = makeFeed("dev.other.app", "stable", "0.2.0", now.Add(24*time.Hour))
	sigText, _ = update.Sign(feedBytes, privA)
	if _, err := newSvc(pubA).Check(context.Background()); !errors.Is(err, update.ErrManifest) {
		t.Fatalf("wrong app id: got %v, want ErrManifest", err)
	}

	// 6. Key rotation: feed signed by privB is accepted when both pubA and pubB are trusted.
	feedBytes = makeFeed("dev.shine.mihomo", "stable", "0.2.0", now.Add(24*time.Hour))
	sigText, _ = update.Sign(feedBytes, privB)
	res, err := newSvc(pubA, pubB).Check(context.Background())
	if err != nil || !res.Available || res.Release.Version != "0.2.0" {
		t.Fatalf("key rotation check failed: res=%+v err=%v", res, err)
	}
}

func TestRejectsCorruptedArchiveChecksumAndSize(t *testing.T) {
	pub, priv := genKeyPair(t)
	goodBytes := []byte("real-installer-payload-bytes-1234567890")
	badChecksumBytes := []byte("evil-installer-payload-bytes-1234567890") // exact same length, wrong hash
	truncatedBytes := []byte("short")

	var serveBytes []byte
	var feedBytes []byte
	var sigText string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write(feedBytes)
		case "/latest.json.sig":
			_, _ = w.Write([]byte(sigText))
		case "/shine-0.2.0-windows-amd64-setup.exe":
			_, _ = w.Write(serveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	feed := update.Feed{
		Schema:  update.SchemaVersion,
		App:     "dev.shine.mihomo",
		Channel: "stable",
		Latest: update.Release{
			Version: "0.2.0",
			Date:    time.Now().UTC(),
			Assets: []update.Asset{
				{
					OS:     "windows",
					Arch:   "amd64",
					Format: update.FormatNSIS,
					URL:    srv.URL + "/shine-0.2.0-windows-amd64-setup.exe",
					Size:   int64(len(goodBytes)),
					SHA256: sha256Hex(goodBytes),
				},
			},
		},
	}
	var err error
	feedBytes, err = json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	sigText, err = update.Sign(feedBytes, priv)
	if err != nil {
		t.Fatal(err)
	}

	svc, err := NewService(Config{
		FeedURL:        srv.URL + "/latest.json",
		PublicKeys:     []ed25519.PublicKey{pub},
		AppID:          "dev.shine.mihomo",
		Channel:        "stable",
		CurrentVersion: "0.1.0",
		InstallKind:    InstallKindInstalled,
		GOOS:           "windows",
		GOARCH:         "amd64",
		HTTP:           srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Check(context.Background())
	if err != nil || !res.Available {
		t.Fatalf("Check failed: res=%+v err=%v", res, err)
	}

	// Corrupted bytes with matching size -> ErrChecksum and no file kept.
	serveBytes = badChecksumBytes
	dlDir := filepath.Join(t.TempDir(), "bad-hash")
	if path, err := svc.Download(context.Background(), res.Asset, dlDir, nil); !errors.Is(err, update.ErrChecksum) || path != "" {
		t.Fatalf("corrupted checksum: path=%q err=%v, want ErrChecksum", path, err)
	}
	if entries, _ := os.ReadDir(dlDir); len(entries) != 0 {
		t.Fatalf("expected corrupted download to be cleaned up, found %v", entries)
	}

	// Truncated bytes -> ErrSize and no file kept.
	serveBytes = truncatedBytes
	dlDir2 := filepath.Join(t.TempDir(), "bad-size")
	if path, err := svc.Download(context.Background(), res.Asset, dlDir2, nil); !errors.Is(err, update.ErrSize) || path != "" {
		t.Fatalf("wrong size: path=%q err=%v, want ErrSize", path, err)
	}
	if entries, _ := os.ReadDir(dlDir2); len(entries) != 0 {
		t.Fatalf("expected truncated download to be cleaned up, found %v", entries)
	}
}

func TestInstalledAndPortableUpdateFlows(t *testing.T) {
	pub, priv := genKeyPair(t)
	nsisBytes := []byte("MZ-fake-nsis-installer-0.2.0")
	zipBytes := makeZipBytes(t, map[string][]byte{
		"shine.exe":         []byte("MZ-fake-portable-shine-0.2.0"),
		"geodata/geoip.dat": []byte("geoip-bytes"),
	})

	var feedBytes []byte
	var sigText string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write(feedBytes)
		case "/latest.json.sig":
			_, _ = w.Write([]byte(sigText))
		case "/shine-0.2.0-windows-amd64-setup.exe":
			_, _ = w.Write(nsisBytes)
		case "/shine-0.2.0-windows-amd64.zip":
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	feed := update.Feed{
		Schema:  update.SchemaVersion,
		App:     "dev.shine.mihomo",
		Channel: "stable",
		Latest: update.Release{
			Version: "0.2.0",
			Date:    time.Now().UTC(),
			Assets: []update.Asset{
				{
					OS:     "windows",
					Arch:   "amd64",
					Format: update.FormatNSIS,
					URL:    srv.URL + "/shine-0.2.0-windows-amd64-setup.exe",
					Size:   int64(len(nsisBytes)),
					SHA256: sha256Hex(nsisBytes),
				},
				{
					OS:     "windows",
					Arch:   "amd64",
					Format: update.FormatZIP,
					URL:    srv.URL + "/shine-0.2.0-windows-amd64.zip",
					Size:   int64(len(zipBytes)),
					SHA256: sha256Hex(zipBytes),
				},
			},
		},
	}
	var err error
	feedBytes, err = json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	sigText, err = update.Sign(feedBytes, priv)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Installed (NSIS) flow selects FormatNSIS and hands Artifact to InstallFunc.
	var gotNSIS update.InstallOptions
	var nsisQuit bool
	installedSvc, err := NewService(Config{
		FeedURL:        srv.URL + "/latest.json",
		PublicKeys:     []ed25519.PublicKey{pub},
		AppID:          "dev.shine.mihomo",
		Channel:        "stable",
		CurrentVersion: "0.1.0",
		InstallKind:    InstallKindInstalled,
		GOOS:           "windows",
		GOARCH:         "amd64",
		HTTP:           srv.Client(),
		InstallFunc: func(opts update.InstallOptions, quit func()) error {
			gotNSIS = opts
			quit()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resNSIS, err := installedSvc.Check(context.Background())
	if err != nil || !resNSIS.Available || resNSIS.Asset.Format != update.FormatNSIS {
		t.Fatalf("installed Check: res=%+v err=%v", resNSIS, err)
	}
	nsisPath, err := installedSvc.Download(context.Background(), resNSIS.Asset, filepath.Join(t.TempDir(), "nsis"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := installedSvc.Install(nsisPath, resNSIS.Asset, resNSIS.Release.Version, func() { nsisQuit = true }, nil); err != nil {
		t.Fatal(err)
	}
	if !nsisQuit || gotNSIS.Artifact != nsisPath || gotNSIS.Payload != "" {
		t.Fatalf("installed Install handoff mismatch: quit=%v opts=%+v", nsisQuit, gotNSIS)
	}

	// 2. Portable (ZIP) flow selects FormatZIP, unpacks safely, and hands Payload dir to InstallFunc.
	var gotPortable update.InstallOptions
	var portableExeFound, portableGeoFound, portableQuit bool
	portableSvc, err := NewService(Config{
		FeedURL:        srv.URL + "/latest.json",
		PublicKeys:     []ed25519.PublicKey{pub},
		AppID:          "dev.shine.mihomo",
		Channel:        "stable",
		CurrentVersion: "0.1.0",
		InstallKind:    InstallKindPortable,
		GOOS:           "windows",
		GOARCH:         "amd64",
		HTTP:           srv.Client(),
		InstallFunc: func(opts update.InstallOptions, quit func()) error {
			gotPortable = opts
			if data, err := os.ReadFile(filepath.Join(opts.Payload, "shine.exe")); err == nil && string(data) == "MZ-fake-portable-shine-0.2.0" {
				portableExeFound = true
			}
			if data, err := os.ReadFile(filepath.Join(opts.Payload, "geodata", "geoip.dat")); err == nil && string(data) == "geoip-bytes" {
				portableGeoFound = true
			}
			quit()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resZip, err := portableSvc.Check(context.Background())
	if err != nil || !resZip.Available || resZip.Asset.Format != update.FormatZIP {
		t.Fatalf("portable Check: res=%+v err=%v", resZip, err)
	}
	zipPath, err := portableSvc.Download(context.Background(), resZip.Asset, filepath.Join(t.TempDir(), "zip"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := portableSvc.Install(zipPath, resZip.Asset, resZip.Release.Version, func() { portableQuit = true }, nil); err != nil {
		t.Fatal(err)
	}
	if !portableQuit || gotPortable.Artifact != "" || gotPortable.Payload == "" || !portableExeFound || !portableGeoFound {
		t.Fatalf("portable Install handoff mismatch: quit=%v exe=%v geo=%v opts=%+v", portableQuit, portableExeFound, portableGeoFound, gotPortable)
	}
}

func TestExtractPortablePayloadRejectsZipSlipAndMissingExe(t *testing.T) {
	dir := t.TempDir()

	// Zip-slip path traversal must be rejected.
	slipZip := filepath.Join(dir, "slip.zip")
	if err := os.WriteFile(slipZip, makeZipBytes(t, map[string][]byte{
		"shine.exe":   []byte("ok"),
		"../evil.exe": []byte("evil"),
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ExtractPortablePayload(slipZip, filepath.Join(dir, "out1"), "shine.exe"); !errors.Is(err, update.ErrManifest) {
		t.Fatalf("expected zip-slip ErrManifest, got %v", err)
	}

	// Missing expected executable must be rejected.
	noExeZip := filepath.Join(dir, "noexe.zip")
	if err := os.WriteFile(noExeZip, makeZipBytes(t, map[string][]byte{
		"README.txt": []byte("hello"),
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ExtractPortablePayload(noExeZip, filepath.Join(dir, "out2"), "shine.exe"); !errors.Is(err, update.ErrManifest) {
		t.Fatalf("expected missing exe ErrManifest, got %v", err)
	}
}

func TestDetectInstallKindAndPublicKeyList(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "shine.exe")
	if err := os.WriteFile(exe, []byte("exe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := DetectInstallKind(exe); got != InstallKindPortable {
		t.Fatalf("without Uninstall.exe got %q, want portable", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "Uninstall.exe"), []byte("uninst"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := DetectInstallKind(exe); got != InstallKindInstalled {
		t.Fatalf("with Uninstall.exe got %q, want installed", got)
	}

	pub1, _ := genKeyPair(t)
	pub2, _ := genKeyPair(t)
	raw := "# comment\n\n" + base64.StdEncoding.EncodeToString(pub1) + "\n" + base64.StdEncoding.EncodeToString(pub2) + "\n"
	keys, err := ParsePublicKeyList(raw)
	if err != nil || len(keys) != 2 {
		t.Fatalf("ParsePublicKeyList: len=%d err=%v", len(keys), err)
	}
}
