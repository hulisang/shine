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
		return "待恢复"
	case proxy.Port != 0:
		return fmt.Sprintf("端口 %d", proxy.Port)
	case m.App.Cfg.SysProxy.Enabled:
		return "等待内核"
	default:
		return "已关闭"
	}
}

func (m *Model) pageSysProxy(c ui.C) {
	theme := c.Theme()
	proxy := m.App.SystemProxyStatus()
	pageHeader(c, "系统代理设置", m.sysProxySummary(proxy), func() {
		if ui.Button(c, "恢复默认").Outline().Small().Clicked() {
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
					ui.Text(c, "开启系统代理").FontSize(14).Bold()
					ui.Text(c, "当内置内核就绪时自动接管系统代理。").FontSize(12).Muted()
				})
				enabled := m.App.Cfg.SysProxy.Enabled
				if ui.Switch(c, &enabled, "").Label("开启系统代理").Changed() {
					m.App.ToggleSysProxy()
				}
			})

		// Host & bypass settings card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "代理地址与绕过列表").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "代理主机").FontSize(13).Width(120)
					ui.TextField(c, &m.SysProxyHost, "代理主机", "127.0.0.1").Width(220)
					ui.Text(c, fmt.Sprintf("当前混合端口：%d", m.App.Cfg.Core.MixedPort)).FontSize(12).Muted()
				})

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "代理绕过列表（每行一条）").FontSize(13)
					ui.TextArea(c, &m.SysProxyBypass, "代理绕过列表", "localhost\n127.*\n<local>").
						FillWidth().Height(180)
				})

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, "保存并应用").Clicked() {
						if m.App.SaveSysProxySettings(strings.TrimSpace(m.SysProxyHost), parseLines(m.SysProxyBypass)) {
							saved := m.App.Store.Config().SysProxy
							m.SysProxyHost = saved.Host
							m.SysProxyBypass = strings.Join(saved.Bypass, "\n")
						}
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
