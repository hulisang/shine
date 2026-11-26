package state

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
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
