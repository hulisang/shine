package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/ui"

	"shine/internal/mihomo"
	"shine/internal/state"
)

var connTabs = []string{"Active", "Closed"}

func (m *Model) pageConnections(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf("↓ %s · ↑ %s · Total %s",
		state.FormatSpeed(m.App.TrafficDown),
		state.FormatSpeed(m.App.TrafficUp),
		state.FormatBytes(m.App.TotalDown+m.App.TotalUp),
	)

	pageHeader(c, "Connections", subtitle, func() {
		if ui.Button(c, "Close All").DestructiveOutline().Small().
			Disabled(len(m.App.ActiveConns) == 0).
			Clicked() {
			m.App.CloseAllConnectionsAsync()
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.Choice(c, &m.ConnTab, connTabs, nil)
			ui.TextField(c, &m.ConnSearch, "Filter connections", "Search host, chain, rule, or process...").
				Icon(IconSearch).Grow(1)
			ui.Text(c, fmt.Sprintf("%d shown", m.prepareConnRows())).FontSize(12).Muted()
		})

		if m.ConnRows.Len() == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(c, IconActivity).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(c, "No matching connections").FontSize(14).Muted()
			})
			return
		}

		cols := []components.TableColumn{
			{Width: 240},
			{Width: 130},
			{Width: 160},
			{Width: 90},
			{Width: 90},
			{},
		}
		t := ui.Table(c, &m.ConnTable, ui.TableSpec{
			Headers:     []string{"Host", "Chain", "Rule", "Download", "Upload", "Age"},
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
	if m.ConnTab == "Closed" {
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
	ui.Drawer(c, &m.ConnDetailOpen, "Connection Details", ui.DrawerSpec{
		Side: ui.DrawerRight,
		Size: 380,
	}, func() {
		ui.Scroll(c).Grow(1).FillWidth().Gap(10).Children(func() {
			detailRow(c, "Target", conn.Target())
			detailRow(c, "Network", strings.ToUpper(conn.Metadata.Network)+" / "+conn.Metadata.Type)
			detailRow(c, "Source", conn.Metadata.SourceIP+":"+conn.Metadata.SourcePort)
			detailRow(c, "Destination IP", conn.Metadata.DestinationIP+":"+conn.Metadata.DestinationPort)
			if conn.Metadata.Process != "" {
				detailRow(c, "Process", conn.Metadata.Process)
			}
			if conn.Metadata.ProcessPath != "" {
				detailRow(c, "Process Path", conn.Metadata.ProcessPath)
			}
			detailRow(c, "Rule", conn.Rule+" "+conn.RulePayload)
			detailRow(c, "Chains", strings.Join(conn.Chains, " → "))
			detailRow(c, "Download", state.FormatBytes(conn.Download))
			detailRow(c, "Upload", state.FormatBytes(conn.Upload))
			detailRow(c, "Age", state.FormatDurationShort(conn.Start))
		})
	}, func() {
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if m.ConnTab == "Active" {
				if ui.Button(c, "Close Connection").Destructive().Clicked() {
					m.App.CloseConnectionAsync(conn.ID)
					m.ConnDetailOpen = false
				}
			}
			if ui.Button(c, "Dismiss").Outline().Clicked() {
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
