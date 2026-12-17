package ui

import (
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
)

func (m *Model) snifferSummary() string {
	s := m.App.Cfg.Sniffer
	if !s.Control {
		return m.T("跟随配置", "Follow Profile")
	}
	if !s.Enable {
		return m.T("已关闭", "Off")
	}
	var protos []string
	if s.HTTP {
		protos = append(protos, "HTTP")
	}
	if s.TLS {
		protos = append(protos, "TLS")
	}
	if s.QUIC {
		protos = append(protos, "QUIC")
	}
	if len(protos) == 0 {
		return m.T("已开启", "On")
	}
	return strings.Join(protos, "/")
}

func (m *Model) pageSniffer() {
	theme := ui.PageTheme()
	subtitle := m.T("托管域名嗅探配置 · ", "Managed Domain Sniffer · ") + m.snifferSummary()

	pageHeader(m.T("域名嗅探设置", "Domain Sniffer"), subtitle, func() {
		if ui.Button(m.T("恢复默认", "Reset Defaults")).Outline().Small().Clicked() {
			def := config.DefaultSnifferSettings()
			def.Control = m.SnifferControl
			m.syncSnifferDraft(def)
			if err := m.App.SaveSnifferSettings(def); err != nil {
				m.Toaster.Show(m.T("保存域名嗅探失败", "Failed to save sniffer"), err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show(m.T("已恢复默认", "Defaults Restored"), m.T("已保存默认域名嗅探配置", "Default sniffer settings saved"), ui.ToastSuccess)
			}
		}
	})

	ui.Scroll().Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Master control & protocol toggles
		ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row().FillWidth().Gap(12).Items(ui.Center).Children(func() {
					ui.Column().Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(m.T("接管订阅域名嗅探", "Manage Profile Sniffer")).FontSize(14).Bold()
						ui.Wrap(m.T("关闭时将继承当前订阅和覆写中的域名嗅探配置。", "When off, the sniffer settings of the active profile and overrides are used as they are.")).FontSize(11).Muted().FillWidth()
					})
					if ui.Switch(&m.SnifferControl, "").Label(m.T("接管订阅域名嗅探", "Manage Profile Sniffer")).Changed() {
						m.saveSnifferDraft()
					}
				})

				ui.Divider()

				ui.Row().FillWidth().Items(ui.Center).Children(func() {
					ui.Column().Gap(2).Grow(1).Children(func() {
						ui.Text(m.T("开启域名嗅探", "Enable Sniffer")).FontSize(13)
						ui.Text(m.T("解析 HTTP Host、TLS SNI 和 QUIC ClientHello 以还原目标域名。", "Recovers the target domain from the HTTP Host header, the TLS SNI and the QUIC ClientHello.")).FontSize(11).Muted()
					})
					ui.Switch(&m.SnifferEnable, "").Label(m.T("开启域名嗅探", "Enable Sniffer")).Disabled(!m.SnifferControl)
				})

				ui.Row().FillWidth().Gap(24).Items(ui.Center).Children(func() {
					ui.Switch(&m.SnifferHTTP, "HTTP").Disabled(!m.SnifferControl || !m.SnifferEnable)
					ui.Switch(&m.SnifferTLS, "TLS").Disabled(!m.SnifferControl || !m.SnifferEnable)
					ui.Switch(&m.SnifferQUIC, "QUIC").Disabled(!m.SnifferControl || !m.SnifferEnable)
				})
			})

		// Force & skip domain lists
		ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(m.T("域名例外列表", "Domain Exceptions")).FontSize(14).Bold()

				ui.Row().FillWidth().Gap(12).Children(func() {
					ui.Column().Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(m.T("强制域名嗅探（每行一条）", "Force Sniff (one per line)")).FontSize(12).Muted()
						ui.TextArea(&m.SnifferForceDomain, m.T("强制域名嗅探", "Force sniff domains"), "+.v2ex.com").
							FillWidth().Height(140).Disabled(!m.SnifferControl)
					})
					ui.Column().Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(m.T("跳过域名嗅探（每行一条）", "Skip Sniff (one per line)")).FontSize(12).Muted()
						ui.TextArea(&m.SnifferSkipDomain, m.T("跳过域名嗅探", "Skip sniff domains"), "Mijia Cloud\n+.push.apple.com").
							FillWidth().Height(140).Disabled(!m.SnifferControl)
					})
				})

				ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(m.T("保存并应用", "Save & Apply")).Primary().Clicked() {
						m.saveSnifferDraft()
					}
				})
			})
	})
}

func (m *Model) saveSnifferDraft() {
	settings := config.SnifferSettings{
		Control:     m.SnifferControl,
		Enable:      m.SnifferEnable,
		HTTP:        m.SnifferHTTP,
		TLS:         m.SnifferTLS,
		QUIC:        m.SnifferQUIC,
		ForceDomain: parseLines(m.SnifferForceDomain),
		SkipDomain:  parseLines(m.SnifferSkipDomain),
	}
	if err := m.App.SaveSnifferSettings(settings); err != nil {
		m.Toaster.Show(m.T("保存域名嗅探失败", "Failed to save sniffer"), err.Error(), ui.ToastError)
		return
	}
	m.syncSnifferDraft(m.App.Cfg.Sniffer)
	m.Toaster.Show(m.T("域名嗅探已保存", "Sniffer Settings Saved"), m.snifferSummary(), ui.ToastSuccess)
}
