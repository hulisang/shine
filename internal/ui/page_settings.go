package ui

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
)

var themeChoices = []string{"深色", "浅色"}

func (m *Model) pageSettings(c ui.C) {
	theme := c.Theme()

	pageHeader(c, "应用设置", "外观、桌面行为与数据目录", nil)

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Appearance card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "外观设置").FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Text(c, "背景色").FontSize(13)
					ui.Spacer(c)
					cur := "深色"
					if m.App.Cfg.Theme == config.ThemeLight {
						cur = "浅色"
					}
					if ui.Choice(c, &cur, themeChoices, nil).Changed() {
						if cur == "浅色" {
							m.ApplyTheme(config.ThemeLight, m.App.Cfg.AccentHex)
						} else {
							m.ApplyTheme(config.ThemeDark, m.App.Cfg.AccentHex)
						}
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text(c, "主题色").FontSize(13)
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
				ui.Text(c, "桌面行为").FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "关闭窗口时最小化到托盘").FontSize(13)
						ui.Text(c, "关闭主窗口后保持 Mihomo 在系统托盘中继续运行。").FontSize(11).Muted()
					})
					closeToTray := m.App.Cfg.CloseToTray
					if ui.Switch(c, &closeToTray, "").Label("最小化到托盘").Changed() {
						m.updateConfig("保存设置失败", func(cfg *config.AppConfig) { cfg.CloseToTray = closeToTray })
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "开机自启").FontSize(13)
						ui.Text(c, "登录 Windows 时自动启动 Shine。").FontSize(11).Muted()
					})
					autoStart := m.App.Cfg.AutoStart
					if ui.Switch(c, &autoStart, "").Label("开机自启").Changed() {
						if err := m.App.Platform.SetAutoStart(autoStart); err != nil {
							m.Toaster.Show("开机自启失败", err.Error(), ui.ToastError)
						} else if m.updateConfig("保存开机自启失败", func(cfg *config.AppConfig) { cfg.AutoStart = autoStart }) {
							m.Toaster.Show("开机自启已更新", "", ui.ToastSuccess)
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
						ui.Text(c, "侧边栏设置").FontSize(14).Bold()
						ui.Wrap(c, "在侧边栏中拖拽卡片即可调整顺序，下方开关控制显隐且不改变已保存的顺序。").FontSize(11).Muted().FillWidth()
					})
					if ui.Button(c, "重置侧边栏").Outline().Small().Clicked() {
						if m.updateConfig("重置侧边栏失败", func(cfg *config.AppConfig) {
							cfg.ResetSiderCards()
						}) {
							m.Toaster.Show("侧边栏已重置", "已恢复默认卡片顺序与显示状态", ui.ToastSuccess)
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
								if ui.Switch(c, &visible, "").Small().Label("显示 " + title).Disabled(locked).Changed() {
									m.updateConfig("保存侧边栏设置失败", func(cfg *config.AppConfig) {
										cfg.SetSiderCardHidden(cardID, !visible)
									})
								}
							})
					}
				})
			})

		// Storage & About card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "存储与关于").FontSize(14).Bold()
				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "数据目录").FontSize(13)
						ui.Text(c, m.App.Store.DataDir()).FontSize(11).Muted().Mono().Ellipsis()
					})
					if ui.Button(c, "打开目录").Outline().Small().Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.DataDir())
					}
				})
				ui.Divider(c)
				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Text(c, "Shine v0.1.0 · 基于 Viva 构建的原生 GPU Mihomo 客户端").FontSize(12).Muted()
				})
			})
	})
}
