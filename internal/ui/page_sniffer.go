package ui

import (
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
)

func (m *Model) snifferSummary() string {
	s := m.App.Cfg.Sniffer
	if !s.Control {
		return "Inherit"
	}
	if !s.Enable {
		return "Disabled"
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
		return "Enabled"
	}
	return strings.Join(protos, "/")
}

func (m *Model) pageSniffer(c ui.C) {
	theme := c.Theme()
	subtitle := "Managed Layer 4 domain sniffing · " + m.snifferSummary()

	pageHeader(c, "Sniffer", subtitle, func() {
		if ui.Button(c, "Reset Defaults").Outline().Small().Clicked() {
			def := config.DefaultSnifferSettings()
			def.Control = m.SnifferControl
			m.syncSnifferDraft(def)
			if err := m.App.SaveSnifferSettings(def); err != nil {
				m.Toaster.Show("Save Sniffer Failed", err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show("Sniffer Reset", "Default sniffer settings saved", ui.ToastSuccess)
			}
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Master control & protocol toggles
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, "Override Profile Sniffer").FontSize(14).Bold()
						ui.Wrap(c, "When off, Shine inherits sniffer settings from the active profile and overrides.").FontSize(11).Muted().FillWidth()
					})
					if ui.Switch(c, &m.SnifferControl, "").Label("Override profile sniffer").Changed() {
						m.saveSnifferDraft()
					}
				})

				ui.Divider(c)

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "Enable Domain Sniffer").FontSize(13)
						ui.Text(c, "Inspect HTTP Host, TLS SNI, and QUIC ClientHello to recover target domains.").FontSize(11).Muted()
					})
					ui.Switch(c, &m.SnifferEnable, "").Label("Enable domain sniffer").Disabled(!m.SnifferControl)
				})

				ui.Row(c).FillWidth().Gap(24).Items(ui.Center).Children(func() {
					ui.Switch(c, &m.SnifferHTTP, "HTTP").Disabled(!m.SnifferControl || !m.SnifferEnable)
					ui.Switch(c, &m.SnifferTLS, "TLS").Disabled(!m.SnifferControl || !m.SnifferEnable)
					ui.Switch(c, &m.SnifferQUIC, "QUIC").Disabled(!m.SnifferControl || !m.SnifferEnable)
				})
			})

		// Force & skip domain lists
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "Domain Exceptions").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(12).Children(func() {
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "Force Domain (one per line)").FontSize(12).Muted()
						ui.TextArea(c, &m.SnifferForceDomain, "Force Domain", "+.v2ex.com").
							FillWidth().Height(140).Disabled(!m.SnifferControl)
					})
					ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
						ui.Text(c, "Skip Domain (one per line)").FontSize(12).Muted()
						ui.TextArea(c, &m.SnifferSkipDomain, "Skip Domain", "Mijia Cloud\n+.push.apple.com").
							FillWidth().Height(140).Disabled(!m.SnifferControl)
					})
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(c, "Save & Apply").Clicked() {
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
		m.Toaster.Show("Save Sniffer Failed", err.Error(), ui.ToastError)
		return
	}
	m.syncSnifferDraft(m.App.Cfg.Sniffer)
	m.Toaster.Show("Sniffer Saved", m.snifferSummary(), ui.ToastSuccess)
}
