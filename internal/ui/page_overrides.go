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
	overrideTabChoices    = []string{"覆写列表", "生效配置与差异"}
	overrideLayoutChoices = []string{"并排", "统一"}
)

func (m *Model) overrideTabLabel(tab string) string {
	if tab == "生效配置与差异" {
		return m.T("生效配置与差异", "Effective & Diff")
	}
	return m.T("覆写列表", "Overrides")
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
			urlField := ui.TextField(&m.OverrideURL, "覆写链接", "https://example.com/override.yaml").Grow(2).Basis(0)
			ui.TextField(&m.OverrideName, "覆写名称", "可选名称").Grow(1).Basis(0)
			ui.Switch(&m.OverrideImportGlobal, "全局").Small().Shrink(0)
			busy := m.App.IsOverrideBusy("__import__")
			if busy {
				ui.Spinner()
			}
			importClicked := ui.Button("导入").Primary().Icon(IconPlus).Disabled(busy || strings.TrimSpace(m.OverrideURL) == "").Clicked()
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
			ui.Wrap("YAML 合并规则：映射递归合并 · key! 强制覆盖 · +key 列表前置 · key+ 列表追加 · <key> 字面键名 · null 删除非托管键。优先级：订阅 → 全局覆写 → 订阅覆写 → 应用设置 → 托管字段。").
				FontSize(11).Muted().FillWidth()
		})

	if len(m.App.Cfg.Overrides) == 0 {
		ui.Column().Grow(1).FillWidth().Center().Gap(10).Pad(32).Children(func() {
			ui.Row().Size(52, 52).Radius(14).Background(theme.Muted).Center().Children(func() {
				ui.Icon(IconOverride).Size(26, 26).Color(theme.Primary)
			})
			ui.Text("暂无覆写配置").FontSize(16).Bold()
			ui.Paragraph("可在上方粘贴远程 YAML 覆写链接、拖入本地 .yaml 文件，或点击「新建空白」编写覆写规则。", 3).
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
			m.overrideOrderCard("全局覆写顺序（从上到下依次应用）", m.App.Cfg.GlobalOverrides, overrideByID, "", nil)
		}

		if active, ok := m.App.ActiveProfileMeta(); ok && len(active.Overrides) > 0 {
			globalSet := make(map[string]bool, len(m.App.Cfg.GlobalOverrides))
			for _, gid := range m.App.Cfg.GlobalOverrides {
				globalSet[gid] = true
			}
			m.overrideOrderCard("当前订阅覆写顺序 · "+active.Name, active.Overrides, overrideByID, active.ID, globalSet)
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
							ui.Text("缺失").FontSize(10).Color(theme.Danger).
								PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
						} else if !enabled {
							ui.Text("已禁用").FontSize(10).Muted().
								PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
						} else if isProfile && globalSet[id] {
							ui.Text("已在全局生效").FontSize(10).Muted().
								PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
						}

						upLabel := "上移 " + name
						downLabel := "下移 " + name
						removeLabel := "移出 " + name
						if isProfile {
							upLabel = "订阅上移 " + name
							downLabel = "订阅下移 " + name
							removeLabel = "解绑 " + name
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
									m.Toaster.Show("调整顺序失败", err.Error(), ui.ToastError)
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
									m.Toaster.Show("调整顺序失败", err.Error(), ui.ToastError)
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
									m.Toaster.Show("更新覆写作用域失败", err.Error(), ui.ToastError)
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
		Hit(hitID, "覆写 "+ov.Name).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(ov.Name).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				if isGlobal {
					ui.Text(fmt.Sprintf("全局 #%d", globalIdx+1)).FontSize(10).Bold().Color(theme.PrimaryForeground).
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Primary)
				} else if isBound {
					ui.Text("订阅绑定").FontSize(10).Bold().Color(theme.Primary).
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Primary.WithAlpha(0.16))
				} else {
					ui.Text(profileTypeLabel(ov.Type)).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				}
				enabled := ov.Enabled
				if ui.Switch(&enabled, "").Small().Label("启用 " + ov.Name).Changed() {
					id := ov.ID
					next := enabled
					ui.After(func() {
						if err := m.App.SetOverrideEnabled(id, next); err != nil {
							m.Toaster.Show("切换覆写状态失败", err.Error(), ui.ToastError)
						}
					})
				}
			})

			metaParts := []string{profileTypeLabel(ov.Type), "更新于 " + state.FormatRelativeTime(ov.UpdatedAt)}
			if !ov.Enabled {
				metaParts = append(metaParts, "已禁用")
			} else if isGlobal && isBound {
				metaParts = append(metaParts, "全局 + 当前订阅")
			} else if isBound {
				metaParts = append(metaParts, "绑定："+activeProf.Name)
			}
			ui.Text(strings.Join(metaParts, " · ")).FontSize(11).Muted().Ellipsis().FillWidth()

			ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
				compact := func(button ui.Box, caption string) ui.Box {
					return button.XSmall().Children(func() {
						ui.Text(caption).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				}
				globalCaption := "全局"
				globalBtn := ui.Button("全局 " + ov.Name).Outline()
				if isGlobal {
					globalCaption = "取消全局"
					globalBtn = ui.Button("取消全局 " + ov.Name).Primary()
				}
				if compact(globalBtn, globalCaption).Clicked() {
					id, next := ov.ID, !isGlobal
					ui.After(func() {
						if err := m.App.SetOverrideGlobal(id, next); err != nil {
							m.Toaster.Show("设置全局覆写失败", err.Error(), ui.ToastError)
						}
					})
				}
				if hasActiveProf {
					bindCaption := "绑定"
					bindLabel := "绑定 " + ov.Name
					if isBound {
						bindCaption = "解绑"
						bindLabel = "解绑 " + ov.Name
					}
					if compact(ui.Button(bindLabel).Outline(), bindCaption).Tooltip("绑定到当前订阅：" + activeProf.Name).Clicked() {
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
								m.Toaster.Show("更新订阅覆写失败", err.Error(), ui.ToastError)
							}
						})
					}
				}
				if ov.Type == "remote" && ov.URL != "" {
					if compact(ui.Button("更新 "+ov.Name).Outline(), "更新").Disabled(busy).Clicked() {
						u, name, id := ov.URL, ov.Name, ov.ID
						ui.After(func() { m.App.DownloadOverrideAsync(u, name, id, isGlobal) })
					}
				}
				if compact(ui.Button("编辑 "+ov.Name).Outline(), "编辑").Clicked() {
					id, name := ov.ID, ov.Name
					ui.After(func() { m.openOverrideEditorByID(id, name) })
				}
				ui.Spacer()
				if ui.Button("删除 " + ov.Name).DangerOutline().XSmall().Icon(IconTrash).IconOnly().Clicked() {
					id, name := ov.ID, ov.Name
					ui.After(func() {
						if err := m.App.DeleteOverride(id); err != nil {
							m.Toaster.Show("删除覆写失败", err.Error(), ui.ToastError)
							return
						}
						m.Toaster.Show("已删除覆写", name, ui.ToastInfo)
					})
				}
			})
		})

	item := ov
	ui.ContextMenu(card, func(items *ui.MenuItems) {
		toggleText := "启用"
		if item.Enabled {
			toggleText = "禁用"
		}
		if items.Item(toggleText).Clicked() {
			ui.After(func() {
				if err := m.App.SetOverrideEnabled(item.ID, !item.Enabled); err != nil {
					m.Toaster.Show("切换覆写状态失败", err.Error(), ui.ToastError)
				}
			})
		}
		globalMenuText := "设为全局覆写"
		if isGlobal {
			globalMenuText = "取消全局覆写"
		}
		if items.Item(globalMenuText).Clicked() {
			ui.After(func() {
				if err := m.App.SetOverrideGlobal(item.ID, !isGlobal); err != nil {
					m.Toaster.Show("设置全局覆写失败", err.Error(), ui.ToastError)
				}
			})
		}
		if hasActiveProf {
			bindMenuText := "绑定到当前订阅"
			if isBound {
				bindMenuText = "从当前订阅解绑"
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
						m.Toaster.Show("更新订阅覆写失败", err.Error(), ui.ToastError)
					}
				})
			}
		}
		items.Separator()
		if item.Type == "remote" && item.URL != "" {
			if items.Item("立即更新").Clicked() {
				ui.After(func() { m.App.DownloadOverrideAsync(item.URL, item.Name, item.ID, isGlobal) })
			}
			if items.Item("复制覆写链接").Clicked() {
				ui.After(func() {
					if err := app.SetClipboardText(item.URL); err != nil {
						m.Toaster.Show("复制失败", err.Error(), ui.ToastError)
					} else {
						m.Toaster.Show("已复制", "覆写链接已复制到剪贴板", ui.ToastSuccess)
					}
				})
			}
			items.Separator()
		}
		if items.Item("编辑 YAML").Clicked() {
			ui.After(func() { m.openOverrideEditorByID(item.ID, item.Name) })
		}
		if items.Item("重命名...").Clicked() {
			ui.After(func() {
				m.OverrideRenameID = item.ID
				m.OverrideRenameName = item.Name
				m.OverrideRenameModalOpen = true
			})
		}
		if items.Item("导出 / 另存为...").Clicked() {
			ui.After(func() { m.exportOverrideYAML(item) })
		}
		items.Separator()
		if items.Item("删除").Clicked() {
			ui.After(func() {
				if err := m.App.DeleteOverride(item.ID); err != nil {
					m.Toaster.Show("删除覆写失败", err.Error(), ui.ToastError)
					return
				}
				m.Toaster.Show("已删除覆写", item.Name, ui.ToastInfo)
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
				if ui.Switch(&m.OverrideMaskSecrets, "遮盖凭据").Small().Changed() {
					m.refreshOverridePreview(true)
				}
				if ui.Choice(&m.OverrideDiffLayout, overrideLayoutChoices, nil).Changed() {
					m.refreshOverridePreview(false)
				}
				ui.Spacer()
				if m.OverridePreviewErr == "" {
					stats := m.OverrideDiff.Snapshot.Result.Stats
					badgeText := "无差异"
					if stats.Added > 0 || stats.Removed > 0 {
						badgeText = fmt.Sprintf("+%d / -%d 行", stats.Added, stats.Removed)
					}
					ui.Text(badgeText).FontSize(11).Mono().Muted().
						PadSides(3, 8, 3, 8).Radius(6).Background(theme.Muted)
				}
				if ui.Button("复制生效配置").Outline().XSmall().Disabled(m.OverridePreviewErr != "" || m.OverridePreview.EffectiveYAML == "").Clicked() {
					txt := m.OverridePreview.EffectiveYAML
					ui.After(func() {
						if err := app.SetClipboardText(txt); err != nil {
							m.Toaster.Show("复制失败", err.Error(), ui.ToastError)
						} else {
							desc := "已复制脱敏后的生效 YAML"
							if !m.OverrideMaskSecrets {
								desc = "已复制完整生效 YAML（包含明文凭据）"
							}
							m.Toaster.Show("已复制", desc, ui.ToastSuccess)
						}
					})
				}
				if ui.Button("刷新预览").Outline().XSmall().Clicked() {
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
				ui.Text("无法生成生效配置").FontSize(13).Bold().Color(theme.Danger)
				ui.Wrap(m.OverridePreviewErr).FontSize(12).Muted().FillWidth()
			})
		return
	}

	ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
		leftTitle := "左侧：基础订阅（" + m.OverridePreview.BaseName + "）"
		rightTitle := "右侧：实际送给内核的生效配置"
		if m.OverridePreview.Masked {
			rightTitle += "（已遮盖密钥与凭据）"
		} else {
			rightTitle += "（明文）"
		}
		if m.OverrideDiffLayout == "统一" {
			ui.Text(leftTitle + " → " + rightTitle).FontSize(11).Muted().Ellipsis().FillWidth()
		} else {
			ui.Text(leftTitle).FontSize(11).Muted().Ellipsis().Grow(1).Basis(0)
			ui.Text(rightTitle).FontSize(11).Muted().Ellipsis().Grow(1).Basis(0)
		}
	})

	ui.Column().Grow(1).FillWidth().Radius(10).Border(1, theme.Border).Clip().Children(func() {
		codeeditor.DiffView("生效配置差异", &m.OverrideDiff).Fill()
	})
}

func (m *Model) effectiveChainSummary() string {
	if m.OverridePreviewErr != "" {
		return "生成预览失败，请检查当前订阅或覆写 YAML 语法。"
	}
	parts := []string{"基础：" + m.OverridePreview.BaseName}
	if len(m.OverridePreview.AppliedGlobal) > 0 {
		parts = append(parts, "全局覆写："+strings.Join(m.OverridePreview.AppliedGlobal, " → "))
	} else {
		parts = append(parts, "全局覆写：无")
	}
	if len(m.OverridePreview.AppliedProfile) > 0 {
		parts = append(parts, "订阅覆写："+strings.Join(m.OverridePreview.AppliedProfile, " → "))
	} else {
		parts = append(parts, "订阅覆写：无")
	}
	return strings.Join(parts, " · ")
}

func (m *Model) openOverrideEditorByID(id, name string) {
	raw, err := m.App.Store.ReadOverrideYAML(id)
	if err != nil {
		m.Toaster.Show("读取覆写失败", err.Error(), ui.ToastError)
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
		Title:         "导入本地 YAML 覆写文件",
		AllowMultiple: true,
		Filters: []app.FileFilter{
			{Name: "YAML 覆写文件", Pattern: "*.yaml;*.yml"},
		},
	}, func(files []app.FileRef, err error) {
		m.fileDialogOpen = false
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			m.App.PushToast("导入覆写失败", err.Error(), ui.ToastError)
			return
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			file := f
			_ = file.ReadAll(func(data []byte, readErr error) {
				if readErr != nil {
					m.App.PushToast("导入覆写失败", readErr.Error(), ui.ToastError)
					return
				}
				name := strings.TrimSuffix(filepath.Base(file.Name()), filepath.Ext(file.Name()))
				m.postImport(func() {
					meta, importErr := m.App.ImportLocalOverride(name, data, false)
					if importErr != nil {
						m.Toaster.Show("导入覆写失败", importErr.Error(), ui.ToastError)
						return
					}
					m.Toaster.Show("已导入覆写", meta.Name, ui.ToastSuccess)
				})
			})
		}
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show("导入不可用", err.Error(), ui.ToastWarning)
	}
}

func (m *Model) exportOverrideYAML(ov config.OverrideMeta) {
	if m.fileDialogOpen {
		return
	}
	raw, err := m.App.Store.ReadOverrideYAML(ov.ID)
	if err != nil {
		m.Toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	suggested := sanitizeFilename(ov.Name) + ".yaml"
	m.fileDialogOpen = true
	err = app.SaveFileAsync(app.SaveFileOptions{
		Title:            "导出覆写 YAML",
		SuggestedName:    suggested,
		DefaultExtension: "yaml",
		Filters: []app.FileFilter{
			{Name: "YAML 覆写文件", Pattern: "*.yaml;*.yml"},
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
				m.App.PushToast("已导出覆写", sink.Name(), ui.ToastSuccess)
			})
		})
	})
	if err != nil {
		m.fileDialogOpen = false
		m.Toaster.Show("导出不可用", err.Error(), ui.ToastWarning)
	}
}

func (m *Model) overrideRenameModal() {
	if !m.OverrideRenameModalOpen {
		return
	}
	ui.Modal(&m.OverrideRenameModalOpen, "重命名覆写", ui.ModalSpec{
		Description: "修改覆写显示名称，不会影响已绑定的订阅或排序。",
		Width:       420,
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text("覆写名称").FontSize(13).Width(84)
			ui.TextField(&m.OverrideRenameName, "覆写名称", "我的覆写").Grow(1)
		})
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Justify(ui.End).Children(func() {
			m.paintToasts(1)
			if ui.Button("取消").Outline().Clicked() {
				m.OverrideRenameModalOpen = false
			}
			if ui.Button("保存名称").Primary().Clicked() {
				name := strings.TrimSpace(m.OverrideRenameName)
				if name == "" {
					ui.After(func() { m.Toaster.Show("名称无效", "覆写名称不能为空。", ui.ToastError) })
					return
				}
				if err := m.App.RenameOverride(m.OverrideRenameID, name); err != nil {
					ui.After(func() { m.Toaster.Show("重命名失败", err.Error(), ui.ToastError) })
					return
				}
				m.OverrideRenameModalOpen = false
				m.Toaster.Show("已重命名", name, ui.ToastSuccess)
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

	ui.Modal(&m.ProfileOverridesModalOpen, "订阅覆写绑定", ui.ModalSpec{
		Description: "勾选并排序绑定到此订阅的 YAML 覆写，按从上到下的顺序在全局覆写之后应用。",
		Width:       560,
	}, func() {
		ui.Column().FillWidth().Gap(10).Children(func() {
			ui.Text(target.Name).FontSize(13).Bold().Ellipsis().FillWidth()

			if len(m.App.Cfg.Overrides) == 0 {
				ui.Paragraph("当前还没有任何覆写配置。请先前往左侧「覆写」页面新建或导入 YAML 覆写。", 2).
					Muted().FillWidth()
				return
			}

			if len(target.Overrides) > 0 {
				ui.Column().FillWidth().Gap(6).Children(func() {
					ui.Text("已绑定顺序（低 → 高）").FontSize(12).Bold()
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
									ui.Text("全局已含").FontSize(10).Muted().
										PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
								}
								if ui.Button("弹窗上移 " + name).Outline().XSmall().Icon(IconArrowUp).IconOnly().Disabled(i == 0).Clicked() {
									ui.After(func() {
										if err := m.App.MoveProfileOverride(target.ID, id, -1); err != nil {
											m.Toaster.Show("调整顺序失败", err.Error(), ui.ToastError)
										}
									})
								}
								if ui.Button("弹窗下移 " + name).Outline().XSmall().Icon(IconArrowDown).IconOnly().Disabled(i == last).Clicked() {
									ui.After(func() {
										if err := m.App.MoveProfileOverride(target.ID, id, 1); err != nil {
											m.Toaster.Show("调整顺序失败", err.Error(), ui.ToastError)
										}
									})
								}
								if ui.Button("弹窗移除 " + name).Ghost().XSmall().Icon(IconClose).IconOnly().Clicked() {
									ui.After(func() {
										next := removeStringCopy(target.Overrides, id)
										if err := m.App.SetProfileOverrides(target.ID, next); err != nil {
											m.Toaster.Show("解除绑定失败", err.Error(), ui.ToastError)
										}
									})
								}
							})
					}
				})
			}

			ui.Column().FillWidth().Gap(6).Children(func() {
				ui.Text("可选覆写").FontSize(12).Bold()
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
											m.Toaster.Show("更新覆写绑定失败", err.Error(), ui.ToastError)
										}
									})
								}
								if globalSet[item.ID] {
									ui.Text("全局").FontSize(10).Muted().
										PadSides(2, 6, 2, 6).Radius(5).Background(theme.Muted)
								}
								if !item.Enabled {
									ui.Text("已禁用").FontSize(10).Muted().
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
			if ui.Button("前往覆写页").Outline().Clicked() {
				m.ProfileOverridesModalOpen = false
				m.Page = config.PageOverrides
			}
			if ui.Button("完成").Primary().Clicked() {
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
