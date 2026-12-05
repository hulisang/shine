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

func sysProxyModeLabel(mode config.SysProxyMode) string {
	if mode == config.SysProxyModePAC {
		return "PAC 脚本"
	}
	return "手动代理"
}

func (m *Model) sysProxySummary(proxy state.SysProxyStatus) string {
	switch {
	case proxy.RecoveryPending:
		return "待恢复"
	case proxy.Port != 0 && proxy.Mode == config.SysProxyModePAC:
		return fmt.Sprintf("PAC · %d", proxy.Port)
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
						ui.Text(c, "开启系统代理").FontSize(14).Bold()
						ui.Wrap(c, "当内置内核就绪时自动接管系统代理；支持手动代理与本地 PAC 脚本模式，关闭或退出时恢复原系统设置。").FontSize(11).Muted().FillWidth()
					})
					enabled := m.App.Cfg.SysProxy.Enabled
					if ui.Switch(c, &enabled, "").Label("开启系统代理").Shrink(0).Changed() {
						m.App.ToggleSysProxy()
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text(c, "代理模式").FontSize(13).Width(88).Shrink(0)
					if ui.Choice(c, &m.SysProxyMode, sysProxyModes, sysProxyModeLabel).Shrink(0).Changed() {
						m.App.SetSysProxyMode(m.SysProxyMode)
					}
					ui.Spacer(c)
					if proxy.Mode == config.SysProxyModePAC && proxy.PACURL != "" {
						ui.Text(c, "PAC 运行中").FontSize(11).Bold().Color(theme.Primary).
							PadSides(2, 6, 2, 6).Radius(4).Background(theme.Primary.WithAlpha(0.14)).Shrink(0)
					}
				})

				if proxy.Mode == config.SysProxyModePAC && proxy.PACURL != "" {
					ui.Wrap(c, "本地 PAC 地址："+proxy.PACURL).FontSize(11).Muted().Mono().FillWidth()
				}
			})

		// Host, bypass & PAC settings card
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "代理地址、绕过与 PAC 配置").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "代理主机").FontSize(13).Width(88).Shrink(0)
					ui.TextField(c, &m.SysProxyHost, "代理主机", "127.0.0.1").Width(180)
					ui.Text(c, fmt.Sprintf("当前混合端口：%d", m.App.Cfg.Core.MixedPort)).FontSize(12).Muted().Shrink(0)
				})

				if m.SysProxyMode == config.SysProxyModePAC {
					ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
						ui.Text(c, "PAC 端口").FontSize(13).Width(88).Shrink(0)
						ui.TextField(c, &m.SysProxyPACPort, "PAC 监听端口", "0 = 自动分配").Width(120)
						ui.Wrap(c, "仅监听 127.0.0.1，填 0 自动分配空闲端口；服务停止时自动恢复系统代理。").FontSize(11).Muted().Grow(1).Basis(0)
					})
				}

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "代理绕过列表（每行一条）").FontSize(13)
					ui.TextArea(c, &m.SysProxyBypass, "代理绕过列表", "localhost\n127.*\n<local>").
						FillWidth().Height(140)
				})

				if m.SysProxyMode == config.SysProxyModePAC {
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Text(c, "自定义 PAC 脚本（可选）").FontSize(13)
						ui.TextArea(c, &m.SysProxyPACScript, "自定义 PAC 脚本", "留空将按绕过列表自动生成 FindProxyForURL；支持 %proxy_host% 与 %proxy_port% 占位符").
							FillWidth().Height(120)
					})
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, "保存并应用").Clicked() {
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
			m.Toaster.Show("无效 PAC 端口", "PAC 监听端口必须在 0 到 65535 之间（0 表示自动分配）", ui.ToastError)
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
