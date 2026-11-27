package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/mihomo"
	"shine/internal/state"
)

var logLevelChoices = []string{"All", "Info", "Warning", "Error", "Debug"}

func (m *Model) pageLogs(c ui.C) {
	theme := c.Theme()
	subtitle := fmt.Sprintf("%d buffered lines · Streaming %s", len(m.App.Logs), m.App.EffectiveLogLevel())

	pageHeader(c, "Logs", subtitle, func() {
		pauseLabel := "Pause"
		if m.App.LogsPaused {
			pauseLabel = "Resume"
		}
		if ui.Button(c, pauseLabel).Outline().Small().Clicked() {
			m.App.LogsPaused = !m.App.LogsPaused
		}
		if ui.Button(c, "Clear").DestructiveOutline().Small().Clicked() {
			m.App.Logs = nil
		}
	})

	ui.Column(c).Grow(1).FillWidth().Pad(16).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.Choice(c, &m.LogLevel, logLevelChoices, nil)
			ui.TextField(c, &m.LogSearch, "Filter logs", "Search log payload...").
				Icon(IconSearch).Grow(1)
		})

		filtered := m.filteredLogs()
		if len(filtered) == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Pad(24).Children(func() {
				ui.Icon(c, IconLogs).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(c, "No log entries yet").FontSize(14).Muted()
			})
			return
		}

		ui.Column(c).Grow(1).FillWidth().Radius(10).Background(theme.Card).Border(1, theme.Border).Pad(4).Children(func() {
			ui.List(c, &m.LogList, len(filtered), func(row ui.ListRow) {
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
				row.Element.PadSides(4, 8, 4, 8).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(row.C, ts).FontSize(11).Muted().Mono().Width(64)
					ui.Text(row.C, lvl).FontSize(10).Bold().Color(col).
						PadSides(1, 6, 1, 6).Radius(4).Background(col.WithAlpha(0.14)).Width(58)
					ui.Text(row.C, entry.Payload).FontSize(12).Mono().Ellipsis().Grow(1)
				})
			}).Label("Mihomo logs").Grow(1).FillWidth()
		})
	})
}

func (m *Model) filteredLogs() []mihomo.LogEntry {
	wantLvl := strings.ToLower(m.LogLevel)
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
