package sys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const linuxProxyJournalVersion = 1

type linuxProxyState struct {
	Mode      string   `json:"mode"` // "none", "manual", "auto"
	HTTPHost  string   `json:"http_host,omitempty"`
	HTTPPort  int      `json:"http_port,omitempty"`
	HTTPSHost string   `json:"https_host,omitempty"`
	HTTPSPort int      `json:"https_port,omitempty"`
	SocksHost string   `json:"socks_host,omitempty"`
	SocksPort int      `json:"socks_port,omitempty"`
	PACURL    string   `json:"pac_url,omitempty"`
	Bypass    []string `json:"bypass,omitempty"`
}

func sameLinuxProxyState(a, b linuxProxyState) bool {
	return a.Mode == b.Mode &&
		a.HTTPHost == b.HTTPHost &&
		a.HTTPPort == b.HTTPPort &&
		a.HTTPSHost == b.HTTPSHost &&
		a.HTTPSPort == b.HTTPSPort &&
		a.SocksHost == b.SocksHost &&
		a.SocksPort == b.SocksPort &&
		a.PACURL == b.PACURL &&
		slices.Equal(a.Bypass, b.Bypass)
}

type linuxProxyJournal struct {
	Version  int             `json:"version"`
	Backend  LinuxDesktop    `json:"backend"`
	Original linuxProxyState `json:"original"`
	Applied  linuxProxyState `json:"applied"`
	Owned    bool            `json:"owned"`
}

// linuxSysProxyController manages GNOME (gsettings) and KDE Plasma (kreadconfig/kwriteconfig)
// system proxies with journaled crash recovery and external change conflict detection.
type linuxSysProxyController struct {
	mu       sync.Mutex
	runner   cmdRunner
	store    proxyStore
	getenv   func(string) string
	lookPath func(string) (string, error)
}

func newLinuxSysProxyController(runner cmdRunner, store proxyStore, getenv func(string) string, lookPath func(string) (string, error)) *linuxSysProxyController {
	if runner == nil {
		runner = execCmdRunner{}
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	return &linuxSysProxyController{
		runner:   runner,
		store:    store,
		getenv:   getenv,
		lookPath: lookPath,
	}
}

func (c *linuxSysProxyController) Apply(spec SysProxySpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.store.lock(); err != nil {
		return fmt.Errorf("lock Linux system proxy journal: %w", err)
	}
	defer c.store.unlock()

	if !spec.Enabled {
		return c.restoreLocked()
	}
	desired, err := buildLinuxDesiredProxy(spec)
	if err != nil {
		return err
	}

	env := DetectLinuxEnvironment(c.getenv)
	backend := env.Desktop
	if backend != LinuxDesktopGNOME && backend != LinuxDesktopKDE {
		return fmt.Errorf("automatic system proxy is supported on GNOME (gsettings) and KDE Plasma (kwriteconfig5/6), not %q (%s); configure HTTP_PROXY / HTTPS_PROXY / ALL_PROXY in your shell or apps", env.RawDesktop, env.DisplayServer)
	}

	j, err := c.loadJournalLocked()
	if err != nil {
		return err
	}
	cur, err := c.readState(context.Background(), backend)
	if err != nil {
		return err
	}
	if j == nil || j.Backend != backend {
		j = &linuxProxyJournal{
			Version:  linuxProxyJournalVersion,
			Backend:  backend,
			Original: cur,
			Owned:    true,
		}
	} else if j.Owned && !sameLinuxProxyState(cur, j.Applied) {
		// Another actor changed system proxy after Shine applied it; update baseline to avoid clobbering.
		j.Original = cur
	}
	j.Applied = desired
	j.Owned = true

	if err := c.saveJournalLocked(j); err != nil {
		return err
	}
	if err := c.writeState(context.Background(), backend, desired); err != nil {
		_ = c.restoreLocked()
		return err
	}
	return nil
}

func (c *linuxSysProxyController) Recover() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.store.lock(); err != nil {
		return fmt.Errorf("lock Linux system proxy journal: %w", err)
	}
	defer c.store.unlock()
	return c.restoreLocked()
}

func (c *linuxSysProxyController) restoreLocked() error {
	j, err := c.loadJournalLocked()
	if err != nil || j == nil || !j.Owned {
		return err
	}
	cur, err := c.readState(context.Background(), j.Backend)
	if err != nil {
		return err
	}
	if !sameLinuxProxyState(cur, j.Applied) {
		if err := c.store.remove(); err != nil {
			return err
		}
		return fmt.Errorf("%w: Linux %s proxy was modified externally", ErrSysProxyChanged, j.Backend)
	}
	if err := c.writeState(context.Background(), j.Backend, j.Original); err != nil {
		return err
	}
	return c.store.remove()
}

func (c *linuxSysProxyController) loadJournalLocked() (*linuxProxyJournal, error) {
	raw, err := c.store.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j linuxProxyJournal
	if err := json.Unmarshal(raw, &j); err != nil || j.Version != linuxProxyJournalVersion {
		return nil, errors.New("invalid Linux proxy journal")
	}
	return &j, nil
}

func (c *linuxSysProxyController) saveJournalLocked(j *linuxProxyJournal) error {
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return c.store.save(b)
}

func buildLinuxDesiredProxy(spec SysProxySpec) (linuxProxyState, error) {
	mode := spec.Mode
	if mode == "" {
		mode = SysProxyManual
	}
	switch mode {
	case SysProxyPAC:
		u, err := url.Parse(strings.TrimSpace(spec.PACURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return linuxProxyState{}, fmt.Errorf("invalid PAC URL %q", spec.PACURL)
		}
		return linuxProxyState{
			Mode:   "auto",
			PACURL: u.String(),
		}, nil
	case SysProxyManual:
		host := strings.TrimSpace(spec.Host)
		if host == "" {
			host = "127.0.0.1"
		}
		if spec.Port < 1 || spec.Port > 65535 {
			return linuxProxyState{}, fmt.Errorf("invalid proxy port %d", spec.Port)
		}
		return linuxProxyState{
			Mode:      "manual",
			HTTPHost:  host,
			HTTPPort:  spec.Port,
			HTTPSHost: host,
			HTTPSPort: spec.Port,
			SocksHost: host,
			SocksPort: spec.Port,
			Bypass:    cleanBypassList(spec.Bypass),
		}, nil
	default:
		return linuxProxyState{}, fmt.Errorf("unsupported system proxy mode %q", spec.Mode)
	}
}

func (c *linuxSysProxyController) readState(ctx context.Context, backend LinuxDesktop) (linuxProxyState, error) {
	switch backend {
	case LinuxDesktopGNOME:
		return c.readGNOME(ctx)
	case LinuxDesktopKDE:
		return c.readKDE(ctx)
	default:
		return linuxProxyState{}, fmt.Errorf("unsupported Linux proxy backend %q", backend)
	}
}

func (c *linuxSysProxyController) writeState(ctx context.Context, backend LinuxDesktop, st linuxProxyState) error {
	switch backend {
	case LinuxDesktopGNOME:
		return c.writeGNOME(ctx, st)
	case LinuxDesktopKDE:
		return c.writeKDE(ctx, st)
	default:
		return fmt.Errorf("unsupported Linux proxy backend %q", backend)
	}
}

// --- GNOME (gsettings) ---

func (c *linuxSysProxyController) readGNOME(ctx context.Context) (linuxProxyState, error) {
	get := func(schema, key string) (string, error) {
		out, err := c.runner.run(ctx, "gsettings", "get", schema, key)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(out), nil
	}
	modeRaw, err := get("org.gnome.system.proxy", "mode")
	if err != nil {
		return linuxProxyState{}, err
	}
	pacRaw, err := get("org.gnome.system.proxy", "autoconfig-url")
	if err != nil {
		return linuxProxyState{}, err
	}
	ignoreRaw, err := get("org.gnome.system.proxy", "ignore-hosts")
	if err != nil {
		return linuxProxyState{}, err
	}
	httpHost, err := get("org.gnome.system.proxy.http", "host")
	if err != nil {
		return linuxProxyState{}, err
	}
	httpPort, err := get("org.gnome.system.proxy.http", "port")
	if err != nil {
		return linuxProxyState{}, err
	}
	httpsHost, err := get("org.gnome.system.proxy.https", "host")
	if err != nil {
		return linuxProxyState{}, err
	}
	httpsPort, err := get("org.gnome.system.proxy.https", "port")
	if err != nil {
		return linuxProxyState{}, err
	}
	socksHost, err := get("org.gnome.system.proxy.socks", "host")
	if err != nil {
		return linuxProxyState{}, err
	}
	socksPort, err := get("org.gnome.system.proxy.socks", "port")
	if err != nil {
		return linuxProxyState{}, err
	}

	st := linuxProxyState{
		Mode:   unquoteGVariant(modeRaw),
		PACURL: unquoteGVariant(pacRaw),
		Bypass: parseGVariantStringArray(ignoreRaw),
	}
	st.HTTPHost = unquoteGVariant(httpHost)
	st.HTTPPort, _ = strconv.Atoi(httpPort)
	st.HTTPSHost = unquoteGVariant(httpsHost)
	st.HTTPSPort, _ = strconv.Atoi(httpsPort)
	st.SocksHost = unquoteGVariant(socksHost)
	st.SocksPort, _ = strconv.Atoi(socksPort)
	if st.Mode == "" {
		st.Mode = "none"
	}
	return st, nil
}

func (c *linuxSysProxyController) writeGNOME(ctx context.Context, st linuxProxyState) error {
	set := func(schema, key, val string) error {
		_, err := c.runner.run(ctx, "gsettings", "set", schema, key, val)
		return err
	}
	mode := st.Mode
	if mode == "" {
		mode = "none"
	}
	if err := set("org.gnome.system.proxy.http", "host", quoteGVariant(st.HTTPHost)); err != nil {
		return err
	}
	if err := set("org.gnome.system.proxy.http", "port", strconv.Itoa(st.HTTPPort)); err != nil {
		return err
	}
	if err := set("org.gnome.system.proxy.https", "host", quoteGVariant(st.HTTPSHost)); err != nil {
		return err
	}
	if err := set("org.gnome.system.proxy.https", "port", strconv.Itoa(st.HTTPSPort)); err != nil {
		return err
	}
	if err := set("org.gnome.system.proxy.socks", "host", quoteGVariant(st.SocksHost)); err != nil {
		return err
	}
	if err := set("org.gnome.system.proxy.socks", "port", strconv.Itoa(st.SocksPort)); err != nil {
		return err
	}
	if err := set("org.gnome.system.proxy", "autoconfig-url", quoteGVariant(st.PACURL)); err != nil {
		return err
	}
	if err := set("org.gnome.system.proxy", "ignore-hosts", formatGVariantStringArray(st.Bypass)); err != nil {
		return err
	}
	return set("org.gnome.system.proxy", "mode", quoteGVariant(mode))
}

func quoteGVariant(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

func unquoteGVariant(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = s[1 : len(s)-1]
		s = strings.ReplaceAll(s, `\'`, `'`)
		s = strings.ReplaceAll(s, `\\`, `\`)
	}
	return s
}

func formatGVariantStringArray(items []string) string {
	if len(items) == 0 {
		return "@as []"
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = quoteGVariant(item)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func parseGVariantStringArray(raw string) []string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "@as ")
	s = strings.TrimSpace(s)
	if s == "[]" || !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(inner, ",") {
		v := unquoteGVariant(part)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// --- KDE Plasma (kreadconfig6/5 + kwriteconfig6/5 + D-Bus KIO notify) ---

func (c *linuxSysProxyController) kdeTools() (readBin, writeBin string, err error) {
	if _, err := c.lookPath("kwriteconfig6"); err == nil {
		if _, err := c.lookPath("kreadconfig6"); err == nil {
			return "kreadconfig6", "kwriteconfig6", nil
		}
	}
	if _, err := c.lookPath("kwriteconfig5"); err == nil {
		if _, err := c.lookPath("kreadconfig5"); err == nil {
			return "kreadconfig5", "kwriteconfig5", nil
		}
	}
	return "", "", errors.New("KDE kreadconfig/kwriteconfig (5 or 6) not found in PATH")
}

func (c *linuxSysProxyController) readKDE(ctx context.Context) (linuxProxyState, error) {
	readBin, _, err := c.kdeTools()
	if err != nil {
		return linuxProxyState{}, err
	}
	kread := func(key string) (string, error) {
		out, err := c.runner.run(ctx, readBin, "--file", "kioslaverc", "--group", "Proxy Settings", "--key", key)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(out), nil
	}
	proxyType, err := kread("ProxyType")
	if err != nil {
		return linuxProxyState{}, err
	}
	httpVal, _ := kread("httpProxy")
	httpsVal, _ := kread("httpsProxy")
	socksVal, _ := kread("socksProxy")
	pacVal, _ := kread("Proxy Config Script")
	noProxyVal, _ := kread("NoProxyFor")

	mode := "none"
	switch proxyType {
	case "1":
		mode = "manual"
	case "2":
		mode = "auto"
	}
	hh, hp := parseKDEProxyEndpoint(httpVal)
	sh, sp := parseKDEProxyEndpoint(httpsVal)
	kh, kp := parseKDEProxyEndpoint(socksVal)
	var bypass []string
	if noProxyVal != "" {
		for _, part := range strings.Split(noProxyVal, ",") {
			if p := strings.TrimSpace(part); p != "" {
				bypass = append(bypass, p)
			}
		}
	}
	return linuxProxyState{
		Mode:      mode,
		HTTPHost:  hh,
		HTTPPort:  hp,
		HTTPSHost: sh,
		HTTPSPort: sp,
		SocksHost: kh,
		SocksPort: kp,
		PACURL:    pacVal,
		Bypass:    bypass,
	}, nil
}

func (c *linuxSysProxyController) writeKDE(ctx context.Context, st linuxProxyState) error {
	_, writeBin, err := c.kdeTools()
	if err != nil {
		return err
	}
	kwrite := func(key, val string) error {
		_, err := c.runner.run(ctx, writeBin, "--file", "kioslaverc", "--group", "Proxy Settings", "--key", key, val)
		return err
	}
	proxyType := "0"
	switch st.Mode {
	case "manual":
		proxyType = "1"
	case "auto":
		proxyType = "2"
	}
	if err := kwrite("ProxyType", proxyType); err != nil {
		return err
	}
	if err := kwrite("httpProxy", formatKDEProxyEndpoint("http", st.HTTPHost, st.HTTPPort)); err != nil {
		return err
	}
	if err := kwrite("httpsProxy", formatKDEProxyEndpoint("http", st.HTTPSHost, st.HTTPSPort)); err != nil {
		return err
	}
	if err := kwrite("socksProxy", formatKDEProxyEndpoint("socks", st.SocksHost, st.SocksPort)); err != nil {
		return err
	}
	if err := kwrite("Proxy Config Script", st.PACURL); err != nil {
		return err
	}
	if err := kwrite("NoProxyFor", strings.Join(st.Bypass, ",")); err != nil {
		return err
	}
	// Best-effort notify running KDE KIO workers to reload kioslaverc.
	if _, err := c.lookPath("dbus-send"); err == nil {
		_, _ = c.runner.run(ctx, "dbus-send", "--type=signal", "/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "string:")
	}
	return nil
}

func formatKDEProxyEndpoint(scheme, host string, port int) string {
	if host == "" || port <= 0 {
		return ""
	}
	return fmt.Sprintf("%s://%s %d", scheme, host, port)
}

func parseKDEProxyEndpoint(raw string) (string, int) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", 0
	}
	// KDE stores either "http://127.0.0.1 7890" or "http://127.0.0.1:7890".
	if fields := strings.Fields(raw); len(fields) == 2 {
		if u, err := url.Parse(fields[0]); err == nil && u.Hostname() != "" {
			if p, err := strconv.Atoi(fields[1]); err == nil && p > 0 {
				return u.Hostname(), p
			}
		}
	}
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
			return u.Hostname(), p
		}
	}
	return "", 0
}
