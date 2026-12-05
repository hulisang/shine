package sys

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
)

func stringProxyValue(s string) proxyValue {
	u := append(utf16.Encode([]rune(s)), 0)
	b := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[i*2:], v)
	}
	return proxyValue{Exists: true, Type: 1, Data: b}
}

func dwordProxyValue(v uint32) proxyValue {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return proxyValue{Exists: true, Type: 4, Data: b}
}

const currentProxyJournalVersion = 2

var (
	legacyProxyNamesV1 = []string{"ProxyServer", "ProxyOverride", "ProxyEnable"}
	proxyNames         = []string{"ProxyServer", "ProxyOverride", "ProxyEnable", "AutoConfigURL"}
)

func journalNames(j *proxyJournal) []string {
	if j != nil && j.Version == 1 {
		return legacyProxyNamesV1
	}
	return proxyNames
}

type proxyValue struct {
	Exists bool   `json:"exists"`
	Type   uint32 `json:"type"`
	Data   []byte `json:"data"`
}

func sameValue(a, b proxyValue) bool {
	return a.Exists == b.Exists && (!a.Exists || a.Type == b.Type && bytes.Equal(a.Data, b.Data))
}

type proxyField struct {
	Original proxyValue  `json:"original"`
	Current  proxyValue  `json:"current"`
	Pending  *proxyValue `json:"pending,omitempty"`
	Owned    bool        `json:"owned"`
}

type proxyJournal struct {
	Version  int                    `json:"version"`
	Fields   map[string]*proxyField `json:"fields"`
	Refresh  bool                   `json:"refresh"`
	Conflict bool                   `json:"conflict"`
}

type proxyBackend interface {
	read(string) (proxyValue, error)
	write(string, proxyValue) error
	refresh() error
}

type proxyStore interface {
	lock() error
	unlock() error
	load() ([]byte, error)
	save([]byte) error
	remove() error
}

type proxyController struct {
	mu      sync.Mutex
	backend proxyBackend
	store   proxyStore
	owned   bool
}

func (c *proxyController) save(j *proxyJournal) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return c.store.save(b)
}

func (c *proxyController) load() (*proxyJournal, error) {
	b, err := c.store.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j proxyJournal
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, fmt.Errorf("invalid proxy journal: %w", err)
	}
	var expectedNames []string
	switch j.Version {
	case 1:
		expectedNames = legacyProxyNamesV1
	case currentProxyJournalVersion:
		expectedNames = proxyNames
	default:
		return nil, errors.New("invalid proxy journal")
	}
	if len(j.Fields) != len(expectedNames) {
		return nil, errors.New("invalid proxy journal")
	}
	for _, n := range expectedNames {
		if j.Fields[n] == nil {
			return nil, errors.New("incomplete proxy journal")
		}
	}
	return &j, nil
}

func (c *proxyController) begin() error {
	if c.owned {
		return nil
	}
	if err := c.store.lock(); err != nil {
		return err
	}
	c.owned = true
	return nil
}

func (c *proxyController) end() error {
	if !c.owned {
		return nil
	}
	c.owned = false
	return c.store.unlock()
}

func (c *proxyController) apply(spec SysProxySpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !spec.Enabled {
		if !c.owned {
			return nil
		}
		j, err := c.load()
		if err != nil {
			return err
		}
		if j == nil {
			return c.end()
		}
		err = c.restore(j)
		if err == nil || errors.Is(err, ErrSysProxyChanged) {
			if unlockErr := c.end(); unlockErr != nil {
				return fmt.Errorf("unlock system proxy: %w", unlockErr)
			}
		}
		return err
	}

	mode := spec.Mode
	if mode == "" {
		mode = SysProxyManual
	}
	var (
		pacURL string
		server string
	)
	switch mode {
	case SysProxyManual:
		host := strings.TrimSpace(spec.Host)
		if host == "" || strings.EqualFold(host, "localhost") {
			host = "127.0.0.1"
		}
		if spec.Port < 1 || spec.Port > 65535 {
			return errors.New("invalid system proxy port")
		}
		server = net.JoinHostPort(host, strconv.Itoa(spec.Port))
	case SysProxyPAC:
		var err error
		pacURL, err = validateLoopbackPACURL(spec.PACURL)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported system proxy mode %q", mode)
	}

	wasOwned := c.owned
	if err := c.begin(); err != nil {
		return err
	}
	j, err := c.load()
	if err != nil {
		if !wasOwned {
			_ = c.end()
		}
		return err
	}
	if j != nil && (!wasOwned || j.Version != currentProxyJournalVersion || j.Refresh || j.Conflict || hasPending(j)) {
		if recErr := c.restore(j); recErr != nil {
			if !wasOwned || errors.Is(recErr, ErrSysProxyChanged) {
				_ = c.end()
			}
			return recErr
		}
		j = nil
	}
	if j == nil {
		j = &proxyJournal{Version: currentProxyJournalVersion, Fields: make(map[string]*proxyField, len(proxyNames))}
		for _, n := range proxyNames {
			v, err := c.backend.read(n)
			if err != nil {
				_ = c.end()
				return err
			}
			j.Fields[n] = &proxyField{Original: v, Current: v}
		}
	}

	var desired map[string]proxyValue
	if mode == SysProxyPAC {
		desired = map[string]proxyValue{
			"ProxyServer":   j.Fields["ProxyServer"].Original,
			"ProxyOverride": j.Fields["ProxyOverride"].Original,
			"ProxyEnable":   dwordProxyValue(0),
			"AutoConfigURL": stringProxyValue(pacURL),
		}
	} else {
		desired = map[string]proxyValue{
			"ProxyServer":   stringProxyValue(server),
			"ProxyOverride": stringProxyValue(strings.Join(spec.Bypass, ";")),
			"ProxyEnable":   dwordProxyValue(1),
			"AutoConfigURL": {},
		}
	}

	// Verify all current registry values match what we last wrote before mutating pending
	// state, and record all pending writes in one pre-write snapshot.
	var toWrite []string
	for _, n := range proxyNames {
		f := j.Fields[n]
		cur, err := c.backend.read(n)
		if err != nil {
			if !wasOwned {
				_ = c.end()
			}
			return err
		}
		if !sameValue(cur, f.Current) {
			j.Conflict = true
			_ = c.save(j)
			rollback := c.restore(j)
			if rollback == nil || errors.Is(rollback, ErrSysProxyChanged) {
				_ = c.end()
				return errors.Join(fmt.Errorf("%w: %s", ErrSysProxyChanged, n), rollback)
			}
			// Rollback failed to finish restoring remaining owned keys, so the lock and
			// journal (with Conflict=true) remain held for retry; do not wrap ErrSysProxyChanged.
			return fmt.Errorf("rollback after external system proxy change (%s): %w", n, rollback)
		}
		if !sameValue(cur, desired[n]) {
			toWrite = append(toWrite, n)
		}
	}
	for _, n := range toWrite {
		target := desired[n]
		j.Fields[n].Pending = &target
		j.Refresh = true
	}
	if err := c.save(j); err != nil {
		if !wasOwned {
			_ = c.end()
		}
		return err
	}

	var applyErr error
	for _, n := range toWrite {
		f := j.Fields[n]
		target := *f.Pending
		if err := c.backend.write(n, target); err != nil {
			applyErr = err
			break
		}
		f.Current = target
		f.Owned = !sameValue(target, f.Original)
		f.Pending = nil
	}
	if applyErr == nil && j.Refresh {
		if err := c.backend.refresh(); err != nil {
			applyErr = err
		} else {
			j.Refresh = false
		}
	}
	if applyErr == nil {
		applyErr = c.save(j)
	}
	if applyErr != nil {
		rollback := c.restore(j)
		if rollback == nil || errors.Is(rollback, ErrSysProxyChanged) {
			_ = c.end()
		}
		return errors.Join(applyErr, rollback)
	}
	return nil
}

func (c *proxyController) recover() (err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.owned {
		return errors.New("cannot recover while proxy is owned")
	}
	if err := c.begin(); err != nil {
		return err
	}
	defer func() {
		if unlockErr := c.end(); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlock system proxy: %w", unlockErr))
		}
	}()
	j, err := c.load()
	if err != nil || j == nil {
		return err
	}
	return c.restore(j)
}

func validateLoopbackPACURL(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", errors.New("PAC URL is required")
	}
	parsed, err := url.Parse(cleaned)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" {
		return "", errors.New("invalid local PAC URL")
	}
	host := parsed.Hostname()
	portStr := parsed.Port()
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", errors.New("invalid local PAC port")
	}
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return "", errors.New("PAC URL must use a loopback host")
		}
	}
	return cleaned, nil
}

func hasPending(j *proxyJournal) bool {
	for _, n := range journalNames(j) {
		if j.Fields[n] != nil && j.Fields[n].Pending != nil {
			return true
		}
	}
	return false
}

func (c *proxyController) restore(j *proxyJournal) error {
	names := journalNames(j)
	// Resolve any pending writes from an interrupted apply or restore.
	for _, n := range names {
		f := j.Fields[n]
		if f.Pending == nil {
			continue
		}
		cur, err := c.backend.read(n)
		if err != nil {
			return err
		}
		if sameValue(cur, *f.Pending) {
			f.Current = *f.Pending
			f.Owned = !sameValue(f.Current, f.Original)
		} else if !sameValue(cur, f.Current) {
			f.Owned = false
			j.Conflict = true
		}
		f.Pending = nil
	}

	actualServer, err := c.backend.read("ProxyServer")
	if err != nil {
		return err
	}
	serverChanged := !sameValue(actualServer, j.Fields["ProxyServer"].Current)

	var errs []error
	var toRestore []string
	for _, n := range names {
		f := j.Fields[n]
		cur, err := c.backend.read(n)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if f.Owned && (!sameValue(cur, f.Current) || (n == "ProxyEnable" && serverChanged)) {
			f.Owned = false
			j.Conflict = true
			continue
		}
		if !f.Owned {
			continue
		}
		orig := f.Original
		f.Pending = &orig
		j.Refresh = true
		toRestore = append(toRestore, n)
	}
	if len(toRestore) > 0 {
		if err := c.save(j); err != nil {
			return errors.Join(append(errs, err)...)
		}
	}
	for _, n := range toRestore {
		f := j.Fields[n]
		if err := c.backend.write(n, f.Original); err != nil {
			errs = append(errs, err)
			continue
		}
		f.Current = f.Original
		f.Owned = false
		f.Pending = nil
	}
	if j.Refresh {
		if err := c.backend.refresh(); err != nil {
			errs = append(errs, err)
		} else {
			j.Refresh = false
		}
	}
	if len(errs) > 0 {
		_ = c.save(j)
		return errors.Join(errs...)
	}
	if err := c.store.remove(); err != nil {
		return err
	}
	if j.Conflict {
		return ErrSysProxyChanged
	}
	return nil
}
