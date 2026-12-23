package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/mihomo"
	"shine/internal/state"
)

var connTabs = []string{"活动中", "已关闭"}

func (m *Model) connTabLabel(tab string) string {
	if tab == "已关闭" {
		return m.T("已关闭", "Closed")
	}
	return m.T("活动中", "Active")
}

const (
	connColHost     = 0
	connColChain    = 1
	connColRule     = 2
	connColSpeed    = 3
	connColDownload = 4
	connColUpload   = 5
	connColDuration = 6
)

func (m *Model) pageConnections() {
	theme := ui.PageTheme()
	subtitle := fmt.Sprintf(m.T("↓ %s · ↑ %s · 总计 %s", "↓ %s · ↑ %s · Total %s"),
		state.FormatSpeed(m.App.TrafficDown),
		state.FormatSpeed(m.App.TrafficUp),
		state.FormatBytes(m.App.TotalDown+m.App.TotalUp),
	)

	pageHeader(m.T("连接", "Connections"), subtitle, func() {
		if ui.Button(m.T("关闭全部", "Close All")).DangerOutline().Small().
			Disabled(len(m.App.ActiveConns) == 0).
			Clicked() {
			m.App.CloseAllConnectionsAsync()
		}
	})

	ui.Column().Grow(1).Basis(0).FillWidth().Pad(16).Gap(10).Children(func() {
		ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.Choice(&m.ConnTab, connTabs, m.connTabLabel).Shrink(0)
			ui.TextField(&m.ConnSearch, m.T("筛选连接", "Filter connections"), m.T("搜索主机、代理链、规则或进程...", "Search host, chain, rule, or process...")).
				Icon(IconSearch).Grow(1).Basis(0)
			ui.Text(fmt.Sprintf(m.T("显示 %d 条", "%d shown"), m.prepareConnRows())).FontSize(12).Muted().Shrink(0)
		})

		if m.ConnRows.Len() == 0 {
			ui.Column().Grow(1).Basis(0).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(IconActivity).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(m.T("暂无匹配连接", "No matching connections")).FontSize(14).Muted()
			})
			return
		}

		var cols []ui.TableColumn
		if ui.PageBounds().Width >= 980 {
			cols = []ui.TableColumn{
				{Title: m.T("主机", "Host"), Width: 185, Sortable: true},
				{Title: m.T("代理链", "Chain"), Width: 96},
				{Title: m.T("规则", "Rule"), Width: 118},
				{Title: m.T("速率", "Speed"), Width: 124, Sortable: true},
				{Title: m.T("下载", "Down"), Width: 78, Sortable: true},
				{Title: m.T("上传", "Up"), Width: 78, Sortable: true},
				{Title: m.T("时长", "Duration"), Width: 76, Sortable: true},
			}
		} else {
			cols = []ui.TableColumn{
				{Title: m.T("主机", "Host"), Width: 110, Sortable: true},
				{Title: m.T("代理链", "Chain"), Width: 64},
				{Title: m.T("规则", "Rule"), Width: 76},
				{Title: m.T("速率", "Speed"), Width: 90, Sortable: true},
				{Title: m.T("下载", "Down"), Width: 66, Sortable: true},
				{Title: m.T("上传", "Up"), Width: 66, Sortable: true},
				{Title: m.T("时长", "Duration"), Width: 68, Sortable: true},
			}
		}
		ui.Part("connections-scrollbar")
		scrollbarID := ui.ID()
		t := ui.Table(&m.ConnTable, ui.TableSpec{
			Columns:        cols,
			FitHeadings:    true,
			Striped:        true,
			Source:         &m.ConnRows,
			Scrollbar:      scrollbarID,
			ScrollbarLabel: m.T("连接列表滚动条", "Connections scrollbar"),
			ScrollbarSize:  8,
		}).Label(m.T("连接列表", "Connections")).Grow(1).Basis(0).FillWidth()

		if col, ok := t.HeaderClicked(); ok {
			m.ConnTable.SortBy(col)
			m.sortConnRows()
		}
		if row, ok := t.RowClicked(); ok && row >= 0 && row < len(m.ConnRows.rows) {
			m.ConnTable.Select(row)
			m.ConnDetailTarget = m.ConnRows.rows[row]
			m.ConnDetailOpen = true
		}
	})
}

func (m *Model) prepareConnRows() int {
	src := m.App.ActiveConns
	if m.ConnTab == "已关闭" {
		src = m.App.ClosedConns
	}
	out := make([]mihomo.Connection, 0, len(src))
	for _, conn := range src {
		chain := ""
		if len(conn.Chains) > 0 {
			chain = strings.Join(conn.Chains, " > ")
		}
		if state.MatchQuery(m.ConnSearch, conn.Target(), chain, conn.Rule, conn.RulePayload, conn.Metadata.Process) {
			out = append(out, conn)
		}
	}
	m.ConnRows.rows = out
	m.ConnRows.lang = m.Lang()
	m.sortConnRows()
	return len(m.ConnRows.rows)
}

func (m *Model) sortConnRows() {
	col, desc, ok := m.ConnTable.Sort()
	if !ok || len(m.ConnRows.rows) < 2 {
		return
	}
	rows := m.ConnRows.rows
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		var cmp int
		switch col {
		case connColHost:
			ha, hb := strings.ToLower(a.Target()), strings.ToLower(b.Target())
			cmp = strings.Compare(ha, hb)
		case connColSpeed:
			sa, sb := a.DownSpeed+a.UpSpeed, b.DownSpeed+b.UpSpeed
			cmp = compareInt64(sa, sb)
			if cmp == 0 {
				cmp = compareInt64(a.DownSpeed, b.DownSpeed)
			}
		case connColDownload:
			cmp = compareInt64(a.Download, b.Download)
		case connColUpload:
			cmp = compareInt64(a.Upload, b.Upload)
		case connColDuration:
			// Duration increases as Start gets older: newer Start = shorter duration.
			switch {
			case a.Start.After(b.Start):
				cmp = -1
			case a.Start.Before(b.Start):
				cmp = 1
			}
		default:
			return false
		}
		if cmp == 0 {
			cmp = strings.Compare(a.ID, b.ID)
		}
		if desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func (m *Model) connectionDetailDrawer() {
	if !m.ConnDetailOpen {
		return
	}
	conn := m.ConnDetailTarget
	// Refresh from live active connections when open so real-time speeds & totals update.
	if m.ConnTab == "活动中" {
		for _, live := range m.App.ActiveConns {
			if live.ID == conn.ID {
				conn = live
				m.ConnDetailTarget = live
				break
			}
		}
	}
	ui.Drawer(&m.ConnDetailOpen, m.T("连接详情", "Connection Details"), ui.DrawerSpec{
		Side: ui.DrawerRight,
		Size: 380,
	}, func() {
		ui.Scroll().Grow(1).FillWidth().Gap(10).Children(func() {
			detailRow(m.T("目标地址", "Target"), conn.Target())
			detailRow(m.T("网络类型", "Network"), strings.ToUpper(conn.Metadata.Network)+" / "+conn.Metadata.Type)
			detailRow(m.T("来源地址", "Source"), conn.Metadata.SourceIP+":"+conn.Metadata.SourcePort)
			detailRow(m.T("目标 IP", "Destination IP"), conn.Metadata.DestinationIP+":"+conn.Metadata.DestinationPort)
			if conn.Metadata.Process != "" {
				detailRow(m.T("进程名", "Process"), conn.Metadata.Process)
			}
			if conn.Metadata.ProcessPath != "" {
				detailRow(m.T("进程路径", "Process Path"), conn.Metadata.ProcessPath)
			}
			detailRow(m.T("命中规则", "Rule"), conn.Rule+" "+conn.RulePayload)
			detailRow(m.T("代理链", "Chain"), strings.Join(conn.Chains, " → "))
			detailRow(m.T("实时下载速率", "Download Speed"), state.FormatSpeed(conn.DownSpeed))
			detailRow(m.T("实时上传速率", "Upload Speed"), state.FormatSpeed(conn.UpSpeed))
			detailRow(m.T("下载量", "Downloaded"), state.FormatBytes(conn.Download))
			detailRow(m.T("上传量", "Uploaded"), state.FormatBytes(conn.Upload))
			detailRow(m.T("持续时长", "Duration"), state.FormatDurationShort(conn.Start, m.Lang()))
		})
	}, func() {
		ui.Row().Gap(8).Justify(ui.End).Children(func() {
			if m.ConnTab == "活动中" {
				if ui.Button(m.T("断开连接", "Disconnect")).Danger().Clicked() {
					m.App.CloseConnectionAsync(conn.ID)
					m.ConnDetailOpen = false
				}
			}
			if ui.Button(m.T("关闭", "Close")).Outline().Clicked() {
				m.ConnDetailOpen = false
			}
		})
	})
}

func detailRow(label, val string) {
	theme := ui.PageTheme()
	ui.Key("detail-" + label)
	ui.Column().FillWidth().Gap(2).PadSides(6, 10, 6, 10).Radius(8).Background(theme.Muted).Children(func() {
		ui.Text(label).FontSize(11).Muted()
		if val == "" {
			val = "-"
		}
		ui.Wrap(val).FontSize(12).Mono()
	})
}
