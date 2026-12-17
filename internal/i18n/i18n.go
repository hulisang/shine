package i18n

import (
	"fmt"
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

// localizedError keeps the original error chain and a display translation.
type localizedError struct {
	zh, en error
}

func (e *localizedError) Error() string { return e.zh.Error() }
func (e *localizedError) Unwrap() error { return e.zh }

// Errorf formats both translations with the same arguments, including wrapped errors.
func Errorf(zh, en string, args ...any) error {
	original := fmt.Errorf(zh, args...)
	translated := append([]any(nil), args...)
	for i, arg := range translated {
		if nested, ok := arg.(*localizedError); ok {
			translated[i] = nested.en
		}
	}
	return &localizedError{zh: original, en: fmt.Errorf(en, translated...)}
}

// ErrorText leaves errors from the OS and third-party services intact.
func ErrorText(err error, lang config.LanguageMode) string {
	if err == nil {
		return ""
	}
	if e, ok := err.(*localizedError); ok && lang == config.LangEN {
		return e.en.Error()
	}
	return err.Error()
}
