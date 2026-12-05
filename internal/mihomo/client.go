package mihomo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// ErrUnsupported indicates that the connected Mihomo core does not support the requested endpoint.
var ErrUnsupported = errors.New("mihomo operation unsupported")

// Endpoint describes how to reach a Mihomo External Controller.
type Endpoint struct {
	// Addr is the HTTP host:port (e.g. "127.0.0.1:9090").
	Addr string
	// IPCPath, when non-empty, dials a Windows Named Pipe or Unix Domain Socket instead of TCP.
	IPCPath string
	// Secret is the optional Bearer token.
	Secret string
}

// Client communicates with Mihomo's RESTful & WebSocket Controller API.
type Client struct {
	endpoint Endpoint
	http     *http.Client
	wsDialer *websocket.Dialer
	ctx      context.Context
	cancel   context.CancelFunc
}

// NewClient constructs a Mihomo API client for the given Endpoint.
func NewClient(ep Endpoint) *Client {
	return newClient(ep, nil)
}

func newClient(ep Endpoint, dial func(context.Context, string, string) (net.Conn, error)) *Client {
	ep.Addr = strings.TrimSpace(ep.Addr)
	ep.Addr = strings.TrimPrefix(ep.Addr, "http://")
	ep.Addr = strings.TrimPrefix(ep.Addr, "https://")
	ep.Addr = strings.TrimRight(ep.Addr, "/")
	if ep.Addr == "" {
		ep.Addr = "127.0.0.1:9090"
	}

	tr := &http.Transport{
		MaxIdleConns:        16,
		IdleConnTimeout:     30 * time.Second,
		DisableCompression:  false,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	ws := &websocket.Dialer{
		HandshakeTimeout: 5 * time.Second,
	}
	if dial == nil && ep.IPCPath != "" {
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialIPC(ctx, ep.IPCPath)
		}
	}
	tr.DialContext = dial
	ws.NetDialContext = dial

	httpClient := &http.Client{
		Transport: tr,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{
		endpoint: ep,
		http:     httpClient,
		wsDialer: ws,
		ctx:      ctx,
		cancel:   cancel,
	}
}

func (c *Client) close() {
	c.cancel()
	c.http.CloseIdleConnections()
}

func (c *Client) sessionContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(c.ctx, cancel)
	if c.ctx.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

func (c *Client) Endpoint() Endpoint { return c.endpoint }

func (c *Client) baseHTTP() string {
	if c.endpoint.IPCPath != "" {
		return "http://localhost"
	}
	return "http://" + c.endpoint.Addr
}

func (c *Client) baseWS() string {
	if c.endpoint.IPCPath != "" {
		return "ws://localhost"
	}
	return "ws://" + c.endpoint.Addr
}

func (c *Client) authHeader() http.Header {
	h := http.Header{}
	if c.endpoint.Secret != "" {
		h.Set("Authorization", "Bearer "+c.endpoint.Secret)
	}
	return h
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, dst any) error {
	return c.doJSONWithClient(ctx, c.http, method, path, reqBody, dst)
}

func (c *Client) doLongJSON(ctx context.Context, method, path string, reqBody any, dst any) error {
	longHTTP := *c.http
	longHTTP.Timeout = 90 * time.Second
	return c.doJSONWithClient(ctx, &longHTTP, method, path, reqBody, dst)
}

func (c *Client) doJSONWithClient(ctx context.Context, httpClient *http.Client, method, path string, reqBody any, dst any) error {
	ctx, cancel := c.sessionContext(ctx)
	defer cancel()
	var body io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseHTTP()+path, body)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.endpoint.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.endpoint.Secret)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		if isOptionalUnsupportedEndpoint(method, path) && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
			return fmt.Errorf("%w: mihomo %s %s: HTTP %d: %s", ErrUnsupported, method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
		}
		return fmt.Errorf("mihomo %s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if dst == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

func isOptionalUnsupportedEndpoint(method, path string) bool {
	if method == http.MethodPost && (path == "/cache/fakeip/flush" || path == "/configs/geo") {
		return true
	}
	if method == http.MethodPut && path == "/debug/gc" {
		return true
	}
	return false
}

func (c *Client) Version(ctx context.Context) (VersionInfo, error) {
	var out VersionInfo
	err := c.doJSON(ctx, http.MethodGet, "/version", nil, &out)
	return out, err
}

func (c *Client) GetConfig(ctx context.Context) (CoreConfig, error) {
	var out CoreConfig
	err := c.doJSON(ctx, http.MethodGet, "/configs", nil, &out)
	return out, err
}

func (c *Client) PatchConfig(ctx context.Context, patch map[string]any) error {
	return c.doJSON(ctx, http.MethodPatch, "/configs", patch, nil)
}

func (c *Client) ReloadConfig(ctx context.Context, config []byte) error {
	return c.doJSON(ctx, http.MethodPut, "/configs?force=true", map[string]string{"payload": string(config)}, nil)
}

func (c *Client) Proxies(ctx context.Context) (map[string]Proxy, error) {
	var out ProxiesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/proxies", nil, &out); err != nil {
		return nil, err
	}
	return out.Proxies, nil
}

func (c *Client) SelectProxy(ctx context.Context, group, proxy string) error {
	p := "/proxies/" + url.PathEscape(group)
	return c.doJSON(ctx, http.MethodPut, p, map[string]string{"name": proxy}, nil)
}

func (c *Client) ProxyDelay(ctx context.Context, name, testURL string, timeoutMs int) (int, error) {
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", fmt.Sprintf("%d", timeoutMs))
	p := "/proxies/" + url.PathEscape(name) + "/delay?" + q.Encode()
	var out struct {
		Delay int `json:"delay"`
	}
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out.Delay, err
}

func (c *Client) GroupDelay(ctx context.Context, group, testURL string, timeoutMs int) (map[string]int, error) {
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", fmt.Sprintf("%d", timeoutMs))
	p := "/group/" + url.PathEscape(group) + "/delay?" + q.Encode()
	var out map[string]int
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

func (c *Client) Rules(ctx context.Context) ([]Rule, error) {
	var out RulesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/rules", nil, &out); err != nil {
		return nil, err
	}
	return out.Rules, nil
}

func (c *Client) Connections(ctx context.Context) (ConnectionsSnapshot, error) {
	var out ConnectionsSnapshot
	err := c.doJSON(ctx, http.MethodGet, "/connections", nil, &out)
	return out, err
}

func (c *Client) CloseConnection(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/connections/"+url.PathEscape(id), nil, nil)
}

func (c *Client) CloseAllConnections(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodDelete, "/connections", nil, nil)
}

func (c *Client) FlushFakeIP(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPost, "/cache/fakeip/flush", nil, nil)
}

func (c *Client) ProxyProviders(ctx context.Context) (map[string]ProxyProvider, error) {
	var out ProxyProvidersResponse
	if err := c.doJSON(ctx, http.MethodGet, "/providers/proxies", nil, &out); err != nil {
		return nil, err
	}
	return out.Providers, nil
}

func (c *Client) UpdateProxyProvider(ctx context.Context, name string) error {
	return c.doLongJSON(ctx, http.MethodPut, "/providers/proxies/"+url.PathEscape(name), nil, nil)
}

func (c *Client) RuleProviders(ctx context.Context) (map[string]RuleProvider, error) {
	var out RuleProvidersResponse
	if err := c.doJSON(ctx, http.MethodGet, "/providers/rules", nil, &out); err != nil {
		return nil, err
	}
	return out.Providers, nil
}

func (c *Client) UpdateRuleProvider(ctx context.Context, name string) error {
	return c.doLongJSON(ctx, http.MethodPut, "/providers/rules/"+url.PathEscape(name), nil, nil)
}

// UpdateGeoDatabases triggers Mihomo to refresh its GeoIP/GeoSite/MMDB/ASN databases.
// It only triggers an update; callers must inspect Geo file status independently.
func (c *Client) UpdateGeoDatabases(ctx context.Context) error {
	return c.doLongJSON(ctx, http.MethodPost, "/configs/geo", nil, nil)
}

// TriggerGC triggers Mihomo's runtime garbage collector (PUT /debug/gc).
func (c *Client) TriggerGC(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPut, "/debug/gc", nil, nil)
}

func (c *Client) streamWS(ctx context.Context, path string, onMessage func([]byte)) error {
	ctx, cancel := c.sessionContext(ctx)
	defer cancel()
	conn, _, err := c.wsDialer.DialContext(ctx, c.baseWS()+path, c.authHeader())
	if err != nil {
		return err
	}
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		onMessage(data)
	}
}

func (c *Client) StreamTraffic(ctx context.Context, onSample func(TrafficSample)) error {
	return c.streamWS(ctx, "/traffic", func(b []byte) {
		var s TrafficSample
		if json.Unmarshal(b, &s) == nil {
			onSample(s)
		}
	})
}

func (c *Client) StreamMemory(ctx context.Context, onSample func(MemorySample)) error {
	return c.streamWS(ctx, "/memory", func(b []byte) {
		var s MemorySample
		if json.Unmarshal(b, &s) == nil {
			onSample(s)
		}
	})
}

func (c *Client) StreamConnections(ctx context.Context, onSnap func(ConnectionsSnapshot)) error {
	return c.streamWS(ctx, "/connections", func(b []byte) {
		var s ConnectionsSnapshot
		if json.Unmarshal(b, &s) == nil {
			onSnap(s)
		}
	})
}

func (c *Client) StreamLogs(ctx context.Context, level string, onLog func(LogEntry)) error {
	path := "/logs"
	if level != "" {
		path += "?level=" + url.QueryEscape(level)
	}
	return c.streamWS(ctx, path, func(b []byte) {
		var e LogEntry
		if json.Unmarshal(b, &e) == nil {
			e.Time = time.Now()
			onLog(e)
		}
	})
}
