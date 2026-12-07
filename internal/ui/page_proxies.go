package ui

import (
	"fmt"
	"sort"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

var proxySortOptions = []string{"默认", "延迟", "名称"}

func (m *Model) proxySortLabel(opt string) string {
	switch opt {
	case "延迟":
		return m.T("延迟", "Delay")
	case "名称":
		return m.T("名称", "Name")
	default:
		return m.T("默认", "Default")
	}
}

func (m *Model) pageProxies(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf(m.T("模式：%s · %d 个分组", "Mode: %s · %d groups"), m.outboundModeLabel(m.App.EffectiveCoreMode()), len(m.App.ProxyGroups))

	pageHeader(c, m.T("代理组", "Proxies"), subtitle, func() {
		if ui.Button(c, m.T("全部展开", "Expand All")).Outline().Small().Clicked() {
			for _, grp := range m.App.ProxyGroups {
				m.CollapsedGroups[grp.Name] = false
			}
		}
		if ui.Button(c, m.T("全部折叠", "Collapse All")).Outline().Small().Clicked() {
			for _, grp := range m.App.ProxyGroups {
				m.CollapsedGroups[grp.Name] = true
			}
		}
		if ui.Button(c, m.T("刷新", "Refresh")).Icon(IconRefresh).Outline().Small().Clicked() {
			m.App.RefreshAllAsync()
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(12).Children(func() {
		// Search, sort, and unavailable filter toolbar
		ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
			ui.TextField(c, &m.ProxySearch, m.T("搜索代理", "Search proxies"), m.T("筛选代理节点或分组...", "Filter proxy nodes or groups...")).
				Icon(IconSearch).Grow(1).Basis(0)
			ui.Switch(c, &m.ProxyHideUnavailable, m.T("隐藏不可用", "Hide Unavailable")).Small().Shrink(0)
			ui.Choice(c, &m.ProxySort, proxySortOptions, m.proxySortLabel).Shrink(0)
		})

		if len(m.App.ProxyGroups) == 0 {
			m.proxiesEmptyState(c)
			return
		}

		area := ui.Scroll(c).Grow(1).FillWidth().Gap(12).Scrollbars()
		scrollState := area.ScrollState()
		if m.proxyScrollPending {
			scrollState.ScrollTo(m.proxyScrollTarget)
			m.proxyScrollPending = false
		}
		areaWidth := max(c.Bounds().Width-348, float32(360))
		area.Children(func() {
			for _, grp := range m.App.ProxyGroups {
				m.proxyGroupCard(c, grp, areaWidth)
			}
		})
	})

	_ = theme
}

func (m *Model) proxiesEmptyState(c ui.C) {
	theme := c.Theme()
	ui.Column(c).Grow(1).FillWidth().Center().Gap(12).Pad(32).Children(func() {
		ui.Row(c).Size(52, 52).Radius(14).Background(theme.Muted).Center().Children(func() {
			ui.Icon(c, IconProxy).Size(26, 26).Color(theme.Primary)
		})
		ui.Text(c, "暂无可用代理组").FontSize(16).Bold()
		ui.Paragraph(c, "请先启动或连接 Mihomo 内核并启用订阅，即可浏览代理组并测试节点延迟。", 3).
			Muted().TextCenter().MaxWidth(420)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "配置内核").Clicked() {
				m.Page = config.PageMihomo
			}
			if ui.Button(c, "管理订阅").Outline().Clicked() {
				m.Page = config.PageProfiles
			}
		})
	})
}

func (m *Model) proxyGroupCard(c ui.C, grp state.ProxyGroupView, areaWidth float32) {
	theme := c.Theme()
	collapsed := m.CollapsedGroups[grp.Name]
	members := m.filteredSortedMembers(grp)
	if m.ProxySearch != "" && len(members) == 0 && !state.MatchQuery(m.ProxySearch, grp.Name) {
		return
	}

	ui.Column(c.Key("grp-"+grp.Name)).FillWidth().Pad(12).Gap(10).Radius(10).
		Background(theme.Card).Border(1, theme.Border.WithAlpha(0.80)).
		Children(func() {
			// Group header row
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				chev := IconChevronDown
				if collapsed {
					chev = IconChevronRight
				}
				if ui.Button(c, "展开/折叠 "+grp.Name).Ghost().XSmall().Icon(chev).IconOnly().Clicked() {
					m.CollapsedGroups[grp.Name] = !collapsed
				}
				ui.Text(c, grp.Name).FontSize(14).Bold()
				ui.Text(c, grp.Type).FontSize(11).Muted().
					PadSides(2, 7, 2, 7).Radius(5).Background(theme.Muted)
				if grp.Now != "" {
					ui.Text(c, grp.Now).FontSize(11).Color(theme.Primary).
						PadSides(2, 8, 2, 8).Radius(5).Background(theme.Primary.WithAlpha(0.12)).Ellipsis()
				}
				ui.Spacer(c)
				ui.Text(c, fmt.Sprintf("%d", len(members))).FontSize(11).Muted()
				if grp.Now != "" {
					if ui.Button(c, "定位 "+grp.Name).Icon(IconLocate).Ghost().XSmall().IconOnly().Clicked() {
						m.locateSelectedProxy(grp, areaWidth)
					}
				}
				if m.App.TestingGroup == grp.Name {
					ui.Spinner(c)
				}
				if ui.Button(c, "测速 "+grp.Name).Icon(IconZap).Outline().XSmall().
					Disabled(m.App.TestingGroup != "").
					Clicked() {
					m.App.TestGroupDelayAsync(grp.Name)
				}
			})

			if collapsed {
				return
			}

			// Multi-column node cards (Sparkle style)
			ui.Grid(c, 195).FillWidth().Gap(8).Children(func() {
				for _, node := range members {
					m.proxyNodeCard(c, grp, node)
				}
			})
		})
}

func (m *Model) locateSelectedProxy(target state.ProxyGroupView, areaWidth float32) {
	if target.Now == "" {
		return
	}
	m.CollapsedGroups[target.Name] = false
	// If active search hides the currently selected node, clear search so locate always lands on it.
	if m.ProxySearch != "" {
		found := false
		for _, n := range m.filteredSortedMembers(target) {
			if n.Name == target.Now {
				found = true
				break
			}
		}
		if !found {
			m.ProxySearch = ""
		}
	}
	m.ProxyLocateGroup = target.Name
	m.ProxyLocateNode = target.Now

	const (
		groupHeaderH float32 = 52
		groupGap     float32 = 12
		gridGap      float32 = 8
		cardH        float32 = 64
	)
	gridW := max(areaWidth-24, float32(195))
	cols := max(int((gridW+gridGap)/(195+gridGap)), 1)

	var y float32
	for _, grp := range m.App.ProxyGroups {
		members := m.filteredSortedMembers(grp)
		if m.ProxySearch != "" && len(members) == 0 && !state.MatchQuery(m.ProxySearch, grp.Name) {
			continue
		}
		if grp.Name == target.Name {
			nodeIdx := 0
			for i, n := range members {
				if n.Name == target.Now {
					nodeIdx = i
					break
				}
			}
			row := nodeIdx / cols
			y += groupHeaderH + float32(row)*(cardH+gridGap)
			m.proxyScrollTarget = max(y-24, 0)
			m.proxyScrollPending = true
			return
		}
		if m.CollapsedGroups[grp.Name] {
			y += groupHeaderH + groupGap
		} else {
			rows := (len(members) + cols - 1) / cols
			if rows < 1 {
				rows = 1
			}
			y += groupHeaderH + float32(rows)*(cardH+gridGap) + groupGap
		}
	}
}

func (m *Model) proxyNodeCard(c ui.C, grp state.ProxyGroupView, node mihomo.Proxy) {
	theme := c.Theme()
	selected := grp.Now == node.Name
	located := m.ProxyLocateGroup == grp.Name && m.ProxyLocateNode == node.Name
	testing := m.App.TestingProxy == node.Name
	delay := node.LastDelay()
	delayText := "--"
	if delay > 0 {
		delayText = fmt.Sprintf("%d ms", delay)
	}

	bg := theme.Background.Mix(theme.Card, 0.40)
	borderCol := theme.Border.WithAlpha(0.72)
	if selected {
		bg = theme.Primary.Mix(theme.Card, 0.90)
		borderCol = theme.Primary.WithAlpha(0.60)
	}
	if located {
		bg = theme.Primary.Mix(theme.Card, 0.80)
		borderCol = theme.Primary.WithAlpha(0.85)
	}

	nodeKey := grp.Name + "/" + node.Name
	var selectArea ui.Box
	ui.Row(c.Key("node-"+nodeKey)).
		Height(64).
		PadSides(8, 8, 8, 10).
		Gap(6).
		Items(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, borderCol).
		Hover(ui.Look{}.Background(theme.Hover.WithAlpha(0.55)).Border(theme.Primary.WithAlpha(0.45))).
		Transition().
		Children(func() {
			selectArea = ui.Column(c.Key("node-body-"+nodeKey)).
				Grow(1).
				Basis(0).
				Gap(6).
				Hit(ui.ID(c.Key("node-hit-"+nodeKey)), grp.Name+" "+node.Name).
				Children(func() {
					ui.Text(c, node.Name).FontSize(12).Bold().Ellipsis()
					ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
						ui.Text(c, node.Type).FontSize(10).Muted().Ellipsis()
						if node.UDP {
							ui.Text(c, "UDP").FontSize(9).Muted().
								PadSides(1, 5, 1, 5).Radius(4).Background(theme.Muted)
						}
						ui.Spacer(c)
						if testing {
							ui.Spinner(c)
						} else {
							ui.Text(c, delayText).FontSize(11).Bold().Color(DelayColor(*theme, delay)).Mono()
						}
					})
				})
			if ui.Button(c, "测试节点 "+grp.Name+" "+node.Name).Ghost().XSmall().Icon(IconZap).IconOnly().
				Disabled(m.App.TestingProxy != "").
				Clicked() {
				m.App.TestProxyDelayAsync(node.Name)
			}
		})

	if selectArea.Clicked() {
		m.ProxyLocateGroup, m.ProxyLocateNode = "", ""
		if grp.Type == "Selector" || grp.Type == "Fallback" {
			m.App.SelectProxyAsync(grp.Name, node.Name)
		} else {
			m.App.TestProxyDelayAsync(node.Name)
		}
	}
}

func (m *Model) filteredSortedMembers(grp state.ProxyGroupView) []mihomo.Proxy {
	out := make([]mihomo.Proxy, 0, len(grp.Members))
	for _, n := range grp.Members {
		if m.ProxyHideUnavailable && n.IsUnavailable() && n.Name != grp.Now {
			continue
		}
		if state.MatchQuery(m.ProxySearch, n.Name, n.Type) {
			out = append(out, n)
		}
	}
	switch m.ProxySort {
	case "延迟":
		sort.SliceStable(out, func(i, j int) bool {
			di, dj := out[i].LastDelay(), out[j].LastDelay()
			if di <= 0 {
				di = 999999
			}
			if dj <= 0 {
				dj = 999999
			}
			return di < dj
		})
	case "名称":
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].Name < out[j].Name
		})
	}
	return out
}
