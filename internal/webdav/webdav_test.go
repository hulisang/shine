package webdav

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"shine/internal/config"
)

func seedTestStore(t *testing.T) *config.Store {
	t.Helper()
	dir := t.TempDir()
	store, err := config.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	profYAML := []byte("proxies:\n  - {name: HK-01, type: ss, server: 1.1.1.1, port: 443, cipher: aes-128-gcm, password: node-secret}\nproxy-groups:\n  - {name: PROXY, type: select, proxies: [HK-01, DIRECT]}\nrules:\n  - MATCH,PROXY\n")
	if _, err := store.CreateLocalProfile("MainSub", profYAML); err != nil {
		t.Fatal(err)
	}
	ovYAML := []byte("log-level: debug\n")
	ov, err := store.CreateOverride("DebugOv", ovYAML, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.AppConfig) {
		c.Theme = config.ThemeDark
		c.Backdrop = config.BackdropMica
		c.Language = config.LangEN
		c.AccentHex = 0x10B981
		c.AutoStart = true
		c.SysProxy.Enabled = true
		c.SysProxy.Mode = config.SysProxyModePAC
		c.TUN.Enable = true
		c.Core.BinaryPath = `C:\machine-a\cores\mihomo.exe`
		c.Core.Secret = "controller-bearer-secret"
		c.Core.SetAuthentication([]string{"alice:topsecret"})
		c.Shortcuts.ToggleSysProxy = "Ctrl+Alt+P"
		c.WebDAV = config.WebDAVConfig{
			URL:            "https://dav.example.com/dav",
			Username:       "u1",
			Password:       "dav-super-secret",
			Dir:            "shine",
			IncludeSecrets: false,
		}
		if len(c.Profiles) > 0 {
			c.Profiles[0].Overrides = []string{ov.ID}
		}
	}); err != nil {
		t.Fatal(err)
	}
	// Put machine-local files in cores/, work/, updates/ that MUST NOT be exported.
	_ = os.WriteFile(filepath.Join(store.CoresDir(), "mihomo.exe"), []byte("big-binary"), 0o600)
	_ = os.WriteFile(filepath.Join(store.WorkDir(), "geoip.metadb"), []byte("geo-data"), 0o600)
	_ = os.MkdirAll(filepath.Join(store.DataDir(), "updates"), 0o755)
	_ = os.WriteFile(filepath.Join(store.DataDir(), "updates", "shine-setup.exe"), []byte("setup"), 0o600)
	return store
}

func TestBuildBackupScopeAndSensitiveFieldPolicy(t *testing.T) {
	store := seedTestStore(t)

	// 1. Default (IncludeSecrets=false): scrubs core.secret, core.authentication, webdav.password, binary_path, auto_start, sys_proxy.enabled, tun.enable.
	zipBytes, manifest, err := BuildBackup(store, BackupOptions{IncludeSecrets: false})
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Schema != BackupSchemaVersion || manifest.App != BackupAppID || manifest.IncludeSecrets {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	var cfgBytes []byte
	for _, f := range zr.File {
		names[f.Name] = true
		if f.Name == "config.json" {
			rc, _ := f.Open()
			cfgBytes, _ = io.ReadAll(rc)
			_ = rc.Close()
		}
	}
	for _, excluded := range []string{"cores/mihomo.exe", "work/geoip.metadb", "updates/shine-setup.exe"} {
		if names[excluded] {
			t.Fatalf("machine-local file %q must not be exported", excluded)
		}
	}
	for _, wantSecret := range []string{"dav-super-secret", "controller-bearer-secret", "alice:topsecret", `C:\machine-a\cores\mihomo.exe`} {
		if strings.Contains(string(cfgBytes), wantSecret) {
			t.Fatalf("config.json in backup leaked %q", wantSecret)
		}
	}

	// 2. IncludeSecrets=true: includes core.secret and core.authentication, STILL never exports webdav.password or binary_path.
	zipWithSecrets, manifest2, err := BuildBackup(store, BackupOptions{IncludeSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	if !manifest2.IncludeSecrets {
		t.Fatal("expected manifest.IncludeSecrets=true")
	}
	validated, err := ValidateBackup(zipWithSecrets)
	if err != nil {
		t.Fatal(err)
	}
	if validated.Config.Core.Secret != "controller-bearer-secret" {
		t.Fatalf("expected Core.Secret preserved, got %q", validated.Config.Core.Secret)
	}
	if len(validated.Config.Core.Authentication) != 1 || validated.Config.Core.Authentication[0] != "alice:topsecret" {
		t.Fatalf("expected Core.Authentication preserved, got %v", validated.Config.Core.Authentication)
	}
	if validated.Config.WebDAV.Password != "" || validated.Config.Core.BinaryPath != "" {
		t.Fatalf("webdav.password and binary_path must never be exported: %+v / %q", validated.Config.WebDAV, validated.Config.Core.BinaryPath)
	}
}

func TestFreshInstallRestorePreservesLocalRuntimeSettings(t *testing.T) {
	srcStore := seedTestStore(t)
	zipBytes, _, err := BuildBackup(srcStore, BackupOptions{IncludeSecrets: true})
	if err != nil {
		t.Fatal(err)
	}

	// Fresh machine B with its own local mihomo path and WebDAV login.
	dstStore, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := dstStore.Update(func(c *config.AppConfig) {
		c.Core.BinaryPath = `D:\fresh-machine\mihomo.exe`
		c.WebDAV = config.WebDAVConfig{
			URL:      "https://dav.machine-b.example/dav",
			Username: "bob",
			Password: "bob-local-password",
			Dir:      "shine",
		}
	}); err != nil {
		t.Fatal(err)
	}

	summary, err := RestoreBackup(dstStore, zipBytes)
	if err != nil {
		t.Fatal(err)
	}
	if summary.ProfileCount != 1 || summary.OverrideCount != 1 || !summary.IncludeSecrets {
		t.Fatalf("unexpected restore summary: %+v", summary)
	}

	got := dstStore.Config()
	if got.Theme != config.ThemeDark || got.Backdrop != config.BackdropMica || got.Language != config.LangEN || got.AccentHex != 0x10B981 {
		t.Fatalf("UI settings not restored: %+v", got)
	}
	if got.Shortcuts.ToggleSysProxy != "Ctrl+Alt+P" {
		t.Fatalf("shortcuts not restored: %+v", got.Shortcuts)
	}
	if got.SysProxy.Enabled || got.TUN.Enable {
		t.Fatalf("sys_proxy.enabled (%v) and tun.enable (%v) must stay false after restore", got.SysProxy.Enabled, got.TUN.Enable)
	}
	if got.Core.BinaryPath != `D:\fresh-machine\mihomo.exe` {
		t.Fatalf("local binary_path was overwritten: %q", got.Core.BinaryPath)
	}
	if got.WebDAV.Password != "bob-local-password" || got.WebDAV.Username != "bob" {
		t.Fatalf("local WebDAV credentials were overwritten: %+v", got.WebDAV)
	}
	if len(got.Profiles) != 1 || got.Profiles[0].Name != "MainSub" || got.ActiveProfile != got.Profiles[0].ID {
		t.Fatalf("profiles not restored cleanly: %+v", got.Profiles)
	}
	if len(got.Overrides) != 1 || got.Overrides[0].Name != "DebugOv" {
		t.Fatalf("overrides not restored cleanly: %+v", got.Overrides)
	}
	// Restored store must build a valid runtime Mihomo config immediately!
	runtimeYAML, err := dstStore.BuildRuntimeConfig(got, `\\.\pipe\shine-test`)
	if err != nil {
		t.Fatalf("BuildRuntimeConfig after restore failed: %v", err)
	}
	if !strings.Contains(string(runtimeYAML), "HK-01") || !strings.Contains(string(runtimeYAML), "log-level: debug") {
		t.Fatalf("restored runtime config missing expected profile/override content:\n%s", string(runtimeYAML))
	}
}

func TestCorruptOrInvalidBackupsNeverOverwriteUsableData(t *testing.T) {
	store := seedTestStore(t)
	origCfg, origProfiles, origOverrides, err := store.SnapshotForBackup()
	if err != nil {
		t.Fatal(err)
	}
	goodZip, _, err := BuildBackup(store, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}

	makeRawZip := func(files map[string][]byte) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for k, v := range files {
			w, _ := zw.Create(k)
			_, _ = w.Write(v)
		}
		_ = zw.Close()
		return buf.Bytes()
	}

	// Build a tampered copy where config.json is altered without updating manifest.json SHA-256.
	tamperZip := func(mut func(map[string][]byte)) []byte {
		zr, err := zip.NewReader(bytes.NewReader(goodZip), int64(len(goodZip)))
		if err != nil {
			t.Fatal(err)
		}
		m := map[string][]byte{}
		for _, f := range zr.File {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			m[f.Name] = b
		}
		mut(m)
		return makeRawZip(m)
	}

	badCases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"not a zip", []byte("corrupted garbage bytes")},
		{"missing manifest", makeRawZip(map[string][]byte{"config.json": []byte("{}")})},
		{"tampered config sha256", tamperZip(func(m map[string][]byte) {
			m["config.json"] = append(m["config.json"], '\n')
		})},
		{"wrong app id in manifest", tamperZip(func(m map[string][]byte) {
			var mf BackupManifest
			_ = json.Unmarshal(m["manifest.json"], &mf)
			mf.App = "dev.other.app"
			m["manifest.json"], _ = json.Marshal(mf)
		})},
		{"missing profile yaml", tamperZip(func(m map[string][]byte) {
			for k := range m {
				if strings.HasPrefix(k, "profiles/") {
					delete(m, k)
				}
			}
		})},
		{"zip slip path", tamperZip(func(m map[string][]byte) {
			m["../evil.yaml"] = []byte("evil: true\n")
		})},
		{"extra unlisted file", tamperZip(func(m map[string][]byte) {
			m["overrides/smuggled.yaml"] = []byte("x: 1\n")
		})},
		{"invalid yaml in profile", func() []byte {
			// Rebuild a valid manifest SHA-256 around broken YAML so YAML validation itself is tested!
			return tamperZip(func(m map[string][]byte) {
				var mf BackupManifest
				_ = json.Unmarshal(m["manifest.json"], &mf)
				for i, f := range mf.Files {
					if strings.HasPrefix(f.Path, "profiles/") {
						broken := []byte("proxies: [\n  unclosed: {:::")
						sum := sha256.Sum256(broken)
						m[f.Path] = broken
						mf.Files[i].Size = int64(len(broken))
						mf.Files[i].SHA256 = hex.EncodeToString(sum[:])
					}
				}
				m["manifest.json"], _ = json.Marshal(mf)
			})
		}()},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := RestoreBackup(store, tc.data); err == nil {
				t.Fatalf("expected RestoreBackup to reject %s", tc.name)
			}
			// Confirm existing usable data is completely unchanged.
			curCfg, curProfiles, curOverrides, err := store.SnapshotForBackup()
			if err != nil {
				t.Fatalf("store damaged after rejected restore %s: %v", tc.name, err)
			}
			if curCfg.ActiveProfile != origCfg.ActiveProfile || curCfg.Core.Secret != origCfg.Core.Secret || len(curProfiles) != len(origProfiles) || len(curOverrides) != len(origOverrides) {
				t.Fatalf("existing data mutated after rejected restore %s", tc.name)
			}
			for id, origData := range origProfiles {
				if !bytes.Equal(curProfiles[id], origData) {
					t.Fatalf("profile %s bytes changed after rejected restore %s", id, tc.name)
				}
			}
		})
	}
}

func TestWebDAVClientProtocolRoundTrip(t *testing.T) {
	// Reject non-loopback plaintext HTTP.
	if _, err := NewClient(ClientConfig{BaseURL: "http://dav.example.com/remote"}); err == nil {
		t.Fatal("expected NewClient to reject remote plaintext HTTP")
	}

	// Spin up an in-memory RFC 4918 WebDAV server over TLS.
	var mu sync.Mutex
	dirs := map[string]bool{"/dav": true}
	files := map[string][]byte{}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:secret123"))

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		clean := strings.TrimRight(r.URL.Path, "/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "MKCOL":
			if dirs[clean] {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			dirs[clean] = true
			w.WriteHeader(http.StatusCreated)
		case "PROPFIND":
			if !dirs[clean] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
			fmt.Fprintf(&b, `<D:response><D:href>%s/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, clean)
			if r.Header.Get("Depth") != "0" {
				for p, data := range files {
					if strings.HasPrefix(p, clean+"/") {
						fmt.Fprintf(&b, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:getcontentlength>%d</D:getcontentlength><D:getlastmodified>%s</D:getlastmodified><D:resourcetype/></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`,
							p, len(data), time.Now().UTC().Format(http.TimeFormat))
					}
				}
			}
			b.WriteString(`</D:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(b.String()))
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			files[clean] = data
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, ok := files[clean]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(files, clean)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	cli, err := NewClient(ClientConfig{
		BaseURL:  srv.URL + "/dav",
		Username: "alice",
		Password: "secret123",
		Dir:      "shine",
		HTTP:     srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := cli.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}

	srcStore := seedTestStore(t)
	zipBytes, _, err := BuildBackup(srcStore, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	name := DefaultBackupFilename(time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC))
	if err := cli.UploadBackup(ctx, name, zipBytes); err != nil {
		t.Fatalf("UploadBackup failed: %v", err)
	}

	list, err := cli.ListBackups(ctx)
	if err != nil || len(list) != 1 || list[0].Name != name || list[0].Size != int64(len(zipBytes)) {
		t.Fatalf("ListBackups = (%+v, %v)", list, err)
	}

	gotBytes, err := cli.DownloadBackup(ctx, name)
	if err != nil || !bytes.Equal(gotBytes, zipBytes) {
		t.Fatalf("DownloadBackup mismatch: len=%d err=%v", len(gotBytes), err)
	}

	freshStore, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreBackup(freshStore, gotBytes); err != nil {
		t.Fatalf("RestoreBackup from WebDAV failed: %v", err)
	}
	if len(freshStore.Config().Profiles) != 1 || freshStore.Config().Profiles[0].Name != "MainSub" {
		t.Fatalf("freshStore profiles mismatch after WebDAV restore: %+v", freshStore.Config().Profiles)
	}

	if err := cli.DeleteBackup(ctx, name); err != nil {
		t.Fatalf("DeleteBackup failed: %v", err)
	}
	if list2, err := cli.ListBackups(ctx); err != nil || len(list2) != 0 {
		t.Fatalf("expected empty list after delete, got (%+v, %v)", list2, err)
	}
}
