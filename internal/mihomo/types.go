package mihomo

import "time"

// VersionInfo matches GET /version.
type VersionInfo struct {
	Meta    bool   `json:"meta"`
	Version string `json:"version"`
}

// DelayHistory records one historical latency probe on a proxy.
type DelayHistory struct {
	Time  time.Time `json:"time"`
	Delay int       `json:"delay"`
}

// Proxy represents one proxy node or proxy group returned by GET /proxies.
type Proxy struct {
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Now     string         `json:"now,omitempty"`
	All     []string       `json:"all,omitempty"`
	UDP     bool           `json:"udp"`
	Alive   bool           `json:"alive"`
	History []DelayHistory `json:"history,omitempty"`
	Hidden  bool           `json:"hidden,omitempty"`
	Icon    string         `json:"icon,omitempty"`
}

// LastDelay returns the latest measured latency in ms (0 if unknown / timeout).
func (p Proxy) LastDelay() int {
	if len(p.History) == 0 {
		return 0
	}
	return p.History[len(p.History)-1].Delay
}

// IsUnavailable reports whether the proxy was tested and failed/timed out.
func (p Proxy) IsUnavailable() bool {
	return len(p.History) > 0 && (p.LastDelay() <= 0 || !p.Alive)
}

// IsGroup reports whether the proxy is a selectable/group node.
func (p Proxy) IsGroup() bool {
	return len(p.All) > 0
}

// ProxiesResponse matches GET /proxies.
type ProxiesResponse struct {
	Proxies map[string]Proxy `json:"proxies"`
}

// Rule matches one entry of GET /rules.
type Rule struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
	Proxy   string `json:"proxy"`
	Size    int    `json:"size,omitempty"`
}

// RulesResponse matches GET /rules.
type RulesResponse struct {
	Rules []Rule `json:"rules"`
}

// ProviderSubscriptionInfo matches subscriptionInfo inside GET /providers/proxies.
type ProviderSubscriptionInfo struct {
	Upload   int64 `json:"Upload"`
	Download int64 `json:"Download"`
	Total    int64 `json:"Total"`
	Expire   int64 `json:"Expire"`
}

// ProxyProvider matches one entry of GET /providers/proxies.
type ProxyProvider struct {
	Name             string                   `json:"name"`
	Type             string                   `json:"type"`
	VehicleType      string                   `json:"vehicleType"`
	Proxies          []Proxy                  `json:"proxies"`
	UpdatedAt        time.Time                `json:"updatedAt"`
	SubscriptionInfo ProviderSubscriptionInfo `json:"subscriptionInfo"`
}

// ProxyProvidersResponse matches GET /providers/proxies.
type ProxyProvidersResponse struct {
	Providers map[string]ProxyProvider `json:"providers"`
}

// RuleProvider matches one entry of GET /providers/rules.
type RuleProvider struct {
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	Behavior    string    `json:"behavior"`
	Format      string    `json:"format"`
	RuleCount   int       `json:"ruleCount"`
	VehicleType string    `json:"vehicleType"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RuleProvidersResponse matches GET /providers/rules.
type RuleProvidersResponse struct {
	Providers map[string]RuleProvider `json:"providers"`
}

// TrafficSample matches one frame from WS /traffic.
type TrafficSample struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// MemorySample matches one frame from WS /memory.
type MemorySample struct {
	Inuse   int64 `json:"inuse"`
	OSLimit int64 `json:"oslimit"`
}

// LogEntry matches one frame from WS /logs.
type LogEntry struct {
	Time    time.Time `json:"-"`
	Type    string    `json:"type"` // debug, info, warning, error
	Payload string    `json:"payload"`
}

// ConnectionMetadata matches metadata inside a Mihomo connection record.
type ConnectionMetadata struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
	Process         string `json:"process"`
	ProcessPath     string `json:"processPath"`
	RemoteDest      string `json:"remoteDestination"`
}

// Connection matches one tracked connection in GET/WS /connections.
type Connection struct {
	ID          string             `json:"id"`
	Metadata    ConnectionMetadata `json:"metadata"`
	Upload      int64              `json:"upload"`
	Download    int64              `json:"download"`
	DownSpeed   int64              `json:"-"`
	UpSpeed     int64              `json:"-"`
	Start       time.Time          `json:"start"`
	Chains      []string           `json:"chains"`
	Rule        string             `json:"rule"`
	RulePayload string             `json:"rulePayload"`
}

// Target returns a human-readable destination host:port string.
func (c Connection) Target() string {
	host := c.Metadata.Host
	if host == "" {
		host = c.Metadata.DestinationIP
	}
	if c.Metadata.DestinationPort != "" {
		return host + ":" + c.Metadata.DestinationPort
	}
	return host
}

// ConnectionsSnapshot matches one frame of GET/WS /connections.
type ConnectionsSnapshot struct {
	DownloadTotal int64        `json:"downloadTotal"`
	UploadTotal   int64        `json:"uploadTotal"`
	Connections   []Connection `json:"connections"`
	Memory        int64        `json:"memory"`
}

// CoreTUNConfig matches the "tun" object returned by GET /configs.
type CoreTUNConfig struct {
	Enable      *bool    `json:"enable"`
	Stack       string   `json:"stack,omitempty"`
	Device      string   `json:"device,omitempty"`
	MTU         int      `json:"mtu,omitempty"`
	AutoRoute   bool     `json:"auto-route,omitempty"`
	StrictRoute bool     `json:"strict-route,omitempty"`
	DNSHijack   []string `json:"dns-hijack,omitempty"`
}

// CoreConfig matches GET /configs.
type CoreConfig struct {
	Port           int           `json:"port"`
	SocksPort      int           `json:"socks-port"`
	RedirPort      int           `json:"redir-port"`
	TProxyPort     int           `json:"tproxy-port"`
	MixedPort      int           `json:"mixed-port"`
	AllowLAN       bool          `json:"allow-lan"`
	BindAddr       string        `json:"bind-address"`
	Authentication []string      `json:"authentication"`
	Mode           string        `json:"mode"`
	LogLevel       string        `json:"log-level"`
	IPv6           bool          `json:"ipv6"`
	GeodataMode    bool          `json:"geodata-mode"`
	Tun            CoreTUNConfig `json:"tun"`
}

// TUNEnabled reports whether the running Mihomo core currently has TUN enabled.
func (c CoreConfig) TUNEnabled() bool {
	return c.Tun.Enable != nil && *c.Tun.Enable
}
