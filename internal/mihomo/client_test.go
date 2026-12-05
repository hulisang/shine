package mihomo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestReloadConfig(t *testing.T) {
	config := []byte("mixed-port: 7890\n# 中文 \"quoted\"\\value\n")
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"success", http.StatusNoContent},
		{"rejected", http.StatusBadRequest},
		{"unauthorized", http.StatusUnauthorized},
		{"server error", http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.RequestURI() != "/configs?force=true" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
				}
				if r.Header.Get("Authorization") != "Bearer test-secret" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected headers: %v", r.Header)
				}
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode body: %v", err)
				}
				if len(body) != 1 || body["payload"] != string(config) {
					t.Errorf("unexpected body: %#v", body)
				}
				if tc.status == http.StatusNoContent {
					w.WriteHeader(tc.status)
				} else {
					http.Error(w, "validation diagnostic", tc.status)
				}
			}))
			defer srv.Close()
			cli := NewClient(Endpoint{Addr: srv.URL, Secret: "test-secret"})
			defer cli.close()
			err := cli.ReloadConfig(context.Background(), config)
			if (err == nil) != (tc.status == http.StatusNoContent) {
				t.Fatalf("unexpected error: %v", err)
			}
			if err != nil && (!strings.Contains(err.Error(), "validation diagnostic") || !strings.Contains(err.Error(), fmt.Sprint(tc.status))) {
				t.Errorf("missing HTTP diagnostic: %v", err)
			}
		})
	}
}

func TestReloadConfigContextAndTransportErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	cli := NewClient(Endpoint{Addr: srv.URL})
	defer cli.close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := cli.ReloadConfig(ctx, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}
	srv.Close()
	cli.http.CloseIdleConnections()
	if err := cli.ReloadConfig(context.Background(), []byte("x")); err == nil {
		t.Fatal("expected transport error")
	}
}

func TestClientRESTAndWebSocket(t *testing.T) {
	upgrader := websocket.Upgrader{}
	selected := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/version":
			_ = json.NewEncoder(w).Encode(VersionInfo{Meta: true, Version: "v1.19.2"})
		case r.URL.Path == "/proxies":
			_ = json.NewEncoder(w).Encode(ProxiesResponse{
				Proxies: map[string]Proxy{
					"PROXY": {Name: "PROXY", Type: "Selector", Now: "HK-01", All: []string{"HK-01", "JP-01"}},
					"HK-01": {Name: "HK-01", Type: "Shadowsocks", Alive: true, History: []DelayHistory{{Delay: 42}}},
				},
			})
		case r.URL.Path == "/proxies/PROXY" && r.Method == http.MethodPut:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			selected = body["name"]
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/proxies/HK-01/delay":
			_ = json.NewEncoder(w).Encode(map[string]int{"delay": 38})
		case r.URL.Path == "/rules":
			_ = json.NewEncoder(w).Encode(RulesResponse{Rules: []Rule{{Type: "DOMAIN-SUFFIX", Payload: "google.com", Proxy: "PROXY"}}})
		case r.URL.Path == "/traffic":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(TrafficSample{Up: 1234, Down: 5678})
			time.Sleep(50 * time.Millisecond)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	cli := NewClient(Endpoint{Addr: addr, Secret: "test-secret"})
	ctx := context.Background()

	ver, err := cli.Version(ctx)
	if err != nil || ver.Version != "v1.19.2" {
		t.Fatalf("version failed: %+v, err=%v", ver, err)
	}
	proxies, err := cli.Proxies(ctx)
	if err != nil || proxies["HK-01"].LastDelay() != 42 {
		t.Fatalf("proxies failed: %+v, err=%v", proxies, err)
	}
	if err := cli.SelectProxy(ctx, "PROXY", "JP-01"); err != nil || selected != "JP-01" {
		t.Fatalf("select proxy failed: selected=%q err=%v", selected, err)
	}
	delay, err := cli.ProxyDelay(ctx, "HK-01", "", 2000)
	if err != nil || delay != 38 {
		t.Fatalf("delay failed: %d, err=%v", delay, err)
	}
	rules, err := cli.Rules(ctx)
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules failed: %+v, err=%v", rules, err)
	}

	wsCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	got := make(chan TrafficSample, 1)
	go func() {
		_ = cli.StreamTraffic(wsCtx, func(s TrafficSample) {
			select {
			case got <- s:
				cancel()
			default:
			}
		})
	}()
	select {
	case s := <-got:
		if s.Up != 1234 || s.Down != 5678 {
			t.Fatalf("unexpected traffic sample: %+v", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for traffic WS sample")
	}
}

func TestClientProvidersAndGeoEndpoints(t *testing.T) {
	var proxyUpdated, ruleUpdated string
	geoStatus := http.StatusNoContent
	geoCalls := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/providers/proxies":
			_ = json.NewEncoder(w).Encode(ProxyProvidersResponse{
				Providers: map[string]ProxyProvider{
					"my airport": {
						Name:        "my airport",
						Type:        "Proxy",
						VehicleType: "HTTP",
						Proxies:     []Proxy{{Name: "HK-1"}, {Name: "JP-1"}},
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.RawPath == "/providers/proxies/my%20airport" ||
			r.Method == http.MethodPut && r.URL.Path == "/providers/proxies/my airport":
			proxyUpdated = r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/providers/rules":
			_ = json.NewEncoder(w).Encode(RuleProvidersResponse{
				Providers: map[string]RuleProvider{
					"reject": {
						Name:        "reject",
						Type:        "Rule",
						Behavior:    "domain",
						Format:      "mrs",
						RuleCount:   1024,
						VehicleType: "HTTP",
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/providers/rules/reject":
			ruleUpdated = r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/configs/geo":
			geoCalls++
			w.WriteHeader(geoStatus)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := NewClient(Endpoint{Addr: srv.Listener.Addr().String()})
	ctx := context.Background()

	pprovs, err := cli.ProxyProviders(ctx)
	if err != nil || len(pprovs) != 1 || len(pprovs["my airport"].Proxies) != 2 {
		t.Fatalf("ProxyProviders = %+v, err=%v", pprovs, err)
	}
	if err := cli.UpdateProxyProvider(ctx, "my airport"); err != nil {
		t.Fatalf("UpdateProxyProvider: %v", err)
	}
	if proxyUpdated == "" {
		t.Fatal("PUT /providers/proxies/{name} was not called")
	}

	rprovs, err := cli.RuleProviders(ctx)
	if err != nil || len(rprovs) != 1 || rprovs["reject"].RuleCount != 1024 {
		t.Fatalf("RuleProviders = %+v, err=%v", rprovs, err)
	}
	if err := cli.UpdateRuleProvider(ctx, "reject"); err != nil {
		t.Fatalf("UpdateRuleProvider: %v", err)
	}
	if ruleUpdated == "" {
		t.Fatal("PUT /providers/rules/{name} was not called")
	}

	if err := cli.UpdateGeoDatabases(ctx); err != nil {
		t.Fatalf("UpdateGeoDatabases: %v", err)
	}
	if geoCalls != 1 {
		t.Fatalf("geoCalls = %d, want 1", geoCalls)
	}

	geoStatus = http.StatusNotFound
	if err := cli.UpdateGeoDatabases(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported on 404, got %v", err)
	}
}

func TestClientTriggerGC(t *testing.T) {
	status := http.StatusNoContent
	calls := 0
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/debug/gc" {
			calls++
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(status)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cli := NewClient(Endpoint{Addr: srv.Listener.Addr().String(), Secret: "gc-secret"})
	if err := cli.TriggerGC(t.Context()); err != nil {
		t.Fatalf("TriggerGC: %v", err)
	}
	if calls != 1 || gotAuth != "Bearer gc-secret" {
		t.Fatalf("calls=%d auth=%q", calls, gotAuth)
	}
	status = http.StatusNotFound
	if err := cli.TriggerGC(t.Context()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported on 404, got %v", err)
	}
}
