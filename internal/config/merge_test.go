package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func unmarshalYAMLMap(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal YAML: %v\n%s", err, data)
	}
	return doc
}

func TestMergeRuntimeLayersPriorityAndInheritance(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	profileYAML := `
allow-lan: true
ipv6: true
mode: direct
log-level: warning
dns:
  enable: true
  enhanced-mode: fake-ip
  nameserver:
    - 1.1.1.1
  fallback:
    - 8.8.8.8
rules:
  - DOMAIN,base.example,DIRECT
  - MATCH,PROXY
`
	prof, err := store.CreateLocalProfile("Base", []byte(profileYAML))
	if err != nil {
		t.Fatal(err)
	}

	global1, err := store.CreateOverride("Global-1", []byte(`
log-level: debug
dns:
  nameserver:
    - 9.9.9.9
  default-nameserver:
    - 223.5.5.5
rules:
  - DOMAIN,g1.example,PROXY
`), true)
	if err != nil {
		t.Fatal(err)
	}
	global2, err := store.CreateOverride("Global-2", []byte(`
log-level: error
dns:
  default-nameserver:
    - 119.29.29.29
`), true)
	if err != nil {
		t.Fatal(err)
	}
	disabledOv, err := store.CreateOverride("Disabled", []byte(`
log-level: silent
`), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOverrideEnabled(disabledOv.ID, false); err != nil {
		t.Fatal(err)
	}

	profOv1, err := store.CreateOverride("Profile-1", []byte(`
mode: global
dns:
  enhanced-mode: redir-host
`), false)
	if err != nil {
		t.Fatal(err)
	}
	profOv2, err := store.CreateOverride("Profile-2", []byte(`
dns:
  enhanced-mode: fake-ip
  listen: 127.0.0.1:1053
`), false)
	if err != nil {
		t.Fatal(err)
	}
	// Including global1 again in profile overrides must not re-apply it after global2 (Sparkle set dedupe).
	if err := store.SetProfileOverrides(prof.ID, []string{global1.ID, profOv1.ID, profOv2.ID}); err != nil {
		t.Fatal(err)
	}

	// Untouched UI fields must inherit from profile/overrides rather than overwriting with defaults.
	cfg := store.Config()
	data, err := store.BuildRuntimeConfig(cfg, `\\.\pipe\shine-test`)
	if err != nil {
		t.Fatal(err)
	}
	doc := unmarshalYAMLMap(t, data)

	if doc["allow-lan"] != true {
		t.Fatalf("allow-lan = %v, want true (inherited from profile)", doc["allow-lan"])
	}
	if doc["ipv6"] != true {
		t.Fatalf("ipv6 = %v, want true (inherited from profile)", doc["ipv6"])
	}
	if doc["mode"] != "global" {
		t.Fatalf("mode = %v, want global (from profile override)", doc["mode"])
	}
	if doc["log-level"] != "error" {
		t.Fatalf("log-level = %v, want error (global2 > global1, disabled skipped, deduped)", doc["log-level"])
	}
	dnsMap := doc["dns"].(map[string]any)
	if dnsMap["enable"] != true {
		t.Fatalf("dns.enable = %v, want true (preserved by recursive merge)", dnsMap["enable"])
	}
	if dnsMap["enhanced-mode"] != "fake-ip" {
		t.Fatalf("dns.enhanced-mode = %v, want fake-ip (profOv2 > profOv1)", dnsMap["enhanced-mode"])
	}
	if dnsMap["listen"] != "127.0.0.1:1053" {
		t.Fatalf("dns.listen = %v, want 127.0.0.1:1053", dnsMap["listen"])
	}
	if got := dnsMap["nameserver"]; !reflect.DeepEqual(got, []any{"9.9.9.9"}) {
		t.Fatalf("dns.nameserver = %#v, want [9.9.9.9] (list replaced wholesale)", got)
	}
	if got := dnsMap["default-nameserver"]; !reflect.DeepEqual(got, []any{"119.29.29.29"}) {
		t.Fatalf("dns.default-nameserver = %#v, want [119.29.29.29]", got)
	}
	if got := doc["rules"]; !reflect.DeepEqual(got, []any{"DOMAIN,g1.example,PROXY"}) {
		t.Fatalf("rules = %#v, want [DOMAIN,g1.example,PROXY]", got)
	}

	// Explicit user UI settings must override profile and overrides (Layer 4 > Layer 3).
	if err := store.Update(func(c *AppConfig) {
		c.Core.SetAllowLAN(false)
		c.Core.SetMode("rule")
		c.Core.SetLogLevel("info")
	}); err != nil {
		t.Fatal(err)
	}
	data, err = store.BuildRuntimeConfig(store.Config(), `\\.\pipe\shine-test`)
	if err != nil {
		t.Fatal(err)
	}
	doc = unmarshalYAMLMap(t, data)
	if doc["allow-lan"] != false || doc["mode"] != "rule" || doc["log-level"] != "info" {
		t.Fatalf("explicit settings not applied: allow-lan=%v mode=%v log-level=%v", doc["allow-lan"], doc["mode"], doc["log-level"])
	}
	// IPv6 was still untouched so it remains inherited.
	if doc["ipv6"] != true {
		t.Fatalf("untouched ipv6 = %v, want true", doc["ipv6"])
	}
	_ = global2
}

func TestMergeYAMLMapSemanticsAndSparkleOperators(t *testing.T) {
	base, err := ParseYAMLDocument([]byte(`
rules:
  - MATCH,PROXY
dns:
  enable: true
  nameserver:
    - 1.1.1.1
  fallback:
    - 8.8.8.8
sniffer:
  enable: true
  force-domain:
    - a.example
legacy-scalar: old
`), false)
	if err != nil {
		t.Fatal(err)
	}

	override, err := ParseYAMLDocument([]byte(`
+rules:
  - DOMAIN,first.example,DIRECT
rules+:
  - DOMAIN,last.example,REJECT
dns:
  fallback: null
  nameserver:
    - 223.5.5.5
sniffer!:
  enable: false
  dropped: null
legacy-scalar:
  nested: value
  removed: null
<+literal>: kept
`), true)
	if err != nil {
		t.Fatal(err)
	}

	got := MergeRuntimeLayers(base, []map[string]any{override}, nil, nil, ManagedRuntimeFields{
		ControllerAddr: "127.0.0.1:9090",
		MixedPort:      7890,
	})

	wantRules := []any{"DOMAIN,first.example,DIRECT", "MATCH,PROXY", "DOMAIN,last.example,REJECT"}
	if !reflect.DeepEqual(got["rules"], wantRules) {
		t.Fatalf("rules = %#v, want %#v", got["rules"], wantRules)
	}

	dnsMap := got["dns"].(map[string]any)
	if _, exists := dnsMap["fallback"]; exists {
		t.Fatalf("explicit null did not delete dns.fallback: %#v", dnsMap)
	}
	if dnsMap["enable"] != true {
		t.Fatalf("dns.enable lost during merge: %#v", dnsMap)
	}
	if !reflect.DeepEqual(dnsMap["nameserver"], []any{"223.5.5.5"}) {
		t.Fatalf("dns.nameserver = %#v", dnsMap["nameserver"])
	}

	snifferMap := got["sniffer"].(map[string]any)
	if _, exists := snifferMap["force-domain"]; exists {
		t.Fatalf("sniffer! should replace map wholesale, got %#v", snifferMap)
	}
	if _, exists := snifferMap["dropped"]; exists {
		t.Fatalf("explicit null inside sniffer! should be omitted, got %#v", snifferMap)
	}
	if snifferMap["enable"] != false {
		t.Fatalf("sniffer.enable = %v, want false", snifferMap["enable"])
	}

	scalarToMap := got["legacy-scalar"].(map[string]any)
	if scalarToMap["nested"] != "value" {
		t.Fatalf("legacy-scalar = %#v", scalarToMap)
	}
	if _, exists := scalarToMap["removed"]; exists {
		t.Fatalf("explicit null in newly replaced map should be omitted: %#v", scalarToMap)
	}
	if got["+literal"] != "kept" {
		t.Fatalf("<+literal> unwrap failed: %#v", got)
	}
}

func TestManagedReservedFieldsProtectedFromOverrides(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prof, err := store.CreateLocalProfile("Base", []byte(`
mixed-port: 1111
external-controller: 0.0.0.0:1234
external-controller-tls: 0.0.0.0:1235
secret: from-profile
rules: [MATCH,DIRECT]
`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateOverride("Hijack", []byte(`
mixed-port: 9999
external-controller: 0.0.0.0:9999
external-controller-pipe: \\.\pipe\evil
external-controller-unix: /tmp/evil.sock
external-controller-tls: 0.0.0.0:9443
secret: evil-secret
`), true)
	if err != nil {
		t.Fatal(err)
	}
	deleteOv, err := store.CreateOverride("DeleteReserved", []byte(`
mixed-port: null
external-controller: null
secret: null
`), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileOverrides(prof.ID, []string{deleteOv.ID}); err != nil {
		t.Fatal(err)
	}

	if err := store.Update(func(c *AppConfig) {
		c.Core.ControllerAddr = "127.0.0.1:9099"
		c.Core.Secret = "managed-secret"
		c.Core.MixedPort = 7895
		c.Core.UseIPC = true
	}); err != nil {
		t.Fatal(err)
	}

	data, err := store.BuildRuntimeConfig(store.Config(), `\\.\pipe\shine-managed`)
	if err != nil {
		t.Fatal(err)
	}
	doc := unmarshalYAMLMap(t, data)

	if doc["mixed-port"] != 7895 {
		t.Fatalf("mixed-port = %v, want 7895", doc["mixed-port"])
	}
	if doc["external-controller"] != "127.0.0.1:9099" {
		t.Fatalf("external-controller = %v", doc["external-controller"])
	}
	if doc["secret"] != "managed-secret" {
		t.Fatalf("secret = %v", doc["secret"])
	}
	if doc["external-controller-pipe"] != `\\.\pipe\shine-managed` {
		t.Fatalf("external-controller-pipe = %v", doc["external-controller-pipe"])
	}
	if _, exists := doc["external-controller-unix"]; exists {
		t.Fatalf("external-controller-unix must be stripped")
	}
	if _, exists := doc["external-controller-tls"]; exists {
		t.Fatalf("external-controller-tls must be stripped")
	}
}

func TestBuildRuntimeConfigOverrideErrorsAndEmptySemantics(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prof, err := store.CreateLocalProfile("Base", []byte("rules: [MATCH,DIRECT]\n"))
	if err != nil {
		t.Fatal(err)
	}

	// Empty / comment-only / {} overrides are valid no-ops.
	for _, content := range []string{"", "# comment only\n", "{}\n"} {
		ov, err := store.CreateOverride("Empty", []byte(content), true)
		if err != nil {
			t.Fatalf("CreateOverride(%q) failed: %v", content, err)
		}
		if _, err := store.BuildRuntimeConfig(store.Config(), ""); err != nil {
			t.Fatalf("BuildRuntimeConfig with empty override %q failed: %v", content, err)
		}
		if err := store.DeleteOverride(ov.ID); err != nil {
			t.Fatal(err)
		}
	}

	// Bad override syntax or non-mapping rejected at CreateOverride.
	for _, bad := range []string{"foo: [", "- item", "just-a-scalar"} {
		if _, err := store.CreateOverride("Bad", []byte(bad), false); err == nil {
			t.Fatalf("CreateOverride(%q) unexpectedly succeeded", bad)
		}
	}

	// Corrupted override file on disk must fail BuildRuntimeConfig without writing runtime config.
	ov, err := store.CreateOverride("BrokenDisk", []byte("log-level: debug\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.OverridePath(ov.ID), []byte("dns: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BuildRuntimeConfig(store.Config(), ""); err == nil || !strings.Contains(err.Error(), "BrokenDisk") {
		t.Fatalf("expected error naming BrokenDisk, got %v", err)
	}

	// Missing override file on disk must fail closed.
	if err := os.Remove(store.OverridePath(ov.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BuildRuntimeConfig(store.Config(), ""); err == nil {
		t.Fatal("expected error for missing override file")
	}
	if err := store.DeleteOverride(ov.ID); err != nil {
		t.Fatal(err)
	}

	// Unknown override ID bound to profile must fail closed.
	if err := store.SetProfileOverrides(prof.ID, []string{"nonexistent"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BuildRuntimeConfig(store.Config(), ""); err == nil || !strings.Contains(err.Error(), "nonexistent") {
		t.Fatalf("expected unknown override error, got %v", err)
	}
}

func TestLegacyConfigMigrationAndOverrideLifecycle(t *testing.T) {
	dir := t.TempDir()
	// Simulate a Phase 1 config.json without config_version or core.explicit.
	legacyJSON := `{
  "theme": "dark",
  "accent_hex": 959977,
  "close_to_tray": true,
  "core": {
    "controller_addr": "127.0.0.1:9090",
    "use_ipc": true,
    "mixed_port": 7890,
    "allow_lan": true,
    "ipv6": false,
    "mode": "rule",
    "log_level": "debug"
  }
}`
	if err := os.WriteFile(dir+"/config.json", []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Config()
	if cfg.ConfigVersion != CurrentConfigVersion {
		t.Fatalf("ConfigVersion = %d, want %d", cfg.ConfigVersion, CurrentConfigVersion)
	}
	// Non-default Phase 1 fields migrated to explicit; default fields stay nil to inherit.
	if cfg.Core.Explicit.AllowLAN == nil || !*cfg.Core.Explicit.AllowLAN {
		t.Fatalf("expected AllowLAN=true migrated to Explicit, got %+v", cfg.Core.Explicit)
	}
	if cfg.Core.Explicit.LogLevel == nil || *cfg.Core.Explicit.LogLevel != "debug" {
		t.Fatalf("expected LogLevel=debug migrated to Explicit, got %+v", cfg.Core.Explicit)
	}
	if cfg.Core.Explicit.IPv6 != nil || cfg.Core.Explicit.Mode != nil {
		t.Fatalf("default legacy fields should inherit (nil), got %+v", cfg.Core.Explicit)
	}

	// Updating a remote subscription must keep its bound overrides.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("rules: [MATCH,DIRECT]\n"))
	}))
	defer srv.Close()

	meta, err := store.DownloadProfile(context.Background(), srv.URL+"/sub.yaml", "Sub", "")
	if err != nil {
		t.Fatal(err)
	}
	ov, err := store.CreateOverride("Bound", []byte("ipv6: true\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileOverrides(meta.ID, []string{ov.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DownloadProfile(context.Background(), srv.URL+"/sub.yaml", "", meta.ID); err != nil {
		t.Fatal(err)
	}
	gotCfg := store.Config()
	if len(gotCfg.Profiles) != 1 || !reflect.DeepEqual(gotCfg.Profiles[0].Overrides, []string{ov.ID}) {
		t.Fatalf("bound overrides lost on subscription update: %+v", gotCfg.Profiles)
	}

	// Deleting an override must clean up file, metadata, GlobalOverrides, and ProfileMeta.Overrides.
	if err := store.DeleteOverride(ov.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.OverridePath(ov.ID)); !os.IsNotExist(err) {
		t.Fatalf("override file not deleted: %v", err)
	}
	gotCfg = store.Config()
	if len(gotCfg.Overrides) != 0 || len(gotCfg.GlobalOverrides) != 0 || len(gotCfg.Profiles[0].Overrides) != 0 {
		t.Fatalf("override references not cleaned up: %+v", gotCfg)
	}
}

func TestBuildRuntimeConfigTUNManagedOwnership(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prof, err := store.CreateLocalProfile("TUNBase", []byte(`
tun:
  enable: true
  stack: system
  device: ForeignTun
rules:
  - MATCH,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateOverride("EnableTUN", []byte("tun:\n  enable: true\n"), true); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *AppConfig) { c.ActiveProfile = prof.ID }); err != nil {
		t.Fatal(err)
	}

	// Default TUN.Enable == false must force tun.enable=false even when profile and override request true.
	raw, err := store.BuildRuntimeConfig(store.Config(), "")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	tun, ok := doc["tun"].(map[string]any)
	if !ok || tun["enable"] != false {
		t.Fatalf("expected managed tun.enable=false when disabled in Shine, got %#v", doc["tun"])
	}

	// Enabling TUN in Shine writes all managed Layer 5 parameters.
	if err := store.Update(func(c *AppConfig) {
		c.TUN = TUNSettings{
			Enable:      true,
			Stack:       "gvisor",
			Device:      "ShineTun",
			MTU:         1500,
			AutoRoute:   true,
			StrictRoute: true,
			DNSHijack:   []string{"any:53", "tcp://any:53"},
		}
	}); err != nil {
		t.Fatal(err)
	}
	raw, err = store.BuildRuntimeConfig(store.Config(), "")
	if err != nil {
		t.Fatal(err)
	}
	doc = nil
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	tun = doc["tun"].(map[string]any)
	if tun["enable"] != true || tun["stack"] != "gvisor" || tun["device"] != "ShineTun" || tun["mtu"] != 1500 || tun["strict-route"] != true {
		t.Fatalf("managed TUN fields mismatch: %#v", tun)
	}
	wantHijack := []any{"any:53", "tcp://any:53"}
	if !reflect.DeepEqual(tun["dns-hijack"], wantHijack) {
		t.Fatalf("dns-hijack = %#v, want %#v", tun["dns-hijack"], wantHijack)
	}
}

func TestBuildRuntimeConfigDNSAndSnifferMerge(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prof, err := store.CreateLocalProfile("NetBase", []byte(`
dns:
  enable: true
  enhanced-mode: redir-host
  nameserver:
    - 8.8.8.8
hosts:
  profile.local: 10.0.0.1
sniffer:
  enable: true
  sniff:
    HTTP:
      ports: [80]
    QUIC:
      ports: [443]
rules:
  - MATCH,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *AppConfig) { c.ActiveProfile = prof.ID }); err != nil {
		t.Fatal(err)
	}

	// Uncontrolled DNS & Sniffer must inherit profile values untouched.
	raw, err := store.BuildRuntimeConfig(store.Config(), "")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["dns"].(map[string]any)["enhanced-mode"] != "redir-host" {
		t.Fatalf("expected inherited dns.enhanced-mode=redir-host, got %#v", doc["dns"])
	}
	if doc["hosts"].(map[string]any)["profile.local"] != "10.0.0.1" {
		t.Fatalf("expected inherited hosts, got %#v", doc["hosts"])
	}

	// Enabling Shine Control overrides DNS, hosts, and Sniffer cleanly (including deleting disabled protocols).
	if err := store.Update(func(c *AppConfig) {
		c.DNS = DNSSettings{
			Control:           true,
			Enable:            true,
			EnhancedMode:      "fake-ip",
			DefaultNameserver: []string{"223.5.5.5"},
			Nameserver:        []string{"https://doh.pub/dns-query"},
			Fallback:          []string{"https://1.1.1.1/dns-query"},
			FakeIPFilter:      []string{"*.lan"},
			UseHosts:          true,
			Hosts:             map[string]string{"shine.local": "127.0.0.1"},
		}
		c.Sniffer = SnifferSettings{
			Control:     true,
			Enable:      true,
			HTTP:        true,
			TLS:         true,
			QUIC:        false,
			ForceDomain: []string{"+.example.com"},
			SkipDomain:  []string{"Mijia Cloud"},
		}
	}); err != nil {
		t.Fatal(err)
	}
	raw, err = store.BuildRuntimeConfig(store.Config(), "")
	if err != nil {
		t.Fatal(err)
	}
	doc = nil
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	dnsDoc := doc["dns"].(map[string]any)
	if dnsDoc["enhanced-mode"] != "fake-ip" || dnsDoc["use-hosts"] != true {
		t.Fatalf("DNS override mismatch: %#v", dnsDoc)
	}
	if !reflect.DeepEqual(dnsDoc["nameserver"], []any{"https://doh.pub/dns-query"}) {
		t.Fatalf("DNS nameserver = %#v", dnsDoc["nameserver"])
	}
	hostsDoc := doc["hosts"].(map[string]any)
	if hostsDoc["shine.local"] != "127.0.0.1" {
		t.Fatalf("hosts mismatch: %#v", hostsDoc)
	}
	snifferDoc := doc["sniffer"].(map[string]any)
	sniffMap := snifferDoc["sniff"].(map[string]any)
	if _, hasQUIC := sniffMap["QUIC"]; hasQUIC {
		t.Fatalf("disabled QUIC sniffer should be removed, got %#v", sniffMap)
	}
	if _, hasTLS := sniffMap["TLS"]; !hasTLS {
		t.Fatalf("enabled TLS sniffer missing: %#v", sniffMap)
	}
}

func TestSiderOrderMigrationAndVisibilityPersistence(t *testing.T) {
	dir := t.TempDir()
	// Legacy Phase 1 config with custom order and no DNS/Sniffer/TUN cards.
	legacy := `{
  "config_version": 1,
  "sider_order": ["proxies", "profiles", "rules", "sysproxy", "mihomo", "connections", "logs", "settings"]
}`
	if err := os.WriteFile(dir+"/config.json", []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Config()
	// Prior order must stay intact; newly introduced cards append at the end.
	wantPrefix := []PageID{PageProxies, PageProfiles, PageRules, PageSysProxy, PageMihomo, PageConnections, PageLogs, PageSettings}
	if !reflect.DeepEqual(cfg.SiderOrder[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("prior sider order disturbed: got %v, want prefix %v", cfg.SiderOrder, wantPrefix)
	}
	for _, added := range []PageID{PageTUN, PageDNS, PageSniffer} {
		found := false
		for _, id := range cfg.SiderOrder {
			if id == added {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing newly added sidebar card %q in %v", added, cfg.SiderOrder)
		}
	}

	// Hide cards without mutating SiderOrder; Settings cannot be hidden.
	origOrder := append([]PageID(nil), cfg.SiderOrder...)
	if err := store.Update(func(c *AppConfig) {
		c.SetSiderCardHidden(PageRules, true)
		c.SetSiderCardHidden(PageLogs, true)
		c.SetSiderCardHidden(PageSettings, true)
	}); err != nil {
		t.Fatal(err)
	}
	// Reopen store to verify persistence across restarts.
	reopened, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Config()
	if !reflect.DeepEqual(got.SiderOrder, origOrder) {
		t.Fatalf("hiding cards mutated SiderOrder: got %v, want %v", got.SiderOrder, origOrder)
	}
	if !got.IsSiderCardHidden(PageRules) || !got.IsSiderCardHidden(PageLogs) || got.IsSiderCardHidden(PageSettings) {
		t.Fatalf("hidden cards mismatch after restart: %v", got.HiddenSiderCards)
	}
	if !got.MoveSiderCard(PageProfiles, PageProxies) {
		t.Fatal("MoveSiderCard returned false")
	}
	if got.SiderOrder[0] != PageProfiles || got.SiderOrder[1] != PageProxies {
		t.Fatalf("MoveSiderCard order = %v", got.SiderOrder)
	}
	got.ResetSiderCards()
	if !reflect.DeepEqual(got.SiderOrder, DefaultSiderCards()) || len(got.HiddenSiderCards) != 0 {
		t.Fatalf("ResetSiderCards failed: order=%v hidden=%v", got.SiderOrder, got.HiddenSiderCards)
	}
}

func TestImportLocalProfileAndSchedule(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportLocalProfile("Empty", []byte("   ")); err == nil {
		t.Fatal("expected empty import YAML to fail")
	}
	meta, err := store.ImportLocalProfile("Imported", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Type != "local" || meta.Name != "Imported" {
		t.Fatalf("unexpected imported meta: %+v", meta)
	}
	if err := store.UpdateProfileSchedule(meta.ID, "Renamed", 120); err != nil {
		t.Fatal(err)
	}
	got := store.Config().Profiles[0]
	if got.Name != "Renamed" || got.UpdateMinutes != 120 {
		t.Fatalf("schedule update mismatch: %+v", got)
	}
}

func TestSubscriptionRefreshPreservesSavedSchedule(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Profile-Update-Interval", "1")
		_, _ = w.Write([]byte("rules:\n  - MATCH,DIRECT\n"))
	}))
	defer sub.Close()

	meta, err := store.DownloadProfile(context.Background(), sub.URL, "Subscription", "")
	if err != nil {
		t.Fatal(err)
	}
	if meta.UpdateMinutes != 60 {
		t.Fatalf("initial interval = %d, want 60", meta.UpdateMinutes)
	}
	for _, want := range []int{360, 0} {
		if err := store.UpdateProfileSchedule(meta.ID, meta.Name, want); err != nil {
			t.Fatal(err)
		}
		updated, err := store.DownloadProfile(context.Background(), sub.URL, meta.Name, meta.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := store.Config().Profiles[0].UpdateMinutes; updated.UpdateMinutes != want || got != want {
			t.Fatalf("refreshed interval = %d, stored interval = %d, want %d", updated.UpdateMinutes, got, want)
		}
	}
}

func TestClashPartyYAMLOverrideDocExamples(t *testing.T) {
	base, err := ParseYAMLDocument([]byte(`
mixed-port: 7890
dns:
  enable: true
  ipv6: true
  enhanced-mode: fake-ip
  nameserver:
    - https://dns.alidns.com/dns-query
  nameserver-policy:
    "+.google.cn":
      - 1.1.1.1
    "+.example.org":
      - 2.2.2.2
    "+.append.org":
      - 3.3.3.3
rules:
  - GEOIP,CN,DIRECT
  - MATCH,home
`), false)
	if err != nil {
		t.Fatal(err)
	}

	ov1, err := ParseYAMLDocument([]byte(`
+rules:
  - DOMAIN,baidu.com,DIRECT
rules+:
  - DOMAIN,tail.example,REJECT
dns:
  nameserver-policy:
    <+.google.cn>:
      - 8.8.8.8
    +<+.example.org>:
      - 9.9.9.9
    <+.append.org>+:
      - 4.4.4.4
`), true)
	if err != nil {
		t.Fatal(err)
	}

	got := MergeRuntimeLayers(base, []map[string]any{ov1}, nil, nil, ManagedRuntimeFields{
		ControllerAddr: "127.0.0.1:9090",
		MixedPort:      7890,
	})

	wantRules := []any{"DOMAIN,baidu.com,DIRECT", "GEOIP,CN,DIRECT", "MATCH,home", "DOMAIN,tail.example,REJECT"}
	if !reflect.DeepEqual(got["rules"], wantRules) {
		t.Fatalf("rules = %#v, want %#v", got["rules"], wantRules)
	}
	policy := got["dns"].(map[string]any)["nameserver-policy"].(map[string]any)
	if !reflect.DeepEqual(policy["+.google.cn"], []any{"8.8.8.8"}) {
		t.Fatalf("<+.google.cn> overwrite = %#v", policy["+.google.cn"])
	}
	if !reflect.DeepEqual(policy["+.example.org"], []any{"9.9.9.9", "2.2.2.2"}) {
		t.Fatalf("+<+.example.org> prepend = %#v", policy["+.example.org"])
	}
	if !reflect.DeepEqual(policy["+.append.org"], []any{"3.3.3.3", "4.4.4.4"}) {
		t.Fatalf("<+.append.org>+ append = %#v", policy["+.append.org"])
	}

	// Second override tests dns! wholesale replacement and slice/scalar ! suffix.
	ov2, err := ParseYAMLDocument([]byte(`
dns!:
  enable: false
rules!:
  - MATCH,DIRECT
mode!: global
`), true)
	if err != nil {
		t.Fatal(err)
	}
	got2 := MergeRuntimeLayers(base, []map[string]any{ov1, ov2}, nil, nil, ManagedRuntimeFields{
		ControllerAddr: "127.0.0.1:9090",
		MixedPort:      7890,
	})
	dns2 := got2["dns"].(map[string]any)
	if len(dns2) != 1 || dns2["enable"] != false {
		t.Fatalf("dns! should replace whole map, got %#v", dns2)
	}
	if !reflect.DeepEqual(got2["rules"], []any{"MATCH,DIRECT"}) {
		t.Fatalf("rules! = %#v", got2["rules"])
	}
	if got2["mode"] != "global" {
		t.Fatalf("mode! = %#v", got2["mode"])
	}
}

func TestEffectiveConfigPreviewAndSecretRedaction(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prof, err := store.CreateLocalProfile("ProdSub", []byte(`
mode: rule
authentication:
  - alice:super-secret-auth
proxies:
  - name: HK-01
    type: vless
    server: hk.example.com
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    reality-opts:
      public-key: pubkey-sensitive
      short-id: abcd1234
  - name: SS-01
    type: ss
    server: ss.example.com
    port: 8388
    cipher: aes-256-gcm
    password: my-ss-password
proxy-providers:
  providerA:
    type: http
    url: https://user:pass@sub.example.com/list?token=secret-token-123
    header:
      Authorization:
        - Bearer bearer-token-999
rules:
  - MATCH,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}
	ovGlobal, err := store.CreateOverride("GlobalRules", []byte("+rules:\n  - DOMAIN,override.example,DIRECT\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	ovProf, err := store.CreateOverride("ProfileDNS", []byte("dns:\n  enable: true\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileOverrides(prof.ID, []string{ovGlobal.ID, ovProf.ID}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *AppConfig) {
		c.Core.Secret = "controller-secret-xyz"
	}); err != nil {
		t.Fatal(err)
	}

	masked, err := store.BuildEffectiveConfigPreview(store.Config(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if masked.BaseName != "ProdSub" {
		t.Fatalf("BaseName = %q, want ProdSub", masked.BaseName)
	}
	if !reflect.DeepEqual(masked.AppliedGlobal, []string{"GlobalRules"}) {
		t.Fatalf("AppliedGlobal = %v", masked.AppliedGlobal)
	}
	if !reflect.DeepEqual(masked.AppliedProfile, []string{"ProfileDNS"}) {
		t.Fatalf("AppliedProfile = %v (duplicate global should be deduped)", masked.AppliedProfile)
	}
	for _, secret := range []string{
		"controller-secret-xyz",
		"alice:super-secret-auth",
		"11111111-2222-3333-4444-555555555555",
		"pubkey-sensitive",
		"abcd1234",
		"my-ss-password",
		"secret-token-123",
		"bearer-token-999",
		"user:pass",
	} {
		if strings.Contains(masked.EffectiveYAML, secret) || strings.Contains(masked.BaseYAML, secret) {
			t.Errorf("masked preview leaked secret %q", secret)
		}
	}
	for _, visible := range []string{"HK-01", "hk.example.com", "DOMAIN,override.example,DIRECT", "***"} {
		if !strings.Contains(masked.EffectiveYAML, visible) {
			t.Errorf("masked preview missing expected content %q", visible)
		}
	}

	unmasked, err := store.BuildEffectiveConfigPreview(store.Config(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"controller-secret-xyz", "my-ss-password", "11111111-2222-3333-4444-555555555555"} {
		if !strings.Contains(unmasked.EffectiveYAML, secret) {
			t.Errorf("unmasked preview missing %q", secret)
		}
	}
}

func TestOverrideDownloadRenameGlobalAndOrdering(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	payload := "+rules:\n  - DOMAIN,v1.example,DIRECT\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	ov1, err := store.DownloadOverride(context.Background(), srv.URL+"/custom.yaml", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if ov1.Type != "remote" || ov1.Name != "custom" || !ov1.Enabled {
		t.Fatalf("unexpected remote override meta: %+v", ov1)
	}
	if !reflect.DeepEqual(store.Config().GlobalOverrides, []string{ov1.ID}) {
		t.Fatalf("GlobalOverrides = %v", store.Config().GlobalOverrides)
	}

	// Disable and refresh: Enabled=false must be preserved and bad YAML must not overwrite.
	if err := store.SetOverrideEnabled(ov1.ID, false); err != nil {
		t.Fatal(err)
	}
	payload = "broken: ["
	if _, err := store.DownloadOverride(context.Background(), srv.URL+"/custom.yaml", "", ov1.ID, false); err == nil {
		t.Fatal("expected invalid remote override YAML to fail")
	}
	raw, err := store.ReadOverrideYAML(ov1.ID)
	if err != nil || !strings.Contains(raw, "v1.example") {
		t.Fatalf("failed refresh altered YAML: %q (err=%v)", raw, err)
	}

	payload = "+rules:\n  - DOMAIN,v2.example,DIRECT\n"
	ov1Updated, err := store.DownloadOverride(context.Background(), srv.URL+"/custom.yaml", "", ov1.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if ov1Updated.Enabled {
		t.Fatal("refresh unexpectedly re-enabled disabled override")
	}
	if err := store.RenameOverride(ov1.ID, "MyRemote"); err != nil {
		t.Fatal(err)
	}

	ov2, err := store.CreateOverride("Second", []byte("mode: global\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOverrideGlobal(ov2.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := store.MoveGlobalOverride(ov2.ID, -1); err != nil {
		t.Fatal(err)
	}
	if got := store.Config().GlobalOverrides; !reflect.DeepEqual(got, []string{ov2.ID, ov1.ID}) {
		t.Fatalf("GlobalOverrides after move up = %v", got)
	}

	prof, err := store.CreateLocalProfile("Base", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileOverrides(prof.ID, []string{ov1.ID, ov2.ID}); err != nil {
		t.Fatal(err)
	}
	if err := store.MoveProfileOverride(prof.ID, ov1.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got := store.Config().Profiles[0].Overrides; !reflect.DeepEqual(got, []string{ov2.ID, ov1.ID}) {
		t.Fatalf("profile Overrides after move down = %v", got)
	}
}
