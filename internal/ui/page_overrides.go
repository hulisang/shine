package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"

	"shine/internal/config"
	"shine/internal/state"
)

var (
	// These are internal keys, not display text: m.overrideTabLabel and
	// m.overrideLayoutLabel translate them, and the values themselves stay
	// Chinese so switching language never changes stored state.
	overrideTabChoices    = []string{"覆写列表", "生效配置与差异"}
	overrideLayoutChoices = []string{"并排", "统一"}
)

func (m *Model) overrideTabLabel(tab string) string {
	if tab == "生效配置与差异" {
		return m.T("生效配置与差异", "Effective & Diff")
	}
	return m.T("覆写列表", "Overrides")
}

func (m *Model) overrideLayoutLabel(layout string) string {
	if layout == "统一" {
		return m.T("统一", "Unified")
	}
	return m.T("并排", "Side by side")
}

func (m *Model) initOverrideDiff() {
	m.OverrideDiff.Snapshot = components.CodeDiffSnapshot{
		Layout:                components.CodeDiffSideBySide,
		Language:              "yaml",
		Highlight:             m.highlightYAML,
		TabWidth:              2,
		ReadOnly:              true,
		VerticalScrollbarID:   codeeditor.Shown,
		HorizontalScrollbarID: codeeditor.Shown,
	}
	m.OverrideDiff.Key = func(event gfx.KeyEvent) gfx.EventResult {
		if event.Release {
			return gfx.EventResult{}
		}
		if res, ok := m.OverrideDiff.Code.ScrollForKey(event.Key, event.Modifiers&gfx.ModifierShift != 0); ok {
			return res
		}
		return gfx.EventResult{}
	}
}

func (m *Model) activeOverrideCounts() (globalCount, profileCount int) {
	enabled := make(map[string]bool, len(m.App.Cfg.Overrides))
	for _, ov := range m.App.Cfg.Overrides {
		if ov.Enabled {
			enabled[ov.ID] = true
		}
	}
	seen := make(map[string]bool, len(m.App.Cfg.GlobalOverrides))
	for _, id := range m.App.Cfg.GlobalOverrides {
		if enabled[id] && !seen[id] {
			seen[id] = true
			globalCount++
		}
	}
	if active, ok := m.App.ActiveProfileMeta(); ok {
		for _, id := range active.Overrides {
			if enabled[id] && !seen[id] {
				seen[id] = true
				profileCount++
			}
		}
	}
	return globalCount, profileCount
}

func (m *Model) globalOverrideIndex(id string) int {
	return slices.Index(m.App.Cfg.GlobalOverrides, id)
}

func (m *Model) activeProfileOverrideIndex(id string) int {
	active, ok := m.App.ActiveProfileMeta()
	if !ok {
		return -1
	}
	return slices.Index(active.Overrides, id)
}

func (m *Model) refreshOverridePreview(force bool) {
	layout := components.CodeDiffSideBySide
	if m.OverrideDiffLayout == "统一" {
		layout = components.CodeDiffUnified
	}
	if !force &&
		m.overridePreviewLoaded &&
		m.overridePreviewRev == m.App.ConfigRev &&
		m.overridePreviewMask == m.OverrideMaskSecrets &&
		m.overridePreviewCore == m.App.CoreStatus.State {
		m.OverrideDiff.Snapshot.Layout = layout
		return
	}
	m.overridePreviewLoaded = true
	m.overridePreviewRev = m.App.ConfigRev
	m.overridePreviewMask = m.OverrideMaskSecrets
	m.overridePreviewCore = m.App.CoreStatus.State

	preview, err := m.App.EffectiveConfigPreview(m.OverrideMaskSecrets)
	if err != nil {
		m.OverridePreview = config.EffectiveConfigPreview{}
		m.OverridePreviewErr = err.Error()
		m.OverrideDiff.Snapshot.Result = components.CodeDiffResult{}
		m.OverrideDiff.Snapshot.Value = ""
		m.OverrideDiff.Snapshot.Layout = layout
		return
	}
	m.OverridePreview = preview
	m.OverridePreviewErr = ""
	m.OverrideDiff.Snapshot = components.CodeDiffSnapshot{
		Result:                components.DiffCodeLines(preview.BaseYAML, preview.EffectiveYAML),
		Layout:                layout,
		Value:                 preview.EffectiveYAML,
		Language:              "yaml",
		Highlight:             m.highlightYAML,
		TabWidth:              2,
		ReadOnly:              true,
		VerticalScrollbarID:   codeeditor.Shown,
		HorizontalScrollbarID: codeeditor.Shown,
	}
}

func (m *Model) pageOverrides() {
	globalActive, profileActive := m.activeOverrideCounts()
	subtitle := fmt.Sprintf(m.T("共 %d 个覆写 · 全局生效 %d · 当前订阅绑定 %d", "%d overrides · %d global · %d profile"), len(m.App.Cfg.Overrides), globalActive, profileActive)

	pageHeader(m.T("覆写", "Overrides"), subtitle, func() {
		if ui.Button(m.T("导入文件", "Import File")).Icon(IconUpload).Outline().Small().Clicked() {
			ui.After(m.openImportOverrideDialog)
		}
		if ui.Button(m.T("新建空白", "New Blank")).Icon(IconPlus).Outline().Small().Clicked() {
			name := fmt.Sprintf(m.T("空白覆写 %d", "Override %d"), len(m.App.Cfg.Overrides)+1)
			meta, err := m.App.CreateLocalOverride(name, nil, false)
			if err != nil {
				m.Toaster.Show(m.T("创建覆写失败", "Failed to create override"), err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show(m.T("已创建覆写", "Override created"), meta.Name, ui.ToastSuccess)
			}
		}
		if ui.Button(m.T("重载内核", "Reload Core")).Primary().Icon(IconRefresh).Small().Clicked() {
			m.App.ReloadActiveProfileAsync()
		}
	})

	ui.Column().Grow(1).FillWidth().Pad(16).Gap(12).Children(func() {
		ui.Row().FillWidth().Gap(12).Items(ui.Center).Children(func() {
			if ui.Choice(&m.OverrideTab, overrideTabChoices, m.overrideTabLabel).Changed() {
				if m.OverrideTab == "生效配置与差异" {
					m.refreshOverridePreview(true)
				}
			}
			ui.Text(m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1).Basis(0)
		})

		if m.OverrideTab == "生效配置与差异" {
			m.overrideEffectiveView()
			return
		}
		m.overrideListView()
	})
}

func (m *Model) overrideListView() {
	theme := ui.PageTheme()

	// Quick remote YAML override import bar
	ui.Row().FillWidth().Pad(12).Gap(12).Radius(12).Items(ui.Center).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			urlField := ui.TextField(&m.OverrideURL, m.T("覆写链接", "Override URL"), "https://example.com/override.yaml").Grow(2).Basis(0)
			ui.TextField(&m.OverrideName, m.T("覆写名称", "Override name"), m.T("可选名称", "Optional")).Grow(1).Basis(0)
			ui.Switch(&m.OverrideImportGlobal, m.T("全局", "Global")).Small().Shrink(0)
			busy := m.App.IsOverrideBusy("__import__")
			if busy {
				ui.Spinner()
			}
			importClicked := ui.Button(m.T("导入", "Import")).Primary().Icon(IconPlus).Disabled(busy || strings.TrimSpace(m.OverrideURL) == "").Clicked()
			if importClicked || (urlField.Submitted() && strings.TrimSpace(m.OverrideURL) != "") {
				u := strings.TrimSpace(m.OverrideURL)
				n := strings.TrimSpace(m.OverrideName)
				global := m.OverrideImportGlobal
				m.OverrideURL = ""
				m.OverrideName = ""
				m.App.DownloadOverrideAsync(u, n, "", global)
			}
		})

	// Compact Clash Party YAML operator cheatsheet
	ui.Row().FillWidth().PadSides(8, 12, 8, 12).Radius(8).Items(ui.Center).
		Background(theme.Muted).
		Children(func() {
			ui.Wrap(m.T("YAML 合并规则：映射递归合并 · key! 强制覆盖 · +key 列表前置 · key+ 列表追加 · <key> 字面键名 · null 删除非托管键。优先级：订阅 → 全局覆写 → 订阅覆写 → 应用设置 → 托管字段。", "YAML merge rules: maps merge recursively · key! overrides · +key prepends to lists · key+ appends to lists · <key> is a literal key · null removes unmanaged keys. Precedence: profile → global overrides → profile overrides → app settings → managed fields.")).
				FontSize(11).Muted().FillWidth()
		})

	if len(m.App.Cfg.Overrides) == 0 {
		ui.Column().Grow(1).FillWidth().Center().Gap(10).Pad(32).Children(func() {
			ui.Row().Size(52, 52).Radius(14).Background(theme.Muted).Center().Children(func() {
				ui.Icon(IconOverride).Size(26, 26).Color(theme.Primary)
			})
			ui.Text(m.T("暂无覆写配置", "No overrides yet")).FontSize(16).Bold()
			ui.Paragraph(m.T("可在上方粘贴远程 YAML 覆写链接、拖入本地 .yaml 文件，或点击「新建空白」编写覆写规则。", "Paste a remote YAML override URL above, drop a local .yaml file, or use New Blank to write override rules."), 3).
				Muted().TextCenter().MaxWidth(460)
		})
		return
	}

	overrideByID := make(map[string]config.OverrideMeta, len(m.App.Cfg.Overrides))
	for _, ov := range m.App.Cfg.Overrides {
		overrideByID[ov.ID] = ov
	}

	ui.Scroll().Grow(1).FillWidth().Gap(12).Scrollbars().Children(func() {
		if len(m.App.Cfg.GlobalOverrides) > 0 {
			m.overrideOrderCard(m.T("全局覆写顺序（从上到下依次应用）", "Global override order (applied top to bottom)"), m.App.Cfg.GlobalOverrides, overrideByID, "", nil)
		}

		if active, ok := m.App.ActiveProfileMeta(); ok && len(active.Overrides) > 0 {
			globalSet := make(map[string]bool, len(m.App.Cfg.GlobalOverrides))
			for _, gid := range m.App.Cfg.GlobalOverrides {
				globalSet[gid] = true
			}
			m.overrideOrderCard(m.T("当前订阅覆写顺序 · ", "Profile override order · ")+active.Name, active.Overrides, overrideByID, active.ID, globalSet)
		}

		ui.Grid(290).FillWidth().Gap(10).Children(func() {
			for _, ov := range m.App.Cfg.Overrides {
				m.overrideCard(ov)
			}
		})
	})
}

func (m *Model) overrideOrderCard(
	title string,
	ids []string,
	byID map[string]config.OverrideMeta,
	profileID string,
	globalSet map[string]bool,
) {
	theme := ui.PageTheme()
	isProfile := profileID != ""
	keyPrefix := "global-ord-"
	if isProfile {
		keyPrefix = "prof-ord-"
	}

	ui.Key(keyPrefix + "card")
	ui.Column().FillWidth().Pad(12).Gap(8).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Text(title).FontSize(13).Bold().Ellipsis().FillWidth()
			for idx, rawID := range ids {
				id := rawID
				ov, ok := byID[id]
				name := id
				enabled := false
				if ok {
					name = ov.Name
					enabled = ov.Enabled
				}
				i := idx
				last := len(ids) - 1
				ui.Key(keyPrefix + id)
				ui.Row().FillWidth().PadSides(6, 10, 6, 10).Gap(8).Radius(8).
					Items(ui.Center).Background(theme.Background).Border(1, theme.Border).
					Children(func() {
						ui.Text(fmt.Sprintf("#%d", i+1)).FontSize(11).Bold().Mono().Color(theme.Primary)
						ui.Text(name).FontSize(12).Bold().Ellipsis().Grow(1).Basis(0)
						if !ok {
							ui.Text(m.T("缺失", "Missing")).FontSize(10).Color(theme.Danger).
								PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
						} else if !enabled {
							ui.Text(m.T("已禁用", "Disabled")).FontSize(10).Muted().
								PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
						} else if isProfile && globalSet[id] {
							ui.Text(m.T("已在全局生效", "Also global")).FontSize(10).Muted().
								PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
						}

						upLabel := m.T("上移 ", "Move up ") + name
						downLabel := m.T("下移 ", "Move down ") + name
						removeLabel := m.T("移出 ", "Remove ") + name
						if isProfile {
							upLabel = m.T("订阅上移 ", "Profile move up ") + name
							downLabel = m.T("订阅下移 ", "Profile move down ") + name
							removeLabel = m.T("解绑 ", "Unbind ") + name
						}
						if ui.Button(upLabel).Outline().XSmall().Icon(IconArrowUp).IconOnly().Disabled(i == 0).Clicked() {
							ui.After(func() {
								var err error
								if isProfile {
									err = m.App.MoveProfileOverride(profileID, id, -1)
								} else {
									err = m.App.MoveGlobalOverride(id, -1)
								}
								if err != nil {
									m.Toaster.Show(m.T("调整顺序失败", "Failed to reorder"), err.Error(), ui.ToastError)
								}
							})
						}
						if ui.Button(downLabel).Outline().XSmall().Icon(IconArrowDown).IconOnly().Disabled(i == last).Clicked() {
							ui.After(func() {
								var err error
								if isProfile {
									err = m.App.MoveProfileOverride(profileID, id, 1)
								} else {
									err = m.App.MoveGlobalOverride(id, 1)
								}
								if err != nil {
									m.Toaster.Show(m.T("调整顺序失败", "Failed to reorder"), err.Error(), ui.ToastError)
								}
							})
						}
						if ui.Button(removeLabel).Ghost().XSmall().Icon(IconClose).IconOnly().Clicked() {
							ui.After(func() {
								var err error
								if isProfile {
									next := removeStringCopy(ids, id)
									err = m.App.SetProfileOverrides(profileID, next)
								} else {
									err = m.App.SetOverrideGlobal(id, false)
								}
								if err != nil {
									m.Toaster.Show(m.T("更新覆写作用域失败", "Failed to update override scope"), err.Error(), ui.ToastError)
								}
							})
						}
					})
			}
		})
}

func (m *Model) overrideCard(ov config.OverrideMeta) {
	theme := ui.PageTheme()
	globalIdx := m.globalOverrideIndex(ov.ID)
	isGlobal := globalIdx >= 0
	activeProf, hasActiveProf := m.App.ActiveProfileMeta()
	boundIdx := m.activeProfileOverrideIndex(ov.ID)
	isBound := boundIdx >= 0
	busy := m.App.IsOverrideBusy(ov.ID)

	bg := theme.Card
	borderCol := theme.Border
	if ov.Enabled && (isGlobal || isBound) {
		bg = theme.Primary.Mix(theme.Card, 0.90)
		borderCol = theme.Primary
	}

	ui.Key("ov-hit-" + ov.ID)
	hitID := ui.ID()
	ui.Key("ov-" + ov.ID)
	card := ui.Column().Pad(14).Gap(10).Radius(12).
		Background(bg).Border(1, borderCol).
		Hit(hitID, m.T("覆写 ", "Override ")+ov.Name).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(ov.Name).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				if isGlobal {
					ui.Text(fmt.Sprintf(m.T("全局 #%d", "Global #%d"), globalIdx+1)).FontSize(10).Bold().Color(theme.PrimaryForeground).
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Primary)
				} else if isBound {
					ui.Text(m.T("订阅绑定", "Bound")).FontSize(10).Bold().Color(theme.Primary).
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Primary.WithAlpha(0.16))
				} else {
					ui.Text(m.profileTypeLabel(ov.Type)).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				}
				enabled := ov.Enabled
				if ui.Switch(&enabled, "").Small().Label(m.T("启用 ", "Enable ") + ov.Name).Changed() {
					id := ov.ID
					next := enabled
					ui.After(func() {
						if err := m.App.SetOverrideEnabled(id, next); err != nil {
							m.Toaster.Show(m.T("切换覆写状态失败", "Failed to toggle override"), err.Error(), ui.ToastError)
						}
					})
				}
			})

			metaParts := []string{
				m.profileTypeLabel(ov.Type),
				m.T("更新于 ", "Updated ") + state.FormatRelativeTime(ov.UpdatedAt, m.Lang()),
			}
			if !ov.Enabled {
				metaParts = append(metaParts, m.T("已禁用", "Disabled"))
			} else if isGlobal && isBound {
				metaParts = append(metaParts, m.T("全局 + 当前订阅", "Global + profile"))
			} else if isBound {
				metaParts = append(metaParts, m.T("绑定：", "Bound: ")+activeProf.Name)
			}
			ui.Text(strings.Join(metaParts, " · ")).FontSize(11).Muted().Ellipsis().FillWidth()

			ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
				compact := func(button ui.Box, caption string) ui.Box {
					return button.XSmall().Children(func() {
						ui.Text(caption).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				}
				globalCaption := m.T("全局", "Global")
				globalBtn := ui.Button(m.T("全局 ", "Global ") + ov.Name).Outline()
				if isGlobal {
					globalCaption = m.T("取消全局", "Unset global")
					globalBtn = ui.Button(m.T("取消全局 ", "Unset global ") + ov.Name).Primary()
				}
				if compact(globalBtn, globalCaption).Clicked() {
					id, next := ov.ID, !isGlobal
					ui.After(func() {
						if err := m.App.SetOverrideGlobal(id, next); err != nil {
							m.Toaster.Show(m.T("设置全局覆写失败", "Failed to set global override"), err.Error(), ui.ToastError)
						}
					})
				}
				if hasActiveProf {
					bindCaption := m.T("绑定", "Bind")
					bindLabel := m.T("绑定 ", "Bind ") + ov.Name
					if isBound {
						bindCaption = m.T("解绑", "Unbind")
						bindLabel = m.T("解绑 ", "Unbind ") + ov.Name
					}
					if compact(ui.Button(bindLabel).Outline(), bindCaption).Tooltip(m.T("绑定到当前订阅：", "Bind to current profile: ") + activeProf.Name).Clicked() {
						id := ov.ID
						prof := activeProf
						bound := isBound
						ui.After(func() {
							var next []string
							if bound {
								next = removeStringCopy(prof.Overrides, id)
							} else {
								next = append(append([]string(nil), prof.Overrides...), id)
							}
							if err := m.App.SetProfileOverrides(prof.ID, next); err != nil {
								m.Toaster.Show(m.T("更新订阅覆写失败", "Failed to update profile overrides"), err.Error(), ui.ToastError)
							}
						})
					}
				}
				if ov.Type == "remote" && ov.URL != "" {
					if compact(ui.Button(m.T("更新 ", "Update ")+ov.Name).Outline(), m.T("更新", "Update")).Disabled(busy).Clicked() {
						u, name, id := ov.URL, ov.Name, ov.ID
						ui.After(func() { m.App.DownloadOverrideAsync(u, name, id, isGlobal) })
					}
				}
				if compact(ui.Button(m.T("编辑 ", "Edit ")+ov.Name).Outline(), m.T("编辑", "Edit")).Clicked() {
					id, name := ov.ID, ov.Name
					ui.After(func() { m.openOverrideEditorByID(id, name) })
				}
				ui.Spacer()
				if ui.Button(m.T("删除 ", "Delete ") + ov.Name).DangerOutline().XSmall().Icon(IconTrash).IconOnly().Clicked() {
					id, name := ov.ID, ov.Name
					ui.After(func() {
						if err := m.App.DeleteOverride(id); err != nil {
							m.Toaster.Show(m.T("删除覆写失败", "Failed to delete override"), err.Error(), ui.ToastError)
							return
						}
						m.Toaster.Show(m.T("已删除覆写", "Override deleted"), name, ui.ToastInfo)
					})
				}
			})
		})

	item := ov
	ui.ContextMenu(card, func(items *ui.MenuItems) {
		toggleText := m.T("启用", "Enable")
		if item.Enabled {
			toggleText = m.T("禁用", "Disable")
		}
		if items.Item(toggleText).Clicked() {
			ui.After(func() {
				if err := m.App.SetOverrideEnabled(item.ID, !item.Enabled); err != nil {
					m.Toaster.Show(m.T("切换覆写状态失败", "Failed to toggle override"), err.Error(), ui.ToastError)
				}
			})
		}
		globalMenuText := m.T("设为全局覆写", "Set as global override")
		if isGlobal {
			globalMenuText = m.T("取消全局覆写", "Unset global override")
		}
		if items.Item(globalMenuText).Clicked() {
			ui.After(func() {
				if err := m.App.SetOverrideGlobal(item.ID, !isGlobal); err != nil {
					m.Toaster.Show(m.T("设置全局覆写失败", "Failed to set global override"), err.Error(), ui.ToastError)
				}
			})
		}
		if hasActiveProf {
			bindMenuText := m.T("绑定到当前订阅", "Bind to current profile")
			if isBound {
				bindMenuText = m.T("从当前订阅解绑", "Unbind from current profile")
			}
			if items.Item(bindMenuText).Clicked() {
				prof := activeProf
				bound := isBound
				ui.After(func() {
					var next []string
					if bound {
						next = removeStringCopy(prof.Overrides, item.ID)
					} else {
						next = append(append([]string(nil), prof.Overrides...), item.ID)
					}
					if err := m.App.SetProfileOverrides(prof.ID, next); err != nil {
						m.Toaster.Show(m.T("更新订阅覆写失败", "Failed to update profile overrides"), err.Error(), ui.ToastError)
					}
				})
			}
		}
		items.Separator()
		if item.Type == "remote" && item.URL != "" {
			if items.Item(m.T("立即更新", "Update now")).Clicked() {
				ui.After(func() { m.App.DownloadOverrideAsync(item.URL, item.Name, item.ID, isGlobal) })
			}
			if items.Item(m.T("复制覆写链接", "Copy override URL")).Clicked() {
				ui.After(func() {
					if err := app.SetClipboardText(item.URL); err != nil {
						m.Toaster.Show(m.T("复制失败", "Copy failed"), err.Error(), ui.ToastError)
					} else {
						m.Toaster.Show(m.T("已复制", "Copied"), m.T("覆写链接已复制到剪贴板", "Override URL copied to clipboard"), ui.ToastSuccess)
					}
				})
			}
			items.Separator()
		}
		if items.Item(m.T("编辑 YAML", "Edit YAML")).Clicked() {
			ui.After(func() { m.openOverrideEditorByID(item.ID, item.Name) })
		}
		if items.Item(m.T("重命名...", "Rename...")).Clicked() {
			ui.After(func() {
				m.OverrideRenameID = item.ID
				m.OverrideRenameName = item.Name
				m.OverrideRenameModalOpen = true
			})
		}
		if items.Item(m.T("导出 / 另存为...", "Export / Save as...")).Clicked() {
			ui.After(func() { m.exportOverrideYAML(item) })
		}
		items.Separator()
		if items.Item(m.T("删除", "Delete")).Clicked() {
			ui.After(func() {
				if err := m.App.DeleteOverride(item.ID); err != nil {
					m.Toaster.Show(m.T("删除覆写失败", "Failed to delete override"), err.Error(), ui.ToastError)
					return
				}
				m.Toaster.Show(m.T("已删除覆写", "Override deleted"), item.Name, ui.ToastInfo)
			})
		}
	})
}

func (m *Model) overrideEffectiveView() {
	theme := ui.PageTheme()
	m.refreshOverridePreview(false)

	// Layer summary + controls bar
	ui.Column().FillWidth().Pad(12).Gap(8).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if ui.Switch(&m.OverrideMaskSecrets, m.T("遮盖凭据", "Mask credentials")).Small().Changed() {
					m.refreshOverridePreview(true)
				}
				if ui.Choice(&m.OverrideDiffLayout, overrideLayoutChoices, m.overrideLayoutLabel).Changed() {
					m.refreshOverridePreview(false)
				}
				ui.Spacer()
				if m.OverridePreviewErr == "" {
					stats := m.OverrideDiff.Snapshot.Result.Stats
					badgeText := m.T("无差异", "No changes")
					if stats.Added > 0 || stats.Removed > 0 {
						badgeText = fmt.Sprintf(m.T("+%d / -%d 行", "+%d / -%d lines"), stats.Added, stats.Removed)
					}
					ui.Text(badgeText).FontSize(11).Mono().Muted().
						PadSides(3, 8, 3, 8).Radius(6).Background(theme.Muted)
				}
				if ui.Button(m.T("复制生效配置", "Copy effective config")).Outline().XSmall().Disabled(m.OverridePreviewErr != "" || m.OverridePreview.EffectiveYAML == "").Clicked() {
					txt := m.OverridePreview.EffectiveYAML
					ui.After(func() {
						if err := app.SetClipboardText(txt); err != nil {
							m.Toaster.Show(m.T("复制失败", "Copy failed"), err.Error(), ui.ToastError)
						} else {
							desc := m.T("已复制脱敏后的生效 YAML", "Masked effective YAML copied")
							if !m.OverrideMaskSecrets {
								desc = m.T("已复制完整生效 YAML（包含明文凭据）", "Full effective YAML copied (includes plaintext credentials)")
							}
							m.Toaster.Show(m.T("已复制", "Copied"), desc, ui.ToastSuccess)
						}
					})
				}
				if ui.Button(m.T("刷新预览", "Refresh preview")).Outline().XSmall().Clicked() {
					m.refreshOverridePreview(true)
				}
			})

			chainText := m.effectiveChainSummary()
			ui.Text(chainText).FontSize(11).Muted().Ellipsis().FillWidth()
		})

	if m.OverridePreviewErr != "" {
		ui.Column().FillWidth().Pad(14).Gap(6).Radius(12).
			Background(theme.Card).Border(1, theme.Danger).
			Children(func() {
				ui.Text(m.T("无法生成生效配置", "Cannot build effective config")).FontSize(13).Bold().Color(theme.Danger)
				ui.Wrap(m.OverridePreviewErr).FontSize(12).Muted().FillWidth()
			})
		return
	}

	ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
		leftTitle := m.T("左侧：基础订阅（", "Left: base profile (") + m.overrideBaseName() + ")"
		rightTitle := m.T("右侧：实际送给内核的生效配置", "Right: effective config sent to the core")
		if m.OverridePreview.Masked {
			rightTitle += m.T("（已遮盖密钥与凭据）", " (secrets and credentials masked)")
		} else {
			rightTitle += m.T("（明文）", " (plaintext)")
		}
		if m.OverrideDiffLayout == "统一" {
			ui.Text(leftTitle + " → " + rightTitle).FontSize(11).Muted().Ellipsis().FillWidth()
		} else {
			ui.Text(leftTitle).FontSize(11).Muted().Ellipsis().Grow(1).Basis(0)
			ui.Text(rightTitle).FontSize(11).Muted().Ellipsis().Grow(1).Basis(0)
		}
	})

	ui.Column().Grow(1).FillWidth().Radius(10).Border(1, theme.Border).Clip().Children(func() {
		codeeditor.DiffView(m.T("生效配置差异", "Effective config diff"), &m.OverrideDiff).Fill()
	})
}

// overrideBaseName names the preview's base document. The placeholder text is the
// only name the app itself supplies — it stands in for the built-in blank config
// when no profile is selected — so it is the only one translated. A name the user
// gave a profile is shown exactly as stored.
func (m *Model) overrideBaseName() string {
	if m.App.Cfg.ActiveProfile != "" && m.OverridePreview.BaseName != "" {
		return m.OverridePreview.BaseName
	}
	return m.T("内置空白配置", "Built-in blank config")
}

func (m *Model) effectiveChainSummary() string {
	if m.OverridePreviewErr != "" {
		return m.T("生成预览失败，请检查当前订阅或覆写 YAML 语法。", "Failed to build the preview; check the current profile or the override YAML syntax.")
	}
	parts := []string{m.T("基础：", "Base: ") + m.overrideBaseName()}
	if len(m.OverridePreview.AppliedGlobal) > 0 {
		parts = append(parts, m.T("全局覆写：", "Global overrides: ")+strings.Join(m.OverridePreview.AppliedGlobal, " → "))
	} else {
		parts = append(parts, m.T("全局覆写：无", "Global overrides: none"))
	}
	if len(m.OverridePreview.AppliedProfile) > 0 {
		parts = append(parts, m.T("订阅覆写：", "Profile overrides: ")+strings.Join(m.OverridePreview.AppliedProfile, " → "))
	} else {
		parts = append(parts, m.T("订阅覆写：无", "Profile overrides: none"))
	}
	return strings.Join(parts, " · ")
}

func (m *Model) openOverrideEditorByID(id, name string) {
	raw, err := m.App.Store.ReadOverrideYAML(id)
	if err != nil {
		m.Toaster.Show(m.T("读取覆写失败", "Failed to read override"), err.Error(), ui.ToastError)
		return
	}
	m.openYAMLModal("override", id, name, raw)
}

func (m *Model) openImportOverrideDialog() {
	if m.fileDialogOpen {
		return
	}
	m.fileDialogOpen = true
	err := app.OpenFilesAsync(app.OpenFileOptions{
		Title:         m.T("导入本地 YAML 覆写文件", "Import local YAML override files"),
		AllowMultiple: true,
		Filters: []app.FileFilter{
			{Name: m.T("YAML 覆写文件", "YAML override files"), Pattern: "*.yaml;*.yml"},
		},
	}, func(files []app.FileRef, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast(m.T("导入覆写失败", "Failed to import override"), err.Error(), ui.ToastError)
			return
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			file := f
			_ = file.ReadAll(func(data []byte, readErr error) {
				if readErr != nil {
					m.App.PushToast(m.T("导入覆写失败", "Failed to import override"), readErr.Error(), ui.ToastError)
					return
				}
				name := strings.TrimSuffix(filepath.Base(file.Name()), filepath.Ext(file.Name()))
				m.postImport(func() {
					meta, importErr := m.App.ImportLocalOverride(name, data, false)
					if importErr != nil {
						m.Toaster.Show(m.T("导入覆写失败", "Failed to import override"), importErr.Error(), ui.ToastError)
						return
					}
					m.Toaster.Show(m.T("已导入覆写", "Override imported"), meta.Name, ui.ToastSuccess)
				})
			})
		}
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show(m.T("导入不可用", "Import unavailable"), err.Error(), ui.ToastWarning)
	}
}

func (m *Model) exportOverrideYAML(ov config.OverrideMeta) {
	if m.fileDialogOpen {
		return
	}
	raw, err := m.App.Store.ReadOverrideYAML(ov.ID)
	if err != nil {
		m.Toaster.Show(m.T("导出失败", "Export failed"), err.Error(), ui.ToastError)
		return
	}
	suggested := sanitizeFilename(ov.Name) + ".yaml"
	m.fileDialogOpen = true
	err = app.SaveFileAsync(app.SaveFileOptions{
		Title:            m.T("导出覆写 YAML", "Export override YAML"),
		SuggestedName:    suggested,
		DefaultExtension: "yaml",
		Filters: []app.FileFilter{
			{Name: m.T("YAML 覆写文件", "YAML override files"), Pattern: "*.yaml;*.yml"},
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
				m.App.PushToast(m.T("已导出覆写", "Override exported"), sink.Name(), ui.ToastSuccess)
			})
		})
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show(m.T("导出不可用", "Export unavailable"), err.Error(), ui.ToastWarning)
	}
}

func (m *Model) overrideRenameModal() {
	if !m.OverrideRenameModalOpen {
		return
	}
	ui.Modal(&m.OverrideRenameModalOpen, m.T("重命名覆写", "Rename override"), ui.ModalSpec{
		Description: m.T("修改覆写显示名称，不会影响已绑定的订阅或排序。", "Changes the display name only; bound profiles and the order are untouched."),
		Width:       420,
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(m.T("覆写名称", "Name")).FontSize(13).Width(84)
			ui.TextField(&m.OverrideRenameName, m.T("覆写名称", "Name"), m.T("我的覆写", "My override")).Grow(1)
		})
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(1)
			if ui.Button(m.T("取消", "Cancel")).Outline().Clicked() {
				m.OverrideRenameModalOpen = false
			}
			if ui.Button(m.T("保存名称", "Save name")).Primary().Clicked() {
				name := strings.TrimSpace(m.OverrideRenameName)
				if name == "" {
					ui.After(func() {
						m.Toaster.Show(m.T("名称无效", "Invalid name"), m.T("覆写名称不能为空。", "The override name cannot be empty."), ui.ToastError)
					})
					return
				}
				if err := m.App.RenameOverride(m.OverrideRenameID, name); err != nil {
					ui.After(func() { m.Toaster.Show(m.T("重命名失败", "Rename failed"), err.Error(), ui.ToastError) })
					return
				}
				m.OverrideRenameModalOpen = false
				m.Toaster.Show(m.T("已重命名", "Renamed"), name, ui.ToastSuccess)
			}
		})
	})
}

func (m *Model) profileOverridesModal() {
	if !m.ProfileOverridesModalOpen {
		return
	}
	theme := ui.PageTheme()
	var target config.ProfileMeta
	found := false
	for _, p := range m.App.Cfg.Profiles {
		if p.ID == m.ProfileOverridesID {
			target = p
			found = true
			break
		}
	}
	if !found {
		m.ProfileOverridesModalOpen = false
		return
	}

	overrideByID := make(map[string]config.OverrideMeta, len(m.App.Cfg.Overrides))
	for _, ov := range m.App.Cfg.Overrides {
		overrideByID[ov.ID] = ov
	}
	globalSet := make(map[string]bool, len(m.App.Cfg.GlobalOverrides))
	for _, gid := range m.App.Cfg.GlobalOverrides {
		globalSet[gid] = true
	}

	ui.Modal(&m.ProfileOverridesModalOpen, m.T("订阅覆写绑定", "Profile override bindings"), ui.ModalSpec{
		Description: m.T("勾选并排序绑定到此订阅的 YAML 覆写，按从上到下的顺序在全局覆写之后应用。", "Tick and order the YAML overrides bound to this profile; they apply after the global overrides, top to bottom."),
		Width:       560,
	}, func() {
		ui.Column().FillWidth().Gap(10).Children(func() {
			ui.Text(target.Name).FontSize(13).Bold().Ellipsis().FillWidth()

			if len(m.App.Cfg.Overrides) == 0 {
				ui.Paragraph(m.T("当前还没有任何覆写配置。请先前往左侧「覆写」页面新建或导入 YAML 覆写。", "There are no overrides yet. Create or import one on the Overrides page first."), 2).
					Muted().FillWidth()
				return
			}

			if len(target.Overrides) > 0 {
				ui.Column().FillWidth().Gap(6).Children(func() {
					ui.Text(m.T("已绑定顺序（低 → 高）", "Bound order (low → high)")).FontSize(12).Bold()
					for idx, rawID := range target.Overrides {
						id := rawID
						ov, ok := overrideByID[id]
						name := id
						if ok {
							name = ov.Name
						}
						i := idx
						last := len(target.Overrides) - 1
						ui.Key("modal-prof-ov-" + id)
						ui.Row().FillWidth().PadSides(5, 8, 5, 8).Gap(6).Radius(7).
							Items(ui.Center).Background(theme.Background).Border(1, theme.Border).
							Children(func() {
								ui.Text(fmt.Sprintf("#%d", i+1)).FontSize(11).Bold().Mono().Color(theme.Primary)
								ui.Text(name).FontSize(12).Ellipsis().Grow(1).Basis(0)
								if globalSet[id] {
									ui.Text(m.T("全局已含", "In global")).FontSize(10).Muted().
										PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
								}
								if ui.Button(m.T("弹窗上移 ", "Move up ") + name).Outline().XSmall().Icon(IconArrowUp).IconOnly().Disabled(i == 0).Clicked() {
									ui.After(func() {
										if err := m.App.MoveProfileOverride(target.ID, id, -1); err != nil {
											m.Toaster.Show(m.T("调整顺序失败", "Failed to reorder"), err.Error(), ui.ToastError)
										}
									})
								}
								if ui.Button(m.T("弹窗下移 ", "Move down ") + name).Outline().XSmall().Icon(IconArrowDown).IconOnly().Disabled(i == last).Clicked() {
									ui.After(func() {
										if err := m.App.MoveProfileOverride(target.ID, id, 1); err != nil {
											m.Toaster.Show(m.T("调整顺序失败", "Failed to reorder"), err.Error(), ui.ToastError)
										}
									})
								}
								if ui.Button(m.T("弹窗移除 ", "Remove ") + name).Ghost().XSmall().Icon(IconClose).IconOnly().Clicked() {
									ui.After(func() {
										next := removeStringCopy(target.Overrides, id)
										if err := m.App.SetProfileOverrides(target.ID, next); err != nil {
											m.Toaster.Show(m.T("解除绑定失败", "Failed to unbind"), err.Error(), ui.ToastError)
										}
									})
								}
							})
					}
				})
			}

			ui.Column().FillWidth().Gap(6).Children(func() {
				ui.Text(m.T("可选覆写", "Available overrides")).FontSize(12).Bold()
				ui.Scroll().FillWidth().Height(190).Gap(6).Scrollbars().Children(func() {
					for _, ov := range m.App.Cfg.Overrides {
						item := ov
						bound := slices.Contains(target.Overrides, item.ID)
						ui.Key("modal-avail-ov-" + item.ID)
						ui.Row().FillWidth().PadSides(5, 8, 5, 8).Gap(8).Radius(7).
							Items(ui.Center).Background(theme.Card).Border(1, theme.Border).
							Children(func() {
								checked := bound
								if ui.Checkbox(&checked, item.Name).Grow(1).Changed() {
									ui.After(func() {
										var next []string
										if checked {
											next = append(append([]string(nil), target.Overrides...), item.ID)
										} else {
											next = removeStringCopy(target.Overrides, item.ID)
										}
										if err := m.App.SetProfileOverrides(target.ID, next); err != nil {
											m.Toaster.Show(m.T("更新覆写绑定失败", "Failed to update override bindings"), err.Error(), ui.ToastError)
										}
									})
								}
								if globalSet[item.ID] {
									ui.Text(m.T("全局", "Global")).FontSize(10).Muted().
										PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
								}
								if !item.Enabled {
									ui.Text(m.T("已禁用", "Disabled")).FontSize(10).Muted().
										PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
								}
							})
					}
				})
			})
		})
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(1)
			if ui.Button(m.T("前往覆写页", "Go to Overrides")).Outline().Clicked() {
				m.ProfileOverridesModalOpen = false
				m.Page = config.PageOverrides
			}
			if ui.Button(m.T("完成", "Done")).Primary().Clicked() {
				m.ProfileOverridesModalOpen = false
			}
		})
	})
}

func removeStringCopy(items []string, target string) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}
