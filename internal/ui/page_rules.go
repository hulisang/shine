package ui

import (
	"fmt"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/ui"

	"shine/internal/mihomo"
	"shine/internal/state"
)

func (m *Model) pageRules(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf("%d total routing rules", len(m.App.Rules))

	pageHeader(c, "Rules", subtitle, func() {
		if ui.Button(c, "Refresh").Icon(IconRefresh).Outline().Small().Clicked() {
			m.App.RefreshAllAsync()
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(10).Children(func() {
		shown := m.prepareRuleRows()
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.TextField(c, &m.RuleSearch, "Filter rules", "Search rule type, domain, IP CIDR, or target proxy...").
				Icon(IconSearch).Grow(1)
			ui.Text(c, fmt.Sprintf("%d matched", shown)).FontSize(12).Muted()
		})

		if shown == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(c, IconRules).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(c, "No matching rules").FontSize(14).Muted()
			})
			return
		}

		cols := []components.TableColumn{
			{Width: 160},
			{Width: 340},
			{},
		}
		t := ui.Table(c, &m.RuleTable, ui.TableSpec{
			Headers:     []string{"Type", "Payload", "Proxy"},
			Columns:     cols,
			FitHeadings: true,
			Striped:     true,
			Source:      &m.RuleRows,
		}).Grow(1).FillWidth()

		if row, ok := t.RowClicked(); ok {
			m.RuleTable.Select(row)
		}
	})
}

func (m *Model) prepareRuleRows() int {
	out := make([]mihomo.Rule, 0, len(m.App.Rules))
	for _, r := range m.App.Rules {
		if state.MatchQuery(m.RuleSearch, r.Type, r.Payload, r.Proxy) {
			out = append(out, r)
		}
	}
	m.RuleRows.rows = out
	return len(out)
}
