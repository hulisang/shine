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

func (m *Model) pageProxies() {
	theme := ui.PageTheme()
	subtitle := fmt.Sprintf(m.T("模式：%s · %d 个分组", "Mode: %s · %d groups"), m.outboundModeLabel(m.App.EffectiveCoreMode()), len(m.App.ProxyGroups))

	pageHeader(m.T("代理组", "Proxies"), subtitle, func() {
		if ui.Button(m.T("全部展开", "Expand All")).Outline().Small().Clicked() {
			for _, grp := range m.App.ProxyGroups {
				m.CollapsedGroups[grp.Name] = false
			}
		}
		if ui.Button(m.T("全部折叠", "Collapse All")).Outline().Small().Clicked() {
			for _, grp := range m.App.ProxyGroups {
				m.CollapsedGroups[grp.Name] = true
			}
		}
		if ui.Button(m.T("刷新", "Refresh")).Icon(IconRefresh).Outline().Small().Clicked() {
			m.App.RefreshAllAsync()
		}
	})

	ui.Column().Grow(1).Basis(0).FillWidth().Pad(16).Gap(12).Children(func() {
		// Search, sort, and unavailable filter toolbar
		ui.Row().FillWidth().Gap(12).Items(ui.Center).Children(func() {
			ui.TextField(&m.ProxySearch, m.T("搜索代理", "Search proxies"), m.T("筛选代理节点或分组...", "Filter proxy nodes or groups...")).
				Icon(IconSearch).Grow(1).Basis(0)
			ui.Switch(&m.ProxyHideUnavailable, m.T("隐藏不可用", "Hide Unavailable")).Small().Shrink(0)
			ui.Choice(&m.ProxySort, proxySortOptions, m.proxySortLabel).Shrink(0)
		})

		if len(m.App.ProxyGroups) == 0 {
			m.proxiesEmptyState()
			return
		}

		area := ui.Scroll().Grow(1).Basis(0).FillWidth().Gap(12).
			Scrollbars().ScrollbarSize(8).
			ScrollbarLabels(m.T("代理组滚动条", "Proxies scrollbar"), "")
		scrollState := area.ScrollState()
		if m.proxyScrollPending {
			scrollState.ScrollTo(m.proxyScrollTarget)
			m.proxyScrollPending = false
		}
		areaWidth := max(ui.PageBounds().Width-317, float32(360))
		area.Children(func() {
			for _, grp := range m.App.ProxyGroups {
				m.proxyGroupCard(grp, areaWidth)
			}
		})
	})

	_ = theme
}

func (m *Model) proxiesEmptyState() {
	theme := ui.PageTheme()
	ui.Column().Grow(1).FillWidth().Center().Gap(12).Pad(32).Children(func() {
		ui.Row().Size(52, 52).Radius(14).Background(theme.Muted).Center().Children(func() {
			ui.Icon(IconProxy).Size(26, 26).Color(theme.Primary)
		})
		ui.Text(m.T("暂无可用代理组", "No proxy groups available")).FontSize(16).Bold()
		ui.Paragraph(m.T("请先启动或连接 Mihomo 内核并启用订阅，即可浏览代理组并测试节点延迟。", "Start or connect the Mihomo core and enable a subscription to browse proxy groups and test node latency."), 3).
			Muted().TextCenter().MaxWidth(420)
		ui.Row().Gap(8).Children(func() {
			if ui.Button(m.T("配置内核", "Configure Core")).Primary().Clicked() {
				m.Page = config.PageMihomo
			}
			if ui.Button(m.T("管理订阅", "Manage Profiles")).Outline().Clicked() {
				m.Page = config.PageProfiles
			}
		})
	})
}

func (m *Model) proxyGroupCard(grp state.ProxyGroupView, areaWidth float32) {
	theme := ui.PageTheme()
	collapsed := m.CollapsedGroups[grp.Name]
	members := m.filteredSortedMembers(grp)
	if m.ProxySearch != "" && len(members) == 0 && !state.MatchQuery(m.ProxySearch, grp.Name) {
		return
	}

	ui.Key("grp-" + grp.Name)
	ui.Column().FillWidth().Pad(12).Gap(10).Radius(10).
		Background(theme.Card).Border(1, theme.Border.WithAlpha(0.80)).
		Children(func() {
			// Group header row
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				chev := IconChevronDown
				if collapsed {
					chev = IconChevronRight
				}
				if ui.Button(fmt.Sprintf(m.T("展开/折叠 %s", "Expand or collapse %s"), grp.Name)).Ghost().XSmall().Icon(chev).IconOnly().Clicked() {
					m.CollapsedGroups[grp.Name] = !collapsed
				}
				ui.Text(grp.Name).FontSize(14).Bold()
				ui.Text(grp.Type).FontSize(11).Muted().
					PadSides(2, 7, 2, 7).Radius(5).Background(theme.Muted)
				if grp.Now != "" {
					ui.Text(grp.Now).FontSize(11).Color(theme.Primary).
						PadSides(2, 8, 2, 8).Radius(5).Background(theme.Primary.WithAlpha(0.12)).Ellipsis()
				}
				ui.Spacer()
				ui.Text(fmt.Sprintf("%d", len(members))).FontSize(11).Muted()
				if grp.Now != "" {
					if ui.Button(fmt.Sprintf(m.T("定位 %s", "Locate %s"), grp.Name)).Icon(IconLocate).Ghost().XSmall().IconOnly().Clicked() {
						m.locateSelectedProxy(grp, areaWidth)
					}
				}
				if m.App.TestingGroup == grp.Name {
					ui.Spinner()
				}
				if ui.Button(fmt.Sprintf(m.T("测速 %s", "Speed test %s"), grp.Name)).Icon(IconZap).Outline().XSmall().
					Disabled(m.App.TestingGroup != "").
					Clicked() {
					m.App.TestGroupDelayAsync(grp.Name)
				}
			})

			if collapsed {
				return
			}

			// Multi-column node cards (Sparkle style)
			ui.Grid(195).FillWidth().Gap(8).Children(func() {
				for _, node := range members {
					m.proxyNodeCard(grp, node)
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

func (m *Model) proxyNodeCard(grp state.ProxyGroupView, node mihomo.Proxy) {
	theme := ui.PageTheme()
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
	ui.Key("node-" + nodeKey)
	ui.Row().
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
			ui.Key("node-hit-" + nodeKey)
			hitID := ui.ID()
			ui.Key("node-body-" + nodeKey)
			selectArea = ui.Column().
				Grow(1).
				Basis(0).
				Gap(6).
				Hit(hitID, grp.Name+" "+node.Name).
				Children(func() {
					ui.Text(node.Name).FontSize(12).Bold().Ellipsis()
					ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
						ui.Text(node.Type).FontSize(10).Muted().Ellipsis()
						if node.UDP {
							ui.Text("UDP").FontSize(9).Muted().
								PadSides(1, 5, 1, 5).Radius(4).Background(theme.Muted)
						}
						ui.Spacer()
						if testing {
							ui.Spinner()
						} else {
							ui.Text(delayText).FontSize(11).Bold().Color(DelayColor(*theme, delay)).Mono()
						}
					})
				})
			if ui.Button(fmt.Sprintf(m.T("测试节点 %s %s", "Test node %s %s"), grp.Name, node.Name)).Ghost().XSmall().Icon(IconZap).IconOnly().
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
