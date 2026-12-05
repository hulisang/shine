package config

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ReservedTopLevelKeys lists Mihomo top-level keys owned by Shine in managed mode.
// Lower layers (profile, overrides, user settings) cannot bypass these constraints.
var ReservedTopLevelKeys = []string{
	"external-controller",
	"external-controller-pipe",
	"external-controller-unix",
	"external-controller-tls",
	"secret",
	"mixed-port",
}

// ManagedTUNFields holds Shine-managed Mihomo TUN parameters enforced in Layer 5.
// Enable defaults to false and cannot be turned on by lower layers (profiles/overrides).
type ManagedTUNFields struct {
	Enable      bool
	Stack       string
	Device      string
	MTU         int
	AutoRoute   bool
	StrictRoute bool
	DNSHijack   []string
}

// ManagedRuntimeFields holds the highest-priority managed controller, inbound, and TUN constraints.
type ManagedRuntimeFields struct {
	ControllerAddr string
	Secret         string
	UseIPC         bool
	IPCPath        string
	MixedPort      int
	TUN            ManagedTUNFields
}

// ParseYAMLDocument parses a YAML mapping document and normalizes nested maps.
// When allowEmpty is false (profiles), empty documents and {} return an error.
// When allowEmpty is true (overrides), empty documents and {} return an empty map.
func ParseYAMLDocument(content []byte, allowEmpty bool) (map[string]any, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return nil, fmt.Errorf("invalid YAML: %w", err)
	}
	if root.Kind == 0 || len(root.Content) == 0 {
		if allowEmpty {
			return map[string]any{}, nil
		}
		return nil, errors.New("profile YAML is empty or not a mapping")
	}
	docNode := root.Content[0]
	if docNode.Kind == yaml.ScalarNode && docNode.Tag == "!!null" {
		if allowEmpty {
			return map[string]any{}, nil
		}
		return nil, errors.New("profile YAML is empty or not a mapping")
	}
	if docNode.Kind != yaml.MappingNode {
		return nil, errors.New("YAML root must be a mapping")
	}

	var raw map[string]any
	if err := docNode.Decode(&raw); err != nil {
		return nil, fmt.Errorf("invalid YAML mapping: %w", err)
	}
	normalized := normalizeStringMap(raw)
	if !allowEmpty && len(normalized) == 0 {
		return nil, errors.New("profile YAML is empty or not a mapping")
	}
	return normalized, nil
}

// MergeYAMLMap merges src into dst in place.
//
// Rules (Clash Party / Sparkle YAML override compatible + explicit null deletion):
//   - Mappings merge recursively; when isOverride is true, "key!" replaces the value wholesale.
//   - Sequences and scalars replace wholesale; when isOverride is true, "+key" prepends and "key+" appends.
//   - When isOverride is true, "<key>" unwraps literal key names containing operator characters
//     (e.g. "<+.google.cn>", "+<+.google.cn>", "<+.google.cn>+").
//   - Explicit null (nil value) deletes the key from dst.
func MergeYAMLMap(dst, src map[string]any, isOverride bool) {
	if len(src) == 0 {
		return
	}
	keys := make([]string, 0, len(src))
	for k := range src {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		pi, pj := overrideKeyPhase(keys[i], isOverride), overrideKeyPhase(keys[j], isOverride)
		if pi != pj {
			return pi < pj
		}
		return keys[i] < keys[j]
	})

	for _, k := range keys {
		v := src[k]
		if v == nil {
			targetKey := k
			if isOverride {
				targetKey = overrideBaseKey(k)
			}
			delete(dst, targetKey)
			continue
		}

		if smap, ok := v.(map[string]any); ok {
			if isOverride && len(k) > 1 && strings.HasSuffix(k, "!") {
				targetKey := trimKeyWrap(strings.TrimSuffix(k, "!"))
				fresh := make(map[string]any, len(smap))
				MergeYAMLMap(fresh, smap, isOverride)
				dst[targetKey] = fresh
				continue
			}
			targetKey := k
			if isOverride {
				targetKey = trimKeyWrap(k)
			}
			if dmap, ok := dst[targetKey].(map[string]any); ok {
				MergeYAMLMap(dmap, smap, isOverride)
				continue
			}
			fresh := make(map[string]any, len(smap))
			MergeYAMLMap(fresh, smap, isOverride)
			dst[targetKey] = fresh
			continue
		}

		if sslice, ok := v.([]any); ok {
			if isOverride && len(k) > 1 && strings.HasPrefix(k, "+") {
				targetKey := trimKeyWrap(strings.TrimPrefix(k, "+"))
				dslice, _ := dst[targetKey].([]any)
				combined := make([]any, 0, len(sslice)+len(dslice))
				combined = append(combined, cloneSlice(sslice)...)
				combined = append(combined, cloneSlice(dslice)...)
				dst[targetKey] = combined
				continue
			}
			if isOverride && len(k) > 1 && strings.HasSuffix(k, "+") {
				targetKey := trimKeyWrap(strings.TrimSuffix(k, "+"))
				dslice, _ := dst[targetKey].([]any)
				combined := make([]any, 0, len(dslice)+len(sslice))
				combined = append(combined, cloneSlice(dslice)...)
				combined = append(combined, cloneSlice(sslice)...)
				dst[targetKey] = combined
				continue
			}
			targetKey := k
			if isOverride {
				targetKey = overrideBaseKey(k)
			}
			dst[targetKey] = cloneSlice(sslice)
			continue
		}

		targetKey := k
		if isOverride {
			targetKey = overrideBaseKey(k)
		}
		dst[targetKey] = cloneValue(v)
	}
}

func overrideKeyPhase(k string, isOverride bool) int {
	if !isOverride || len(k) <= 1 {
		return 0
	}
	if strings.HasPrefix(k, "+") {
		return 1
	}
	if strings.HasSuffix(k, "+") {
		return 2
	}
	return 0
}

func overrideBaseKey(k string) string {
	if len(k) > 1 && strings.HasSuffix(k, "!") {
		return trimKeyWrap(strings.TrimSuffix(k, "!"))
	}
	return trimKeyWrap(k)
}

// MergeRuntimeLayers merges all five managed configuration layers from lowest to highest priority:
//  1. Profile YAML (base)
//  2. Global overrides (in user-defined order)
//  3. Profile-bound overrides (in user-defined order)
//  4. Explicit user settings (sparse map; omitted keys inherit from lower layers)
//  5. Shine managed fields (reserved controller, IPC, secret, and mixed-port constraints)
func MergeRuntimeLayers(
	base map[string]any,
	globalOverrides []map[string]any,
	profileOverrides []map[string]any,
	userPatch map[string]any,
	managed ManagedRuntimeFields,
) map[string]any {
	doc := cloneMap(base)
	for _, ov := range globalOverrides {
		MergeYAMLMap(doc, ov, true)
	}
	for _, ov := range profileOverrides {
		MergeYAMLMap(doc, ov, true)
	}
	if len(userPatch) > 0 {
		MergeYAMLMap(doc, userPatch, false)
	}
	applyManagedFields(doc, managed)
	return doc
}

func applyManagedFields(doc map[string]any, managed ManagedRuntimeFields) {
	doc["mixed-port"] = managed.MixedPort
	doc["external-controller"] = managed.ControllerAddr
	if managed.Secret != "" {
		doc["secret"] = managed.Secret
	} else {
		delete(doc, "secret")
	}
	delete(doc, "external-controller-pipe")
	delete(doc, "external-controller-unix")
	delete(doc, "external-controller-tls")
	if managed.UseIPC && managed.IPCPath != "" {
		if strings.HasPrefix(managed.IPCPath, `\\.\pipe\`) {
			doc["external-controller-pipe"] = managed.IPCPath
		} else {
			doc["external-controller-unix"] = managed.IPCPath
		}
	}
	// tun.enable is always owned by Shine: lower layers cannot auto-enable TUN.
	if managed.TUN.Enable {
		tunMap, ok := doc["tun"].(map[string]any)
		if !ok || tunMap == nil {
			tunMap = make(map[string]any)
		}
		tunMap["enable"] = true
		if managed.TUN.Stack != "" {
			tunMap["stack"] = managed.TUN.Stack
		} else {
			tunMap["stack"] = "mixed"
		}
		if managed.TUN.Device != "" {
			tunMap["device"] = managed.TUN.Device
		}
		if managed.TUN.MTU > 0 {
			tunMap["mtu"] = managed.TUN.MTU
		}
		tunMap["auto-route"] = managed.TUN.AutoRoute
		tunMap["strict-route"] = managed.TUN.StrictRoute
		if len(managed.TUN.DNSHijack) > 0 {
			arr := make([]any, len(managed.TUN.DNSHijack))
			for i, item := range managed.TUN.DNSHijack {
				arr[i] = item
			}
			tunMap["dns-hijack"] = arr
		} else {
			delete(tunMap, "dns-hijack")
		}
		doc["tun"] = tunMap
	} else {
		if existing, ok := doc["tun"].(map[string]any); ok && existing != nil {
			existing["enable"] = false
			doc["tun"] = existing
		} else {
			doc["tun"] = map[string]any{"enable": false}
		}
	}
}

func trimKeyWrap(key string) string {
	if len(key) >= 2 && strings.HasPrefix(key, "<") && strings.HasSuffix(key, ">") {
		return key[1 : len(key)-1]
	}
	return key
}

func normalizeStringMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = normalizeValue(v)
	}
	return out
}

func normalizeValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return normalizeStringMap(x)
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeValue(item)
		}
		return out
	default:
		return v
	}
}

func cloneMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneSlice(src []any) []any {
	if src == nil {
		return nil
	}
	out := make([]any, len(src))
	for i, item := range src {
		out[i] = cloneValue(item)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		return cloneSlice(x)
	default:
		return v
	}
}
