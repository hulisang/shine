package sys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const darwinProxyJournalVersion = 1

type darwinEndpointState struct {
	Enabled bool   `json:"enabled"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
}

type darwinPACState struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type darwinServiceProxy struct {
	Web    darwinEndpointState `json:"web"`
	Secure darwinEndpointState `json:"secure"`
	Socks  darwinEndpointState `json:"socks"`
	PAC    darwinPACState      `json:"pac"`
	Bypass []string            `json:"bypass,omitempty"`
}

func sameDarwinServiceProxy(a, b darwinServiceProxy) bool {
	return a.Web == b.Web &&
		a.Secure == b.Secure &&
		a.Socks == b.Socks &&
		a.PAC == b.PAC &&
		slices.Equal(a.Bypass, b.Bypass)
}

type darwinServiceJournalEntry struct {
	Original darwinServiceProxy `json:"original"`
	Applied  darwinServiceProxy `json:"applied"`
	Owned    bool               `json:"owned"`
}

type darwinProxyJournal struct {
	Version  int                                   `json:"version"`
	Services map[string]*darwinServiceJournalEntry `json:"services"`
}

// darwinSysProxyController manages macOS networksetup proxies with journaled crash recovery
// and external modification conflict protection.
type darwinSysProxyController struct {
	mu     sync.Mutex
	runner cmdRunner
	store  proxyStore
}

func newDarwinSysProxyController(runner cmdRunner, store proxyStore) *darwinSysProxyController {
	if runner == nil {
		runner = execCmdRunner{}
	}
	return &darwinSysProxyController{runner: runner, store: store}
}

func (c *darwinSysProxyController) Apply(spec SysProxySpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.store.lock(); err != nil {
		return fmt.Errorf("lock macOS system proxy journal: %w", err)
	}
	defer c.store.unlock()

	if !spec.Enabled {
		return c.restoreLocked()
	}
	desired, err := buildDarwinDesiredProxy(spec)
	if err != nil {
		return err
	}

	j, err := c.loadJournalLocked()
	if err != nil {
		return err
	}
	services, err := c.listActiveServices(context.Background())
	if err != nil {
		return err
	}
	if len(services) == 0 {
		return errors.New("no active macOS network services found via networksetup")
	}

	if j == nil {
		j = &darwinProxyJournal{
			Version:  darwinProxyJournalVersion,
			Services: make(map[string]*darwinServiceJournalEntry, len(services)),
		}
	}

	for _, svc := range services {
		cur, err := c.readServiceProxy(context.Background(), svc)
		if err != nil {
			return fmt.Errorf("read macOS proxy for %q: %w", svc, err)
		}
		entry, exists := j.Services[svc]
		if !exists {
			entry = &darwinServiceJournalEntry{
				Original: cur,
				Owned:    true,
			}
			j.Services[svc] = entry
		} else if entry.Owned && !sameDarwinServiceProxy(cur, entry.Applied) {
			// Another process changed this service after Shine applied it; refresh baseline
			// so Shine does not clobber the newer external configuration on restore.
			entry.Original = cur
		}
		entry.Applied = desired
		entry.Owned = true
	}

	// Persist journal BEFORE touching macOS networksetup so a crash mid-apply stays recoverable.
	if err := c.saveJournalLocked(j); err != nil {
		return err
	}

	var applyErrs []error
	for _, svc := range services {
		if err := c.writeServiceProxy(context.Background(), svc, desired); err != nil {
			applyErrs = append(applyErrs, fmt.Errorf("apply proxy on %q: %w", svc, err))
		}
	}
	if len(applyErrs) > 0 {
		_ = c.restoreLocked()
		return errors.Join(applyErrs...)
	}
	return nil
}

func (c *darwinSysProxyController) Recover() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.store.lock(); err != nil {
		return fmt.Errorf("lock macOS system proxy journal: %w", err)
	}
	defer c.store.unlock()
	return c.restoreLocked()
}

func (c *darwinSysProxyController) restoreLocked() error {
	j, err := c.loadJournalLocked()
	if err != nil || j == nil {
		return err
	}
	var conflicts []string
	var restoreErrs []error
	for svc, entry := range j.Services {
		if entry == nil || !entry.Owned {
			continue
		}
		cur, err := c.readServiceProxy(context.Background(), svc)
		if err != nil {
			restoreErrs = append(restoreErrs, fmt.Errorf("read macOS proxy for %q: %w", svc, err))
			continue
		}
		if !sameDarwinServiceProxy(cur, entry.Applied) {
			conflicts = append(conflicts, svc)
			entry.Owned = false
			continue
		}
		if err := c.writeServiceProxy(context.Background(), svc, entry.Original); err != nil {
			restoreErrs = append(restoreErrs, fmt.Errorf("restore macOS proxy for %q: %w", svc, err))
			continue
		}
		entry.Owned = false
	}

	if len(restoreErrs) > 0 {
		_ = c.saveJournalLocked(j)
		return errors.Join(restoreErrs...)
	}
	if err := c.store.remove(); err != nil {
		return err
	}
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return fmt.Errorf("%w: macOS services modified externally: %s", ErrSysProxyChanged, strings.Join(conflicts, ", "))
	}
	return nil
}

func (c *darwinSysProxyController) loadJournalLocked() (*darwinProxyJournal, error) {
	raw, err := c.store.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j darwinProxyJournal
	if err := json.Unmarshal(raw, &j); err != nil || j.Version != darwinProxyJournalVersion {
		return nil, errors.New("invalid macOS proxy journal")
	}
	if j.Services == nil {
		j.Services = map[string]*darwinServiceJournalEntry{}
	}
	return &j, nil
}

func (c *darwinSysProxyController) saveJournalLocked(j *darwinProxyJournal) error {
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return c.store.save(b)
}

func buildDarwinDesiredProxy(spec SysProxySpec) (darwinServiceProxy, error) {
	mode := spec.Mode
	if mode == "" {
		mode = SysProxyManual
	}
	switch mode {
	case SysProxyPAC:
		u, err := url.Parse(strings.TrimSpace(spec.PACURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return darwinServiceProxy{}, fmt.Errorf("invalid PAC URL %q", spec.PACURL)
		}
		return darwinServiceProxy{
			PAC: darwinPACState{Enabled: true, URL: u.String()},
		}, nil
	case SysProxyManual:
		host := strings.TrimSpace(spec.Host)
		if host == "" {
			host = "127.0.0.1"
		}
		if spec.Port < 1 || spec.Port > 65535 {
			return darwinServiceProxy{}, fmt.Errorf("invalid proxy port %d", spec.Port)
		}
		ep := darwinEndpointState{Enabled: true, Host: host, Port: spec.Port}
		bypass := cleanBypassList(spec.Bypass)
		return darwinServiceProxy{
			Web:    ep,
			Secure: ep,
			Socks:  ep,
			Bypass: bypass,
		}, nil
	default:
		return darwinServiceProxy{}, fmt.Errorf("unsupported system proxy mode %q", spec.Mode)
	}
}

func cleanBypassList(in []string) []string {
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || s == "<local>" {
			continue
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (c *darwinSysProxyController) listActiveServices(ctx context.Context) ([]string, error) {
	out, err := c.runner.run(ctx, "networksetup", "-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	return parseDarwinNetworkServices(out), nil
}

func parseDarwinNetworkServices(out string) []string {
	var services []string
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "*") || strings.HasPrefix(s, "An asterisk (*)") {
			continue
		}
		services = append(services, s)
	}
	return services
}

func (c *darwinSysProxyController) readServiceProxy(ctx context.Context, service string) (darwinServiceProxy, error) {
	webOut, err := c.runner.run(ctx, "networksetup", "-getwebproxy", service)
	if err != nil {
		return darwinServiceProxy{}, err
	}
	secOut, err := c.runner.run(ctx, "networksetup", "-getsecurewebproxy", service)
	if err != nil {
		return darwinServiceProxy{}, err
	}
	socksOut, err := c.runner.run(ctx, "networksetup", "-getsocksfirewallproxy", service)
	if err != nil {
		return darwinServiceProxy{}, err
	}
	pacOut, err := c.runner.run(ctx, "networksetup", "-getautoproxyurl", service)
	if err != nil {
		return darwinServiceProxy{}, err
	}
	bypassOut, err := c.runner.run(ctx, "networksetup", "-getproxybypassdomains", service)
	if err != nil {
		return darwinServiceProxy{}, err
	}
	return darwinServiceProxy{
		Web:    parseDarwinEndpointOutput(webOut),
		Secure: parseDarwinEndpointOutput(secOut),
		Socks:  parseDarwinEndpointOutput(socksOut),
		PAC:    parseDarwinPACOutput(pacOut),
		Bypass: parseDarwinBypassOutput(bypassOut),
	}, nil
}

func parseDarwinEndpointOutput(out string) darwinEndpointState {
	var st darwinEndpointState
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "enabled":
			st.Enabled = strings.EqualFold(v, "yes")
		case "server":
			st.Host = v
		case "port":
			st.Port, _ = strconv.Atoi(v)
		}
	}
	if !st.Enabled {
		st.Host = ""
		st.Port = 0
	}
	return st
}

func parseDarwinPACOutput(out string) darwinPACState {
	var st darwinPACState
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "enabled":
			st.Enabled = strings.EqualFold(v, "yes")
		case "url":
			if !strings.EqualFold(v, "(null)") {
				st.URL = v
			}
		}
	}
	if !st.Enabled {
		st.URL = ""
	}
	return st
}

func parseDarwinBypassOutput(out string) []string {
	var domains []string
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "There aren't any bypass domains") {
			continue
		}
		domains = append(domains, s)
	}
	return domains
}

func (c *darwinSysProxyController) writeServiceProxy(ctx context.Context, service string, st darwinServiceProxy) error {
	if st.Web.Enabled {
		if _, err := c.runner.run(ctx, "networksetup", "-setwebproxy", service, st.Web.Host, strconv.Itoa(st.Web.Port)); err != nil {
			return err
		}
		if _, err := c.runner.run(ctx, "networksetup", "-setwebproxystate", service, "on"); err != nil {
			return err
		}
	} else {
		if _, err := c.runner.run(ctx, "networksetup", "-setwebproxystate", service, "off"); err != nil {
			return err
		}
	}

	if st.Secure.Enabled {
		if _, err := c.runner.run(ctx, "networksetup", "-setsecurewebproxy", service, st.Secure.Host, strconv.Itoa(st.Secure.Port)); err != nil {
			return err
		}
		if _, err := c.runner.run(ctx, "networksetup", "-setsecurewebproxystate", service, "on"); err != nil {
			return err
		}
	} else {
		if _, err := c.runner.run(ctx, "networksetup", "-setsecurewebproxystate", service, "off"); err != nil {
			return err
		}
	}

	if st.Socks.Enabled {
		if _, err := c.runner.run(ctx, "networksetup", "-setsocksfirewallproxy", service, st.Socks.Host, strconv.Itoa(st.Socks.Port)); err != nil {
			return err
		}
		if _, err := c.runner.run(ctx, "networksetup", "-setsocksfirewallproxystate", service, "on"); err != nil {
			return err
		}
	} else {
		if _, err := c.runner.run(ctx, "networksetup", "-setsocksfirewallproxystate", service, "off"); err != nil {
			return err
		}
	}

	if st.PAC.Enabled && st.PAC.URL != "" {
		if _, err := c.runner.run(ctx, "networksetup", "-setautoproxyurl", service, st.PAC.URL); err != nil {
			return err
		}
		if _, err := c.runner.run(ctx, "networksetup", "-setautoproxystate", service, "on"); err != nil {
			return err
		}
	} else {
		if _, err := c.runner.run(ctx, "networksetup", "-setautoproxystate", service, "off"); err != nil {
			return err
		}
	}

	bypassArgs := []string{"-setproxybypassdomains", service}
	if len(st.Bypass) == 0 {
		bypassArgs = append(bypassArgs, "Empty")
	} else {
		bypassArgs = append(bypassArgs, st.Bypass...)
	}
	if _, err := c.runner.run(ctx, "networksetup", bypassArgs...); err != nil {
		return err
	}
	return nil
}
