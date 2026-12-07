package ui

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"shine/internal/config"
)

// AccentPreset is a selectable accent color swatch in Settings.
type AccentPreset struct {
	Name   string
	NameEN string
	Hex    uint32
}

var AccentPresets = []AccentPreset{
	{Name: "天蓝", NameEN: "Sky", Hex: 0x0EA5E9},
	{Name: "靛蓝", NameEN: "Indigo", Hex: 0x6366F1},
	{Name: "翠绿", NameEN: "Emerald", Hex: 0x10B981},
	{Name: "琥珀", NameEN: "Amber", Hex: 0xF59E0B},
	{Name: "玫红", NameEN: "Rose", Hex: 0xF43F5E},
}

// ResolveThemeDark resolves whether the active UI theme should render in dark mode.
func ResolveThemeDark(mode config.ThemeMode, sys app.Appearance) bool {
	switch mode {
	case config.ThemeLight:
		return false
	case config.ThemeDark:
		return true
	default: // ThemeSystem
		return sys != app.AppearanceLight
	}
}

// BuildTheme constructs a Sparkle-inspired Light or Dark gfx.Theme with the chosen accent color.
func BuildTheme(mode config.ThemeMode, accentHex uint32) gfx.Theme {
	return BuildThemeEx(mode, app.SystemAppearance(), accentHex, false)
}

// BuildThemeEx constructs the active theme accounting for system appearance and optional
// translucent Windows 11 Mica/Acrylic window backdrop activation.
func BuildThemeEx(mode config.ThemeMode, sys app.Appearance, accentHex uint32, backdropActive bool) gfx.Theme {
	if accentHex == 0 {
		accentHex = 0x0EA5E9
	}
	accent := gfx.RGB24(accentHex)

	if !ResolveThemeDark(mode, sys) {
		t := gfx.LightTheme()
		t.Background = gfx.RGB24(0xF6F7F9)
		t.Card = gfx.RGB24(0xFFFFFF)
		t.CardElevated = gfx.RGB24(0xFFFFFF)
		t.Popover = gfx.RGB24(0xFFFFFF)
		t.Border = gfx.RGB24(0xE5E7EE)
		t.Hover = gfx.RGB24(0xEFF1F5)
		t.Input = gfx.RGB24(0xFFFFFF)
		t.Muted = gfx.RGB24(0xECEEF3)
		t.MutedForeground = gfx.RGB24(0x6B7280)
		t.Foreground = gfx.RGB24(0x111318)
		t.CardForeground = gfx.RGB24(0x111318)
		t.Primary = accent
		t.PrimaryForeground = gfx.RGB24(0xFFFFFF)
		t.Ring = accent.WithAlpha(0.38)
		t.Selection = accent.WithAlpha(0.14)
		t.SelectionForeground = gfx.RGB24(0x111318)
		t.Success = gfx.RGB24(0x16A34A)
		t.Danger = gfx.RGB24(0xDC2626)
		if backdropActive {
			t.Background = t.Background.WithAlpha(0.76)
			t.Card = t.Card.WithAlpha(0.86)
		}
		t.Chart = [5]gfx.Color{
			accent,              // Download
			gfx.RGB24(0x10B981), // Upload
			gfx.RGB24(0x8B5CF6),
			gfx.RGB24(0xF59E0B),
			gfx.RGB24(0xEC4899),
		}
		return t
	}

	// Default: refined neutral charcoal Dark Theme (low-noise hairline borders, calm luminance steps).
	t := gfx.DarkTheme()
	t.Background = gfx.RGB24(0x0D0F12)
	t.Card = gfx.RGB24(0x14171D)
	t.CardElevated = gfx.RGB24(0x1A1E26)
	t.Popover = gfx.RGB24(0x181B22)
	t.Border = gfx.RGB24(0x232730)
	t.Hover = gfx.RGB24(0x1C2029)
	t.Input = gfx.RGB24(0x101318)
	t.Muted = gfx.RGB24(0x1A1E27)
	t.MutedForeground = gfx.RGB24(0x808899)
	t.Foreground = gfx.RGB24(0xEDF0F5)
	t.CardForeground = gfx.RGB24(0xEDF0F5)
	t.Primary = accent
	t.PrimaryForeground = gfx.RGB24(0xFFFFFF)
	t.Ring = accent.WithAlpha(0.45)
	t.Selection = accent.WithAlpha(0.20)
	t.SelectionForeground = gfx.RGB24(0xFFFFFF)
	t.Success = gfx.RGB24(0x10B981)
	t.Danger = gfx.RGB24(0xF87171)
	if backdropActive {
		t.Background = t.Background.WithAlpha(0.72)
		t.Card = t.Card.WithAlpha(0.84)
	}
	t.Chart = [5]gfx.Color{
		accent,              // Download
		gfx.RGB24(0x10B981), // Upload
		gfx.RGB24(0xA78BFA),
		gfx.RGB24(0xFBBF24),
		gfx.RGB24(0xFB7185),
	}
	return t
}

// DelayColor returns green/amber/red/muted depending on proxy latency in milliseconds.
func DelayColor(t gfx.Theme, delayMs int) gfx.Color {
	switch {
	case delayMs <= 0:
		return t.MutedForeground
	case delayMs < 200:
		return t.Success
	case delayMs < 600:
		return gfx.RGB24(0xF59E0B)
	default:
		return t.Danger
	}
}

// LogLevelColor maps a Mihomo log level to its semantic accent color.
func LogLevelColor(t gfx.Theme, level string) gfx.Color {
	switch level {
	case "error":
		return t.Danger
	case "warning":
		return gfx.RGB24(0xF59E0B)
	case "debug":
		return gfx.RGB24(0xA78BFA)
	default:
		return t.Primary
	}
}
