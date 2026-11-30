package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

var logLevelSettings = []string{"debug", "info", "warning", "error", "silent"}

func (m *Model) pageMihomo(c ui.C) {
	theme := c.Theme()
	st := m.App.CoreStatus
	subtitle := fmt.Sprintf("状态：%s", coreStateLabel(st.State))
	if st.Version != "" {
		subtitle += " · " + st.Version
	}
	if m.App.MemoryInuse > 0 {
		subtitle += " · 内存 " + state.FormatBytes(m.App.MemoryInuse)
	}

	pageHeader(c, "内核设置", subtitle, func() {
		if m.App.BusyCore {
			ui.Spinner(c)
		}
		running := st.State == mihomo.StateRunning || st.State == mihomo.StateExternal
		if running {
			if ui.Button(c, "重启内核").Icon(IconRefresh).Outline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StartCoreAsync()
			}
			if ui.Button(c, "停止内核").DestructiveOutline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StopCoreAsync()
			}
		} else if st.State == mihomo.StateStarting && m.App.BusyCore {
			if ui.Button(c, "取消启动").Outline().Small().Clicked() {
				m.App.StopCoreAsync()
			}
		} else if st.State == mihomo.StateStopping {
			if ui.Button(c, "重试停止").DestructiveOutline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StopCoreAsync()
			}
		} else {
			startLabel := "启动内核"
			if m.App.Cfg.Core.ExternalMode {
				startLabel = "连接外部内核"
			}
			if ui.Button(c, startLabel).Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StartCoreAsync()
			}
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Status banner card
		ui.Column(c).FillWidth().Pad(14).Gap(6).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "内核运行状态").FontSize(14).Bold()
					ui.Spacer(c)
					if st.PID > 0 {
						ui.Text(c, fmt.Sprintf("PID %d", st.PID)).FontSize(11).Muted().Mono()
					}
					if ui.Button(c, "打开内核目录").Outline().XSmall().Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.CoresDir())
					}
				})
				if st.Endpoint.IPCPath != "" {
					ui.Text(c, "IPC 通道："+st.Endpoint.IPCPath).FontSize(12).Muted().Mono()
				} else {
					ui.Text(c, "控制器地址：http://"+m.App.Cfg.Core.ControllerAddr).FontSize(12).Muted().Mono()
				}
				if st.LastError != "" {
					ui.Wrap(c, "最近错误："+st.LastError).FontSize(12).Color(theme.Danger)
				}
				if st.StopMethod != "" {
					ui.Text(c, "停止方式："+string(st.StopMethod)).FontSize(12).Muted()
				}
			})

		// Mode & Sidecar / External Controller config
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "进程与外部控制器").FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "外部控制器模式").FontSize(13)
						ui.Text(c, "连接到已在运行的 Mihomo API，而不启动内置内核进程。").FontSize(11).Muted()
					})
					ext := m.App.Cfg.Core.ExternalMode
					if ui.Switch(c, &ext, "").Label("外部控制器模式").Changed() {
						m.updateConfig("保存内核设置失败", func(cfg *config.AppConfig) { cfg.Core.ExternalMode = ext })
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "优先使用原生 IPC（命名管道 / Unix Socket）").FontSize(13)
						ui.Text(c, "通过 "+m.App.Platform.DefaultIPCPath()+" 与内置 Mihomo 内核通信。").FontSize(11).Muted()
					})
					useIPC := m.App.Cfg.Core.UseIPC
					if ui.Switch(c, &useIPC, "").Label("优先使用原生 IPC").Changed() {
						m.updateConfig("保存内核设置失败", func(cfg *config.AppConfig) { cfg.Core.UseIPC = useIPC })
					}
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "内核路径").FontSize(13).Width(110)
					ui.TextField(c, &m.CoreBinPath, "Mihomo 内核路径", "自动检测 cores/mihomo.exe 或系统 PATH").Grow(1)
					if ui.Button(c, "自动检测").Outline().Small().Clicked() {
						found := mihomo.DetectBinary("", m.App.Store.CoresDir())
						if found == "" {
							m.Toaster.Show("未找到内核", "请将 mihomo.exe 放入 "+m.App.Store.CoresDir(), ui.ToastWarning)
						} else {
							m.CoreBinPath = found
							m.Toaster.Show("已检测到内核", found, ui.ToastSuccess)
						}
					}
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "监听地址").FontSize(13).Width(110)
					ui.TextField(c, &m.CoreController, "监听地址", "127.0.0.1:9090").Width(220)
					ui.Text(c, "访问密钥").FontSize(13).Width(64)
					ui.TextField(c, &m.CoreSecret, "访问密钥", "可选的 Bearer 密钥").Secure().Grow(1)
				})
			})

		// Inbound & Network parameters
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "端口与网络设置").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "混合端口").FontSize(13).Width(110)
					ui.TextField(c, &m.CoreMixedPort, "混合端口", "7890").Width(120)
					ui.Text(c, "日志等级").FontSize(13).Width(64)
					lvl := m.App.EffectiveLogLevel()
					if ui.Select(c, &lvl, logLevelSettings, logLevelLabel).Placeholder("日志等级").Label("日志等级").Width(130).Changed() {
						m.App.SetLogLevel(lvl)
					}
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "测速链接").FontSize(13).Width(110)
					ui.TextField(c, &m.CoreDelayURL, "测速链接", "https://www.gstatic.com/generate_204").Grow(1)
				})

				ui.Row(c).FillWidth().Gap(24).Items(ui.Center).Children(func() {
					allowLAN := m.App.EffectiveAllowLAN()
					if ui.Switch(c, &allowLAN, "允许局域网连接").Changed() {
						m.App.SetAllowLAN(allowLAN)
					}
					ipv6 := m.App.EffectiveIPv6()
					if ui.Switch(c, &ipv6, "IPv6").Changed() {
						m.App.SetIPv6(ipv6)
					}
				})

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, "保存内核设置").Clicked() {
						port, err := strconv.Atoi(strings.TrimSpace(m.CoreMixedPort))
						if err != nil || port < 1 || port > 65535 {
							m.Toaster.Show("无效端口", "混合端口必须在 1 到 65535 之间", ui.ToastError)
							return
						}
						if m.updateConfig("保存内核设置失败", func(cfg *config.AppConfig) {
							cfg.Core.BinaryPath = strings.TrimSpace(m.CoreBinPath)
							cfg.Core.ControllerAddr = strings.TrimSpace(m.CoreController)
							cfg.Core.Secret = strings.TrimSpace(m.CoreSecret)
							cfg.Core.MixedPort = port
							cfg.Core.DelayTestURL = strings.TrimSpace(m.CoreDelayURL)
						}) {
							m.Toaster.Show("已保存", "内核设置已更新", ui.ToastSuccess)
						}
					}
				})
			})
	})
}
