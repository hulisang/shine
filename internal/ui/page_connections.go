package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/mihomo"
	"shine/internal/state"
)

var connTabs = []string{"活动中", "已关闭"}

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
			ui.Choice(c, &m.ConnTab, connTabs, nil)
			ui.TextField(c, &m.ConnSearch, "筛选连接", "搜索主机、代理链、规则或进程...").
				Icon(IconSearch).Grow(1)
			ui.Text(c, fmt.Sprintf("显示 %d 条", m.prepareConnRows())).FontSize(12).Muted()
		})

		if m.ConnRows.Len() == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(c, IconActivity).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(c, "暂无匹配连接").FontSize(14).Muted()
			})
			return
		}

		cols := []ui.TableColumn{
			{Title: "主机", Width: 240},
			{Title: "代理链", Width: 130},
			{Title: "规则", Width: 160},
			{Title: "下载", Width: 90},
			{Title: "上传", Width: 90},
			{Title: "时长"},
		}
		t := ui.Table(c, &m.ConnTable, ui.TableSpec{
			Columns:     cols,
			FitHeadings: true,
			Striped:     true,
			Source:      &m.ConnRows,
		}).Grow(1).FillWidth()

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
	return len(out)
}

func (m *Model) connectionDetailDrawer(c ui.C) {
	if !m.ConnDetailOpen {
		return
	}
	conn := m.ConnDetailTarget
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
