package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/state"
)

var tunStackChoices = []string{"system", "gvisor", "mixed"}

func (m *Model) tunSummary(tun state.TUNStatusSnapshot) string {
	switch {
	case tun.LastError != "" && tun.Desired && !tun.Active:
		return "Enable failed"
	case tun.Active:
		stack := m.App.CoreConfig.Tun.Stack
		if stack == "" {
			stack = m.App.Cfg.TUN.Stack
		}
		return "Active · " + stack
	case tun.Desired && !tun.ActualKnown && tun.CoreRunning:
		return "Status unverified"
	case tun.Desired && tun.CoreRunning:
		return "Pending / Not active"
	case tun.Desired:
		return "Waiting for core"
	default:
		return "Off"
	}
}

func (m *Model) pageTUN(c ui.C) {
	theme := c.Theme()
	status := m.App.TUNStatus()

	pageHeader(c, "TUN Mode", m.tunSummary(status), func() {
		if ui.Button(c, "Reset Defaults").Outline().Small().Clicked() {
			def := config.DefaultTUNSettings()
			def.Enable = m.App.Cfg.TUN.Enable
			m.syncTUNDraft(def)
			if err := m.App.SaveTUNSettings(def); err != nil {
				m.Toaster.Show("Save TUN Failed", err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show("TUN Reset", "Default TUN parameters saved", ui.ToastSuccess)
			}
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Desired vs Actual status & master toggle card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(12).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, "Enable Virtual Network Interface (TUN)").FontSize(14).Bold()
						ui.Wrap(c, "Managed in Layer 5 (off by default; profiles and overrides cannot auto-enable TUN). Enabling elevates only the Mihomo sidecar via UAC.").FontSize(11).Muted().FillWidth()
					})
					desired := m.App.Cfg.TUN.Enable
					if ui.Switch(c, &desired, "").Label("Enable TUN").Changed() {
						m.TUNEnable = desired
						m.App.SetTUNEnabled(desired)
					}
				})

				ui.Divider(c)

				desiredLabel := "Disabled"
				if status.Desired {
					desiredLabel = "Enabled"
				}
				actualLabel := "Inactive"
				actualColor := theme.MutedForeground
				if status.Active {
					actualLabel = "Active"
					actualColor = theme.Success
				} else if status.Desired && status.LastError != "" {
					actualLabel = "Failed"
					actualColor = theme.Danger
				} else if status.CoreRunning && !status.ActualKnown {
					actualLabel = "Unverified"
				}
				privLabel := "Standard"
				if status.Elevated {
					privLabel = "Elevated"
				}

				ui.Row(c).FillWidth().Gap(16).Items(ui.Center).Children(func() {
					ui.Text(c, "Desired: "+desiredLabel).FontSize(12).Muted()
					ui.Text(c, "Actual (Core): "+actualLabel).FontSize(12).Bold().Color(actualColor)
					ui.Text(c, "Sidecar Privilege: "+privLabel).FontSize(12).Muted()
				})

				if status.LastError != "" {
					ui.Wrap(c, "Last TUN error: "+status.LastError).FontSize(12).Color(theme.Danger)
				}
			})

		// TUN parameters card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "TUN Interface Parameters").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "Network Stack").FontSize(13).Width(120)
					ui.Choice(c, &m.TUNStack, tunStackChoices, nil)
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "Device Name").FontSize(13).Width(120)
					ui.TextField(c, &m.TUNDevice, "TUN Device Name", "Mihomo").Width(200)
					ui.Text(c, "MTU").FontSize(13).Width(42)
					ui.TextField(c, &m.TUNMTU, "TUN MTU", "9000").Width(100)
				})

				ui.Row(c).FillWidth().Gap(24).Items(ui.Center).Children(func() {
					ui.Switch(c, &m.TUNAutoRoute, "Auto Route")
					ui.Switch(c, &m.TUNStrictRoute, "Strict Route")
				})

				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, "DNS Hijack (one endpoint per line)").FontSize(12).Muted()
					ui.TextArea(c, &m.TUNDNSHijack, "DNS Hijack", "any:53").FillWidth().Height(90)
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(c, "Save & Apply").Clicked() {
						mtu, err := strconv.Atoi(strings.TrimSpace(m.TUNMTU))
						if err != nil || mtu < 576 || mtu > 65535 {
							m.Toaster.Show("Invalid MTU", "MTU must be between 576 and 65535", ui.ToastError)
							return
						}
						settings := config.TUNSettings{
							Enable:      m.App.Cfg.TUN.Enable,
							Stack:       m.TUNStack,
							Device:      strings.TrimSpace(m.TUNDevice),
							MTU:         mtu,
							AutoRoute:   m.TUNAutoRoute,
							StrictRoute: m.TUNStrictRoute,
							DNSHijack:   parseLines(m.TUNDNSHijack),
						}
						if err := m.App.SaveTUNSettings(settings); err != nil {
							m.Toaster.Show("Save TUN Failed", err.Error(), ui.ToastError)
							return
						}
						m.syncTUNDraft(m.App.Cfg.TUN)
						m.Toaster.Show("TUN Saved", fmt.Sprintf("Stack %s · MTU %d", m.App.Cfg.TUN.Stack, m.App.Cfg.TUN.MTU), ui.ToastSuccess)
					}
				})
			})
	})
}
