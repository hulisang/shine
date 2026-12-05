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

func (m *Model) pageProfiles(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf(m.T("共 %d 个订阅 · 数据目录：%s", "%d profiles · Data dir: %s"), len(m.App.Cfg.Profiles), m.App.Store.DataDir())

	pageHeader(c, m.T("订阅管理", "Profiles"), subtitle, func() {
		if ui.Button(c, m.T("导入文件", "Import File")).Icon(IconUpload).Outline().Small().Clicked() {
			// Native file dialogs pump messages; finish the click pass first.
			c.After(m.openImportYAMLDialog)
		}
		if ui.Button(c, m.T("新建空白", "New Blank")).Icon(IconPlus).Outline().Small().Clicked() {
			meta, err := m.App.CreateLocalProfile(fmt.Sprintf(m.T("空白订阅 %d", "Blank Profile %d"), len(m.App.Cfg.Profiles)+1))
			if err != nil {
				m.Toaster.Show(m.T("创建失败", "Create failed"), err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show(m.T("已创建订阅", "Profile Created"), meta.Name, ui.ToastSuccess)
			}
		}
		if ui.Button(c, m.T("重载内核", "Reload Core")).Icon(IconRefresh).Small().Clicked() {
			m.App.ReloadActiveProfileAsync()
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(14).Children(func() {
		// Sparkle-style quick URL subscription import bar
		ui.Row(c).FillWidth().Pad(12).Gap(8).Radius(12).Items(ui.Center).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				urlField := ui.TextField(c, &m.SubURL, "订阅链接", "https://example.com/subscribe?token=...").Grow(2)
				ui.TextField(c, &m.SubName, "订阅名称", "可选名称").Grow(1)
				busy := m.App.IsProfileBusy("__import__")
				if busy {
					ui.Spinner(c)
				}
				importClicked := ui.Button(c, "导入").Icon(IconPlus).Disabled(busy || strings.TrimSpace(m.SubURL) == "").Clicked()
				if importClicked || (urlField.Submitted() && strings.TrimSpace(m.SubURL) != "") {
					u := strings.TrimSpace(m.SubURL)
					n := strings.TrimSpace(m.SubName)
					m.SubURL = ""
					m.SubName = ""
					m.App.DownloadProfileAsync(u, n, "")
				}
			})

		ui.Text(c, m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().FillWidth()

		if len(m.App.Cfg.Profiles) == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(10).Pad(32).Children(func() {
				ui.Row(c).Size(52, 52).Radius(14).Background(theme.Muted).Center().Children(func() {
					ui.Icon(c, IconProfiles).Size(26, 26).Color(theme.Primary)
				})
				ui.Text(c, "暂无订阅配置").FontSize(16).Bold()
				ui.Paragraph(c, "可在上方粘贴 Mihomo/Clash 订阅链接、拖入本地 .yaml 配置文件，或点击「新建空白」。", 3).
					Muted().TextCenter().MaxWidth(440)
			})
			return
		}

		ui.Scroll(c).Grow(1).FillWidth().Gap(10).Scrollbars().Children(func() {
			ui.Grid(c, 290).FillWidth().Gap(10).Children(func() {
				for _, p := range m.App.Cfg.Profiles {
					m.profileCard(c, p)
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
		Title:         "导入本地 Mihomo YAML 配置",
		AllowMultiple: true,
		Filters: []app.FileFilter{
			{Name: "YAML 配置文件", Pattern: "*.yaml;*.yml"},
		},
	}, func(files []app.FileRef, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast("导入失败", err.Error(), ui.ToastError)
			return
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			file := f
			_ = file.ReadAll(func(data []byte, readErr error) {
				if readErr != nil {
					m.App.PushToast("导入失败", readErr.Error(), ui.ToastError)
					return
				}
				name := strings.TrimSuffix(filepath.Base(file.Name()), filepath.Ext(file.Name()))
				m.App.Inv.Post(func() {
					meta, importErr := m.App.ImportLocalProfile(name, data)
					if importErr != nil {
						m.Toaster.Show("导入失败", importErr.Error(), ui.ToastError)
						return
					}
					m.Toaster.Show("已导入订阅", meta.Name, ui.ToastSuccess)
				})
			})
		}
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show("导入不可用", err.Error(), ui.ToastWarning)
	}
}

func (m *Model) exportProfileYAML(p config.ProfileMeta) {
	if m.fileDialogOpen {
		return
	}
	raw, err := m.App.Store.ReadProfileYAML(p.ID)
	if err != nil {
		m.Toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	suggested := sanitizeFilename(p.Name) + ".yaml"
	m.fileDialogOpen = true
	err = app.SaveFileAsync(app.SaveFileOptions{
		Title:            "导出配置 YAML",
		SuggestedName:    suggested,
		DefaultExtension: "yaml",
		Filters: []app.FileFilter{
			{Name: "YAML 配置文件", Pattern: "*.yaml;*.yml"},
		},
	}, func(sink *app.FileSink, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast("导出失败", err.Error(), ui.ToastError)
			return
		}
		if sink == nil {
			return
		}
		_ = sink.Write([]byte(raw), func(writeErr error) {
			if writeErr != nil {
				m.App.PushToast("导出失败", writeErr.Error(), ui.ToastError)
				_ = sink.Close(nil)
				return
			}
			_ = sink.Close(func(closeErr error) {
				if closeErr != nil {
					m.App.PushToast("导出失败", closeErr.Error(), ui.ToastError)
					return
				}
				m.App.PushToast("已导出订阅", sink.Name(), ui.ToastSuccess)
			})
		})
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show("导出不可用", err.Error(), ui.ToastWarning)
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

func profileTypeLabel(kind string) string {
	switch kind {
	case "remote":
		return "远程"
	case "local":
		return "本地"
	default:
		return kind
	}
}

func (m *Model) profileApplyStatus() string {
	applied := m.App.ProfileApply
	status := "未应用托管配置"
	if applied.Applied {
		status = "已应用：" + applied.Name
		if applied.ID != "" && applied.ID == m.App.Cfg.ActiveProfile {
			for _, p := range m.App.Cfg.Profiles {
				if p.ID == applied.ID && !p.UpdatedAt.Equal(applied.UpdatedAt) {
					status += "（旧版本）"
					break
				}
			}
		}
	} else if m.App.CoreStatus.State == mihomo.StateExternal {
		status += " · 外部内核"
	} else if m.App.CoreStatus.State != mihomo.StateRunning {
		status += " · 内核未运行"
	}
	if applied.Pending {
		status += " · 正在应用选中配置"
	}
	if applied.LastError != "" {
		status += " · 应用失败"
	}
	return status
}

func (m *Model) profileCard(c ui.C, p config.ProfileMeta) {
	theme := c.Theme()
	active := m.App.Cfg.ActiveProfile == p.ID
	busy := m.App.IsProfileBusy(p.ID)
	bg := theme.Card
	borderCol := theme.Border
	if active {
		bg = theme.Primary.Mix(theme.Card, 0.88)
		borderCol = theme.Primary
	}
	frac, usageText := formatUsageFraction(p)

	card := ui.Column(c.Key("prof-"+p.ID)).Pad(14).Gap(10).Radius(12).
		Background(bg).Border(1, borderCol).
		Hit(ui.ID(c.Key("prof-hit-"+p.ID)), "订阅 "+p.Name).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, p.Name).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				if active {
					ui.Text(c, "当前使用").FontSize(10).Bold().Color(theme.PrimaryForeground).
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Primary)
				} else {
					ui.Text(c, profileTypeLabel(p.Type)).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				}
			})

			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Text(c, usageText).FontSize(11).Muted()
					ui.Spacer(c)
					ui.Text(c, state.FormatExpire(p.Expire)).FontSize(11).Muted()
				})
				if p.Total > 0 {
					ui.Progress(c, frac).FillWidth().Height(6)
				}
				metaLine := "更新于 " + state.FormatRelativeTime(p.UpdatedAt)
				if p.Type == "remote" && p.UpdateMinutes > 0 {
					metaLine += " · 自动更新 " + formatUpdateInterval(p.UpdateMinutes)
				}
				if len(p.Overrides) > 0 {
					metaLine += fmt.Sprintf(" · %d 个覆写", len(p.Overrides))
				}
				ui.Text(c, metaLine).FontSize(11).Muted().Ellipsis()
			})

			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				// Keep the profile name in the button's accessible label, not its visible caption.
				compact := func(button ui.Box, caption string) ui.Box {
					return button.XSmall().Children(func() {
						ui.Text(c, caption).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				}
				if !active {
					if compact(ui.Button(c, "启用 "+p.Name), "启用").Clicked() {
						id := p.ID
						c.After(func() { m.App.ActivateProfile(id) })
					}
				}
				if p.Type == "remote" && p.URL != "" {
					if compact(ui.Button(c, "更新 "+p.Name).Outline(), "更新").
						Disabled(busy).
						Clicked() {
						urlStr, name, id := p.URL, p.Name, p.ID
						c.After(func() { m.App.DownloadProfileAsync(urlStr, name, id) })
					}
				}
				if compact(ui.Button(c, "编辑 "+p.Name).Outline(), "编辑").Clicked() {
					id, name := p.ID, p.Name
					c.After(func() {
						raw, err := m.App.Store.ReadProfileYAML(id)
						if err != nil {
							m.Toaster.Show("读取失败", err.Error(), ui.ToastError)
							return
						}
						m.openProfileEditor(id, name, raw)
					})
				}
				ui.Spacer(c)
				if ui.Button(c, "删除 "+p.Name).DestructiveOutline().XSmall().Icon(IconTrash).IconOnly().Clicked() {
					id, name := p.ID, p.Name
					c.After(func() {
						if err := m.App.DeleteProfile(id); err != nil {
							m.Toaster.Show("删除失败", err.Error(), ui.ToastError)
							return
						}
						m.Toaster.Show("已删除订阅", name, ui.ToastInfo)
					})
				}
			})
		})

	prof := p
	ui.ContextMenu(c, card, func(items *ui.MenuItems) {
		if !active {
			if items.Item("启用").Clicked() {
				c.After(func() { m.App.ActivateProfile(prof.ID) })
			}
		}
		if prof.Type == "remote" && prof.URL != "" {
			if items.Item("立即更新").Clicked() {
				c.After(func() { m.App.DownloadProfileAsync(prof.URL, prof.Name, prof.ID) })
			}
			if items.Item("复制订阅链接").Clicked() {
				c.After(func() {
					if err := app.SetClipboardText(prof.URL); err != nil {
						m.Toaster.Show("复制失败", err.Error(), ui.ToastError)
					} else {
						m.Toaster.Show("已复制", "订阅链接已复制到剪贴板", ui.ToastSuccess)
					}
				})
			}
			if prof.HomeURL != "" {
				if items.Item("打开主页").Clicked() {
					c.After(func() {
						if err := app.OpenURL(prof.HomeURL); err != nil {
							m.Toaster.Show("打开链接失败", err.Error(), ui.ToastError)
						}
					})
				}
			}
			if items.Item("自动更新设置...").Clicked() {
				c.After(func() {
					m.ScheduleProfileID = prof.ID
					m.ScheduleName = prof.Name
					m.ScheduleMinutesStr = strconv.Itoa(prof.UpdateMinutes)
					m.ScheduleModalOpen = true
				})
			}
			items.Separator()
		}
		if items.Item("覆写绑定...").Clicked() {
			c.After(func() {
				m.ProfileOverridesID = prof.ID
				m.ProfileOverridesName = prof.Name
				m.ProfileOverridesModalOpen = true
			})
		}
		if items.Item("编辑文件").Clicked() {
			c.After(func() {
				raw, err := m.App.Store.ReadProfileYAML(prof.ID)
				if err != nil {
					m.Toaster.Show("读取失败", err.Error(), ui.ToastError)
					return
				}
				m.openProfileEditor(prof.ID, prof.Name, raw)
			})
		}
		if items.Item("导出 / 另存为...").Clicked() {
			c.After(func() { m.exportProfileYAML(prof) })
		}
		items.Separator()
		if items.Item("删除").Clicked() {
			c.After(func() {
				if err := m.App.DeleteProfile(prof.ID); err != nil {
					m.Toaster.Show("删除失败", err.Error(), ui.ToastError)
					return
				}
				m.Toaster.Show("已删除订阅", prof.Name, ui.ToastInfo)
			})
		}
	})
}

func formatUpdateInterval(minutes int) string {
	if minutes <= 0 {
		return "关闭"
	}
	if minutes%1440 == 0 {
		return fmt.Sprintf("%d 天", minutes/1440)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d 小时", minutes/60)
	}
	return fmt.Sprintf("%d 分钟", minutes)
}

func (m *Model) profileEditModal(c ui.C) {
	if !m.EditModalOpen {
		return
	}
	m.syncProfileEditorSnapshots()
	title := "编辑配置 YAML"
	desc := "支持行号、YAML 语法高亮以及查找替换（Ctrl+F / Ctrl+H），保存前会自动校验格式。"
	if m.EditTargetKind == "override" {
		title = "编辑覆写 YAML"
		desc = "支持行号、语法高亮与查找替换，兼容 ! / + / <> / null 覆写规则，保存前自动校验。"
	}
	ui.Modal(c, &m.EditModalOpen, title, ui.ModalSpec{
		Description: desc,
		Width:       780,
	}, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if m.EditProfileName != "" {
					ui.Text(c, m.EditProfileName).FontSize(13).Bold().Ellipsis().Grow(1)
				} else {
					ui.Spacer(c)
				}
				lines := strings.Count(m.EditYAML, "\n") + 1
				ui.Text(c, fmt.Sprintf("%d 行", lines)).FontSize(11).Muted().Mono()
				if ui.Button(c, "查找").Icon(IconSearch).Outline().XSmall().Clicked() {
					m.openFindBar(false)
				}
				if ui.Button(c, "替换").Outline().XSmall().Clicked() {
					m.openFindBar(true)
				}
			})
			if m.EditFindOpen {
				codeeditor.FindBarView(c, "查找与替换", &m.EditFind).FillWidth()
			}
			m.paintEditCodeControl(c).FillWidth().Height(400)
		})
	}, func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(c, 1)
			if ui.Button(c, "取消").Outline().Clicked() {
				m.EditModalOpen = false
			}
			if ui.Button(c, "保存 YAML").Clicked() {
				content := m.EditDoc.String()
				m.EditYAML = content
				var err error
				if m.EditTargetKind == "override" {
					err = m.App.SaveOverrideYAML(m.EditProfileID, content)
				} else {
					err = m.App.SaveProfileYAML(m.EditProfileID, content)
				}
				if err != nil {
					c.After(func() { m.Toaster.Show("保存失败", err.Error(), ui.ToastError) })
					return
				}
				m.EditModalOpen = false
				m.Toaster.Show("已保存", m.EditProfileName, ui.ToastSuccess)
			}
		})
	})
}

func (m *Model) profileScheduleModal(c ui.C) {
	if !m.ScheduleModalOpen {
		return
	}
	ui.Modal(c, &m.ScheduleModalOpen, "订阅自动更新设置", ui.ModalSpec{
		Description: "设置更新间隔（分钟），填 0 表示关闭后台自动更新。",
		Width:       460,
	}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "订阅名称").FontSize(13).Width(125)
				ui.TextField(c, &m.ScheduleName, "订阅名称", "我的订阅").Grow(1)
			})
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "更新间隔（分钟）").FontSize(13).Width(125)
				ui.TextField(c, &m.ScheduleMinutesStr, "更新间隔（分钟）", "0").Width(120)
				ui.Spacer(c)
			})
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				for _, preset := range []struct {
					label string
					mins  string
				}{
					{"关闭", "0"},
					{"1 小时", "60"},
					{"6 小时", "360"},
					{"12 小时", "720"},
					{"24 小时", "1440"},
				} {
					if ui.Button(c, preset.label).Outline().XSmall().Clicked() {
						m.ScheduleMinutesStr = preset.mins
					}
				}
			})
		})
	}, func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(c, 1)
			if ui.Button(c, "取消").Outline().Clicked() {
				m.ScheduleModalOpen = false
			}
			if ui.Button(c, "保存设置").Clicked() {
				mins, err := strconv.Atoi(strings.TrimSpace(m.ScheduleMinutesStr))
				if err != nil || mins < 0 {
					c.After(func() { m.Toaster.Show("无效的更新间隔", "请输入非负整数（分钟）。", ui.ToastError) })
					return
				}
				if err := m.App.UpdateProfileSchedule(m.ScheduleProfileID, m.ScheduleName, mins); err != nil {
					c.After(func() { m.Toaster.Show("保存定时更新失败", err.Error(), ui.ToastError) })
					return
				}
				m.ScheduleModalOpen = false
				m.Toaster.Show("定时更新已保存", formatUpdateInterval(mins), ui.ToastSuccess)
			}
		})
	})
}
