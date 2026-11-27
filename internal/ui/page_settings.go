package ui

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
)

var themeChoices = []string{"Dark", "Light"}

func (m *Model) pageSettings(c ui.C) {
	theme := c.Theme()

	pageHeader(c, "Settings", "Appearance, behavior, and data directory", nil)

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Appearance card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "Appearance").FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Text(c, "Color Mode").FontSize(13)
					ui.Spacer(c)
					cur := "Dark"
					if m.App.Cfg.Theme == config.ThemeLight {
						cur = "Light"
					}
					if ui.Choice(c, &cur, themeChoices, nil).Changed() {
						if cur == "Light" {
							m.ApplyTheme(config.ThemeLight, m.App.Cfg.AccentHex)
						} else {
							m.ApplyTheme(config.ThemeDark, m.App.Cfg.AccentHex)
						}
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text(c, "Accent Color").FontSize(13)
					ui.Spacer(c)
					for _, preset := range AccentPresets {
						col := gfx.RGB24(preset.Hex)
						chosen := m.App.Cfg.AccentHex == preset.Hex
						if ui.ColorSwatch(c.Key("accent-"+preset.Name), col, chosen, preset.Name).Clicked() {
							m.ApplyTheme(m.App.Cfg.Theme, preset.Hex)
						}
					}
				})
			})

		// Desktop behavior card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "Desktop Behavior").FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "Close Window to System Tray").FontSize(13)
						ui.Text(c, "Keep Mihomo running in the notification area when closing the window.").FontSize(11).Muted()
					})
					closeToTray := m.App.Cfg.CloseToTray
					if ui.Switch(c, &closeToTray, "").Label("Close to tray").Changed() {
						_ = m.App.Store.Update(func(cfg *config.AppConfig) { cfg.CloseToTray = closeToTray })
						m.App.Cfg = m.App.Store.Config()
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "Launch on Login").FontSize(13)
						ui.Text(c, "Automatically start Shine when you sign in to Windows.").FontSize(11).Muted()
					})
					autoStart := m.App.Cfg.AutoStart
					if ui.Switch(c, &autoStart, "").Label("Launch on login").Changed() {
						if err := m.App.Platform.SetAutoStart(autoStart); err != nil {
							m.Toaster.Show("Auto-Start", err.Error(), ui.ToastError)
						} else {
							_ = m.App.Store.Update(func(cfg *config.AppConfig) { cfg.AutoStart = autoStart })
							m.App.Cfg = m.App.Store.Config()
							m.Toaster.Show("Auto-Start Updated", "", ui.ToastSuccess)
						}
					}
				})
			})

		// Sidebar cards visibility & order card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, "Sidebar Cards").FontSize(14).Bold()
						ui.Wrap(c, "Drag cards in the sidebar to reorder. Toggle visibility without changing saved order.").FontSize(11).Muted().FillWidth()
					})
					if ui.Button(c, "Reset Sidebar").Outline().Small().Clicked() {
						if err := m.App.Store.Update(func(cfg *config.AppConfig) {
							cfg.ResetSiderCards()
						}); err != nil {
							m.Toaster.Show("Reset Sidebar Failed", err.Error(), ui.ToastError)
						} else {
							m.App.Cfg = m.App.Store.Config()
							m.Toaster.Show("Sidebar Reset", "Default card order and visibility restored", ui.ToastSuccess)
						}
					}
				})

				ui.Grid(c, 220).FillWidth().Gap(8).Children(func() {
					for _, id := range m.App.Cfg.SiderOrder {
						cardID := id
						title, _, _, _ := m.siderCardInfo(cardID)
						visible := !m.App.Cfg.IsSiderCardHidden(cardID)
						locked := cardID == config.PageSettings
						ui.Row(c.Key("sider-vis-"+string(cardID))).PadSides(6, 10, 6, 10).Gap(8).Radius(8).
							Items(ui.Center).Background(theme.Background).Border(1, theme.Border).
							Children(func() {
								ui.Text(c, title).FontSize(12).Bold().Grow(1)
								if ui.Switch(c, &visible, "").Small().Label("Show " + title).Disabled(locked).Changed() {
									if err := m.App.Store.Update(func(cfg *config.AppConfig) {
										cfg.SetSiderCardHidden(cardID, !visible)
									}); err == nil {
										m.App.Cfg = m.App.Store.Config()
									}
								}
							})
					}
				})
			})

		// Storage & About card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "Storage & About").FontSize(14).Bold()
				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "Data Directory").FontSize(13)
						ui.Text(c, m.App.Store.DataDir()).FontSize(11).Muted().Mono().Ellipsis()
					})
					if ui.Button(c, "Open Folder").Outline().Small().Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.DataDir())
					}
				})
				ui.Divider(c)
				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Text(c, "Shine v0.1.0 · Native GPU Mihomo GUI built with Viva").FontSize(12).Muted()
				})
			})
	})
}
