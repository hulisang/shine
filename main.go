//go:build !vivadev

package main

import (
	"log"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/i18n"
	"shine/internal/mihomo"
	"shine/internal/state"
	"shine/internal/sys"
	shineui "shine/internal/ui"
)

func init() {
	// AppKit on macOS requires the native event loop to run on the initial OS thread.
	// Skip under go test binaries so the test harness does not hold the main thread while tests run.
	if runtime.GOOS == "darwin" && (len(os.Args) == 0 || !strings.HasSuffix(os.Args[0], ".test")) {
		runtime.LockOSThread()
	}
}

func main() {
	if handled, err := mihomo.RunSidecarGuard(os.Args[1:]); handled {
		if err != nil {
			log.Fatalf("shine: TUN guardian: %v", err)
		}
		return
	}
	platform := sys.Default()
	if slices.Contains(os.Args[1:], "--recover-sysproxy") {
		if err := platform.RecoverSysProxy(); err != nil {
			log.Fatalf("shine: recover system proxy: %v", err)
		}
		return
	}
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
	startMinimizedFlag := slices.Contains(os.Args[1:], "--minimized")

	err = app.RunApplication(func(a *app.Application) error {
		var mainWin *app.Window
		var stopAppearance func()

		var quitOnce sync.Once
		stopSignals := make(chan struct{})
		quitApp := func() {
			quitOnce.Do(func() {
				close(stopSignals)
				if stopAppearance != nil {
					stopAppearance()
					stopAppearance = nil
				}
				appState.Shutdown()
				a.Quit()
			})
		}
		appState.SetAppQuitHandler(quitApp)

		// Handle OS termination signals cleanly so sidecar Mihomo, Unix sockets, and system proxy are restored.
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			defer signal.Stop(sigCh)
			select {
			case <-sigCh:
				quitApp()
			case <-stopSignals:
			}
		}()

		// Sync real OS appearance on the native event-loop thread before opening the window.
		model.SyncSystemAppearance()

		winCfg := buildWindowConfig(model)
		winCfg.OnCloseRequest = func(allow func()) {
			if model.App.Cfg.CloseToTray && mainWin != nil {
				mainWin.Hide()
				return
			}
			allow()
		}
		closePage := winCfg.OnClosed
		winCfg.OnClosed = func() {
			closePage()
			quitApp()
		}

		var openErr error
		mainWin, openErr = a.OpenWindow(winCfg, new(gfx.Canvas))
		if openErr != nil {
			return openErr
		}

		stopAppearance = app.WatchSystemAppearance(func() {
			model.SyncSystemAppearance()
			inv.Invalidate()
		})
		a.OnReopen(func() {
			if mainWin != nil {
				mainWin.Show()
			}
		})

		toggleWindow := func() {
			if mainWin == nil {
				return
			}
			if mainWin.Hidden() {
				mainWin.Show()
			} else {
				mainWin.Hide()
			}
		}
		appState.SetWindowToggleHandler(toggleWindow)

		// Register system tray icon & Sparkle-style quick menu.
		_, trayErr := a.AddStatusItem(app.StatusItemConfig{
			Tooltip: i18n.T(i18n.Resolve(appState.Store.Config().Language, app.PreferredLanguages()), "Shine - Mihomo 代理客户端", "Shine - Mihomo Proxy Client"),
			Icon: app.StatusIcon{
				Size: 32,
				RGBA: sys.RenderShineIcon(32),
			},
			OnClick: func(_ app.StatusClick) {
				mainWin.Show()
			},
			Menu: func() []app.MenuItem {
				cfg := appState.Store.Config()
				lang := i18n.Resolve(cfg.Language, app.PreferredLanguages())
				t := func(zh, en string) string { return i18n.T(lang, zh, en) }

				proxy := appState.SystemProxyStatus()
				proxyTitle := t("系统代理", "System Proxy")
				if proxy.RecoveryPending {
					proxyTitle += t("（待恢复）", " (Recovery Pending)")
				} else if cfg.SysProxy.Enabled && proxy.Port == 0 {
					proxyTitle += t("（等待内核）", " (Waiting for Core)")
				} else if proxy.Port != 0 && proxy.Mode == config.SysProxyModePAC {
					proxyTitle += " (PAC)"
				}
				return []app.MenuItem{
					{
						ID:    "show",
						Title: t("显示窗口", "Show Window"),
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
						Title:   t("虚拟网卡", "TUN Mode"),
						Checked: appState.TUNStatus().Active,
						OnSelect: func() {
							appState.SetTUNEnabled(!cfg.TUN.Enable)
							inv.Invalidate()
						},
					},
					{
						ID:    "mode",
						Title: t("出站模式", "Outbound Mode"),
						Submenu: []app.MenuItem{
							{
								ID:      "mode-rule",
								Title:   t("规则模式", "Rule"),
								Checked: appState.EffectiveCoreMode() == "rule",
								OnSelect: func() {
									appState.SetOutboundMode("rule")
									inv.Invalidate()
								},
							},
							{
								ID:      "mode-global",
								Title:   t("全局模式", "Global"),
								Checked: appState.EffectiveCoreMode() == "global",
								OnSelect: func() {
									appState.SetOutboundMode("global")
									inv.Invalidate()
								},
							},
							{
								ID:      "mode-direct",
								Title:   t("直连模式", "Direct"),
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
						ID:       "quit",
						Title:    t("退出应用", "Quit Shine"),
						OnSelect: quitApp,
					},
				}
			},
		})

		// Start silently in the system tray when StartMinimized is enabled and tray is available.
		if trayErr == nil && (appState.Cfg.StartMinimized || startMinimizedFlag) {
			mainWin.Hide()
		}

		// Register configured system-wide global shortcuts and surface any conflicts.
		if statuses := appState.ApplyGlobalShortcuts(appState.Cfg.Shortcuts); len(statuses) > 0 {
			for _, st := range statuses {
				if st.Conflict && st.Error != "" {
					appState.PushToast(appState.T("全局快捷键注册冲突", "Global shortcut conflict"), st.Error, ui.ToastWarning)
					break
				}
			}
		}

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
