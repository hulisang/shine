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

func (m *Model) pageTUN(c ui.C) {
	theme := c.Theme()
	status := m.App.TUNStatus()

	pageHeader(c, m.T("虚拟网卡设置", "TUN Settings"), m.tunSummary(status), func() {
		if ui.Button(c, m.T("恢复默认", "Reset Defaults")).Outline().Small().Clicked() {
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

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Desired vs Actual status & master toggle card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(12).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, "开启虚拟网卡 (TUN)").FontSize(14).Bold()
						ui.Wrap(c, "默认关闭，订阅和覆写不会自动开启虚拟网卡。开启时仅通过 UAC 提权启动 Mihomo 内核。").FontSize(11).Muted().FillWidth()
					})
					desired := m.App.Cfg.TUN.Enable
					if ui.Switch(c, &desired, "").Label("开启虚拟网卡").Changed() {
						m.TUNEnable = desired
						m.App.SetTUNEnabled(desired)
					}
				})

				ui.Divider(c)

				desiredLabel := "已关闭"
				if status.Desired {
					desiredLabel = "已开启"
				}
				actualLabel := "未激活"
				actualColor := theme.MutedForeground
				if status.Active {
					actualLabel = "运行中"
					actualColor = theme.Success
				} else if status.Desired && status.LastError != "" {
					actualLabel = "失败"
					actualColor = theme.Danger
				} else if status.CoreRunning && !status.ActualKnown {
					actualLabel = "未验证"
				}
				privLabel := "普通"
				if status.Elevated {
					privLabel = "管理员"
				}

				ui.Row(c).FillWidth().Gap(16).Items(ui.Center).Children(func() {
					ui.Text(c, "期望状态："+desiredLabel).FontSize(12).Muted()
					ui.Text(c, "内核实际："+actualLabel).FontSize(12).Bold().Color(actualColor)
					ui.Text(c, "内核权限："+privLabel).FontSize(12).Muted()
				})

				if status.LastError != "" {
					ui.Wrap(c, "最近错误："+status.LastError).FontSize(12).Color(theme.Danger)
				}
			})

		// TUN parameters card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "虚拟网卡参数").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "TUN 模式堆栈").FontSize(13).Width(120)
					ui.Choice(c, &m.TUNStack, tunStackChoices, tunStackLabel)
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "TUN 网卡名称").FontSize(13).Width(120)
					ui.TextField(c, &m.TUNDevice, "虚拟网卡名称", "Mihomo").Width(200)
					ui.Text(c, "MTU").FontSize(13).Width(42)
					ui.TextField(c, &m.TUNMTU, "虚拟网卡 MTU", "9000").Width(100)
				})

				ui.Row(c).FillWidth().Gap(24).Items(ui.Center).Children(func() {
					ui.Switch(c, &m.TUNAutoRoute, "自动设置路由规则")
					ui.Switch(c, &m.TUNStrictRoute, "严格路由")
				})

				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, "DNS 劫持（每行一个地址）").FontSize(12).Muted()
					ui.TextArea(c, &m.TUNDNSHijack, "DNS 劫持", "any:53").FillWidth().Height(90)
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.profileApplyStatus()).FontSize(11).Muted().Ellipsis().Grow(1)
					if ui.Button(c, "保存并应用").Clicked() {
						mtu, err := strconv.Atoi(strings.TrimSpace(m.TUNMTU))
						if err != nil || mtu < 576 || mtu > 65535 {
							m.Toaster.Show("无效的 MTU", "MTU 必须在 576 到 65535 之间", ui.ToastError)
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
							m.Toaster.Show("保存虚拟网卡失败", err.Error(), ui.ToastError)
							return
						}
						m.syncTUNDraft(m.App.Cfg.TUN)
						m.Toaster.Show("虚拟网卡已保存", fmt.Sprintf("堆栈 %s · MTU %d", tunStackLabel(m.App.Cfg.TUN.Stack), m.App.Cfg.TUN.MTU), ui.ToastSuccess)
					}
				})
			})
	})
}
