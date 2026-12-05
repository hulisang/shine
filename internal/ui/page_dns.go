package ui

import (
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
)

var dnsEnhancedModeChoices = []string{"fake-ip", "redir-host"}

func (m *Model) dnsEnhancedModeLabel(mode string) string {
	switch mode {
	case "redir-host":
		return m.T("真实 IP", "Redir-Host")
	default:
		return m.T("虚假 IP", "Fake-IP")
	}
}

func (m *Model) dnsSummary() string {
	dns := m.App.Cfg.DNS
	if !dns.Control {
		return m.T("跟随配置", "Follow Profile")
	}
	if !dns.Enable {
		return m.T("已关闭", "Off")
	}
	return m.dnsEnhancedModeLabel(dns.EnhancedMode)
}

func (m *Model) pageDNS(c ui.C) {
	theme := c.Theme()
	subtitle := m.T("托管 DNS 与 Hosts 配置 · ", "Managed DNS & Hosts · ") + m.dnsSummary()

	pageHeader(c, m.T("DNS 设置", "DNS Settings"), subtitle, func() {
		if m.App.FlushingFakeIP {
			ui.Spinner(c)
		}
		if ui.Button(c, m.T("清除 Fake-IP 缓存", "Flush Fake-IP")).Outline().Small().Disabled(m.App.FlushingFakeIP).Clicked() {
			m.App.FlushFakeIPAsync()
		}
		if ui.Button(c, m.T("恢复默认", "Reset Defaults")).Outline().Small().Clicked() {
			def := config.DefaultDNSSettings()
			def.Control = m.DNSControl
			m.syncDNSDraft(def)
			if err := m.App.SaveDNSSettings(def); err != nil {
				m.Toaster.Show(m.T("保存 DNS 失败", "Failed to save DNS"), err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show(m.T("已恢复默认", "Defaults Restored"), m.T("已保存默认 DNS 参数", "Default DNS parameters saved"), ui.ToastSuccess)
			}
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Control & master enable card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, "接管订阅 DNS 与 Hosts").FontSize(14).Bold()
						ui.Wrap(c, "关闭时将不修改订阅和覆写中的 dns 与 hosts 配置。").FontSize(11).Muted().FillWidth()
					})
					if ui.Switch(c, &m.DNSControl, "").Label("接管订阅 DNS").Changed() {
						m.saveDNSDraft()
					}
				})

				ui.Divider(c)

				ui.Row(c).FillWidth().Gap(16).Items(ui.Center).Children(func() {
					ui.Switch(c, &m.DNSEnable, "开启 Mihomo DNS").Disabled(!m.DNSControl)
					ui.Spacer(c)
					ui.Text(c, "域名映射模式").FontSize(13)
					if m.DNSControl {
						ui.Choice(c, &m.DNSEnhancedMode, dnsEnhancedModeChoices, m.dnsEnhancedModeLabel)
					} else {
						ui.Text(c, m.dnsEnhancedModeLabel(m.DNSEnhancedMode)).FontSize(12).Muted().
							PadSides(4, 10, 4, 10).Radius(6).Background(theme.Muted)
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "使用 Hosts 映射").FontSize(13)
						ui.Text(c, "在配置中启用 dns.use-hosts 并应用下方 Hosts 条目。").FontSize(11).Muted()
					})
					ui.Switch(c, &m.DNSUseHosts, "").Label("使用 Hosts").Disabled(!m.DNSControl)
				})
			})

		// Nameserver & filter lists card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "DNS 服务器与 Fake-IP 过滤").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(12).Children(func() {
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "基础服务器（每行一个）").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSDefaultNameserver, "基础服务器", "223.5.5.5\n119.29.29.29").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "默认解析服务器（每行一个）").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSNameserver, "默认解析服务器", "https://doh.pub/dns-query\nhttps://dns.alidns.com/dns-query").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
				})

				ui.Row(c).FillWidth().Gap(12).Children(func() {
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "备用服务器（每行一个）").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSFallback, "备用服务器", "https://1.1.1.1/dns-query").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "虚假 IP 过滤器（每行一条）").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSFakeIPFilter, "虚假 IP 过滤器", "*.lan\n*.local").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
				})

				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, "自定义 Hosts（每行格式：域名=IP）").FontSize(12).Muted()
					ui.TextArea(c, &m.DNSHosts, "自定义 Hosts", "app.local=127.0.0.1").
						FillWidth().Height(96).Disabled(!m.DNSControl)
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(c, "保存并应用").Clicked() {
						m.saveDNSDraft()
					}
				})
			})
	})
}

func (m *Model) saveDNSDraft() {
	settings := config.DNSSettings{
		Control:           m.DNSControl,
		Enable:            m.DNSEnable,
		EnhancedMode:      m.DNSEnhancedMode,
		DefaultNameserver: parseLines(m.DNSDefaultNameserver),
		Nameserver:        parseLines(m.DNSNameserver),
		Fallback:          parseLines(m.DNSFallback),
		FakeIPFilter:      parseLines(m.DNSFakeIPFilter),
		UseHosts:          m.DNSUseHosts,
		Hosts:             parseHostsMap(m.DNSHosts),
	}
	if err := m.App.SaveDNSSettings(settings); err != nil {
		m.Toaster.Show("保存 DNS 失败", err.Error(), ui.ToastError)
		return
	}
	m.syncDNSDraft(m.App.Cfg.DNS)
	m.Toaster.Show("DNS 已保存", m.dnsSummary(), ui.ToastSuccess)
}
