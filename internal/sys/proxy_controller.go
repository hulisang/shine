package sys

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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
	return proxyValue{true, 1, b}
}
func dwordProxyValue(v uint32) proxyValue {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return proxyValue{true, 4, b}
}

var proxyNames = []string{"ProxyServer", "ProxyOverride", "ProxyEnable"}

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
	Pending  *proxyValue `json:"pending"`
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
	b, e := json.Marshal(j)
	if e != nil {
		return e
	}
	return c.store.save(b)
}
func (c *proxyController) load() (*proxyJournal, error) {
	b, e := c.store.load()
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	// All fields are required: accepting a truncated object could restore zero values.
	var raw map[string]json.RawMessage
	if e = json.Unmarshal(b, &raw); e != nil || raw == nil {
		return nil, errors.New("invalid proxy recovery journal")
	}
	for _, key := range []string{"version", "fields", "refresh", "conflict"} {
		if len(raw[key]) == 0 || bytes.Equal(raw[key], []byte("null")) {
			return nil, errors.New("incomplete proxy recovery journal")
		}
	}
	var fields map[string]map[string]json.RawMessage
	if e = json.Unmarshal(raw["fields"], &fields); e != nil {
		return nil, errors.New("invalid proxy recovery fields")
	}
	for _, name := range proxyNames {
		field := fields[name]
		for _, key := range []string{"original", "current", "pending", "owned"} {
			if len(field[key]) == 0 {
				return nil, errors.New("incomplete proxy recovery field")
			}
		}
		for _, key := range []string{"original", "current"} {
			var value map[string]json.RawMessage
			if json.Unmarshal(field[key], &value) != nil || len(value["exists"]) == 0 || len(value["type"]) == 0 || len(value["data"]) == 0 {
				return nil, errors.New("incomplete proxy recovery value")
			}
		}
		if !bytes.Equal(field["pending"], []byte("null")) {
			var value map[string]json.RawMessage
			if json.Unmarshal(field["pending"], &value) != nil || len(value["exists"]) == 0 || len(value["type"]) == 0 || len(value["data"]) == 0 {
				return nil, errors.New("incomplete pending proxy value")
			}
		}
	}
	var j proxyJournal
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&j); e != nil {
		return nil, fmt.Errorf("invalid proxy recovery journal: %w", e)
	}
	var extra any
	if e = d.Decode(&extra); !errors.Is(e, io.EOF) {
		return nil, errors.New("invalid trailing proxy journal data")
	}
	if j.Version != 1 || len(j.Fields) != len(proxyNames) {
		return nil, errors.New("invalid proxy recovery journal")
	}
	for _, n := range proxyNames {
		if j.Fields[n] == nil {
			return nil, errors.New("invalid proxy recovery journal fields")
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
func (c *proxyController) apply(spec SysProxySpec) (err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !spec.Enabled {
		if !c.owned {
			return nil
		}
		j, e := c.load()
		if e != nil {
			return e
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
	host := strings.TrimSpace(spec.Host)
	if host == "" || strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return errors.New("invalid system proxy port")
	}
	server := net.JoinHostPort(host, strconv.Itoa(spec.Port))
	desired := map[string]proxyValue{"ProxyServer": stringProxyValue(server), "ProxyOverride": stringProxyValue(strings.Join(spec.Bypass, ";")), "ProxyEnable": dwordProxyValue(1)}
	wasOwned := c.owned
	if err = c.begin(); err != nil {
		return err
	}
	j, e := c.load()
	if e != nil {
		if !wasOwned {
			_ = c.end()
		}
		return e
	}
	if !wasOwned && j != nil {
		if recoveryErr := c.restore(j); recoveryErr != nil {
			if unlockErr := c.end(); unlockErr != nil {
				if errors.Is(recoveryErr, ErrSysProxyChanged) {
					recoveryErr = nil
				}
				return errors.Join(recoveryErr, fmt.Errorf("unlock system proxy: %w", unlockErr))
			}
			return recoveryErr
		}
		j = nil
	}
	if j == nil {
		j = &proxyJournal{Version: 1, Fields: map[string]*proxyField{}}
		for _, n := range proxyNames {
			v, e := c.backend.read(n)
			if e != nil {
				_ = c.end()
				return e
			}
			j.Fields[n] = &proxyField{Original: v, Current: v}
		}
		if e = c.save(j); e != nil {
			_ = c.end()
			return e
		}
	}
	for _, n := range proxyNames {
		f := j.Fields[n]
		v, e := c.backend.read(n)
		if e != nil {
			err = e
			break
		}
		if !sameValue(v, f.Current) {
			err = fmt.Errorf("%w: %s", ErrSysProxyChanged, n)
			break
		}
		target := desired[n]
		if sameValue(v, target) {
			continue
		}
		f.Pending = &target
		j.Refresh = true
		if e = c.save(j); e != nil {
			err = e
			break
		}
		if e = c.backend.write(n, target); e != nil {
			err = e
			break
		}
		f.Current = target
		f.Owned = true
		f.Pending = nil
		if e = c.save(j); e != nil {
			err = e
			break
		}
	}
	if err == nil {
		if e = c.backend.refresh(); e != nil {
			err = e
		} else {
			j.Refresh = false
			err = c.save(j)
		}
	}
	if err != nil {
		rollback := c.restore(j)
		if rollback != nil && !errors.Is(rollback, ErrSysProxyChanged) {
			err = rollback
		} else {
			err = errors.Join(err, rollback)
		}
		if rollback == nil || errors.Is(rollback, ErrSysProxyChanged) {
			if unlockErr := c.end(); unlockErr != nil {
				return fmt.Errorf("unlock system proxy: %w", unlockErr)
			}
		}
	}
	return err
}
func (c *proxyController) recover() (err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.owned {
		return errors.New("cannot recover while proxy is owned")
	}
	if e := c.begin(); e != nil {
		return e
	}
	defer func() {
		if unlockErr := c.end(); unlockErr != nil {
			if errors.Is(err, ErrSysProxyChanged) {
				err = nil
			}
			err = errors.Join(err, fmt.Errorf("unlock system proxy: %w", unlockErr))
		}
	}()
	j, e := c.load()
	if e != nil || j == nil {
		return e
	}
	return c.restore(j)
}
func (c *proxyController) restore(j *proxyJournal) error {
	var errs []error
	serverChanged := false
	// Resolve pending intent before deciding what is still ours.
	for _, n := range proxyNames {
		f := j.Fields[n]
		if f.Pending == nil {
			continue
		}
		v, e := c.backend.read(n)
		if e != nil {
			return e
		}
		if sameValue(v, *f.Pending) {
			f.Current = *f.Pending
			f.Owned = !sameValue(f.Current, f.Original)
		} else if !sameValue(v, f.Current) {
			f.Owned = true
		}
		f.Pending = nil
		if e = c.save(j); e != nil {
			return e
		}
	}
	server := j.Fields["ProxyServer"]
	actual, e := c.backend.read("ProxyServer")
	if e != nil {
		return e
	}
	if !sameValue(actual, server.Current) {
		serverChanged = true
	}
	for _, n := range proxyNames {
		f := j.Fields[n]
		v, e := c.backend.read(n)
		if e != nil {
			errs = append(errs, e)
			continue
		}
		if !sameValue(v, f.Current) || f.Owned && n == "ProxyEnable" && serverChanged {
			f.Owned = false
			j.Conflict = true
			if e = c.save(j); e != nil {
				return errors.Join(append(errs, e)...)
			}
			continue
		}
		if !f.Owned {
			continue
		}
		target := f.Original
		f.Pending = &target
		j.Refresh = true
		if e = c.save(j); e != nil {
			return errors.Join(append(errs, e)...)
		}
		if e = c.backend.write(n, target); e != nil {
			errs = append(errs, e)
			continue
		}
		f.Current = target
		f.Owned = false
		f.Pending = nil
		if e = c.save(j); e != nil {
			return errors.Join(append(errs, e)...)
		}
	}
	if j.Refresh {
		if e = c.backend.refresh(); e != nil {
			errs = append(errs, e)
		} else {
			j.Refresh = false
			if e = c.save(j); e != nil {
				return errors.Join(append(errs, e)...)
			}
		}
	}
	for _, f := range j.Fields {
		if f.Owned || f.Pending != nil {
			return errors.Join(errs...)
		}
	}
	if j.Refresh {
		return errors.Join(errs...)
	}
	if e = c.store.remove(); e != nil {
		errs = append(errs, e)
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if j.Conflict {
		return ErrSysProxyChanged
	}
	return nil
}
