package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/mihomo"
	"shine/internal/state"
)

var logLevelChoices = []string{"全部", "信息", "警告", "错误", "调试"}

func (m *Model) logFilterLabel(opt string) string {
	switch opt {
	case "信息":
		return m.T("信息", "Info")
	case "警告":
		return m.T("警告", "Warning")
	case "错误":
		return m.T("错误", "Error")
	case "调试":
		return m.T("调试", "Debug")
	default:
		return m.T("全部", "All")
	}
}

func (m *Model) pageLogs() {
	theme := ui.PageTheme()
	subtitle := fmt.Sprintf(m.T("已缓存 %d 条 · 日志等级：%s", "%d buffered · Level: %s"), len(m.App.Logs), m.logLevelLabelText(m.App.EffectiveLogLevel()))

	pageHeader(m.T("实时日志", "Logs"), subtitle, func() {
		pauseLabel := m.T("暂停", "Pause")
		if m.App.LogsPaused {
			pauseLabel = m.T("继续", "Resume")
		}
		if ui.Button(pauseLabel).Outline().Small().Clicked() {
			m.App.LogsPaused = !m.App.LogsPaused
		}
		if ui.Button(m.T("清空", "Clear")).DangerOutline().Small().Clicked() {
			m.App.Logs = nil
		}
	})

	ui.Column().Grow(1).Basis(0).FillWidth().Pad(16).Gap(10).Children(func() {
		ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.Choice(&m.LogLevel, logLevelChoices, m.logFilterLabel).Shrink(0)
			ui.TextField(&m.LogSearch, m.T("筛选日志", "Filter logs"), m.T("搜索日志内容...", "Search log messages...")).
				Icon(IconSearch).Grow(1).Basis(0)
		})

		filtered := m.filteredLogs()
		if len(filtered) == 0 {
			ui.Column().Grow(1).Basis(0).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(IconLogs).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(m.T("暂无日志记录", "No log entries")).FontSize(14).Muted()
			})
			return
		}

		ui.Column().Grow(1).Basis(0).FillWidth().Radius(10).Background(theme.Card).Border(1, theme.Border).Pad(4).Children(func() {
			ui.List(&m.LogList, len(filtered), func(row ui.ListRow) {
				entry := filtered[row.Index]
				lvl := strings.ToUpper(entry.Type)
				if lvl == "" {
					lvl = "INFO"
				}
				ts := "--:--:--"
				if !entry.Time.IsZero() {
					ts = entry.Time.Format("15:04:05")
				}
				col := LogLevelColor(*theme, entry.Type)
				row.Element.PadSides(4, 12, 4, 8).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(ts).FontSize(11).Muted().Mono().Width(64)
					ui.Text(lvl).FontSize(10).Bold().Color(col).
						PadSides(1, 6, 1, 6).Radius(4).Background(col.WithAlpha(0.14)).Width(58)
					ui.Text(entry.Payload).FontSize(12).Mono().Ellipsis().Grow(1).Basis(0)
				})
			}).Label(m.T("Mihomo 日志", "Mihomo Logs")).
				Grow(1).Basis(0).FillWidth().
				Follow(!m.App.LogsPaused).
				Scrollbars().ScrollbarSize(8).
				ScrollbarLabels(m.T("日志列表滚动条", "Logs scrollbar"), "")
		})
	})
}

func logFilterValue(label string) string {
	switch label {
	case "信息":
		return "info"
	case "警告":
		return "warning"
	case "错误":
		return "error"
	case "调试":
		return "debug"
	default:
		return "all"
	}
}

func (m *Model) filteredLogs() []mihomo.LogEntry {
	wantLvl := logFilterValue(m.LogLevel)
	if wantLvl == "all" && strings.TrimSpace(m.LogSearch) == "" {
		return m.App.Logs
	}
	out := make([]mihomo.LogEntry, 0, len(m.App.Logs))
	for _, e := range m.App.Logs {
		if wantLvl != "all" && strings.ToLower(e.Type) != wantLvl {
			continue
		}
		if state.MatchQuery(m.LogSearch, e.Type, e.Payload) {
			out = append(out, e)
		}
	}
	return out
}
