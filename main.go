package main

import (
	"log"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/state"
	"shine/internal/sys"
	shineui "shine/internal/ui"
)

func buildWindowConfig(m *shineui.Model) app.Config {
	page := ui.NewPage(ui.PageConfig{
		View:        m.View,
		Theme:       &m.Theme,
		Invalidator: m.App.Inv,
	})

	winIcon := app.WindowIcon{
		Size: 128,
		RGBA: sys.RenderShineIcon(128),
	}

	base := app.Config{
		Title:          "Shine",
		Class:          "dev.shine.mihomo",
		Icon:           winIcon,
		Width:          1080,
		Height:         700,
		MinWidth:       860,
		MinHeight:      560,
		WindowMode:     app.WindowCustomTitlebar,
		TitlebarHeight: 40,
		Invalidator:    m.App.Inv,
		OnWake:         m.OnWake,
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

	return ui.Configure(page, base)
}

func main() {
	platform := sys.Default()
	proxyRecovery := platform.RecoverSysProxy()
	if proxyRecovery != nil {
		log.Printf("shine: startup system proxy recovery: %v", proxyRecovery)
	}
	store, err := config.OpenStore("")
	if err != nil {
		log.Fatalf("shine: open config store: %v", err)
	}
	inv := &app.Invalidator{}
	appState := state.New(store, platform, inv)
	appState.ReportSysProxyRecovery(proxyRecovery)
	model := shineui.NewModel(appState)

	err = app.RunApplication(func(a *app.Application) error {
		var mainWin *app.Window

		winCfg := buildWindowConfig(model)
		winCfg.OnCloseRequest = func(allow func()) {
			if model.App.Cfg.CloseToTray && mainWin != nil {
				mainWin.Hide()
				return
			}
			allow()
		}
		winCfg.OnClosed = func() {
			appState.Shutdown()
			a.Quit()
		}

		var openErr error
		mainWin, openErr = a.OpenWindow(winCfg, new(gfx.Canvas))
		if openErr != nil {
			return openErr
		}

		// Register system tray icon & Sparkle-style quick menu.
		_, _ = a.AddStatusItem(app.StatusItemConfig{
			Tooltip: "Shine - Mihomo GUI",
			Icon: app.StatusIcon{
				Size: 32,
				RGBA: sys.RenderShineIcon(32),
			},
			OnClick: func(_ app.StatusClick) {
				if mainWin != nil {
					mainWin.Show()
				}
			},
			Menu: func() []app.MenuItem {
				cfg := appState.Store.Config()
				proxy := appState.SystemProxyStatus()
				proxyTitle := "System Proxy"
				if proxy.RecoveryPending {
					proxyTitle += " (Recovery Pending)"
				} else if cfg.SysProxy.Enabled && proxy.Port == 0 {
					proxyTitle += " (Waiting for Core)"
				}
				return []app.MenuItem{
					{
						ID:    "show",
						Title: "Show Shine",
						OnSelect: func() {
							if mainWin != nil {
								mainWin.Show()
							}
						},
					},
					{Separator: true},
					{
						ID:       "sysproxy",
						Title:    proxyTitle,
						Checked:  proxy.Port != 0,
						OnSelect: appState.ToggleSysProxy,
					},
					{
						ID:    "mode",
						Title: "Outbound Mode",
						Submenu: []app.MenuItem{
							{
								ID:      "mode-rule",
								Title:   "Rule",
								Checked: cfg.Core.Mode == "rule",
								OnSelect: func() {
									appState.SetOutboundMode("rule")
									inv.Invalidate()
								},
							},
							{
								ID:      "mode-global",
								Title:   "Global",
								Checked: cfg.Core.Mode == "global",
								OnSelect: func() {
									appState.SetOutboundMode("global")
									inv.Invalidate()
								},
							},
							{
								ID:      "mode-direct",
								Title:   "Direct",
								Checked: cfg.Core.Mode == "direct",
								OnSelect: func() {
									appState.SetOutboundMode("direct")
									inv.Invalidate()
								},
							},
						},
					},
					{Separator: true},
					{
						ID:    "quit",
						Title: "Quit Shine",
						OnSelect: func() {
							appState.Shutdown()
							a.Quit()
						},
					},
				}
			},
		})

		// Auto-start sidecar if a mihomo binary is already present, or connect if ExternalMode is set.
		if appState.Cfg.Core.ExternalMode || appState.Cfg.Core.BinaryPath != "" {
			appState.StartCoreAsync()
		}

		return nil
	})
	appState.Shutdown()
	if err != nil {
		log.Fatal(err)
	}
}
