package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

func (m *Model) pageProfiles() {
	theme := ui.PageTheme()
	subtitle := fmt.Sprintf(m.T("共 %d 个订阅 · 数据目录：%s", "%d profiles · Data dir: %s"), len(m.App.Cfg.Profiles), m.App.Store.DataDir())

	pageHeader(m.T("订阅管理", "Profiles"), subtitle, func() {
		if ui.Button(m.T("导入文件", "Import File")).Icon(IconUpload).Outline().Small().Clicked() {
			// Native file dialogs pump messages; finish the click pass first.
			ui.After(m.openImportYAMLDialog)
		}
		if ui.Button(m.T("新建空白", "New Blank")).Icon(IconPlus).Outline().Small().Clicked() {
			meta, err := m.App.CreateLocalProfile(fmt.Sprintf(m.T("空白订阅 %d", "Blank Profile %d"), len(m.App.Cfg.Profiles)+1))
			if err != nil {
				m.Toaster.Show(m.T("创建失败", "Create failed"), err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show(m.T("已创建订阅", "Profile Created"), meta.Name, ui.ToastSuccess)
			}
		}
		if ui.Button(m.T("重载内核", "Reload Core")).Primary().Icon(IconRefresh).Small().Clicked() {
			m.App.ReloadActiveProfileAsync()
		}
	})

	ui.Column().Grow(1).FillWidth().Pad(16).Gap(14).Children(func() {
		// Sparkle-style quick URL subscription import bar
		ui.Row().FillWidth().Pad(12).Gap(8).Radius(12).Items(ui.Center).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				urlField := ui.TextField(&m.SubURL, m.T("订阅链接", "Subscription URL"), "https://example.com/subscribe?token=...").Grow(2)
				ui.TextField(&m.SubName, m.T("订阅名称", "Subscription name"), m.T("可选名称", "Optional name")).Grow(1)
				busy := m.App.IsProfileBusy("__import__")
				if busy {
					ui.Spinner()
				}
				importClicked := ui.Button(m.T("导入", "Import")).Primary().Icon(IconPlus).Disabled(busy || strings.TrimSpace(m.SubURL) == "").Clicked()
				if importClicked || (urlField.Submitted() && strings.TrimSpace(m.SubURL) != "") {
					u := strings.TrimSpace(m.SubURL)
					n := strings.TrimSpace(m.SubName)
					m.SubURL = ""
					m.SubName = ""
					m.App.DownloadProfileAsync(u, n, "")
				}
			})

		ui.Text(m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().FillWidth()

		if len(m.App.Cfg.Profiles) == 0 {
			ui.Column().Grow(1).FillWidth().Center().Gap(10).Pad(32).Children(func() {
				ui.Row().Size(52, 52).Radius(14).Background(theme.Muted).Center().Children(func() {
					ui.Icon(IconProfiles).Size(26, 26).Color(theme.Primary)
				})
				ui.Text(m.T("暂无订阅配置", "No profiles yet")).FontSize(16).Bold()
				ui.Paragraph(m.T("可在上方粘贴 Mihomo/Clash 订阅链接、拖入本地 .yaml 配置文件，或点击「新建空白」。", "Paste a Mihomo/Clash subscription URL above, drop a local .yaml file here, or click New Blank."), 3).
					Muted().TextCenter().MaxWidth(440)
			})
			return
		}

		ui.Scroll().Grow(1).FillWidth().Gap(10).Scrollbars().Children(func() {
			ui.Grid(290).FillWidth().Gap(10).Children(func() {
				for _, p := range m.App.Cfg.Profiles {
					m.profileCard(p)
				}
			})
		})
	})
}

func (m *Model) openImportYAMLDialog() {
	if m.fileDialogOpen {
		return
	}
	m.fileDialogOpen = true
	err := app.OpenFilesAsync(app.OpenFileOptions{
		Title:         m.T("导入本地 Mihomo YAML 配置", "Import Local Mihomo YAML Configuration"),
		AllowMultiple: true,
		Filters: []app.FileFilter{
			{Name: m.T("YAML 配置文件", "YAML files"), Pattern: "*.yaml;*.yml"},
		},
	}, func(files []app.FileRef, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast(m.T("导入失败", "Import failed"), err.Error(), ui.ToastError)
			return
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			file := f
			_ = file.ReadAll(func(data []byte, readErr error) {
				if readErr != nil {
					m.App.PushToast(m.T("导入失败", "Import failed"), readErr.Error(), ui.ToastError)
					return
				}
				name := strings.TrimSuffix(filepath.Base(file.Name()), filepath.Ext(file.Name()))
				m.postImport(func() {
					meta, importErr := m.App.ImportLocalProfile(name, data)
					if importErr != nil {
						m.Toaster.Show(m.T("导入失败", "Import failed"), importErr.Error(), ui.ToastError)
						return
					}
					m.Toaster.Show(m.T("已导入订阅", "Profile Imported"), meta.Name, ui.ToastSuccess)
				})
			})
		}
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show(m.T("导入不可用", "Import unavailable"), err.Error(), ui.ToastWarning)
	}
}

func (m *Model) exportProfileYAML(p config.ProfileMeta) {
	if m.fileDialogOpen {
		return
	}
	raw, err := m.App.Store.ReadProfileYAML(p.ID)
	if err != nil {
		m.Toaster.Show(m.T("导出失败", "Export failed"), err.Error(), ui.ToastError)
		return
	}
	suggested := sanitizeFilename(p.Name) + ".yaml"
	m.fileDialogOpen = true
	err = app.SaveFileAsync(app.SaveFileOptions{
		Title:            m.T("导出配置 YAML", "Export Profile YAML"),
		SuggestedName:    suggested,
		DefaultExtension: "yaml",
		Filters: []app.FileFilter{
			{Name: m.T("YAML 配置文件", "YAML files"), Pattern: "*.yaml;*.yml"},
		},
	}, func(sink *app.FileSink, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast(m.T("导出失败", "Export failed"), err.Error(), ui.ToastError)
			return
		}
		if sink == nil {
			return
		}
		_ = sink.Write([]byte(raw), func(writeErr error) {
			if writeErr != nil {
				m.App.PushToast(m.T("导出失败", "Export failed"), writeErr.Error(), ui.ToastError)
				_ = sink.Close(nil)
				return
			}
			_ = sink.Close(func(closeErr error) {
				if closeErr != nil {
					m.App.PushToast(m.T("导出失败", "Export failed"), closeErr.Error(), ui.ToastError)
					return
				}
				m.App.PushToast(m.T("已导出订阅", "Profile exported"), sink.Name(), ui.ToastSuccess)
			})
		})
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show(m.T("导出不可用", "Export unavailable"), err.Error(), ui.ToastWarning)
	}
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "profile"
	}
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", `"`, "-", "<", "-", ">", "-", "|", "-")
	return replacer.Replace(name)
}

func (m *Model) profileTypeLabel(kind string) string {
	switch kind {
	case "remote":
		return m.T("远程", "Remote")
	case "local":
		return m.T("本地", "Local")
	default:
		return kind
	}
}

func (m *Model) profileApplyStatus() string {
	applied := m.App.ProfileApply
	status := m.T("未应用托管配置", "No managed configuration applied")
	if applied.Applied {
		status = m.T("已应用：", "Applied: ") + applied.Name
		if applied.ID != "" && applied.ID == m.App.Cfg.ActiveProfile {
			for _, p := range m.App.Cfg.Profiles {
				if p.ID == applied.ID && !p.UpdatedAt.Equal(applied.UpdatedAt) {
					status += m.T("（旧版本）", " (outdated)")
					break
				}
			}
		}
	} else if m.App.CoreStatus.State == mihomo.StateExternal {
		status += m.T(" · 外部内核", " · external core")
	} else if m.App.CoreStatus.State != mihomo.StateRunning {
		status += m.T(" · 内核未运行", " · core not running")
	}
	if applied.Pending {
		status += m.T(" · 正在应用选中配置", " · applying the selected configuration")
	}
	if applied.LastError != "" {
		status += m.T(" · 应用失败", " · apply failed")
	}
	return status
}

func (m *Model) profileCard(p config.ProfileMeta) {
	theme := ui.PageTheme()
	active := m.App.Cfg.ActiveProfile == p.ID
	busy := m.App.IsProfileBusy(p.ID)
	bg := theme.Card
	borderCol := theme.Border
	if active {
		bg = theme.Primary.Mix(theme.Card, 0.88)
		borderCol = theme.Primary
	}
	frac, usageText := m.formatUsageFraction(p)

	ui.Key("prof-hit-" + p.ID)
	hitID := ui.ID()
	ui.Key("prof-" + p.ID)
	card := ui.Column().Pad(14).Gap(10).Radius(12).
		Background(bg).Border(1, borderCol).
		Hit(hitID, m.T("订阅 ", "Profile ")+p.Name).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(p.Name).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				if active {
					ui.Text(m.T("当前使用", "In use")).FontSize(10).Bold().Color(theme.PrimaryForeground).
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Primary)
				} else {
					ui.Text(m.profileTypeLabel(p.Type)).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				}
			})

			ui.Column().FillWidth().Gap(4).Children(func() {
				ui.Row().FillWidth().Items(ui.Center).Children(func() {
					ui.Text(usageText).FontSize(11).Muted()
					ui.Spacer()
					ui.Text(state.FormatExpire(p.Expire, m.Lang())).FontSize(11).Muted()
				})
				if p.Total > 0 {
					ui.Progress(frac).FillWidth().Height(6)
				}
				metaLine := m.T("更新于 ", "Updated ") + state.FormatRelativeTime(p.UpdatedAt, m.Lang())
				if p.Type == "remote" && p.UpdateMinutes > 0 {
					metaLine += m.T(" · 自动更新 ", " · auto-update ") + m.formatUpdateInterval(p.UpdateMinutes)
				}
				if len(p.Overrides) > 0 {
					metaLine += fmt.Sprintf(m.T(" · %d 个覆写", " · %d overrides"), len(p.Overrides))
				}
				ui.Text(metaLine).FontSize(11).Muted().Ellipsis()
			})

			ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
				// Keep the profile name in the button's accessible label, not its visible caption.
				compact := func(button ui.Box, caption string) ui.Box {
					return button.XSmall().Children(func() {
						ui.Text(caption).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				}
				if !active {
					if compact(ui.Button(m.T("启用 ", "Enable ")+p.Name).Primary(), m.T("启用", "Enable")).Clicked() {
						id := p.ID
						ui.After(func() { m.App.ActivateProfile(id) })
					}
				}
				if p.Type == "remote" && p.URL != "" {
					if compact(ui.Button(m.T("更新 ", "Update ")+p.Name).Outline(), m.T("更新", "Update")).
						Disabled(busy).
						Clicked() {
						urlStr, name, id := p.URL, p.Name, p.ID
						ui.After(func() { m.App.DownloadProfileAsync(urlStr, name, id) })
					}
				}
				if compact(ui.Button(m.T("编辑 ", "Edit ")+p.Name).Outline(), m.T("编辑", "Edit")).Clicked() {
					id, name := p.ID, p.Name
					ui.After(func() {
						raw, err := m.App.Store.ReadProfileYAML(id)
						if err != nil {
							m.Toaster.Show(m.T("读取失败", "Read failed"), err.Error(), ui.ToastError)
							return
						}
						m.openProfileEditor(id, name, raw)
					})
				}
				ui.Spacer()
				if ui.Button(m.T("删除 ", "Delete ") + p.Name).DangerOutline().XSmall().Icon(IconTrash).IconOnly().Clicked() {
					id, name := p.ID, p.Name
					ui.After(func() {
						if err := m.App.DeleteProfile(id); err != nil {
							m.Toaster.Show(m.T("删除失败", "Delete failed"), err.Error(), ui.ToastError)
							return
						}
						m.Toaster.Show(m.T("已删除订阅", "Profile Deleted"), name, ui.ToastInfo)
					})
				}
			})
		})

	prof := p
	ui.ContextMenu(card, func(items *ui.MenuItems) {
		if !active {
			if items.Item(m.T("启用", "Enable")).Clicked() {
				ui.After(func() { m.App.ActivateProfile(prof.ID) })
			}
		}
		if prof.Type == "remote" && prof.URL != "" {
			if items.Item(m.T("立即更新", "Update Now")).Clicked() {
				ui.After(func() { m.App.DownloadProfileAsync(prof.URL, prof.Name, prof.ID) })
			}
			if items.Item(m.T("复制订阅链接", "Copy Subscription URL")).Clicked() {
				ui.After(func() {
					if err := app.SetClipboardText(prof.URL); err != nil {
						m.Toaster.Show(m.T("复制失败", "Copy failed"), err.Error(), ui.ToastError)
					} else {
						m.Toaster.Show(m.T("已复制", "Copied"), m.T("订阅链接已复制到剪贴板", "Subscription URL copied to the clipboard"), ui.ToastSuccess)
					}
				})
			}
			if prof.HomeURL != "" {
				if items.Item(m.T("打开主页", "Open Home Page")).Clicked() {
					ui.After(func() {
						if err := app.OpenURL(prof.HomeURL); err != nil {
							m.Toaster.Show(m.T("打开链接失败", "Failed to open link"), err.Error(), ui.ToastError)
						}
					})
				}
			}
			if items.Item(m.T("自动更新设置...", "Auto-Update Settings...")).Clicked() {
				ui.After(func() {
					m.ScheduleProfileID = prof.ID
					m.ScheduleName = prof.Name
					m.ScheduleMinutesStr = strconv.Itoa(prof.UpdateMinutes)
					m.ScheduleModalOpen = true
				})
			}
			items.Separator()
		}
		if items.Item(m.T("覆写绑定...", "Override Bindings...")).Clicked() {
			ui.After(func() {
				m.ProfileOverridesID = prof.ID
				m.ProfileOverridesName = prof.Name
				m.ProfileOverridesModalOpen = true
			})
		}
		if items.Item(m.T("编辑文件", "Edit File")).Clicked() {
			ui.After(func() {
				raw, err := m.App.Store.ReadProfileYAML(prof.ID)
				if err != nil {
					m.Toaster.Show(m.T("读取失败", "Read failed"), err.Error(), ui.ToastError)
					return
				}
				m.openProfileEditor(prof.ID, prof.Name, raw)
			})
		}
		if items.Item(m.T("导出 / 另存为...", "Export / Save As...")).Clicked() {
			ui.After(func() { m.exportProfileYAML(prof) })
		}
		items.Separator()
		if items.Item(m.T("删除", "Delete")).Clicked() {
			ui.After(func() {
				if err := m.App.DeleteProfile(prof.ID); err != nil {
					m.Toaster.Show(m.T("删除失败", "Delete failed"), err.Error(), ui.ToastError)
					return
				}
				m.Toaster.Show(m.T("已删除订阅", "Profile Deleted"), prof.Name, ui.ToastInfo)
			})
		}
	})
}

func (m *Model) formatUpdateInterval(minutes int) string {
	if minutes <= 0 {
		return m.T("关闭", "Off")
	}
	if minutes%1440 == 0 {
		return fmt.Sprintf(m.T("%d 天", "%d days"), minutes/1440)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf(m.T("%d 小时", "%d hours"), minutes/60)
	}
	return fmt.Sprintf(m.T("%d 分钟", "%d minutes"), minutes)
}

func (m *Model) profileEditModal() {
	if !m.EditModalOpen {
		return
	}
	m.syncProfileEditorSnapshots()
	title := m.T("编辑配置 YAML", "Edit Profile YAML")
	desc := m.T("支持行号、YAML 语法高亮以及查找替换（Ctrl+F / Ctrl+H），保存前会自动校验格式。", "Line numbers, YAML syntax highlighting and find/replace (Ctrl+F / Ctrl+H); the format is validated before saving.")
	if m.EditTargetKind == "override" {
		title = m.T("编辑覆写 YAML", "Edit Override YAML")
		desc = m.T("支持行号、语法高亮与查找替换，兼容 ! / + / <> / null 覆写规则，保存前自动校验。", "Line numbers, syntax highlighting and find/replace, with the ! / + / <> / null override rules; validated before saving.")
	}
	ui.Modal(&m.EditModalOpen, title, ui.ModalSpec{
		Description: desc,
		Width:       780,
	}, func() {
		ui.Column().FillWidth().Gap(8).Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if m.EditProfileName != "" {
					ui.Text(m.EditProfileName).FontSize(13).Bold().Ellipsis().Grow(1)
				} else {
					ui.Spacer()
				}
				lines := strings.Count(m.EditYAML, "\n") + 1
				ui.Text(fmt.Sprintf(m.T("%d 行", "%d lines"), lines)).FontSize(11).Muted().Mono()
				if ui.Button(m.T("查找", "Find")).Icon(IconSearch).Outline().XSmall().Clicked() {
					m.openFindBar(false)
				}
				if ui.Button(m.T("替换", "Replace")).Outline().XSmall().Clicked() {
					m.openFindBar(true)
				}
			})
			if m.EditFindOpen {
				codeeditor.FindBarView(m.T("查找与替换", "Find and Replace"), &m.EditFind).FillWidth()
			}
			m.paintEditCodeControl().FillWidth().Height(400)
		})
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(1)
			if ui.Button(m.T("取消", "Cancel")).Outline().Clicked() {
				m.EditModalOpen = false
			}
			if ui.Button(m.T("保存 YAML", "Save YAML")).Primary().Clicked() {
				content := m.EditDoc.String()
				m.EditYAML = content
				var err error
				if m.EditTargetKind == "override" {
					err = m.App.SaveOverrideYAML(m.EditProfileID, content)
				} else {
					err = m.App.SaveProfileYAML(m.EditProfileID, content)
				}
				if err != nil {
					ui.After(func() { m.Toaster.Show(m.T("保存失败", "Save failed"), err.Error(), ui.ToastError) })
					return
				}
				m.EditModalOpen = false
				m.Toaster.Show(m.T("已保存", "Saved"), m.EditProfileName, ui.ToastSuccess)
			}
		})
	})
}

func (m *Model) profileScheduleModal() {
	if !m.ScheduleModalOpen {
		return
	}
	ui.Modal(&m.ScheduleModalOpen, m.T("订阅自动更新设置", "Profile Auto-Update"), ui.ModalSpec{
		Description: m.T("设置更新间隔（分钟），填 0 表示关闭后台自动更新。", "Set the update interval in minutes; 0 turns background auto-update off."),
		Width:       460,
	}, func() {
		ui.Column().FillWidth().Gap(10).Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(m.T("订阅名称", "Profile name")).FontSize(13).Width(125)
				ui.TextField(&m.ScheduleName, m.T("订阅名称", "Profile name"), m.T("我的订阅", "My profile")).Grow(1)
			})
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(m.T("更新间隔（分钟）", "Update interval (minutes)")).FontSize(13).Width(125)
				ui.TextField(&m.ScheduleMinutesStr, m.T("更新间隔（分钟）", "Update interval (minutes)"), "0").Width(120)
				ui.Spacer()
			})
			ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
				for _, preset := range []struct {
					label string
					mins  string
				}{
					{m.T("关闭", "Off"), "0"},
					{m.T("1 小时", "1 hour"), "60"},
					{m.T("6 小时", "6 hours"), "360"},
					{m.T("12 小时", "12 hours"), "720"},
					{m.T("24 小时", "24 hours"), "1440"},
				} {
					if ui.Button(preset.label).Outline().XSmall().Clicked() {
						m.ScheduleMinutesStr = preset.mins
					}
				}
			})
		})
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(1)
			if ui.Button(m.T("取消", "Cancel")).Outline().Clicked() {
				m.ScheduleModalOpen = false
			}
			if ui.Button(m.T("保存设置", "Save")).Primary().Clicked() {
				mins, err := strconv.Atoi(strings.TrimSpace(m.ScheduleMinutesStr))
				if err != nil || mins < 0 {
					ui.After(func() {
						m.Toaster.Show(m.T("无效的更新间隔", "Invalid update interval"), m.T("请输入非负整数（分钟）。", "Enter a non-negative whole number of minutes."), ui.ToastError)
					})
					return
				}
				if err := m.App.UpdateProfileSchedule(m.ScheduleProfileID, m.ScheduleName, mins); err != nil {
					ui.After(func() {
						m.Toaster.Show(m.T("保存定时更新失败", "Failed to save the auto-update schedule"), err.Error(), ui.ToastError)
					})
					return
				}
				m.ScheduleModalOpen = false
				m.Toaster.Show(m.T("定时更新已保存", "Auto-update saved"), m.formatUpdateInterval(mins), ui.ToastSuccess)
			}
		})
	})
}
