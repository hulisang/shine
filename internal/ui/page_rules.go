package ui

import (
	"fmt"

	"github.com/vivaui/viva/ui"

	"shine/internal/mihomo"
	"shine/internal/state"
)

func (m *Model) pageRules(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf("共 %d 条分流规则", len(m.App.Rules))

	pageHeader(c, "分流规则", subtitle, func() {
		if ui.Button(c, "刷新").Icon(IconRefresh).Outline().Small().Clicked() {
			m.App.RefreshAllAsync()
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(10).Children(func() {
		shown := m.prepareRuleRows()
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.TextField(c, &m.RuleSearch, "筛选规则", "搜索规则类型、域名、IP 段或目标代理...").
				Icon(IconSearch).Grow(1)
			ui.Text(c, fmt.Sprintf("匹配 %d 条", shown)).FontSize(12).Muted()
		})

		if shown == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(c, IconRules).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(c, "暂无匹配规则").FontSize(14).Muted()
			})
			return
		}

		cols := []ui.TableColumn{
			{Title: "类型", Width: 160},
			{Title: "内容", Width: 340},
			{Title: "代理"},
		}
		t := ui.Table(c, &m.RuleTable, ui.TableSpec{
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
