package config

import (
	"strings"
	"testing"
)

func TestCoreOpsPortsBindAddressAndAuthMergeAndRedaction(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if store.Config().Core.AutoRestart {
		t.Fatal("AutoRestart must default to false (opt-in)")
	}
	if store.Config().Core.AutoRestartMax != 3 {
		t.Fatalf("AutoRestartMax default = %d, want 3", store.Config().Core.AutoRestartMax)
	}

	profYAML := []byte(`port: 17891
socks-port: 17892
bind-address: 127.0.0.1
proxies: []
rules:
  - MATCH,DIRECT
`)
	meta, err := store.ImportLocalProfile("Base", profYAML)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *AppConfig) { c.ActiveProfile = meta.ID }); err != nil {
		t.Fatal(err)
	}

	// Untouched Layer 4 fields inherit profile values.
	raw, err := store.BuildRuntimeConfig(store.Config(), "")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ParseYAMLDocument(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if doc["port"] != 17891 || doc["socks-port"] != 17892 || doc["bind-address"] != "127.0.0.1" {
		t.Fatalf("untouched Layer 4 should inherit profile ports/bind-address: %+v", doc)
	}

	// Explicitly configure independent ports (including 0 to disable port), bind-address, auth, GC, and AutoRestart.
	if err := store.Update(func(c *AppConfig) {
		c.Core.SetHTTPPort(0)
		c.Core.SetSocksPort(7892)
		c.Core.SetRedirPort(7893)
		c.Core.SetTProxyPort(7894)
		c.Core.SetBindAddress("*")
		c.Core.SetAuthentication([]string{"alice:s3cr3t"})
		c.Core.AutoGCMinutes = 15
		c.Core.AutoRestart = true
		c.Core.AutoRestartMax = 5
	}); err != nil {
		t.Fatal(err)
	}

	// Reopen from disk to verify persistence.
	reopened, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := reopened.Config()
	if cfg.Core.AutoGCMinutes != 15 || !cfg.Core.AutoRestart || cfg.Core.AutoRestartMax != 5 {
		t.Fatalf("ops settings did not persist: %+v", cfg.Core)
	}
	raw, err = reopened.BuildRuntimeConfig(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	doc, err = ParseYAMLDocument(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if doc["port"] != 0 || doc["socks-port"] != 7892 || doc["redir-port"] != 7893 || doc["tproxy-port"] != 7894 {
		t.Fatalf("explicit ports not merged into runtime config: %+v", doc)
	}
	if doc["bind-address"] != "*" {
		t.Fatalf("bind-address = %v, want *", doc["bind-address"])
	}
	authSlice, ok := doc["authentication"].([]any)
	if !ok || len(authSlice) != 1 || authSlice[0] != "alice:s3cr3t" {
		t.Fatalf("authentication not merged: %+v", doc["authentication"])
	}

	// Verify authentication is masked in effective config preview by default.
	preview, err := reopened.BuildEffectiveConfigPreview(cfg, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(preview.EffectiveYAML, "alice:s3cr3t") {
		t.Fatal("masked effective config preview leaked authentication credential")
	}
}

func TestValidateAuthEntry(t *testing.T) {
	for _, good := range []string{"alice:pass", "user:pa:ss", " u : p "} {
		if err := ValidateAuthEntry(good); err != nil {
			t.Errorf("ValidateAuthEntry(%q) unexpected err: %v", good, err)
		}
	}
	for _, bad := range []string{"", "nouserpass", ":onlypass", "onlyuser:"} {
		if err := ValidateAuthEntry(bad); err == nil {
			t.Errorf("ValidateAuthEntry(%q) expected error", bad)
		}
	}
}
