package ui

import (
	"fmt"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/chart"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

var outboundModeLabels = []string{"Rule", "Global", "Direct"}

// View renders the entire Shine application window (Sparkle-inspired 2-column layout).
func (m *Model) View(c ui.C) {
	theme := c.Theme()

	ui.Column(c).Fill().Background(theme.Background).Children(func() {
		m.titlebar(c)
		ui.Divider(c)
		ui.Row(c).Grow(1).FillWidth().Children(func() {
			m.sidebar(c)
			ui.Column(c).Width(1).FillHeight().Background(theme.Border)
			m.mainContent(c)
		})
	})

	// Modals & Drawers
	m.profileEditModal(c)
	m.connectionDetailDrawer(c)

	// Toasts must be declared last so they render above everything.
	m.paintToasts(c)
}

func (m *Model) paintToasts(c ui.C) {
	toasts := m.Toaster.GetToasts()
	if len(toasts) == 0 {
		return
	}
	// Use Viva's expanded stack spacing and keep the newest cards that fit.
	const inset, gap = 16, 12
	viewport, theme := c.Bounds(), c.Theme()
	remaining := viewport.Height - 2*inset
	first := len(toasts)
	for first > 0 && len(toasts)-first < components.ToastQueueLimit {
		item := &toasts[first-1]
		height := components.ToastHeight(c.Canvas(), *theme, viewport, components.ToastSnapshot{
			Description: item.GetDescription(), Type: item.Kind,
		}, components.ToastOptions{})
		if first < len(toasts) && height > remaining {
			break
		}
		remaining -= height + gap
		first--
	}
	for i := first - 1; i >= 0; i-- {
		m.Toaster.Close(ui.ToastID(toasts[i].GetN()))
	}
	m.Toaster.Expanded = true
	// Viva slides each toast by its own height, which can put simultaneous
	// notifications out of bounds on entry and over one another on exit.
	motion := theme.Transition
	theme.Transition.Duration = 0
	ui.Toasts(c, &m.Toaster)
	theme.Transition = motion
}

func (m *Model) titlebar(c ui.C) {
	theme := c.Theme()
	lead, trail := app.TitlebarInsets()
	padL := max(lead+12, float32(14))
	padR := max(trail+12, float32(14))

	ui.Row(c).Height(40).FillWidth().
		PadSides(0, padR, 0, padL).
		Gap(10).
		Items(ui.Center).
		Background(theme.Card).
		MovesWindow().
		Children(func() {
			// Brand icon + title
			ui.Row(c).Size(24, 24).Radius(6).Background(theme.Primary).Center().Children(func() {
				ui.Icon(c, IconSparkle).Size(14, 14).Color(theme.PrimaryForeground)
			})
			ui.Text(c, "Shine").FontSize(14).Bold()
			ui.Text(c, "Mihomo").FontSize(11).Muted().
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
				PadSides(4, 10, 4, 8).Radius(12).Background(theme.Muted).
				Children(func() {
					ui.Row(c).Size(7, 7).Radius(4).Background(statusColor)
					verText := coreStateLabel(m.App.CoreStatus.State)
					if m.App.CoreStatus.Version != "" {
						verText = m.App.CoreStatus.Version
					}
					ui.Text(c, verText).FontSize(11).Color(theme.Foreground)
				})

			// Quick theme toggle
			themeIcon := IconSun
			themeLabel := "Switch to light theme"
			if m.App.Cfg.Theme == config.ThemeLight {
				themeIcon = IconMoon
				themeLabel = "Switch to dark theme"
			}
			if ui.Button(c, themeLabel).Ghost().XSmall().Icon(themeIcon).IconOnly().Clicked() {
				m.ToggleDarkLight()
			}
		})
}

func (m *Model) sidebar(c ui.C) {
	theme := c.Theme()

	ui.Column(c).Width(284).FillHeight().Pad(12).Gap(10).Background(theme.Background).Children(func() {
		// Sparkle's iconic Outbound Mode Switcher (Rule / Global / Direct)
		curMode := modeDisplayName(m.App.Cfg.Core.Mode)
		if ui.Choice(c, &curMode, outboundModeLabels, nil).FillWidth().Changed() {
			m.App.SetOutboundMode(modeFromDisplay(curMode))
		}

		// Scrollable 2-column Sparkle feature card grid
		ui.Scroll(c).Grow(1).FillWidth().Gap(8).Scrollbars().Children(func() {
			order := m.App.Cfg.SiderOrder
			for i := 0; i < len(order); i += 2 {
				rowKey := fmt.Sprintf("sider-row-%d", i)
				ui.Row(c.Key(rowKey)).FillWidth().Gap(8).Children(func() {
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

func (m *Model) siderCard(c ui.C, id config.PageID) {
	theme := c.Theme()
	active := m.Page == id
	title, sub, icon, accentOn := m.siderCardInfo(id)

	bg := theme.Card
	borderCol := theme.Border
	titleCol := theme.CardForeground
	subCol := theme.MutedForeground
	iconBg := theme.Muted
	iconCol := theme.Foreground

	if active {
		bg = theme.Primary.Mix(theme.Card, 0.84)
		borderCol = theme.Primary
		iconBg = theme.Primary
		iconCol = theme.PrimaryForeground
	} else if accentOn {
		iconBg = theme.Primary.WithAlpha(0.18)
		iconCol = theme.Primary
	}

	card := ui.Column(c.Key("card-"+string(id))).
		Grow(1).
		Basis(0).
		Height(94).
		Pad(10).
		Gap(4).
		Radius(12).
		Background(bg).
		Border(1, borderCol).
		Hover(ui.Look{}.Border(theme.Primary.WithAlpha(0.6))).
		Transition().
		Hit(ui.ID(c.Key("hit-"+string(id))), title).
		Children(func() {
			ui.Row(c).FillWidth().Height(26).Items(ui.Center).Children(func() {
				ui.Row(c).Size(26, 26).Radius(7).Background(iconBg).Center().Children(func() {
					ui.Icon(c, icon).Size(14, 14).Color(iconCol)
				})
				ui.Spacer(c)
				if id == config.PageSysProxy {
					enabled := m.App.Cfg.SysProxy.Enabled
					if ui.Switch(c, &enabled, "").Small().Label("Toggle system proxy").Changed() {
						m.App.ToggleSysProxy()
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
}

func (m *Model) siderCardInfo(id config.PageID) (title, sub string, icon gfx.Icon, accentOn bool) {
	switch id {
	case config.PageSysProxy:
		proxy := m.App.SystemProxyStatus()
		return "SysProxy", m.sysProxySummary(proxy), IconGlobe, proxy.Port != 0
	case config.PageMihomo:
		sub = coreStateLabel(m.App.CoreStatus.State)
		if m.App.MemoryInuse > 0 {
			sub = state.FormatBytes(m.App.MemoryInuse)
			accentOn = true
		}
		return "Mihomo", sub, IconCore, accentOn
	case config.PageProfiles:
		sub = fmt.Sprintf("%d profiles", len(m.App.Cfg.Profiles))
		if p, ok := m.App.ActiveProfileMeta(); ok {
			sub = p.Name
			accentOn = true
		}
		return "Profiles", sub, IconProfiles, accentOn
	case config.PageProxies:
		sub = fmt.Sprintf("%d groups", len(m.App.ProxyGroups))
		if len(m.App.ProxyGroups) > 0 && m.App.ProxyGroups[0].Now != "" {
			sub = m.App.ProxyGroups[0].Now
			accentOn = true
		}
		return "Proxies", sub, IconProxy, accentOn
	case config.PageRules:
		return "Rules", fmt.Sprintf("%d rules", len(m.App.Rules)), IconRules, false
	case config.PageConnections:
		return "Connections", fmt.Sprintf("%d active", len(m.App.ActiveConns)), IconActivity, len(m.App.ActiveConns) > 0
	case config.PageLogs:
		return "Logs", fmt.Sprintf("%d lines", len(m.App.Logs)), IconLogs, false
	case config.PageSettings:
		return "Settings", string(m.App.Cfg.Theme), IconSettings, false
	default:
		return string(id), "", IconSparkle, false
	}
}

func (m *Model) trafficSparklineCard(c ui.C) {
	theme := c.Theme()

	ui.Column(c).FillWidth().Pad(10).Gap(6).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, "Traffic").FontSize(12).Bold()
				ui.Spacer(c)
				ui.Text(c, "↓ "+state.FormatSpeed(m.App.TrafficDown)).FontSize(11).Color(theme.Chart[0]).Mono()
			})
			ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, "Total "+state.FormatBytes(m.App.TotalDown+m.App.TotalUp)).FontSize(10).Muted()
				ui.Spacer(c)
				ui.Text(c, "↑ "+state.FormatSpeed(m.App.TrafficUp)).FontSize(11).Color(theme.Chart[1]).Mono()
			})
			chart.View(c, "Sidebar traffic chart", &m.TrafficChart).FillWidth().Height(64)
		})
}

func (m *Model) mainContent(c ui.C) {
	ui.Column(c).Grow(1).Basis(0).FillHeight().Children(func() {
		switch m.Page {
		case config.PageProxies:
			m.pageProxies(c)
		case config.PageProfiles:
			m.pageProfiles(c)
		case config.PageConnections:
			m.pageConnections(c)
		case config.PageRules:
			m.pageRules(c)
		case config.PageLogs:
			m.pageLogs(c)
		case config.PageSysProxy:
			m.pageSysProxy(c)
		case config.PageMihomo:
			m.pageMihomo(c)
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
