package state

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"shine/internal/config"
	"shine/internal/mihomo"
)

func TestRenderPACScriptDefaultAndCustom(t *testing.T) {
	def := RenderPACScript("", "localhost", 7890, []string{"<local>", "127.*", "10.0.0.0/8"})
	for _, want := range []string{
		"function FindProxyForURL(url, host)",
		"isPlainHostName(host)",
		`shExpMatch(host, "127.*")`,
		`isInNet(host, "10.0.0.0", "255.0.0.0")`,
		`return "PROXY 127.0.0.1:7890; DIRECT";`,
	} {
		if !strings.Contains(def, want) {
			t.Errorf("Default PAC script missing %q:\n%s", want, def)
		}
	}

	custom := RenderPACScript(`function FindProxyForURL(u, h) { return "PROXY %proxy_host%:%proxy_port%"; }`, "127.0.0.1", 7895, nil)
	if !strings.Contains(custom, `PROXY 127.0.0.1:7895`) {
		t.Fatalf("Custom PAC template not expanded: %s", custom)
	}
}

func TestPACModeLifecycleSwitchAndUnexpectedStopRecovery(t *testing.T) {
	s, _, _, calls := newProxyTestApp(t)
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.SysProxy.Enabled = true
		c.SysProxy.Mode = config.SysProxyModeManual
	}); err != nil {
		t.Fatal(err)
	}

	// Start core in Manual mode.
	s.StartCoreAsync()
	waitCoreTask(t, s)
	s.Drain(nil)
	calls.want(t, "start", "check:127.0.0.1:7890", "apply:7890")
	if st := s.SystemProxyStatus(); st.Mode != config.SysProxyModeManual || st.PACURL != "" {
		t.Fatalf("unexpected initial manual status: %+v", st)
	}

	// Switch Manual -> PAC mode: local PAC HTTP server starts and serves valid PAC script.
	if !s.SaveSysProxyConfig(config.SysProxyModePAC, "127.0.0.1", []string{"localhost", "<local>"}, 0, "") {
		t.Fatal("SaveSysProxyConfig PAC failed")
	}
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")
	st := s.SystemProxyStatus()
	if st.Mode != config.SysProxyModePAC || st.PACURL == "" || !strings.HasPrefix(st.PACURL, "http://127.0.0.1:") {
		t.Fatalf("expected active local PAC URL, got %+v", st)
	}

	resp, err := http.Get(st.PACURL)
	if err != nil {
		t.Fatalf("GET %s failed: %v", st.PACURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "x-ns-proxy-autoconfig") {
		t.Fatalf("unexpected PAC HTTP response: status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(string(body), "PROXY 127.0.0.1:7890; DIRECT") {
		t.Fatalf("unexpected PAC body: %s", body)
	}

	// Update custom PAC script live: rev increments and HTTP body updates immediately.
	prevURL := st.PACURL
	if !s.SaveSysProxyConfig(config.SysProxyModePAC, "127.0.0.1", []string{"localhost"}, 0, `function FindProxyForURL(u,h){return "PROXY %proxy_host%:%proxy_port%";}`) {
		t.Fatal("updating custom PAC script failed")
	}
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")
	st2 := s.SystemProxyStatus()
	if st2.PACURL == prevURL {
		t.Fatalf("expected PAC URL rev to advance after script change: %s", st2.PACURL)
	}
	resp2, err := http.Get(st2.PACURL)
	if err != nil {
		t.Fatalf("GET updated PAC failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if !strings.Contains(string(body2), `PROXY 127.0.0.1:7890`) {
		t.Fatalf("updated PAC body mismatch: %s", body2)
	}

	// Switch PAC -> Manual: local PAC HTTP server shuts down cleanly.
	oldPACURL := st2.PACURL
	if !s.SaveSysProxyConfig(config.SysProxyModeManual, "127.0.0.1", []string{"localhost"}, 0, "") {
		t.Fatal("switch PAC -> Manual failed")
	}
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")
	if st3 := s.SystemProxyStatus(); st3.Mode != config.SysProxyModeManual || st3.PACURL != "" {
		t.Fatalf("expected manual mode after switch-back, got %+v", st3)
	}
	if _, err := http.Get(oldPACURL); err == nil {
		t.Fatal("local PAC HTTP server remained reachable after switching back to Manual mode")
	}

	// Switch back to PAC, then simulate unexpected PAC server listener failure -> OS proxy must restore immediately!
	if !s.SaveSysProxyConfig(config.SysProxyModePAC, "127.0.0.1", []string{"localhost"}, 0, "") {
		t.Fatal("re-enabling PAC failed")
	}
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")

	s.lifecycleMu.Lock()
	ln := s.pacServer.ln
	s.lifecycleMu.Unlock()
	_ = ln.Close() // Simulate unexpected listener crash without setting stopped=true.

	waitUntil(t, 3*time.Second, "OS proxy restored after unexpected PAC server stop", func() bool {
		return s.SystemProxyStatus().Port == 0 && s.SystemProxyStatus().PACURL == ""
	})
	calls.want(t, "restore")

	// Re-enable PAC then stop core -> OS proxy restored AND PAC HTTP server stopped.
	if !s.SaveSysProxyConfig(config.SysProxyModePAC, "127.0.0.1", []string{"localhost"}, 0, "") {
		t.Fatal("re-enabling PAC before stop failed")
	}
	calls.want(t, "check:127.0.0.1:7890", "apply:7890")
	pacBeforeStop := s.SystemProxyStatus().PACURL
	s.StopCoreAsync()
	waitCoreTask(t, s)
	calls.want(t, "restore", "stop")
	if _, err := http.Get(pacBeforeStop); err == nil {
		t.Fatal("local PAC HTTP server still running after core stop")
	}
}

func TestPerConnectionSpeedCalculation(t *testing.T) {
	s, _, _, _ := newProxyTestApp(t)
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	s.UpdateConnectionsAt(mihomo.ConnectionsSnapshot{
		Connections: []mihomo.Connection{
			{ID: "c1", Download: 1000, Upload: 500, Start: t0.Add(-10 * time.Second)},
			{ID: "c2", Download: 2000, Upload: 100, Start: t0.Add(-5 * time.Second)},
		},
	}, t0)
	if s.ActiveConns[0].DownSpeed != 0 || s.ActiveConns[0].UpSpeed != 0 {
		t.Fatalf("first sample should start at 0 speed, got %+v", s.ActiveConns[0])
	}

	// 2 seconds later: c1 downloaded +4096B (2048 B/s) and uploaded +1024B (512 B/s); c2 closed.
	s.UpdateConnectionsAt(mihomo.ConnectionsSnapshot{
		Connections: []mihomo.Connection{
			{ID: "c1", Download: 5096, Upload: 1524, Start: t0.Add(-10 * time.Second)},
		},
	}, t0.Add(2*time.Second))

	if len(s.ActiveConns) != 1 || s.ActiveConns[0].DownSpeed != 2048 || s.ActiveConns[0].UpSpeed != 512 {
		t.Fatalf("unexpected speed after 2s delta: %+v", s.ActiveConns)
	}
	if len(s.ClosedConns) != 1 || s.ClosedConns[0].ID != "c2" || s.ClosedConns[0].DownSpeed != 0 {
		t.Fatalf("closed connection not archived with 0 speed: %+v", s.ClosedConns)
	}
}
