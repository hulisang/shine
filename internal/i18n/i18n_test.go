package i18n

import (
	"testing"

	"shine/internal/config"
)

func TestResolveLanguage(t *testing.T) {
	tests := []struct {
		name   string
		pref   config.LanguageMode
		system []string
		want   config.LanguageMode
	}{
		{"explicit zh overrides english OS", config.LangZH, []string{"en-US"}, config.LangZH},
		{"explicit en overrides chinese OS", config.LangEN, []string{"zh-CN"}, config.LangEN},
		{"system zh-CN", config.LangSystem, []string{"zh-CN", "en-US"}, config.LangZH},
		{"system zh-Hans-CN", config.LangSystem, []string{"zh-Hans-CN"}, config.LangZH},
		{"system zh_TW", config.LangSystem, []string{"zh_TW"}, config.LangZH},
		{"system en-US", config.LangSystem, []string{"en-US", "zh-CN"}, config.LangEN},
		{"system non-zh fallback to en", config.LangSystem, []string{"ja-JP"}, config.LangEN},
		{"system empty falls back to zh", config.LangSystem, nil, config.LangZH},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Resolve(tc.pref, tc.system); got != tc.want {
				t.Fatalf("Resolve(%q, %v) = %q, want %q", tc.pref, tc.system, got, tc.want)
			}
		})
	}
}

func TestTranslate(t *testing.T) {
	if got := T(config.LangZH, "应用设置", "Settings"); got != "应用设置" {
		t.Fatalf("got %q, want 应用设置", got)
	}
	if got := T(config.LangEN, "应用设置", "Settings"); got != "Settings" {
		t.Fatalf("got %q, want Settings", got)
	}
}
