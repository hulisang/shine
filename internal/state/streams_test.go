package state

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"shine/internal/mihomo"
)

func TestRefreshAllAsyncSupersedesOlderSnapshots(t *testing.T) {
	var attempts atomic.Int32
	betaEntered, betaCanceled := make(chan struct{}), make(chan struct{})
	stopEntered, stopCanceled := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/rules", func(w http.ResponseWriter, r *http.Request) {
		switch attempts.Add(1) {
		case 1:
			close(betaEntered)
			<-r.Context().Done()
			close(betaCanceled)
		case 2:
			_, _ = w.Write([]byte(`{"rules":[{"type":"DomainSuffix","payload":"gamma.marker.invalid"},{"type":"Match"}]}`))
		case 3:
			_, _ = w.Write([]byte(`{"rules":[{"type":"Match"}]}`))
		case 4:
			close(stopEntered)
			<-r.Context().Done()
			close(stopCanceled)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s, _, _, _ := newProxyTestApp(t)
	s.StartStreams(mihomo.NewClient(mihomo.Endpoint{Addr: srv.URL}))

	waitRules := func() {
		t.Helper()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.After(3 * time.Second)
		for {
			s.mu.Lock()
			ready := s.inRules != nil
			s.mu.Unlock()
			if ready {
				return
			}
			select {
			case <-ticker.C:
			case <-deadline:
				t.Fatal("rules did not reach the inbox")
			}
		}
	}
	assertGamma := func() {
		t.Helper()
		s.Drain(nil)
		if len(s.Rules) != 2 || s.Rules[0].Payload != "gamma.marker.invalid" || s.Rules[1].Type != "Match" {
			t.Fatalf("displayed rules = %+v, want Gamma", s.Rules)
		}
	}

	s.RefreshAllAsync()
	waitSignal(t, betaEntered)
	s.RefreshAllAsync()
	waitRules()
	assertGamma()
	select {
	case <-betaCanceled:
	case <-time.After(3 * time.Second):
		t.Fatal("the newer refresh did not cancel Beta's blocked rules request")
	}

	// Supersede a response that has already reached the inbox but hasn't been shown.
	s.RefreshAllAsync()
	waitRules()
	s.RefreshAllAsync()
	waitSignal(t, stopEntered)
	assertGamma()

	s.StopStreams()
	waitSignal(t, stopCanceled)
	s.Drain(nil)
	if len(s.Rules) != 0 {
		t.Fatalf("stopped rules were not cleared: %+v", s.Rules)
	}
}

func TestOldProxyDelayCompletionDoesNotAffectNewSession(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
	}{
		{"Success", http.StatusOK},
		{"Failure", http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			controller := func(node string, status int) (*mihomo.Client, <-chan struct{}, func(), <-chan struct{}) {
				entered, release, refreshed := make(chan struct{}), make(chan struct{}), make(chan struct{})
				finish := sync.OnceFunc(func() { close(release) })
				onRefresh := sync.OnceFunc(func() { close(refreshed) })
				mux := http.NewServeMux()
				mux.HandleFunc("GET /proxies/"+node+"/delay", func(w http.ResponseWriter, r *http.Request) {
					close(entered)
					<-release
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"delay":42}`))
				})
				mux.HandleFunc("GET /configs", func(w http.ResponseWriter, r *http.Request) {
					onRefresh()
					_, _ = w.Write([]byte(`{}`))
				})
				srv := httptest.NewServer(mux)
				t.Cleanup(srv.Close)
				t.Cleanup(finish)
				return mihomo.NewClient(mihomo.Endpoint{Addr: srv.URL}), entered, finish, refreshed
			}
			old, oldEntered, releaseOld, _ := controller("old", tt.status)
			current, newEntered, releaseNew, newRefresh := controller("new", http.StatusOK)
			s, _, _, _ := newProxyTestApp(t)
			s.StartStreams(old)
			oldSession, _ := s.controllerSession()
			oldDone := make(chan struct{})
			cfg := s.Cfg.Core
			go func() {
				defer close(oldDone)
				s.testProxyDelay(oldSession, old, "old", cfg)
			}()
			waitSignal(t, oldEntered)

			s.StartStreams(current)
			s.TestProxyDelayAsync("new")
			waitSignal(t, newEntered)
			releaseOld()
			waitSignal(t, oldDone)
			s.mu.Lock()
			toasts, refreshStarted := slices.Clone(s.inToasts), s.refreshCancel != nil
			s.mu.Unlock()
			s.Drain(nil)
			if s.TestingProxy != "new" || len(toasts) != 0 || refreshStarted {
				t.Fatalf("old completion affected the new session: testing=%q toasts=%+v refresh=%v", s.TestingProxy, toasts, refreshStarted)
			}

			releaseNew()
			waitSignal(t, newRefresh)
			s.mu.Lock()
			toasts = slices.Clone(s.inToasts)
			s.mu.Unlock()
			s.Drain(nil)
			if s.TestingProxy != "" || len(toasts) != 1 || toasts[0].Title != "new" || toasts[0].Body != "Latency: 42 ms" {
				t.Fatalf("new completion was not delivered: testing=%q toasts=%+v", s.TestingProxy, toasts)
			}
		})
	}
}

func TestWebSocketStreamsIsolateSessions(t *testing.T) {
	paths := []string{"/traffic", "/memory", "/connections", "/logs"}
	type peer struct {
		path string
		conn *websocket.Conn
	}
	controller := func() (*mihomo.Client, <-chan peer, <-chan string) {
		connected := make(chan peer, len(paths))
		redial := make(chan string, 1)
		mux := http.NewServeMux()
		for _, path := range paths {
			var dialed atomic.Bool
			mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
				if dialed.Swap(true) {
					select {
					case redial <- path:
					default:
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				upgrader := websocket.Upgrader{}
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				connected <- peer{path, conn}
				<-t.Context().Done()
			})
		}
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return mihomo.NewClient(mihomo.Endpoint{Addr: srv.URL}), connected, redial
	}
	accept := func(connected <-chan peer) map[string]*websocket.Conn {
		t.Helper()
		peers := make(map[string]*websocket.Conn, len(paths))
		deadline := time.After(3 * time.Second)
		for len(peers) != len(paths) {
			select {
			case p := <-connected:
				peers[p.path] = p.conn
			case <-deadline:
				t.Fatalf("connected streams = %d, want %d", len(peers), len(paths))
			}
		}
		return peers
	}
	type frames struct {
		traffic mihomo.TrafficSample
		memory  mihomo.MemorySample
		conns   mihomo.ConnectionsSnapshot
		log     mihomo.LogEntry
	}
	batch := func(marker string, n int64) frames {
		return frames{
			traffic: mihomo.TrafficSample{Up: n * 1024, Down: n * 2048},
			memory:  mihomo.MemorySample{Inuse: n * 4096},
			conns: mihomo.ConnectionsSnapshot{
				UploadTotal: n * 10, DownloadTotal: n * 20, Connections: []mihomo.Connection{{ID: marker}},
			},
			log: mihomo.LogEntry{Type: "info", Payload: marker},
		}
	}

	old, oldConnected, oldRedial := controller()
	current, currentConnected, _ := controller()
	s, _, _, _ := newProxyTestApp(t)
	s.CoreStatus.State = mihomo.StateRunning // Let Drain expose memory samples.
	send := func(peers map[string]*websocket.Conn, f frames) {
		t.Helper()
		for i, value := range []any{f.traffic, f.memory, f.conns, f.log} {
			if err := peers[paths[i]].WriteJSON(value); err != nil {
				t.Fatalf("send %s: %v", paths[i], err)
			}
		}
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.After(3 * time.Second)
		for {
			s.mu.Lock()
			ready := slices.Contains(s.inTraffic, f.traffic) && s.inMemory != nil && *s.inMemory == f.memory &&
				s.inConns != nil && len(s.inConns.Connections) == 1 && s.inConns.Connections[0].ID == f.log.Payload &&
				len(s.inLogs) > 0 && s.inLogs[len(s.inLogs)-1].Payload == f.log.Payload
			s.mu.Unlock()
			if ready {
				return
			}
			select {
			case <-ticker.C:
			case <-deadline:
				t.Fatalf("not all streams delivered the %q batch", f.log.Payload)
			}
		}
	}
	assertData := func(f frames) {
		t.Helper()
		if s.TrafficUp != f.traffic.Up || s.TrafficDown != f.traffic.Down || s.MemoryInuse != f.memory.Inuse {
			t.Errorf("%s: traffic=%d/%d memory=%d, want %d/%d and %d", f.log.Payload, s.TrafficUp, s.TrafficDown, s.MemoryInuse, f.traffic.Up, f.traffic.Down, f.memory.Inuse)
		}
		if s.TotalUp != f.conns.UploadTotal || s.TotalDown != f.conns.DownloadTotal ||
			len(s.ActiveConns) != 1 || s.ActiveConns[0].ID != f.log.Payload || len(s.ClosedConns) != 0 {
			t.Errorf("%s: totals=%d/%d active=%+v closed=%+v", f.log.Payload, s.TotalUp, s.TotalDown, s.ActiveConns, s.ClosedConns)
		}
	}
	assertLogs := func(want ...string) {
		t.Helper()
		got := make([]string, len(s.Logs))
		for i, entry := range s.Logs {
			got[i] = entry.Payload
		}
		if !slices.Equal(got, want) {
			t.Errorf("logs = %v, want %v", got, want)
		}
	}

	s.StartStreams(old)
	s.mu.Lock()
	oldCtx := s.streamCtx
	s.mu.Unlock()
	oldCallbacks := s.newStreamCallbacks(oldCtx)
	oldPeers := accept(oldConnected)
	shown := batch("old-shown", 1)
	send(oldPeers, shown)
	s.Drain(nil)
	assertData(shown)
	assertLogs("old-shown")
	send(oldPeers, batch("old-queued", 2))

	s.StartStreams(current)
	if oldCtx.Err() == nil {
		t.Fatal("switch did not cancel the old stream context")
	}
	s.Drain(nil)
	if s.TrafficUp != 0 || s.TrafficDown != 0 || s.MemoryInuse != 0 || s.TotalUp != 0 || s.TotalDown != 0 ||
		len(s.ActiveConns) != 0 || len(s.ClosedConns) != 0 {
		t.Errorf("old telemetry survived the switch: traffic=%d/%d memory=%d totals=%d/%d active=%v closed=%v", s.TrafficUp, s.TrafficDown, s.MemoryInuse, s.TotalUp, s.TotalDown, s.ActiveConns, s.ClosedConns)
	}
	// Logs accepted before cancellation are history, even if not yet displayed.
	assertLogs("old-shown", "old-queued")

	fresh := batch("current", 3)
	send(accept(currentConnected), fresh)
	// Simulate already-decoded old frames reaching the production callbacks late.
	stale := batch("old-late", 4)
	oldCallbacks.traffic(stale.traffic)
	oldCallbacks.memory(stale.memory)
	oldCallbacks.connections(stale.conns)
	oldCallbacks.log(stale.log)
	s.Drain(nil)
	assertData(fresh)
	assertLogs("old-shown", "old-queued", "current")
	var up, down [TrafficHistoryLen]float32
	up[len(up)-1], down[len(down)-1] = float32(fresh.traffic.Up)/1024, float32(fresh.traffic.Down)/1024
	if !slices.Equal(s.UpHistory, up[:]) || !slices.Equal(s.DownHistory, down[:]) {
		t.Errorf("traffic history includes more than the current sample: up=%v down=%v", s.UpHistory, s.DownHistory)
	}

	for path, conn := range oldPeers {
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		_, _, err := conn.ReadMessage()
		var netErr net.Error
		if err == nil || (errors.As(err, &netErr) && netErr.Timeout()) {
			t.Fatalf("old %s socket was not closed: %v", path, err)
		}
	}
	select {
	case path := <-oldRedial:
		t.Fatalf("old %s stream redialed after the switch", path)
	case <-time.After(3 * time.Second): // Longer than one reconnect delay.
	}
}

func TestTrafficStreamReconnectsAndStops(t *testing.T) {
	var attempts atomic.Int32
	unexpected := make(chan int32, 1)
	connected := make(chan *websocket.Conn)
	upgrader := websocket.Upgrader{}
	done := t.Context().Done()
	mux := http.NewServeMux()
	mux.HandleFunc("/traffic", func(w http.ResponseWriter, r *http.Request) {
		switch n := attempts.Add(1); {
		case n > 3:
			select {
			case unexpected <- n:
			default:
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case r.Header.Get("Authorization") != "Bearer test-secret":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case n == 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		select {
		case connected <- conn:
		case <-done:
			conn.Close()
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s, _, _, _ := newProxyTestApp(t)
	s.StartStreams(mihomo.NewClient(mihomo.Endpoint{Addr: srv.URL, Secret: "test-secret"}))

	nextConnection := func(phase string) *websocket.Conn {
		t.Helper()
		select {
		case conn := <-connected:
			t.Cleanup(func() { conn.Close() })
			return conn
		case <-time.After(5 * time.Second):
			t.Fatalf("no traffic connection after %s (%d requests)", phase, attempts.Load())
			return nil
		}
	}
	sendAndWait := func(conn *websocket.Conn, sample mihomo.TrafficSample) {
		t.Helper()
		if err := conn.WriteJSON(sample); err != nil {
			t.Fatal(err)
		}
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.After(5 * time.Second)
		for {
			s.mu.Lock()
			received := slices.Contains(s.inTraffic, sample)
			s.mu.Unlock()
			if received {
				return
			}
			select {
			case <-ticker.C:
			case <-deadline:
				t.Fatalf("traffic sample did not reach the inbox: %+v", sample)
			}
		}
	}

	first := nextConnection("HTTP 503")
	sendAndWait(first, mihomo.TrafficSample{Up: 1024, Down: 2048})
	s.Drain(nil)
	if s.TrafficUp != 1024 || s.TrafficDown != 2048 {
		t.Fatalf("first sample: up=%d down=%d", s.TrafficUp, s.TrafficDown)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := nextConnection("socket disconnect")
	sendAndWait(second, mihomo.TrafficSample{Up: 3072, Down: 4096})
	s.Drain(nil)
	up, down := s.UpHistory[TrafficHistoryLen-2:], s.DownHistory[TrafficHistoryLen-2:]
	if s.TrafficUp != 3072 || s.TrafficDown != 4096 || !slices.Equal(up, []float32{1, 3}) || !slices.Equal(down, []float32{2, 4}) {
		t.Fatalf("reconnected traffic: up=%d down=%d history=%v/%v", s.TrafficUp, s.TrafficDown, up, down)
	}

	// Leave a sample queued when stopping, as when an update races a UI action.
	sendAndWait(second, mihomo.TrafficSample{Up: 5120, Down: 6144})
	s.StopStreams()
	s.Drain(nil)
	if s.TrafficUp != 0 || s.TrafficDown != 0 || !slices.Equal(up, []float32{0, 0}) || !slices.Equal(down, []float32{0, 0}) {
		t.Fatalf("stopped traffic was not cleared: up=%d down=%d history=%v/%v", s.TrafficUp, s.TrafficDown, up, down)
	}
	if err := second.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, _, err := second.ReadMessage()
	var netErr net.Error
	if err == nil || (errors.As(err, &netErr) && netErr.Timeout()) {
		t.Fatalf("client did not close the active socket on stop: %v", err)
	}
	select {
	case n := <-unexpected:
		t.Fatalf("unexpected traffic connection attempt %d", n)
	case <-time.After(3 * time.Second): // Longer than one reconnect delay.
	}
}
