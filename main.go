//go:build !vivadev

package main

import (
	"log"
	"os"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
	"shine/internal/sys"
	shineui "shine/internal/ui"
)

func main() {
	if handled, err := mihomo.RunSidecarGuard(os.Args[1:]); handled {
		if err != nil {
			log.Fatalf("shine: TUN guardian: %v", err)
		}
		return
	}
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
				mainWin.Show()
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
							mainWin.Show()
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
						ID:      "tun",
						Title:   "TUN Mode",
						Checked: appState.TUNStatus().Active,
						OnSelect: func() {
							appState.SetTUNEnabled(!cfg.TUN.Enable)
							inv.Invalidate()
						},
					},
					{
						ID:    "mode",
						Title: "Outbound Mode",
						Submenu: []app.MenuItem{
							{
								ID:      "mode-rule",
								Title:   "Rule",
								Checked: appState.EffectiveCoreMode() == "rule",
								OnSelect: func() {
									appState.SetOutboundMode("rule")
									inv.Invalidate()
								},
							},
							{
								ID:      "mode-global",
								Title:   "Global",
								Checked: appState.EffectiveCoreMode() == "global",
								OnSelect: func() {
									appState.SetOutboundMode("global")
									inv.Invalidate()
								},
							},
							{
								ID:      "mode-direct",
								Title:   "Direct",
								Checked: appState.EffectiveCoreMode() == "direct",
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
		appState.StartProfileScheduler()

		return nil
	})
	appState.Shutdown()
	if err != nil {
		log.Fatal(err)
	}
}
