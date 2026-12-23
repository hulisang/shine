package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/state"
)

func (m *Model) pageRules() {
	theme := ui.PageTheme()
	subtitle := fmt.Sprintf(m.T("共 %d 条分流规则", "%d routing rules"), len(m.App.Rules))

	pageHeader(m.T("分流规则", "Rules"), subtitle, func() {
		if ui.Button(m.T("刷新", "Refresh")).Icon(IconRefresh).Outline().Small().Clicked() {
			m.App.RefreshAllAsync()
		}
	})

	ui.Column().Grow(1).Basis(0).FillWidth().Pad(16).Gap(10).Children(func() {
		shown := m.prepareRuleRows()
		ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.TextField(&m.RuleSearch, m.T("筛选规则", "Filter rules"), m.T("搜索规则类型、域名、IP 段或目标代理...", "Search rule type, domain, CIDR, or proxy...")).
				Icon(IconSearch).Grow(1).Basis(0)
			ui.Text(fmt.Sprintf(m.T("匹配 %d 条", "%d matched"), shown)).FontSize(12).Muted().Shrink(0)
		})

		if shown == 0 {
			ui.Column().Grow(1).Basis(0).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(IconRules).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(m.T("暂无匹配规则", "No matching rules")).FontSize(14).Muted()
			})
			return
		}

		cols := []ui.TableColumn{
			{Title: m.T("类型", "Type"), Width: 160},
			{Title: m.T("内容", "Payload"), Width: 340},
			{Title: m.T("代理", "Proxy")},
		}
		if ui.PageBounds().Width < 980 {
			cols = []ui.TableColumn{
				{Title: m.T("类型", "Type"), Width: 130},
				{Title: m.T("内容", "Payload"), Width: 240},
				{Title: m.T("代理", "Proxy")},
			}
		}
		ui.Part("rules-scrollbar")
		scrollbarID := ui.ID()
		t := ui.Table(&m.RuleTable, ui.TableSpec{
			Columns:         cols,
			FitHeadings:     true,
			Striped:         true,
			Source:          &m.RuleRows,
			Scrollbar:       scrollbarID,
			ScrollbarLabel:  m.T("分流规则滚动条", "Rules scrollbar"),
			ScrollbarSize:   8,
			ScrollbarGutter: 8,
		}).Label(m.T("分流规则列表", "Routing rules")).Grow(1).Basis(0).FillWidth()

		if row, ok := t.RowClicked(); ok {
			m.RuleTable.Select(row)
		}
	})
}

func (m *Model) prepareRuleRows() int {
	if strings.TrimSpace(m.RuleSearch) == "" {
		m.RuleRows.rows = m.App.Rules
		return len(m.App.Rules)
	}
	out := m.RuleRows.filtered[:0]
	for _, r := range m.App.Rules {
		if state.MatchQuery(m.RuleSearch, r.Type, r.Payload, r.Proxy) {
			out = append(out, r)
		}
	}
	m.RuleRows.filtered = out
	m.RuleRows.rows = out
	return len(out)
}
