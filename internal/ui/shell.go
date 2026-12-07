package ui

import (
	"fmt"
	"time"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/chart"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

var outboundModeValues = []string{"rule", "global", "direct"}

func (m *Model) outboundModeLabel(mode string) string {
	switch mode {
	case "global":
		return m.T("全局", "Global")
	case "direct":
		return m.T("直连", "Direct")
	default:
		return m.T("规则", "Rule")
	}
}

func (m *Model) coreStateText(st mihomo.CoreState) string {
	switch st {
	case mihomo.StateRunning:
		return m.T("运行中", "Running")
	case mihomo.StateExternal:
		return m.T("外部内核", "External")
	case mihomo.StateStarting:
		return m.T("启动中", "Starting")
	case mihomo.StateStopping:
		return m.T("停止中", "Stopping")
	case mihomo.StateError:
		return m.T("异常", "Error")
	default:
		return m.T("已停止", "Stopped")
	}
}

// View renders the entire Shine application window (Sparkle-inspired 2-column layout).
func (m *Model) View(c ui.C) {
	theme := c.Theme()

	ui.Column(c).Fill().Background(theme.Background).Children(func() {
		m.titlebar(c)
		ui.Divider(c)
		ui.Row(c).Grow(1).FillWidth().Children(func() {
			m.sidebar(c)
			ui.Column(c).Width(1).FillHeight().Background(theme.Border.WithAlpha(0.75))
			m.mainContent(c)
		})
		if !m.EditModalOpen && !m.ScheduleModalOpen && !m.OverrideRenameModalOpen && !m.ProfileOverridesModalOpen && !m.WebDAVRestoreModal {
			m.paintToasts(c, components.ToastQueueLimit)
		}
	})

	m.profileEditModal(c)
	m.profileScheduleModal(c)
	m.profileOverridesModal(c)
	m.overrideRenameModal(c)
	m.webdavRestoreModal(c)
	m.connectionDetailDrawer(c)
}

// paintToasts keeps Viva's timing and deduplication, but declares regular layout
// rows rather than painting a stack over the page and its popups.
func (m *Model) paintToasts(c ui.C, limit int) {
	t := &m.Toaster
	if t.Len() == 0 {
		return
	}
	canvas, theme := c.Canvas(), c.Theme()
	now := time.Unix(0, 0).Add(canvas.Now())
	// These identities are only used by this toaster's private lifetime queue.
	t.SetScope(gfx.Item(1).Scope())
	queue := t.QueuePtr()
	for id, ok := queue.Expire(now); ok; id, ok = queue.Expire(now) {
		n, _ := id.In(t.GetScope())
		t.Close(ui.ToastID(n / 3))
	}
	for t.Len() > components.ToastQueueLimit {
		t.Close(ui.ToastID(t.GetToasts()[0].GetN()))
	}
	toasts := t.GetToasts()
	if len(toasts) == 0 {
		return
	}
	for i := range toasts {
		item := &toasts[i]
		if !item.GetShown() {
			queue.Add(t.ID(item.GetN()), now, item.Kind == ui.ToastLoading)
			item.SetShown(true)
		}
	}
	var held bool
	notices := ui.Row(c).Gap(8)
	height := float32(40)
	if limit == 1 {
		// The dialog footer shares its single line with Cancel and Save.
		notices.Grow(1).Basis(0)
		height = 32
	} else {
		notices.FillWidth().PadSides(4, 12, 4, 12)
	}
	notices.Children(func() {
		for _, item := range toasts[max(0, len(toasts)-limit):] {
			id := ui.ToastID(item.GetN())
			title, description := item.GetTitle(), item.GetDescription()
			color := theme.Primary
			switch item.Kind {
			case ui.ToastSuccess:
				color = theme.Success
			case ui.ToastWarning:
				color = gfx.RGB24(0xD97706)
			case ui.ToastError:
				color = theme.Danger
			}
			rowID := ui.ID(c.Key(fmt.Sprintf("toast-hit-%d", id)))
			row := ui.Row(c.KeyInt(int(id))).Grow(1).Basis(0).Height(height).Radius(6).
				PadX(8).Gap(8).Items(ui.Center).Background(theme.Popover).Border(1, theme.Border).
				Hit(rowID, title).TabStop(false)
			if description != "" {
				row.Tooltip(description)
			}
			row.Children(func() {
				ui.Row(c).Size(3, 16).Radius(2).Background(color)
				if limit == 1 || description == "" {
					message := title
					if description != "" {
						message += " · " + description
					}
					ui.Text(c, message).Grow(1).Basis(0).FontSize(11).Bold().Ellipsis()
				} else {
					ui.Column(c).Grow(1).Basis(0).Children(func() {
						ui.Text(c, title).FontSize(11).Bold().Ellipsis()
						ui.Text(c, description).FontSize(11).Muted().Ellipsis()
					})
				}
				closeButton := ui.Button(c, "关闭通知").Ghost().XSmall().Icon(IconClose).IconOnly()
				closeID := closeButton.N().ID
				held = held || canvas.Hovered() == rowID || canvas.Hovered() == closeID || canvas.Focused() == closeID
				if closeButton.Clicked() {
					c.After(func() { t.Close(id) })
				}
			})
		}
	})
	if held {
		queue.PauseAll(now)
	} else {
		queue.ResumeAll(now)
	}
	if deadline, ok := queue.NextDeadline(); ok {
		canvas.RequestFrameIn(max(deadline.Sub(now), time.Millisecond))
	}
}

func (m *Model) titlebar(c ui.C) {
	theme := c.Theme()
	lead, trail := c.TitlebarInsets()
	padL := max(lead+12, float32(14))
	padR := max(trail+12, float32(14))

	ui.Row(c).Height(40).FillWidth().
		PadSides(0, padR, 0, padL).
		Gap(10).
		Items(ui.Center).
		Background(theme.Card.Mix(theme.Background, 0.55)).
		MovesWindow().
		Children(func() {
			// Brand icon + title
			ui.Row(c).Size(22, 22).Radius(6).Background(theme.Primary).Center().Children(func() {
				ui.Icon(c, IconSparkle).Size(13, 13).Color(theme.PrimaryForeground)
			})
			ui.Text(c, "Shine").FontSize(14).Bold()
			ui.Text(c, "Mihomo").FontSize(10).Muted().
				PadSides(2, 6, 2, 6).Radius(4).Background(theme.Muted)

			ui.Spacer(c)

			// Core status pill
			statusColor := theme.MutedForeground
			switch m.App.CoreStatus.State {
			case mihomo.StateRunning, mihomo.StateExternal:
				statusColor = theme.Success
			case mihomo.StateError:
				statusColor = theme.Danger
			case mihomo.StateStarting, mihomo.StateStopping:
				statusColor = gfx.RGB24(0xF59E0B)
			}
			ui.Row(c).Gap(6).Items(ui.Center).
				PadSides(3, 10, 3, 8).Radius(12).Background(theme.Card).Border(1, theme.Border.WithAlpha(0.75)).
				Children(func() {
					ui.Row(c).Size(6, 6).Radius(3).Background(statusColor)
					verText := m.coreStateText(m.App.CoreStatus.State)
					if m.App.CoreStatus.Version != "" {
						verText = m.App.CoreStatus.Version
					}
					ui.Text(c, verText).FontSize(11).Color(theme.Foreground).Mono()
				})

			// Quick theme toggle
			themeIcon := IconSun
			themeLabel := m.T("切换浅色主题", "Switch to Light Theme")
			if !m.EffectiveDark() {
				themeIcon = IconMoon
				themeLabel = m.T("切换深色主题", "Switch to Dark Theme")
			}
			if ui.Button(c, themeLabel).Ghost().XSmall().Icon(themeIcon).IconOnly().Clicked() {
				m.ToggleDarkLight()
			}
		})
}

func (m *Model) sidebar(c ui.C) {
	theme := c.Theme()

	ui.Column(c).Width(284).FillHeight().Pad(12).Gap(10).Background(theme.Card.Mix(theme.Background, 0.65)).Children(func() {
		// Sparkle's iconic Outbound Mode Switcher (Rule / Global / Direct)
		curMode := m.App.EffectiveCoreMode()
		if ui.Choice(c, &curMode, outboundModeValues, m.outboundModeLabel).FillWidth().Changed() {
			m.App.SetOutboundMode(curMode)
		}

		// Scrollable 2-column Sparkle feature card grid (drag cards to reorder)
		clear(m.siderCardIDs)
		ui.Scroll(c).Grow(1).FillWidth().Gap(6).Scrollbars().Children(func() {
			order := m.App.Cfg.VisibleSiderCards()
			for i := 0; i < len(order); i += 2 {
				rowKey := fmt.Sprintf("sider-row-%d", i)
				ui.Row(c.Key(rowKey)).FillWidth().Gap(6).Children(func() {
					m.siderCard(c, order[i])
					if i+1 < len(order) {
						m.siderCard(c, order[i+1])
					} else {
						ui.Spacer(c)
					}
				})
			}

			// Sparkle-style Live Traffic Sparkline Card
			m.trafficSparklineCard(c)
		})
	})
}

func (m *Model) acceptSiderDrop(source, target gfx.ID) bool {
	fromID, okFrom := m.siderCardIDs[source]
	toID, okTo := m.siderCardIDs[target]
	return okFrom && okTo && fromID != toID
}

func (m *Model) handleSiderDrop(source, target gfx.ID) {
	fromID, okFrom := m.siderCardIDs[source]
	toID, okTo := m.siderCardIDs[target]
	if !okFrom || !okTo {
		return
	}
	m.updateConfig("保存侧边栏排序失败", func(cfg *config.AppConfig) {
		cfg.MoveSiderCard(fromID, toID)
	})
}

func (m *Model) siderCard(c ui.C, id config.PageID) {
	theme := c.Theme()
	active := m.Page == id
	title, sub, icon, accentOn := m.siderCardInfo(id)
	hitID := ui.ID(c.Key("hit-" + string(id)))
	m.siderCardIDs[hitID] = id

	bg := theme.Card
	borderCol := theme.Border.WithAlpha(0.72)
	titleCol := theme.CardForeground
	subCol := theme.MutedForeground
	iconBg := theme.Muted
	iconCol := theme.MutedForeground

	if active {
		bg = theme.Primary.Mix(theme.Card, 0.90)
		borderCol = theme.Primary.WithAlpha(0.55)
		iconBg = theme.Primary.WithAlpha(0.16)
		iconCol = theme.Primary
	} else if accentOn {
		iconBg = theme.Primary.WithAlpha(0.10)
		iconCol = theme.Primary
	}
	if m.SiderDrag.Dragging() && m.SiderDrag.Target() == hitID {
		borderCol = theme.Primary.WithAlpha(0.7)
		bg = theme.Primary.Mix(theme.Card, 0.84)
	}

	card := ui.Column(c.Key("card-"+string(id))).
		Grow(1).
		Basis(0).
		Height(78).
		Pad(8).
		Gap(2).
		Radius(10).
		Background(bg).
		Border(1, borderCol).
		Hover(ui.Look{}.Background(theme.Hover).Border(theme.Border)).
		Transition().
		Hit(hitID, title).
		DragSource(&m.SiderDrag).
		DropTarget(&m.SiderDrag, m.acceptSiderDrop, m.handleSiderDrop).
		Children(func() {
			ui.Row(c).FillWidth().Height(24).Items(ui.Center).Children(func() {
				ui.Row(c).Size(24, 24).Radius(6).Background(iconBg).Center().Children(func() {
					ui.Icon(c, icon).Size(13, 13).Color(iconCol)
				})
				ui.Spacer(c)
				if id == config.PageSysProxy {
					enabled := m.App.Cfg.SysProxy.Enabled
					if ui.Switch(c, &enabled, "").Small().Label(m.T("切换系统代理", "Toggle System Proxy")).Changed() {
						m.App.ToggleSysProxy()
					}
				} else if id == config.PageTUN {
					enabled := m.App.Cfg.TUN.Enable
					if ui.Switch(c, &enabled, "").Small().Label(m.T("切换虚拟网卡", "Toggle TUN")).Changed() {
						m.TUNEnable = enabled
						m.App.SetTUNEnabled(enabled)
					}
				} else if id == config.PageMihomo {
					dotCol := theme.MutedForeground
					if m.App.CoreStatus.State == mihomo.StateRunning || m.App.CoreStatus.State == mihomo.StateExternal {
						dotCol = theme.Success
					} else if m.App.CoreStatus.State == mihomo.StateError {
						dotCol = theme.Danger
					}
					ui.Row(c).Size(8, 8).Radius(4).Background(dotCol)
				}
			})

			ui.Spacer(c)
			ui.Text(c, title).FontSize(13).Bold().Color(titleCol).Ellipsis()
			ui.Text(c, sub).FontSize(11).Color(subCol).Ellipsis()
		})

	if card.Clicked() {
		m.Page = id
	}
	if id != config.PageSettings {
		ui.ContextMenu(c, card, func(items *ui.MenuItems) {
			if items.Item(m.T("隐藏卡片", "Hide Card")).Clicked() {
				cardID := id
				c.After(func() {
					if m.updateConfig(m.T("保存侧边栏设置失败", "Failed to save sidebar settings"), func(cfg *config.AppConfig) {
						cfg.SetSiderCardHidden(cardID, true)
					}) && m.Page == cardID {
						m.Page = config.PageSettings
					}
				})
			}
			if items.Item(m.T("自定义侧边栏...", "Customize Sidebar...")).Clicked() {
				c.After(func() { m.Page = config.PageSettings })
			}
		})
	}
}

func (m *Model) siderCardInfo(id config.PageID) (title, sub string, icon gfx.Icon, accentOn bool) {
	switch id {
	case config.PageSysProxy:
		proxy := m.App.SystemProxyStatus()
		return m.T("系统代理", "System Proxy"), m.sysProxySummary(proxy), IconGlobe, proxy.Port != 0
	case config.PageTUN:
		tun := m.App.TUNStatus()
		return m.T("虚拟网卡", "TUN Mode"), m.tunSummary(tun), IconShield, tun.Active
	case config.PageMihomo:
		sub = m.coreStateText(m.App.CoreStatus.State)
		if m.App.MemoryInuse > 0 {
			sub = state.FormatBytes(m.App.MemoryInuse)
			accentOn = true
		}
		return m.T("内核设置", "Mihomo Core"), sub, IconCore, accentOn
	case config.PageProfiles:
		sub = fmt.Sprintf(m.T("%d 个订阅", "%d profiles"), len(m.App.Cfg.Profiles))
		if p, ok := m.App.ActiveProfileMeta(); ok {
			sub = p.Name
			accentOn = true
		}
		return m.T("订阅管理", "Profiles"), sub, IconProfiles, accentOn
	case config.PageOverrides:
		activeGlobal, activeProfile := m.activeOverrideCounts()
		totalActive := activeGlobal + activeProfile
		sub = fmt.Sprintf(m.T("%d 个覆写", "%d overrides"), len(m.App.Cfg.Overrides))
		if totalActive > 0 {
			sub = fmt.Sprintf(m.T("%d 个生效中", "%d active"), totalActive)
			accentOn = true
		}
		return m.T("覆写", "Overrides"), sub, IconOverride, accentOn
	case config.PageProxies:
		sub = fmt.Sprintf(m.T("%d 个分组", "%d groups"), len(m.App.ProxyGroups))
		if len(m.App.ProxyGroups) > 0 && m.App.ProxyGroups[0].Now != "" {
			sub = m.App.ProxyGroups[0].Now
			accentOn = true
		}
		return m.T("代理组", "Proxies"), sub, IconProxy, accentOn
	case config.PageRules:
		return m.T("分流规则", "Rules"), fmt.Sprintf(m.T("%d 条规则", "%d rules"), len(m.App.Rules)), IconRules, false
	case config.PageResources:
		return m.T("外部资源", "Resources"), m.resourcesSummary(), IconResources, len(m.App.ProxyProviders)+len(m.App.RuleProviders) > 0
	case config.PageConnections:
		return m.T("连接", "Connections"), fmt.Sprintf(m.T("%d 个活动", "%d active"), len(m.App.ActiveConns)), IconActivity, len(m.App.ActiveConns) > 0
	case config.PageLogs:
		return m.T("日志", "Logs"), fmt.Sprintf(m.T("%d 条日志", "%d entries"), len(m.App.Logs)), IconLogs, false
	case config.PageDNS:
		return "DNS", m.dnsSummary(), IconDNS, m.App.Cfg.DNS.Control && m.App.Cfg.DNS.Enable
	case config.PageSniffer:
		return m.T("域名嗅探", "Sniffer"), m.snifferSummary(), IconSniffer, m.App.Cfg.Sniffer.Control && m.App.Cfg.Sniffer.Enable
	case config.PageSettings:
		return m.T("应用设置", "Settings"), m.themeModeLabel(m.App.Cfg.Theme), IconSettings, false
	default:
		return string(id), "", IconSparkle, false
	}
}

func (m *Model) trafficSparklineCard(c ui.C) {
	theme := c.Theme()

	ui.Column(c).FillWidth().Pad(10).Gap(6).Radius(10).
		Background(theme.Card).Border(1, theme.Border.WithAlpha(0.72)).
		Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, m.T("实时流量", "Traffic")).FontSize(12).Bold()
				ui.Spacer(c)
				ui.Text(c, "↓ "+state.FormatSpeed(m.App.TrafficDown)).FontSize(11).Color(theme.Chart[0]).Mono()
			})
			ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, m.T("总计 ", "Total ")+state.FormatBytes(m.App.TotalDown+m.App.TotalUp)).FontSize(10).Muted()
				ui.Spacer(c)
				ui.Text(c, "↑ "+state.FormatSpeed(m.App.TrafficUp)).FontSize(11).Color(theme.Chart[1]).Mono()
			})
			chart.View(c, m.T("侧边栏流量图", "Sidebar Traffic Chart"), &m.TrafficChart).FillWidth().Height(64)
		})
}

func (m *Model) mainContent(c ui.C) {
	ui.Column(c).Grow(1).Basis(0).FillHeight().Children(func() {
		switch m.Page {
		case config.PageProxies:
			m.pageProxies(c)
		case config.PageProfiles:
			m.pageProfiles(c)
		case config.PageOverrides:
			m.pageOverrides(c)
		case config.PageConnections:
			m.pageConnections(c)
		case config.PageRules:
			m.pageRules(c)
		case config.PageResources:
			m.pageResources(c)
		case config.PageLogs:
			m.pageLogs(c)
		case config.PageSysProxy:
			m.pageSysProxy(c)
		case config.PageTUN:
			m.pageTUN(c)
		case config.PageMihomo:
			m.pageMihomo(c)
		case config.PageDNS:
			m.pageDNS(c)
		case config.PageSniffer:
			m.pageSniffer(c)
		case config.PageSettings:
			m.pageSettings(c)
		default:
			m.pageProxies(c)
		}
	})
}

// pageHeader renders a consistent Sparkle-style header strip across every right-hand view.
func pageHeader(c ui.C, title, subtitle string, actions func()) {
	theme := c.Theme()
	ui.Row(c).FillWidth().PadSides(14, 18, 12, 18).Gap(10).Items(ui.Center).
		Background(theme.Background).
		Children(func() {
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(18).Bold()
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(12).Muted().Ellipsis()
				}
			})
			if actions != nil {
				ui.Row(c).Gap(8).Items(ui.Center).Children(actions)
			}
		})
	ui.Divider(c)
}
