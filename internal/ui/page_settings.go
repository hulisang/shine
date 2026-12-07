package ui

import (
	"fmt"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/update"

	"shine/internal/appupdate"
	"shine/internal/config"
	"shine/internal/state"
)

var (
	themeModeChoices = []config.ThemeMode{config.ThemeSystem, config.ThemeDark, config.ThemeLight}
	backdropChoices  = []config.BackdropMode{config.BackdropNone, config.BackdropMica, config.BackdropAcrylic}
	languageChoices  = []config.LanguageMode{config.LangSystem, config.LangZH, config.LangEN}
)

func (m *Model) themeModeLabel(mode config.ThemeMode) string {
	switch mode {
	case config.ThemeLight:
		return m.T("浅色", "Light")
	case config.ThemeDark:
		return m.T("深色", "Dark")
	default:
		return m.T("跟随系统", "System")
	}
}

func (m *Model) backdropModeLabel(mode config.BackdropMode) string {
	switch mode {
	case config.BackdropMica:
		return "Mica"
	case config.BackdropAcrylic:
		return "Acrylic"
	default:
		return m.T("关闭", "Off")
	}
}

func (m *Model) languageModeLabel(lang config.LanguageMode) string {
	switch lang {
	case config.LangZH:
		return "简体中文"
	case config.LangEN:
		return "English"
	default:
		return m.T("自动", "Auto")
	}
}

func (m *Model) pageSettings(c ui.C) {
	theme := c.Theme()

	pageHeader(
		c,
		m.T("应用设置", "Settings"),
		m.T("外观、窗口材质、全局快捷键、语言与数据目录", "Appearance, backdrop, global shortcuts, language, and storage"),
		nil,
	)

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Appearance & Language card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, m.T("外观与语言", "Appearance & Language")).FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.T("主题模式", "Theme")).FontSize(13)
					ui.Spacer(c)
					curTheme := m.App.Cfg.Theme
					if ui.Choice(c, &curTheme, themeModeChoices, m.themeModeLabel).Shrink(0).Changed() {
						m.ApplyTheme(curTheme, m.App.Cfg.AccentHex)
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("窗口材质（Windows 11）", "Window Backdrop (Windows 11)")).FontSize(13)
						ui.Wrap(c, m.T("可选 Mica 或 Acrylic 原生半透明材质，不支持的系统会自动回退为纯色背景。", "Optional native Mica or Acrylic translucency; falls back to solid fill when unsupported.")).FontSize(11).Muted().FillWidth()
					})
					curBackdrop := m.App.Cfg.Backdrop
					if ui.Choice(c, &curBackdrop, backdropChoices, m.backdropModeLabel).Shrink(0).Changed() {
						m.ApplyBackdrop(curBackdrop)
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text(c, m.T("主题色", "Accent Color")).FontSize(13)
					ui.Spacer(c)
					for _, preset := range AccentPresets {
						col := gfx.RGB24(preset.Hex)
						chosen := m.App.Cfg.AccentHex == preset.Hex
						label := m.T(preset.Name, preset.NameEN)
						if ui.ColorSwatch(c.Key("accent-"+preset.Name), col, chosen, label).Clicked() {
							m.ApplyTheme(m.App.Cfg.Theme, preset.Hex)
						}
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("界面语言", "Language")).FontSize(13)
						ui.Wrap(c, m.T("支持简体中文与 English，默认跟随系统语言，切换后立即生效。", "Supports Simplified Chinese and English; defaults to system language and applies immediately.")).FontSize(11).Muted().FillWidth()
					})
					curLang := m.App.Cfg.Language
					if ui.Choice(c, &curLang, languageChoices, m.languageModeLabel).Shrink(0).Changed() {
						m.ApplyLanguage(curLang)
					}
				})
			})

		// Desktop behavior card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, m.T("桌面行为", "Desktop Behavior")).FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("关闭窗口时最小化到托盘", "Minimize to tray on close")).FontSize(13)
						ui.Wrap(c, m.T("关闭主窗口后保持 Mihomo 在系统托盘中继续运行。", "Keep Mihomo running in the system tray when closing the main window.")).FontSize(11).Muted().FillWidth()
					})
					closeToTray := m.App.Cfg.CloseToTray
					if ui.Switch(c, &closeToTray, "").Label(m.T("最小化到托盘", "Minimize to tray")).Shrink(0).Changed() {
						m.updateConfig(m.T("保存设置失败", "Failed to save settings"), func(cfg *config.AppConfig) { cfg.CloseToTray = closeToTray })
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("静默启动到托盘", "Start minimized to tray")).FontSize(13)
						ui.Wrap(c, m.T("启动 Shine 时不弹出主窗口，直接驻留系统托盘运行。", "Start Shine hidden in the system tray without showing the main window.")).FontSize(11).Muted().FillWidth()
					})
					startMin := m.App.Cfg.StartMinimized
					if ui.Switch(c, &startMin, "").Label(m.T("静默启动到托盘", "Start minimized to tray")).Shrink(0).Changed() {
						m.updateConfig(m.T("保存设置失败", "Failed to save settings"), func(cfg *config.AppConfig) { cfg.StartMinimized = startMin })
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("开机自启", "Launch on login")).FontSize(13)
						ui.Wrap(c, m.T("登录 Windows 时自动启动 Shine。", "Automatically start Shine when signing in to Windows.")).FontSize(11).Muted().FillWidth()
					})
					autoStart := m.App.Cfg.AutoStart
					if ui.Switch(c, &autoStart, "").Label(m.T("开机自启", "Launch on login")).Shrink(0).Changed() {
						if err := m.App.Platform.SetAutoStart(autoStart); err != nil {
							m.Toaster.Show(m.T("开机自启失败", "Auto-start failed"), err.Error(), ui.ToastError)
						} else if m.updateConfig(m.T("保存开机自启失败", "Failed to save auto-start"), func(cfg *config.AppConfig) { cfg.AutoStart = autoStart }) {
							m.Toaster.Show(m.T("开机自启已更新", "Auto-start updated"), "", ui.ToastSuccess)
						}
					}
				})
			})

		// Global shortcuts card
		m.pageSettingsShortcutsCard(c)

		// Sidebar cards visibility & order card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("侧边栏设置", "Sidebar Cards")).FontSize(14).Bold()
						ui.Wrap(c, m.T("在侧边栏中拖拽卡片即可调整顺序，下方开关控制显隐且不改变已保存的顺序。", "Drag cards in the sidebar to reorder; toggles below control visibility without altering saved order.")).FontSize(11).Muted().FillWidth()
					})
					if ui.Button(c, m.T("重置侧边栏", "Reset Sidebar")).Outline().Small().Shrink(0).Clicked() {
						if m.updateConfig(m.T("重置侧边栏失败", "Failed to reset sidebar"), func(cfg *config.AppConfig) {
							cfg.ResetSiderCards()
						}) {
							m.Toaster.Show(m.T("侧边栏已重置", "Sidebar Reset"), m.T("已恢复默认卡片顺序与显示状态", "Restored default sidebar card order and visibility"), ui.ToastSuccess)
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
								ui.Text(c, title).FontSize(12).Bold().Grow(1).Ellipsis()
								if ui.Switch(c, &visible, "").Small().Label(m.T("显示 ", "Show ") + title).Disabled(locked).Shrink(0).Changed() {
									m.updateConfig(m.T("保存侧边栏设置失败", "Failed to save sidebar settings"), func(cfg *config.AppConfig) {
										cfg.SetSiderCardHidden(cardID, !visible)
									})
								}
							})
					}
				})
			})

		// App self-update card (Ed25519 signed feed via viva/update)
		m.pageSettingsAppUpdateCard(c)

		// WebDAV backup & restore card
		m.pageSettingsWebDAVCard(c)

		// Storage & About card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, m.T("存储与关于", "Storage & About")).FontSize(14).Bold()
				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("数据目录", "Data Directory")).FontSize(13)
						ui.Text(c, m.App.Store.DataDir()).FontSize(11).Muted().Mono().Ellipsis()
					})
					if ui.Button(c, m.T("打开目录", "Open Folder")).Outline().Small().Shrink(0).Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.DataDir())
					}
				})
				ui.Divider(c)
				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ver := m.App.AppUpdate.CurrentVersion
					if ver == "" {
						ver = appupdate.CurrentVersion()
					}
					ui.Text(c, fmt.Sprintf(
						m.T("Shine v%s · 基于 Viva 构建的原生 GPU Mihomo 客户端", "Shine v%s · Native GPU Mihomo Desktop Client built with Viva"),
						ver,
					)).FontSize(12).Muted()
				})
			})
	})
}

func (m *Model) pageSettingsAppUpdateCard(c ui.C) {
	theme := c.Theme()
	upd := m.App.AppUpdate

	installLabel := m.T("便携版 (ZIP)", "Portable (ZIP)")
	if upd.InstallKind == appupdate.InstallKindInstalled {
		installLabel = m.T("安装版 (NSIS)", "Installed (NSIS)")
	}

	ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
					ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
						ui.Text(c, m.T("应用更新", "App Update")).FontSize(14).Bold()
						ui.Text(c, "v"+upd.CurrentVersion).FontSize(11).Muted().Mono()
						ui.Text(c, installLabel).FontSize(10).Bold().Color(theme.Primary).
							PadSides(2, 6, 2, 6).Radius(4).Background(theme.Primary.WithAlpha(0.14))
					})
					ui.Wrap(c, m.T(
						"通过 Ed25519 签名清单检查并验证 SHA-256 与文件大小；安装版静默运行 NSIS 升级，便携版原子替换程序文件。",
						"Verifies Ed25519 signed feeds, size, and SHA-256; installed copies run silent NSIS upgrade and portable copies swap files atomically.",
					)).FontSize(11).Muted().FillWidth()
				})
				if upd.Checking {
					ui.Spinner(c)
				}
				if ui.Button(c, m.T("检查更新", "Check Updates")).Outline().Small().
					Disabled(!upd.Configured || upd.Checking || upd.Downloading || upd.Installing).
					Shrink(0).Clicked() {
					m.App.CheckAppUpdateAsync()
				}
			})

			if !upd.Configured {
				reason := upd.UnconfiguredReason
				if reason == "" {
					reason = m.T("未配置发布更新源与签名公钥（开发构建）", "Update feed or Ed25519 public key not configured (dev build)")
				}
				ui.Wrap(c, reason).FontSize(11).Muted().FillWidth()
			} else if upd.UpToDate && upd.Available == nil && upd.LastError == "" {
				ui.Text(c, m.T("当前已是最新版本", "You are running the latest version")).FontSize(12).Color(theme.Success)
			}

			if upd.Available != nil {
				av := upd.Available
				pkgLabel := m.T("便携 ZIP", "Portable ZIP")
				switch av.Asset.Format {
				case update.FormatNSIS:
					pkgLabel = m.T("NSIS 安装包", "NSIS Setup")
				case update.FormatTarGz:
					pkgLabel = "Linux tar.gz"
				}
				shaShort := av.Asset.SHA256
				if len(shaShort) > 16 {
					shaShort = shaShort[:16] + "..."
				}
				ui.Column(c).FillWidth().Pad(10).Gap(8).Radius(8).
					Background(theme.Background).Border(1, theme.Border).
					Children(func() {
						ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
							ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
								ui.Text(c, fmt.Sprintf(m.T("发现新版本 v%s（%s）", "Update available: v%s (%s)"), av.Version, pkgLabel)).FontSize(13).Bold()
								ui.Text(c, fmt.Sprintf("%s · SHA-256 %s", state.FormatBytes(av.Asset.Size), shaShort)).FontSize(11).Muted().Mono().Ellipsis()
							})
							switch {
							case upd.Installing:
								ui.Spinner(c)
								ui.Text(c, upd.InstallStep).FontSize(11).Muted()
							case upd.Downloading:
								if ui.Button(c, m.T("取消下载", "Cancel")).Outline().Small().Shrink(0).Clicked() {
									m.App.CancelAppUpdateDownload()
								}
							case av.DownloadPath != "":
								if ui.Button(c, m.T("安装并重启", "Install & Restart")).Small().Shrink(0).Clicked() {
									m.App.InstallAppUpdateAsync()
								}
							default:
								if ui.Button(c, m.T("下载更新", "Download Update")).Small().Shrink(0).Clicked() {
									m.App.DownloadAppUpdateAsync()
								}
							}
						})
						if upd.Downloading && upd.TotalBytes > 0 {
							frac := float32(upd.DownloadedBytes) / float32(upd.TotalBytes)
							ui.Progress(c, frac).FillWidth()
							ui.Text(c, fmt.Sprintf("%s / %s", state.FormatBytes(upd.DownloadedBytes), state.FormatBytes(upd.TotalBytes))).
								FontSize(11).Muted().Mono()
						}
					})
			}

			if upd.LastError != "" {
				ui.Wrap(c, upd.LastError).FontSize(11).Color(theme.Danger).FillWidth()
			}
		})
}

func (m *Model) webdavDraftConfig() config.WebDAVConfig {
	return config.WebDAVConfig{
		URL:            m.WebDAVURL,
		Dir:            m.WebDAVDir,
		Username:       m.WebDAVUsername,
		Password:       m.WebDAVPassword,
		IncludeSecrets: m.WebDAVIncludeSecrets,
	}
}

func (m *Model) pageSettingsWebDAVCard(c ui.C) {
	theme := c.Theme()
	dav := m.App.WebDAV

	ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
					ui.Text(c, m.T("WebDAV 备份与恢复", "WebDAV Backup & Restore")).FontSize(14).Bold()
					ui.Wrap(c, m.T(
						"纳入 config.json、订阅 YAML 与覆写 YAML（含 SHA-256 校验清单）；排除 cores/、work/、updates/ 与 WebDAV 密码。恢复前完整校验，坏备份绝不覆盖本地数据。",
						"Includes config.json, profile YAMLs, and override YAMLs with SHA-256 manifest; excludes cores/, work/, updates/, and WebDAV password. Invalid backups never overwrite local data.",
					)).FontSize(11).Muted().FillWidth()
				})
				if dav.Busy {
					ui.Spinner(c)
				}
			})

			ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
				ui.TextField(c, &m.WebDAVURL, m.T("WebDAV 地址", "WebDAV URL"), "https://dav.example.com/dav").Grow(2).Basis(0)
				ui.TextField(c, &m.WebDAVDir, m.T("远程目录", "Remote Folder"), "shine").Grow(1).Basis(0)
			})

			ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
				ui.TextField(c, &m.WebDAVUsername, m.T("用户名", "Username"), m.T("WebDAV 账号", "Account")).Grow(1).Basis(0)
				ui.TextField(c, &m.WebDAVPassword, m.T("密码 / 应用专用密码", "Password / App Password"), m.T("仅保存于本机，不写入备份包", "Stored locally only, never exported")).Grow(1).Basis(0)
			})

			ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
					ui.Text(c, m.T("备份中包含控制器密钥与代理认证", "Include controller secret & proxy auth")).FontSize(13)
					ui.Wrap(c, m.T(
						"默认关闭（导出时剔除 core.secret 与 core.authentication）；订阅与覆写文件仍包含节点凭据，请仅使用 HTTPS 可信 WebDAV。",
						"Off by default (scrubs core.secret and core.authentication); profile and override files still contain node credentials—use trusted HTTPS WebDAV.",
					)).FontSize(11).Muted().FillWidth()
				})
				ui.Switch(c, &m.WebDAVIncludeSecrets, "").Label(m.T("包含敏感密钥", "Include secrets")).Shrink(0)
			})

			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if ui.Button(c, m.T("保存 WebDAV", "Save WebDAV")).Outline().Small().Disabled(dav.Busy).Shrink(0).Clicked() {
					if m.App.SaveWebDAVConfig(m.webdavDraftConfig()) {
						saved := m.App.Store.Config().WebDAV
						m.WebDAVURL = saved.URL
						m.WebDAVDir = saved.Dir
						m.WebDAVUsername = saved.Username
						m.WebDAVPassword = saved.Password
						m.WebDAVIncludeSecrets = saved.IncludeSecrets
					}
				}
				if ui.Button(c, m.T("测试连接", "Test")).Outline().Small().Disabled(dav.Busy).Shrink(0).Clicked() {
					m.App.TestWebDAVAsync(m.webdavDraftConfig())
				}
				if ui.Button(c, m.T("刷新列表", "Refresh")).Outline().Small().Disabled(dav.Busy).Shrink(0).Clicked() {
					m.App.RefreshWebDAVBackupsAsync(m.webdavDraftConfig())
				}
				ui.Spacer(c)
				if ui.Button(c, m.T("立即备份", "Backup Now")).Small().Disabled(dav.Busy).Shrink(0).Clicked() {
					cfg := m.webdavDraftConfig()
					m.App.SaveWebDAVConfig(cfg)
					m.App.UploadWebDAVBackupAsync(cfg)
				}
			})

			if dav.LastStatus != "" && dav.LastError == "" {
				ui.Text(c, dav.LastStatus).FontSize(11).Color(theme.Success)
			}
			if dav.LastError != "" {
				ui.Wrap(c, dav.LastError).FontSize(11).Color(theme.Danger).FillWidth()
			}

			if len(dav.Backups) > 0 {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, fmt.Sprintf(m.T("远端备份列表（%d）", "Remote Backups (%d)"), len(dav.Backups))).FontSize(12).Bold()
					for _, item := range dav.Backups {
						backup := item
						meta := state.FormatBytes(backup.Size)
						if !backup.Modified.IsZero() {
							meta += " · " + backup.Modified.Local().Format("2006-01-02 15:04")
						}
						ui.Row(c.Key("dav-"+backup.Name)).FillWidth().PadSides(8, 10, 8, 10).Gap(8).Radius(8).
							Items(ui.Center).Background(theme.Background).Border(1, theme.Border).
							Children(func() {
								ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
									ui.Text(c, backup.Name).FontSize(12).Bold().Mono().Ellipsis()
									ui.Text(c, meta).FontSize(11).Muted()
								})
								if ui.Button(c, m.T("恢复", "Restore")).Outline().XSmall().Disabled(dav.Busy).Shrink(0).Clicked() {
									m.WebDAVRestoreTarget = backup.Name
									m.WebDAVRestoreModal = true
								}
								if ui.Button(c, m.T("删除", "Delete")).DestructiveOutline().XSmall().Disabled(dav.Busy).Shrink(0).Clicked() {
									m.App.DeleteWebDAVBackupAsync(m.webdavDraftConfig(), backup.Name)
								}
							})
					}
				})
			}
		})
}

func (m *Model) webdavRestoreModal(c ui.C) {
	if !m.WebDAVRestoreModal {
		return
	}
	target := m.WebDAVRestoreTarget
	ui.Modal(c, &m.WebDAVRestoreModal, m.T("确认从 WebDAV 恢复？", "Restore from WebDAV?"), ui.ModalSpec{
		Width: 440,
	}, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Wrap(c, fmt.Sprintf(
				m.T("将下载并校验 %s，通过后替换本地配置、订阅与覆写。本机内核路径、开机自启与 WebDAV 登录凭据会保留，系统代理与 TUN 保持关闭。",
					"This will download and verify %s, then replace local config, profiles, and overrides. Local core path, launch-on-login, and WebDAV credentials are preserved, while system proxy and TUN remain off."),
				target,
			)).FontSize(12).FillWidth()
		})
	}, func() {
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, m.T("取消", "Cancel")).Outline().Clicked() {
				m.WebDAVRestoreModal = false
			}
			if ui.Button(c, m.T("确认恢复", "Confirm Restore")).Clicked() {
				m.WebDAVRestoreModal = false
				m.App.RestoreWebDAVBackupAsync(m.webdavDraftConfig(), target)
			}
		})
	})
}

func (m *Model) pageSettingsShortcutsCard(c ui.C) {
	theme := c.Theme()

	ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
					ui.Text(c, m.T("全局快捷键", "Global Shortcuts")).FontSize(14).Bold()
					ui.Wrap(c, m.T("格式如 Ctrl+Alt+P（需包含修饰键，留空不注册）；与其他应用冲突时会显示提示。", "Format like Ctrl+Alt+P (modifier required, empty disables); registration conflicts are flagged below.")).FontSize(11).Muted().FillWidth()
				})
				if ui.Button(c, m.T("填入推荐", "Defaults")).Outline().XSmall().Shrink(0).Clicked() {
					rec := state.RecommendedShortcuts()
					m.ShortcutSysProxy = rec.ToggleSysProxy
					m.ShortcutCycleMode = rec.CycleMode
					m.ShortcutToggleWin = rec.ToggleWindow
				}
				if ui.Button(c, m.T("保存快捷键", "Save Shortcuts")).Small().Shrink(0).Clicked() {
					if m.App.SaveGlobalShortcuts(config.ShortcutSettings{
						ToggleSysProxy: m.ShortcutSysProxy,
						CycleMode:      m.ShortcutCycleMode,
						ToggleWindow:   m.ShortcutToggleWin,
					}) {
						saved := m.App.Store.Config().Shortcuts
						m.ShortcutSysProxy = saved.ToggleSysProxy
						m.ShortcutCycleMode = saved.CycleMode
						m.ShortcutToggleWin = saved.ToggleWindow
					}
				}
			})

			m.shortcutSettingRow(c,
				state.ShortcutActionToggleSysProxy,
				m.T("开关系统代理", "Toggle System Proxy"),
				&m.ShortcutSysProxy,
				"Ctrl+Alt+P",
			)
			m.shortcutSettingRow(c,
				state.ShortcutActionCycleMode,
				m.T("切换出站模式", "Cycle Outbound Mode"),
				&m.ShortcutCycleMode,
				"Ctrl+Alt+M",
			)
			m.shortcutSettingRow(c,
				state.ShortcutActionToggleWindow,
				m.T("唤起 / 隐藏窗口", "Show / Hide Window"),
				&m.ShortcutToggleWin,
				"Ctrl+Alt+S",
			)
		})
}

func (m *Model) shortcutSettingRow(c ui.C, action, label string, field *string, placeholder string) {
	theme := c.Theme()
	st := m.App.ShortcutStatuses[action]

	ui.Column(c.Key("shortcut-" + action)).FillWidth().Gap(4).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(13).Width(136).Shrink(0)
			ui.TextField(c, field, label, placeholder).Width(170)
			switch {
			case st.Conflict:
				ui.Text(c, m.T("注册冲突", "Conflict")).FontSize(10).Bold().Color(theme.Danger).
					PadSides(2, 6, 2, 6).Radius(4).Background(theme.Danger.WithAlpha(0.14)).Shrink(0)
			case st.Registered:
				ui.Text(c, fmt.Sprintf("%s %s", m.T("已注册", "Active"), st.Spec)).FontSize(10).Bold().Color(theme.Success).
					PadSides(2, 6, 2, 6).Radius(4).Background(theme.Success.WithAlpha(0.14)).Shrink(0)
			case st.Error != "":
				ui.Text(c, m.T("未生效", "Inactive")).FontSize(10).Bold().Color(theme.Danger).
					PadSides(2, 6, 2, 6).Radius(4).Background(theme.Danger.WithAlpha(0.14)).Shrink(0)
			}
			ui.Spacer(c)
		})
		if st.Error != "" {
			ui.Wrap(c, st.Error).FontSize(11).Color(theme.Danger).FillWidth()
		}
	})
}
