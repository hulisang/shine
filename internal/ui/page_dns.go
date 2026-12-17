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

func (m *Model) pageDNS() {
	theme := ui.PageTheme()
	subtitle := m.T("托管 DNS 与 Hosts 配置 · ", "Managed DNS & Hosts · ") + m.dnsSummary()

	pageHeader(m.T("DNS 设置", "DNS Settings"), subtitle, func() {
		if m.App.FlushingFakeIP {
			ui.Spinner()
		}
		if ui.Button(m.T("清除 Fake-IP 缓存", "Flush Fake-IP")).Outline().Small().Disabled(m.App.FlushingFakeIP).Clicked() {
			m.App.FlushFakeIPAsync()
		}
		if ui.Button(m.T("恢复默认", "Reset Defaults")).Outline().Small().Clicked() {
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

	ui.Scroll().Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Control & master enable card
		ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row().FillWidth().Gap(12).Items(ui.Center).Children(func() {
					ui.Column().Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(m.T("接管订阅 DNS 与 Hosts", "Manage Profile DNS & Hosts")).FontSize(14).Bold()
						ui.Wrap(m.T("关闭时将不修改订阅和覆写中的 dns 与 hosts 配置。", "Leaves the dns and hosts settings in the profile and overrides untouched while off.")).FontSize(11).Muted().FillWidth()
					})
					if ui.Switch(&m.DNSControl, "").Label(m.T("接管订阅 DNS", "Manage Profile DNS")).Changed() {
						m.saveDNSDraft()
					}
				})

				ui.Divider()

				ui.Row().FillWidth().Gap(16).Items(ui.Center).Children(func() {
					ui.Switch(&m.DNSEnable, m.T("开启 Mihomo DNS", "Enable Mihomo DNS")).Disabled(!m.DNSControl)
					ui.Spacer()
					ui.Text(m.T("域名映射模式", "Domain Mapping")).FontSize(13)
					if m.DNSControl {
						ui.Choice(&m.DNSEnhancedMode, dnsEnhancedModeChoices, m.dnsEnhancedModeLabel)
					} else {
						ui.Text(m.dnsEnhancedModeLabel(m.DNSEnhancedMode)).FontSize(12).Muted().
							PadSides(4, 10, 4, 10).Radius(6).Background(theme.Muted)
					}
				})

				ui.Row().FillWidth().Items(ui.Center).Children(func() {
					ui.Column().Gap(2).Grow(1).Children(func() {
						ui.Text(m.T("使用 Hosts 映射", "Use Hosts Mapping")).FontSize(13)
						ui.Text(m.T("在配置中启用 dns.use-hosts 并应用下方 Hosts 条目。", "Turns on dns.use-hosts in the generated config and applies the Hosts entries below.")).FontSize(11).Muted()
					})
					ui.Switch(&m.DNSUseHosts, "").Label(m.T("使用 Hosts", "Use Hosts")).Disabled(!m.DNSControl)
				})
			})

		// Nameserver & filter lists card
		ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(m.T("DNS 服务器与 Fake-IP 过滤", "DNS Servers & Fake-IP Filter")).FontSize(14).Bold()

				ui.Row().FillWidth().Gap(12).Children(func() {
					ui.Column().Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(m.T("基础服务器（每行一个）", "Bootstrap Servers (one per line)")).FontSize(12).Muted()
						ui.TextArea(&m.DNSDefaultNameserver, m.T("基础服务器", "Bootstrap servers"), "223.5.5.5\n119.29.29.29").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
					ui.Column().Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(m.T("默认解析服务器（每行一个）", "Default Resolvers (one per line)")).FontSize(12).Muted()
						ui.TextArea(&m.DNSNameserver, m.T("默认解析服务器", "Default resolvers"), "https://doh.pub/dns-query\nhttps://dns.alidns.com/dns-query").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
				})

				ui.Row().FillWidth().Gap(12).Children(func() {
					ui.Column().Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(m.T("备用服务器（每行一个）", "Fallback Servers (one per line)")).FontSize(12).Muted()
						ui.TextArea(&m.DNSFallback, m.T("备用服务器", "Fallback servers"), "https://1.1.1.1/dns-query").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
					ui.Column().Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(m.T("虚假 IP 过滤器（每行一条）", "Fake-IP Filters (one per line)")).FontSize(12).Muted()
						ui.TextArea(&m.DNSFakeIPFilter, m.T("虚假 IP 过滤器", "Fake-IP filters"), "*.lan\n*.local").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
				})

				ui.Column().FillWidth().Gap(4).Children(func() {
					ui.Text(m.T("自定义 Hosts（每行格式：域名=IP）", "Custom Hosts (one per line, domain=IP)")).FontSize(12).Muted()
					ui.TextArea(&m.DNSHosts, m.T("自定义 Hosts", "Custom hosts"), "app.local=127.0.0.1").
						FillWidth().Height(96).Disabled(!m.DNSControl)
				})

				ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(m.T("保存并应用", "Save & Apply")).Primary().Clicked() {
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
		m.Toaster.Show(m.T("保存 DNS 失败", "Failed to save DNS"), err.Error(), ui.ToastError)
		return
	}
	m.syncDNSDraft(m.App.Cfg.DNS)
	m.Toaster.Show(m.T("DNS 已保存", "DNS Saved"), m.dnsSummary(), ui.ToastSuccess)
}
