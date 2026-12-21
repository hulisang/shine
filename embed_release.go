package main

import (
	_ "embed"
	"strings"

	"shine/internal/appupdate"
	"shine/internal/config"
)

//go:embed viva.toml
var embeddedVivaTOML string

func init() {
	version, appID := parseVivaAppMetadata(embeddedVivaTOML)
	appupdate.InitRuntimeMetadata(version, appID, "stable")
	config.SetAppVersion(version)
}

// parseVivaAppMetadata extracts [app] version and id from viva.toml without extra dependencies.
func parseVivaAppMetadata(raw string) (version, appID string) {
	inApp := false
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inApp = trimmed == "[app]"
			continue
		}
		if !inApp {
			continue
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if idx := strings.IndexByte(val, '#'); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		}
		val = strings.Trim(val, `"'`)
		switch key {
		case "version":
			version = val
		case "id":
			appID = val
		}
	}
	return version, appID
}
