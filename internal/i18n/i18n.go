package i18n

import (
	"strings"

	"shine/internal/config"
)

// Resolve maps a configured LanguageMode (including LangSystem) and OS preferred BCP-47 tags
// to a concrete display language (LangZH or LangEN).
func Resolve(pref config.LanguageMode, systemPreferred []string) config.LanguageMode {
	switch pref {
	case config.LangZH:
		return config.LangZH
	case config.LangEN:
		return config.LangEN
	}
	for _, raw := range systemPreferred {
		tag := strings.ToLower(strings.TrimSpace(raw))
		if tag == "" {
			continue
		}
		if strings.HasPrefix(tag, "zh") {
			return config.LangZH
		}
		return config.LangEN
	}
	return config.LangZH
}

// T picks the localized string for lang (English for LangEN, Simplified Chinese otherwise).
func T(lang config.LanguageMode, zh, en string) string {
	if lang == config.LangEN {
		return en
	}
	return zh
}
