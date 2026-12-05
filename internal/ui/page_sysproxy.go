package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/state"
)

var sysProxyModes = []config.SysProxyMode{config.SysProxyModeManual, config.SysProxyModePAC}

func (m *Model) sysProxyModeLabel(mode config.SysProxyMode) string {
	if mode == config.SysProxyModePAC {
		return m.T("PAC 脚本", "PAC Script")
	}
	return m.T("手动代理", "Manual")
}

func (m *Model) sysProxySummary(proxy state.SysProxyStatus) string {
	switch {
	case proxy.RecoveryPending:
		return m.T("待恢复", "Pending Restore")
	case proxy.Port != 0 && proxy.Mode == config.SysProxyModePAC:
		return fmt.Sprintf("PAC · %d", proxy.Port)
	case proxy.Port != 0:
		return fmt.Sprintf(m.T("端口 %d", "Port %d"), proxy.Port)
	case m.App.Cfg.SysProxy.Enabled:
		return m.T("等待内核", "Waiting for Core")
	default:
		return m.T("已关闭", "Off")
	}
}

func (m *Model) pageSysProxy(c ui.C) {
	theme := c.Theme()
	proxy := m.App.SystemProxyStatus()
	pageHeader(c, m.T("系统代理设置", "System Proxy"), m.sysProxySummary(proxy), func() {
		if ui.Button(c, m.T("恢复默认", "Reset Defaults")).Outline().Small().Clicked() {
			def := config.DefaultBypass()
			m.SysProxyMode = config.SysProxyModeManual
			m.SysProxyHost = "127.0.0.1"
			m.SysProxyBypass = strings.Join(def, "\n")
			m.SysProxyPACPort = "0"
			m.SysProxyPACScript = ""
			m.App.SaveSysProxyConfig(m.SysProxyMode, m.SysProxyHost, def, 0, "")
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Master enable & mode card
		ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(12).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
						ui.Text(c, m.T("开启系统代理", "Enable System Proxy")).FontSize(14).Bold()
						ui.Wrap(c, m.T("当内置内核就绪时自动接管系统代理；支持手动代理与本地 PAC 脚本模式，关闭或退出时恢复原系统设置。", "Automatically configures system proxy when the core is ready; supports Manual and local PAC modes and restores original settings on disable or exit.")).FontSize(11).Muted().FillWidth()
					})
					enabled := m.App.Cfg.SysProxy.Enabled
					if ui.Switch(c, &enabled, "").Label(m.T("开启系统代理", "Enable System Proxy")).Shrink(0).Changed() {
						m.App.ToggleSysProxy()
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text(c, m.T("代理模式", "Proxy Mode")).FontSize(13).Width(88).Shrink(0)
					if ui.Choice(c, &m.SysProxyMode, sysProxyModes, m.sysProxyModeLabel).Shrink(0).Changed() {
						m.App.SetSysProxyMode(m.SysProxyMode)
					}
					ui.Spacer(c)
					if proxy.Mode == config.SysProxyModePAC && proxy.PACURL != "" {
						ui.Text(c, m.T("PAC 运行中", "PAC Active")).FontSize(11).Bold().Color(theme.Primary).
							PadSides(2, 6, 2, 6).Radius(4).Background(theme.Primary.WithAlpha(0.14)).Shrink(0)
					}
				})

				if proxy.Mode == config.SysProxyModePAC && proxy.PACURL != "" {
					ui.Wrap(c, m.T("本地 PAC 地址：", "Local PAC URL: ")+proxy.PACURL).FontSize(11).Muted().Mono().FillWidth()
				}
			})

		// Host, bypass & PAC settings card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, m.T("代理地址、绕过与 PAC 配置", "Host, Bypass & PAC")).FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, m.T("代理主机", "Proxy Host")).FontSize(13).Width(88).Shrink(0)
					ui.TextField(c, &m.SysProxyHost, m.T("代理主机", "Proxy Host"), "127.0.0.1").Width(180)
					ui.Text(c, fmt.Sprintf(m.T("当前混合端口：%d", "Mixed port: %d"), m.App.Cfg.Core.MixedPort)).FontSize(12).Muted().Shrink(0)
				})

				if m.SysProxyMode == config.SysProxyModePAC {
					ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
						ui.Text(c, m.T("PAC 端口", "PAC Port")).FontSize(13).Width(88).Shrink(0)
						ui.TextField(c, &m.SysProxyPACPort, m.T("PAC 监听端口", "PAC Listen Port"), m.T("0 = 自动分配", "0 = Auto")).Width(120)
						ui.Wrap(c, m.T("仅监听 127.0.0.1，填 0 自动分配空闲端口；服务停止时自动恢复系统代理。", "Listens on 127.0.0.1 only. Use 0 to auto-assign a free port.")).FontSize(11).Muted().Grow(1).Basis(0)
					})
				}

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, m.T("代理绕过列表（每行一条）", "Bypass List (one per line)")).FontSize(13)
					ui.TextArea(c, &m.SysProxyBypass, m.T("代理绕过列表", "Proxy Bypass List"), "localhost\n127.*\n<local>").
						FillWidth().Height(140)
				})

				if m.SysProxyMode == config.SysProxyModePAC {
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Text(c, m.T("自定义 PAC 脚本（可选）", "Custom PAC Script (optional)")).FontSize(13)
						ui.TextArea(c, &m.SysProxyPACScript, m.T("自定义 PAC 脚本", "Custom PAC Script"), m.T("留空将按绕过列表自动生成 FindProxyForURL；支持 %proxy_host% 与 %proxy_port% 占位符", "Leave empty to auto-generate FindProxyForURL from the bypass list; supports %proxy_host% and %proxy_port%.")).
							FillWidth().Height(120)
					})
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, m.T("保存并应用", "Save & Apply")).Clicked() {
						m.saveSysProxyDraft()
					}
				})
			})
	})
}

func (m *Model) saveSysProxyDraft() {
	pacPort := 0
	if raw := strings.TrimSpace(m.SysProxyPACPort); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 || v > 65535 {
			m.Toaster.Show(m.T("无效 PAC 端口", "Invalid PAC Port"), m.T("PAC 监听端口必须在 0 到 65535 之间（0 表示自动分配）", "PAC listen port must be between 0 and 65535 (0 = auto)"), ui.ToastError)
			return
		}
		pacPort = v
	}
	if m.App.SaveSysProxyConfig(
		m.SysProxyMode,
		strings.TrimSpace(m.SysProxyHost),
		parseLines(m.SysProxyBypass),
		pacPort,
		m.SysProxyPACScript,
	) {
		saved := m.App.Store.Config().SysProxy
		m.SysProxyMode = saved.Mode
		m.SysProxyHost = saved.Host
		m.SysProxyBypass = strings.Join(saved.Bypass, "\n")
		m.SysProxyPACPort = strconv.Itoa(saved.PACPort)
		m.SysProxyPACScript = saved.PACScript
	}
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
