package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/state"
)

func (m *Model) sysProxySummary(proxy state.SysProxyStatus) string {
	switch {
	case proxy.RecoveryPending:
		return "Recovery pending"
	case proxy.Port != 0:
		return fmt.Sprintf("Port %d", proxy.Port)
	case m.App.Cfg.SysProxy.Enabled:
		return "Waiting for core"
	default:
		return "Off"
	}
}

func (m *Model) pageSysProxy(c ui.C) {
	theme := c.Theme()
	proxy := m.App.SystemProxyStatus()
	pageHeader(c, "System Proxy", m.sysProxySummary(proxy), func() {
		if ui.Button(c, "Reset Defaults").Outline().Small().Clicked() {
			def := config.DefaultBypass()
			m.SysProxyHost = "127.0.0.1"
			m.SysProxyBypass = strings.Join(def, "\n")
			m.App.SaveSysProxySettings(m.SysProxyHost, def)
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Master enable card
		ui.Row(c).FillWidth().Pad(14).Gap(12).Radius(12).Items(ui.Center).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Column(c).Gap(2).Grow(1).Children(func() {
					ui.Text(c, "Enable System Proxy").FontSize(14).Bold()
					ui.Text(c, "Uses the system proxy when the managed core is ready.").FontSize(12).Muted()
				})
				enabled := m.App.Cfg.SysProxy.Enabled
				if ui.Switch(c, &enabled, "").Label("Enable system proxy").Changed() {
					m.App.ToggleSysProxy()
				}
			})

		// Host & bypass settings card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "Proxy Endpoint & Bypass List").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "Proxy Host").FontSize(13).Width(120)
					ui.TextField(c, &m.SysProxyHost, "Proxy Host", "127.0.0.1").Width(220)
					ui.Text(c, fmt.Sprintf("Configured mixed port: %d", m.App.Cfg.Core.MixedPort)).FontSize(12).Muted()
				})

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "Bypass Domains (one per line)").FontSize(13)
					ui.TextArea(c, &m.SysProxyBypass, "Bypass domains", "localhost\n127.*\n<local>").
						FillWidth().Height(180).Mono()
				})

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, "Save & Apply").Clicked() {
						lines := parseLines(m.SysProxyBypass)
						if len(lines) == 0 {
							lines = config.DefaultBypass()
						}
						host := strings.TrimSpace(m.SysProxyHost)
						if host == "" {
							host = "127.0.0.1"
						}
						m.App.SaveSysProxySettings(host, lines)
					}
				})
			})
	})
}

func parseLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
