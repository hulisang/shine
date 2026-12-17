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

func tunStackLabel(stack string) string {
	switch strings.ToLower(strings.TrimSpace(stack)) {
	case "system":
		return "System"
	case "gvisor":
		return "gVisor"
	case "mixed":
		return "Mixed"
	default:
		return stack
	}
}

func (m *Model) tunSummary(tun state.TUNStatusSnapshot) string {
	switch {
	case tun.LastError != "" && tun.Desired && !tun.Active:
		return m.T("启用失败", "Failed")
	case tun.Active:
		stack := m.App.CoreConfig.Tun.Stack
		if stack == "" {
			stack = m.App.Cfg.TUN.Stack
		}
		return m.T("运行中 · ", "Active · ") + tunStackLabel(stack)
	case tun.Desired && !tun.ActualKnown && tun.CoreRunning:
		return m.T("状态未验证", "Unverified")
	case tun.Desired && tun.CoreRunning:
		return m.T("等待生效 / 未激活", "Pending / Inactive")
	case tun.Desired:
		return m.T("等待内核", "Waiting for Core")
	default:
		return m.T("已关闭", "Off")
	}
}

func (m *Model) pageTUN() {
	theme := ui.PageTheme()
	status := m.App.TUNStatus()

	pageHeader(m.T("虚拟网卡设置", "TUN Settings"), m.tunSummary(status), func() {
		if ui.Button(m.T("恢复默认", "Reset Defaults")).Outline().Small().Clicked() {
			def := config.DefaultTUNSettings()
			def.Enable = m.App.Cfg.TUN.Enable
			m.syncTUNDraft(def)
			if err := m.App.SaveTUNSettings(def); err != nil {
				m.Toaster.Show(m.T("保存虚拟网卡失败", "Failed to save TUN settings"), err.Error(), ui.ToastError)
			} else {
				m.Toaster.Show(m.T("已恢复默认", "Defaults Restored"), m.T("已保存默认虚拟网卡参数", "Default TUN parameters saved"), ui.ToastSuccess)
			}
		}
	})

	ui.Scroll().Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Desired vs Actual status & master toggle card
		ui.Column().FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row().FillWidth().Items(ui.Center).Gap(12).Children(func() {
					ui.Column().Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(m.T("开启虚拟网卡 (TUN)", "Enable TUN")).FontSize(14).Bold()
						ui.Wrap(m.T("默认关闭，订阅和覆写不会自动开启虚拟网卡。开启时仅通过 UAC 提权启动 Mihomo 内核。", "Off by default; profiles and overrides never turn it on. Turning it on only starts the Mihomo core elevated through UAC.")).FontSize(11).Muted().FillWidth()
					})
					desired := m.App.Cfg.TUN.Enable
					if ui.Switch(&desired, "").Label(m.T("开启虚拟网卡", "Enable TUN")).Changed() {
						m.TUNEnable = desired
						m.App.SetTUNEnabled(desired)
					}
				})

				ui.Divider()

				desiredLabel := m.T("已关闭", "Off")
				if status.Desired {
					desiredLabel = m.T("已开启", "On")
				}
				actualLabel := m.T("未激活", "Inactive")
				actualColor := theme.MutedForeground
				if status.Active {
					actualLabel = m.T("运行中", "Active")
					actualColor = theme.Success
				} else if status.Desired && status.LastError != "" {
					actualLabel = m.T("失败", "Failed")
					actualColor = theme.Danger
				} else if status.CoreRunning && !status.ActualKnown {
					actualLabel = m.T("未验证", "Unverified")
				}
				privLabel := m.T("普通", "Standard")
				if status.Elevated {
					privLabel = m.T("管理员", "Administrator")
				}

				ui.Row().FillWidth().Gap(16).Items(ui.Center).Children(func() {
					ui.Text(m.T("期望状态：", "Desired: ") + desiredLabel).FontSize(12).Muted()
					ui.Text(m.T("内核实际：", "Core actual: ") + actualLabel).FontSize(12).Bold().Color(actualColor)
					ui.Text(m.T("内核权限：", "Core privilege: ") + privLabel).FontSize(12).Muted()
				})

				if status.LastError != "" {
					ui.Wrap(m.T("最近错误：", "Last error: ") + status.LastError).FontSize(12).Color(theme.Danger)
				}
			})

		// TUN parameters card
		ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(m.T("虚拟网卡参数", "TUN Parameters")).FontSize(14).Bold()

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(m.T("TUN 模式堆栈", "TUN Stack")).FontSize(13).Width(120)
					ui.Choice(&m.TUNStack, tunStackChoices, tunStackLabel)
				})

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(m.T("TUN 网卡名称", "TUN Device")).FontSize(13).Width(120)
					ui.TextField(&m.TUNDevice, m.T("虚拟网卡名称", "TUN device name"), "Mihomo").Width(200)
					ui.Text("MTU").FontSize(13).Width(42)
					ui.TextField(&m.TUNMTU, m.T("虚拟网卡 MTU", "TUN MTU"), "9000").Width(100)
				})

				ui.Row().FillWidth().Gap(24).Items(ui.Center).Children(func() {
					ui.Switch(&m.TUNAutoRoute, m.T("自动设置路由规则", "Auto Route"))
					ui.Switch(&m.TUNStrictRoute, m.T("严格路由", "Strict Route"))
				})

				ui.Column().FillWidth().Gap(4).Children(func() {
					ui.Text(m.T("DNS 劫持（每行一个地址）", "DNS Hijack (one address per line)")).FontSize(12).Muted()
					ui.TextArea(&m.TUNDNSHijack, m.T("DNS 劫持", "DNS hijack addresses"), "any:53").FillWidth().Height(90)
				})

				ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(m.T("保存并应用", "Save & Apply")).Primary().Clicked() {
						mtu, err := strconv.Atoi(strings.TrimSpace(m.TUNMTU))
						if err != nil || mtu < 576 || mtu > 65535 {
							m.Toaster.Show(m.T("无效的 MTU", "Invalid MTU"), m.T("MTU 必须在 576 到 65535 之间", "MTU must be between 576 and 65535"), ui.ToastError)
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
							m.Toaster.Show(m.T("保存虚拟网卡失败", "Failed to save TUN settings"), err.Error(), ui.ToastError)
							return
						}
						m.syncTUNDraft(m.App.Cfg.TUN)
						m.Toaster.Show(m.T("虚拟网卡已保存", "TUN Settings Saved"), fmt.Sprintf(m.T("堆栈 %s · MTU %d", "Stack %s · MTU %d"), tunStackLabel(m.App.Cfg.TUN.Stack), m.App.Cfg.TUN.MTU), ui.ToastSuccess)
					}
				})
			})
	})
}
