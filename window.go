package main

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"

	"shine/internal/sys"
	shineui "shine/internal/ui"
)

func buildWindowConfig(m *shineui.Model) app.Config {
	page := ui.NewPage(ui.PageConfig{
		View:              m.View,
		Theme:             &m.Theme,
		FollowSystemTheme: true,
	})

	winIcon := app.WindowIcon{
		Size: 128,
		RGBA: sys.RenderShineIcon(128),
	}

	base := app.Config{
		Title:            "Shine",
		Class:            "dev.shine.mihomo",
		Icon:             winIcon,
		Width:            1080,
		Height:           700,
		MinWidth:         860,
		MinHeight:        560,
		WindowMode:       app.WindowCustomTitlebar,
		TitlebarHeight:   40,
		Invalidator:      m.App.Inv,
		Delivery:         &m.Delivery,
		OnWake:           m.OnWake,
		OnFileDrop:       m.OnFileDrop,
		WindowBackdrop:   m.WindowBackdropStyle,
		OnBackdropChange: m.SetBackdropActive,
		WindowBorderColor: func() app.Color {
			c := m.Theme.Border
			return app.Color{Red: float64(c.Red), Green: float64(c.Green), Blue: float64(c.Blue), Alpha: float64(c.Alpha)}
		},
		WindowControls: func() app.WindowControlsStyle {
			return app.WindowControlsStyle{
				Foreground: m.Theme.Foreground,
				Hover:      m.Theme.Hover,
			}
		},
	}

	return desktop.Configure(page, base)
}
