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

const (
	connColHost     = 0
	connColChain    = 1
	connColRule     = 2
	connColSpeed    = 3
	connColDownload = 4
	connColUpload   = 5
	connColDuration = 6
)

func (m *Model) pageConnections(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf("↓ %s · ↑ %s · 总计 %s",
		state.FormatSpeed(m.App.TrafficDown),
		state.FormatSpeed(m.App.TrafficUp),
		state.FormatBytes(m.App.TotalDown+m.App.TotalUp),
	)

	pageHeader(c, "连接", subtitle, func() {
		if ui.Button(c, "关闭全部").DestructiveOutline().Small().
			Disabled(len(m.App.ActiveConns) == 0).
			Clicked() {
			m.App.CloseAllConnectionsAsync()
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.Choice(c, &m.ConnTab, connTabs, nil).Shrink(0)
			ui.TextField(c, &m.ConnSearch, "筛选连接", "搜索主机、代理链、规则或进程...").
				Icon(IconSearch).Grow(1).Basis(0)
			ui.Text(c, fmt.Sprintf("显示 %d 条", m.prepareConnRows())).FontSize(12).Muted().Shrink(0)
		})

		if m.ConnRows.Len() == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(c, IconActivity).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(c, "暂无匹配连接").FontSize(14).Muted()
			})
			return
		}

		var cols []ui.TableColumn
		if c.Bounds().Width >= 980 {
			cols = []ui.TableColumn{
				{Title: "主机", Width: 185, Sortable: true},
				{Title: "代理链", Width: 96},
				{Title: "规则", Width: 118},
				{Title: "速率", Width: 124, Sortable: true},
				{Title: "下载", Width: 78, Sortable: true},
				{Title: "上传", Width: 78, Sortable: true},
				{Title: "时长", Width: 76, Sortable: true},
			}
		} else {
			cols = []ui.TableColumn{
				{Title: "主机", Width: 110, Sortable: true},
				{Title: "代理链", Width: 64},
				{Title: "规则", Width: 76},
				{Title: "速率", Width: 90, Sortable: true},
				{Title: "下载", Width: 66, Sortable: true},
				{Title: "上传", Width: 66, Sortable: true},
				{Title: "时长", Width: 68, Sortable: true},
			}
		}
		t := ui.Table(c, &m.ConnTable, ui.TableSpec{
			Columns:     cols,
			FitHeadings: true,
			Striped:     true,
			Source:      &m.ConnRows,
		}).Grow(1).FillWidth()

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

func (m *Model) connectionDetailDrawer(c ui.C) {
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
	ui.Drawer(c, &m.ConnDetailOpen, "连接详情", ui.DrawerSpec{
		Side: ui.DrawerRight,
		Size: 380,
	}, func() {
		ui.Scroll(c).Grow(1).FillWidth().Gap(10).Children(func() {
			detailRow(c, "目标地址", conn.Target())
			detailRow(c, "网络类型", strings.ToUpper(conn.Metadata.Network)+" / "+conn.Metadata.Type)
			detailRow(c, "来源地址", conn.Metadata.SourceIP+":"+conn.Metadata.SourcePort)
			detailRow(c, "目标 IP", conn.Metadata.DestinationIP+":"+conn.Metadata.DestinationPort)
			if conn.Metadata.Process != "" {
				detailRow(c, "进程名", conn.Metadata.Process)
			}
			if conn.Metadata.ProcessPath != "" {
				detailRow(c, "进程路径", conn.Metadata.ProcessPath)
			}
			detailRow(c, "命中规则", conn.Rule+" "+conn.RulePayload)
			detailRow(c, "代理链", strings.Join(conn.Chains, " → "))
			detailRow(c, "实时下载速率", state.FormatSpeed(conn.DownSpeed))
			detailRow(c, "实时上传速率", state.FormatSpeed(conn.UpSpeed))
			detailRow(c, "下载量", state.FormatBytes(conn.Download))
			detailRow(c, "上传量", state.FormatBytes(conn.Upload))
			detailRow(c, "持续时长", state.FormatDurationShort(conn.Start))
		})
	}, func() {
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if m.ConnTab == "活动中" {
				if ui.Button(c, "断开连接").Destructive().Clicked() {
					m.App.CloseConnectionAsync(conn.ID)
					m.ConnDetailOpen = false
				}
			}
			if ui.Button(c, "关闭").Outline().Clicked() {
				m.ConnDetailOpen = false
			}
		})
	})
}

func detailRow(c ui.C, label, val string) {
	theme := c.Theme()
	ui.Column(c.Key("detail-"+label)).FillWidth().Gap(2).PadSides(6, 10, 6, 10).Radius(8).Background(theme.Muted).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		if val == "" {
			val = "-"
		}
		ui.Wrap(c, val).FontSize(12).Mono()
	})
}
