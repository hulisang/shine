package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestFailedUpdateKeepsProxyPreferences(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	previous := store.Config().SysProxy
	if err := os.Remove(store.configPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.configPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	err = store.Update(func(c *AppConfig) {
		c.SysProxy.Enabled = true
		c.SysProxy.Bypass[0] = "changed"
	})
	if err == nil {
		t.Fatal("expected a write error")
	}
	if got := store.Config().SysProxy; got.Enabled || got.Bypass[0] != previous.Bypass[0] {
		t.Fatalf("failed write changed in-memory settings: %+v", got)
	}
}

func TestBuildRuntimeConfigStrictAndNoWrite(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := []byte("old runtime config")
	if err := os.WriteFile(store.RuntimeConfigPath(), old, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := store.Config()
	cfg.ActiveProfile = "selected"
	for _, tc := range []struct {
		name, content      string
		missing, directory bool
	}{
		{name: "missing", missing: true},
		{name: "read error", directory: true},
		{name: "empty", content: "  \n"},
		{name: "empty mapping", content: "{}"},
		{name: "sequence", content: "- item"},
		{name: "scalar", content: "hello"},
		{name: "invalid", content: "foo: ["},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := store.ProfilePath(cfg.ActiveProfile)
			_ = os.Remove(p)
			if tc.directory {
				if err := os.Mkdir(p, 0o700); err != nil {
					t.Fatal(err)
				}
				defer os.Remove(p)
			} else if !tc.missing {
				if err := os.WriteFile(p, []byte(tc.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.BuildRuntimeConfig(cfg, ""); err == nil {
				t.Fatal("expected error")
			}
			got, err := os.ReadFile(store.RuntimeConfigPath())
			if err != nil || string(got) != string(old) {
				t.Fatalf("runtime changed: %q, %v", got, err)
			}
		})
	}
	cfg.ActiveProfile = ""
	data, err := store.BuildRuntimeConfig(cfg, "")
	if err != nil || !strings.Contains(string(data), "MATCH,PROXY") {
		t.Fatalf("default: %s, %v", data, err)
	}
	got, err := os.ReadFile(store.RuntimeConfigPath())
	if err != nil || string(got) != string(old) {
		t.Fatalf("build wrote runtime: %q, %v", got, err)
	}
}

func TestRuntimeConfigOverlayIPC(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Config()
	cfg.ActiveProfile = "selected"
	profile := "external-controller-pipe: inherited-pipe\nexternal-controller-unix: inherited-socket\nsecret: inherited\nproxies: []\nrules: [MATCH,DIRECT]\n"
	if err := os.WriteFile(store.ProfilePath(cfg.ActiveProfile), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.Core.MixedPort = 12345
	cfg.Core.SetAllowLAN(true)
	cfg.Core.SetIPv6(true)
	cfg.Core.SetMode("global")
	cfg.Core.SetLogLevel("debug")
	cfg.Core.ControllerAddr = "127.0.0.1:1234"
	for _, tc := range []struct {
		name, ipc, key string
		use            bool
	}{
		{name: "disabled", ipc: "/tmp/test", use: false}, {name: "empty", use: true}, {name: "unix", ipc: "/tmp/test", key: "external-controller-unix", use: true}, {name: "pipe", ipc: `\\.\pipe\test`, key: "external-controller-pipe", use: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg.Core.UseIPC = tc.use
			cfg.Core.Secret = ""
			data, err := store.BuildRuntimeConfig(cfg, tc.ipc)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := yaml.Unmarshal(data, &doc); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"external-controller-pipe", "external-controller-unix"} {
				v, ok := doc[key]
				if key == tc.key {
					if !ok || v != tc.ipc {
						t.Fatalf("%s = %v", key, v)
					}
				} else if ok {
					t.Fatalf("unexpected %s = %v", key, v)
				}
			}
			if _, ok := doc["secret"]; ok {
				t.Fatal("inherited secret retained")
			}
			for key, want := range map[string]any{"mixed-port": 12345, "allow-lan": true, "ipv6": true, "mode": "global", "log-level": "debug", "external-controller": "127.0.0.1:1234"} {
				if doc[key] != want {
					t.Errorf("%s = %v, want %v", key, doc[key], want)
				}
			}
			if _, ok := doc["rules"]; !ok {
				t.Fatal("profile rules lost")
			}
		})
	}
	cfg.Core.Secret = "configured"
	data, err := store.BuildRuntimeConfig(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["secret"] != "configured" {
		t.Fatalf("secret = %v", doc["secret"])
	}
}

func TestWriteRuntimeConfigFailureKeepsDestination(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A directory at the destination forces replacement to fail after staging.
	p := store.RuntimeConfigPath()
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+"/old", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteRuntimeConfig([]byte("new")); err == nil {
		t.Fatal("expected replacement error")
	}
	got, err := os.ReadFile(p + "/old")
	if err != nil || string(got) != "old" {
		t.Fatalf("destination changed: %q, %v", got, err)
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "."+filepath.Base(p)+"-") {
			t.Fatalf("staged file left behind: %s", entry.Name())
		}
	}
}

func TestParseSubscriptionUserinfo(t *testing.T) {
	info := ParseSubscriptionUserinfo("upload=1024; download=2048; total=10737418240; expire=1893456000")
	if info.Upload != 1024 || info.Download != 2048 || info.Total != 10737418240 || info.Expire != 1893456000 {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestStoreDownloadAndGenerateRuntimeConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=100; download=200; total=1000; expire=1900000000")
		w.Header().Set("Content-Disposition", `attachment; filename="MySub.yaml"`)
		_, _ = w.Write([]byte("proxies:\n  - {name: HK-01, type: ss, server: 1.1.1.1, port: 443, cipher: aes-128-gcm, password: pass}\nproxy-groups:\n  - {name: PROXY, type: select, proxies: [HK-01, DIRECT]}\nrules:\n  - MATCH,PROXY\n"))
	}))
	defer srv.Close()

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.DownloadProfile(context.Background(), srv.URL+"/sub", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "MySub" || meta.Upload != 100 || meta.Download != 200 || meta.Total != 1000 {
		t.Fatalf("unexpected profile meta: %+v", meta)
	}
	if store.Config().ActiveProfile != meta.ID {
		t.Fatalf("expected active profile %q, got %q", meta.ID, store.Config().ActiveProfile)
	}

	data, err := store.BuildRuntimeConfig(store.Config(), `\\.\pipe\shine-mihomo-test`)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteRuntimeConfig(data); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(store.RuntimeConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"mixed-port: 7890", `external-controller-pipe: \\.\pipe\shine-mihomo-test`, "HK-01"} {
		if !strings.Contains(text, want) {
			t.Fatalf("runtime config missing %q:\n%s", want, text)
		}
	}
}

func TestOutboundRequestUserAgentTracksAppVersion(t *testing.T) {
	SetAppVersion("1.2.3")
	t.Cleanup(func() { SetAppVersion("") })

	agents := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents <- r.UserAgent()
		if strings.HasSuffix(r.URL.Path, ".yaml") {
			_, _ = w.Write([]byte("+rules:\n  - DOMAIN,v1.example,DIRECT\n"))
			return
		}
		_, _ = w.Write([]byte("rules:\n  - MATCH,DIRECT\n"))
	}))
	defer srv.Close()

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DownloadProfile(context.Background(), srv.URL+"/sub", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DownloadOverride(context.Background(), srv.URL+"/custom.yaml", "", "", true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"subscription", "override"} {
		if got := <-agents; got != "clash.meta/1.19.0 shine/1.2.3" {
			t.Fatalf("%s User-Agent = %q", name, got)
		}
	}
}

func TestDesktopExperienceConfigDefaultsAndNormalize(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Config()
	if cfg.Theme != ThemeSystem {
		t.Fatalf("default Theme = %q, want %q", cfg.Theme, ThemeSystem)
	}
	if cfg.Backdrop != BackdropNone {
		t.Fatalf("default Backdrop = %q, want %q", cfg.Backdrop, BackdropNone)
	}
	if cfg.Language != LangSystem {
		t.Fatalf("default Language = %q, want %q", cfg.Language, LangSystem)
	}

	if err := store.Update(func(c *AppConfig) {
		c.Theme = ThemeLight
		c.Backdrop = BackdropMica
		c.Language = LangEN
		c.StartMinimized = true
		c.Shortcuts = ShortcutSettings{
			ToggleSysProxy: "Ctrl+Alt+P",
			CycleMode:      "Ctrl+Alt+M",
			ToggleWindow:   "Ctrl+Alt+S",
		}
	}); err != nil {
		t.Fatal(err)
	}

	reloaded, err := OpenStore(store.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Config()
	if got.Theme != ThemeLight || got.Backdrop != BackdropMica || got.Language != LangEN || !got.StartMinimized {
		t.Fatalf("persisted desktop settings mismatch: %+v", got)
	}
	if got.Shortcuts.ToggleSysProxy != "Ctrl+Alt+P" || got.Shortcuts.CycleMode != "Ctrl+Alt+M" || got.Shortcuts.ToggleWindow != "Ctrl+Alt+S" {
		t.Fatalf("persisted shortcuts mismatch: %+v", got.Shortcuts)
	}
}
