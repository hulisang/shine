package state

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/app"

	"shine/internal/config"
	"shine/internal/mihomo"
)

func TestResourcesRefreshSingleUpdateAndIndependentGeoStatus(t *testing.T) {
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(store, &proxyTestPlatform{}, &app.Invalidator{})

	var mu sync.Mutex
	proxyCount := 2
	ruleCount := 100
	updatedAt := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	var geoPostCalls atomic.Int32
	var proxyUpdateCalls atomic.Int32
	var ruleUpdateCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/configs":
			_ = json.NewEncoder(w).Encode(mihomo.CoreConfig{Mode: "rule", GeodataMode: true})
		case r.Method == http.MethodGet && r.URL.Path == "/proxies":
			_ = json.NewEncoder(w).Encode(mihomo.ProxiesResponse{Proxies: map[string]mihomo.Proxy{}})
		case r.Method == http.MethodGet && r.URL.Path == "/rules":
			_ = json.NewEncoder(w).Encode(mihomo.RulesResponse{Rules: nil})
		case r.Method == http.MethodGet && r.URL.Path == "/providers/proxies":
			mu.Lock()
			n := proxyCount
			ts := updatedAt
			mu.Unlock()
			nodes := make([]mihomo.Proxy, n)
			for i := range nodes {
				nodes[i] = mihomo.Proxy{Name: "N"}
			}
			_ = json.NewEncoder(w).Encode(mihomo.ProxyProvidersResponse{
				Providers: map[string]mihomo.ProxyProvider{
					"default": {Name: "default", VehicleType: "Compatible", Proxies: nodes},
					"Beta":    {Name: "Beta", VehicleType: "HTTP", Proxies: nodes, UpdatedAt: ts},
					"Alpha":   {Name: "Alpha", VehicleType: "File", Proxies: nodes[:1], UpdatedAt: ts},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/providers/proxies/Beta":
			proxyUpdateCalls.Add(1)
			mu.Lock()
			proxyCount = 5
			updatedAt = updatedAt.Add(time.Minute)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/providers/rules":
			mu.Lock()
			rc := ruleCount
			ts := updatedAt
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(mihomo.RuleProvidersResponse{
				Providers: map[string]mihomo.RuleProvider{
					"reject": {Name: "reject", Behavior: "domain", Format: "mrs", RuleCount: rc, VehicleType: "HTTP", UpdatedAt: ts},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/providers/rules/reject":
			ruleUpdateCalls.Add(1)
			mu.Lock()
			ruleCount = 250
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/configs/geo":
			geoPostCalls.Add(1)
			// Simulate Mihomo writing geoip.dat and ASN.mmdb into WorkDir.
			_ = os.WriteFile(filepath.Join(store.WorkDir(), "geoip.dat"), []byte("fresh-geoip"), 0o644)
			_ = os.WriteFile(filepath.Join(store.WorkDir(), "ASN.mmdb"), []byte("fresh-asn"), 0o644)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := mihomo.NewClient(mihomo.Endpoint{Addr: srv.Listener.Addr().String()})
	s.StartStreams(cli)
	defer s.StopStreams()

	// RefreshResourcesAsync must query /providers/* and inspect disk Geo files WITHOUT calling POST /configs/geo.
	s.RefreshResourcesAsync()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.Drain(nil)
		if !s.RefreshingResources && len(s.ProxyProviders) == 2 && len(s.RuleProviders) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if geoPostCalls.Load() != 0 {
		t.Fatalf("RefreshResourcesAsync must never call POST /configs/geo, got %d calls", geoPostCalls.Load())
	}
	if len(s.ProxyProviders) != 2 || s.ProxyProviders[0].Name != "Alpha" || s.ProxyProviders[1].Name != "Beta" {
		t.Fatalf("expected Compatible filtered and sorted providers, got %+v", s.ProxyProviders)
	}
	if len(s.RuleProviders) != 1 || s.RuleProviders[0].RuleCount != 100 {
		t.Fatalf("unexpected rule providers: %+v", s.RuleProviders)
	}
	for _, g := range s.GeoResources {
		if g.Exists {
			t.Fatalf("expected all geo files missing before update, got %+v", g)
		}
	}

	// Single proxy provider refresh updates only Beta and refreshes node count.
	s.UpdateProxyProviderAsync("Beta")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.Drain(nil)
		if !s.IsProxyProviderUpdating("Beta") && len(s.ProxyProviders) == 2 && len(s.ProxyProviders[1].Proxies) == 5 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if proxyUpdateCalls.Load() != 1 || len(s.ProxyProviders[1].Proxies) != 5 {
		t.Fatalf("proxy provider update failed: calls=%d providers=%+v", proxyUpdateCalls.Load(), s.ProxyProviders)
	}

	// Single rule provider refresh updates reject and refreshes rule count.
	s.UpdateRuleProviderAsync("reject")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.Drain(nil)
		if !s.IsRuleProviderUpdating("reject") && len(s.RuleProviders) == 1 && s.RuleProviders[0].RuleCount == 250 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ruleUpdateCalls.Load() != 1 || s.RuleProviders[0].RuleCount != 250 {
		t.Fatalf("rule provider update failed: calls=%d providers=%+v", ruleUpdateCalls.Load(), s.RuleProviders)
	}

	// Triggering POST /configs/geo refreshes disk status independently afterwards.
	s.UpdateGeoDatabasesAsync()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.Drain(nil)
		if !s.UpdatingGeo && geoPostCalls.Load() == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if geoPostCalls.Load() != 1 {
		t.Fatalf("POST /configs/geo calls = %d, want 1", geoPostCalls.Load())
	}
	foundGeoIP, foundASN, foundGeoSite := false, false, false
	for _, g := range s.GeoResources {
		switch g.Key {
		case "geoip":
			foundGeoIP = g.Exists && g.Size == int64(len("fresh-geoip"))
		case "asn":
			foundASN = g.Exists && g.Size == int64(len("fresh-asn"))
		case "geosite":
			foundGeoSite = g.Exists
		}
	}
	if !foundGeoIP || !foundASN || foundGeoSite {
		t.Fatalf("independent disk inspection mismatch after geo update: %+v", s.GeoResources)
	}
}
