package mihomo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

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
