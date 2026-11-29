package ui

import (
	"github.com/vivaui/viva/ui"

	"shine/internal/config"
)

var dnsEnhancedModeChoices = []string{"fake-ip", "redir-host"}

func (m *Model) dnsSummary() string {
	dns := m.App.Cfg.DNS
	if !dns.Control {
		return "Inherit"
	}
	if !dns.Enable {
		return "Disabled"
	}
	return dns.EnhancedMode
}

func (m *Model) pageDNS(c ui.C) {
	theme := c.Theme()
	subtitle := "Managed Layer 4 DNS & hosts · " + m.dnsSummary()

	pageHeader(c, "DNS", subtitle, func() {
		if m.App.FlushingFakeIP {
			ui.Spinner(c)
		}
		if ui.Button(c, "Flush Fake-IP").Outline().Small().Disabled(m.App.FlushingFakeIP).Clicked() {
			m.App.FlushFakeIPAsync()
		}
		if ui.Button(c, "Reset Defaults").Outline().Small().Clicked() {
			def := config.DefaultDNSSettings()
			def.Control = m.DNSControl
			m.syncDNSDraft(def)
			if err := m.App.SaveDNSSettings(def); err != nil {
				m.Toaster.Show("Save DNS Failed", err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show("DNS Reset", "Default DNS parameters saved", ui.ToastSuccess)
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
						ui.Text(c, "Override Profile DNS & Hosts").FontSize(14).Bold()
						ui.Wrap(c, "When off, Shine leaves dns and hosts untouched so subscription or override YAML applies.").FontSize(11).Muted().FillWidth()
					})
					if ui.Switch(c, &m.DNSControl, "").Label("Override profile DNS").Changed() {
						m.saveDNSDraft()
					}
				})

				ui.Divider(c)

				ui.Row(c).FillWidth().Gap(16).Items(ui.Center).Children(func() {
					ui.Switch(c, &m.DNSEnable, "Enable Mihomo DNS").Disabled(!m.DNSControl)
					ui.Spacer(c)
					ui.Text(c, "Enhanced Mode").FontSize(13)
					if m.DNSControl {
						ui.Choice(c, &m.DNSEnhancedMode, dnsEnhancedModeChoices, nil)
					} else {
						ui.Text(c, m.DNSEnhancedMode).FontSize(12).Muted().
							PadSides(4, 10, 4, 10).Radius(6).Background(theme.Muted)
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "Use Hosts Mapping").FontSize(13)
						ui.Text(c, "Emit dns.use-hosts alongside top-level hosts entries.").FontSize(11).Muted()
					})
					ui.Switch(c, &m.DNSUseHosts, "").Label("Use hosts").Disabled(!m.DNSControl)
				})
			})

		// Nameserver & filter lists card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "DNS Servers & Fake-IP Filter").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(12).Children(func() {
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "Default Nameserver (one per line)").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSDefaultNameserver, "Default Nameserver", "223.5.5.5\n119.29.29.29").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "Nameserver (one per line)").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSNameserver, "Nameserver", "https://doh.pub/dns-query\nhttps://dns.alidns.com/dns-query").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
				})

				ui.Row(c).FillWidth().Gap(12).Children(func() {
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "Fallback Nameserver (one per line)").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSFallback, "Fallback Nameserver", "https://1.1.1.1/dns-query").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "Fake-IP Filter (one per line)").FontSize(12).Muted()
						ui.TextArea(c, &m.DNSFakeIPFilter, "Fake-IP Filter", "*.lan\n*.local").
							FillWidth().Height(96).Disabled(!m.DNSControl)
					})
				})

				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, "Top-Level Hosts (domain=ip per line)").FontSize(12).Muted()
					ui.TextArea(c, &m.DNSHosts, "Top-Level Hosts", "app.local=127.0.0.1").
						FillWidth().Height(96).Disabled(!m.DNSControl)
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(c, "Save & Apply").Clicked() {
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
		m.Toaster.Show("Save DNS Failed", err.Error(), ui.ToastError)
		return
	}
	m.syncDNSDraft(m.App.Cfg.DNS)
	m.Toaster.Show("DNS Saved", m.dnsSummary(), ui.ToastSuccess)
}
