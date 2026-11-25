package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestFailedUpdateKeepsProxyPreferences(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	previous := store.Config().SysProxy
	if err := os.Mkdir(store.configPath()+".tmp", 0700); err != nil {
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

	outPath, err := store.GenerateRuntimeConfig(store.Config(), `\\.\pipe\shine-mihomo-test`)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(outPath)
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
