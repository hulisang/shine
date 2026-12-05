package ui

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
	"shine/internal/state"
)

var (
	logLevelSettings = []string{"debug", "info", "warning", "error", "silent"}
	coreChannels     = []mihomo.CoreChannel{mihomo.ChannelStable, mihomo.ChannelAlpha}
)

func coreChannelLabel(ch mihomo.CoreChannel) string {
	switch ch {
	case mihomo.ChannelAlpha:
		return "测试版 (Alpha)"
	default:
		return "正式版"
	}
}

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

		// Core download & safe switching card
		m.pageMihomoVersionsCard(c)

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
					ui.Text(c, "内核路径").FontSize(13).Width(110).Shrink(0)
					ui.TextField(c, &m.CoreBinPath, "Mihomo 内核路径", "自动检测 cores/mihomo.exe 或系统 PATH").Grow(1).Basis(0)
					if ui.Button(c, "自动检测").Outline().Small().Shrink(0).Clicked() {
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
							m.syncedCoreBinPath = m.App.Cfg.Core.BinaryPath
							m.App.RefreshInstalledCores()
							m.Toaster.Show("已保存", "内核设置已更新", ui.ToastSuccess)
						}
					}
				})
			})
	})
}

func (m *Model) pageMihomoVersionsCard(c ui.C) {
	theme := c.Theme()
	channel := m.CoreChannel
	if channel != mihomo.ChannelAlpha {
		channel = mihomo.ChannelStable
	}
	checking := m.App.CheckingCoreRelease[channel]
	rel := m.App.CoreReleases[channel]
	relErr := m.App.CoreReleaseErrors[channel]

	ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "内核下载与切换").FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Choice(c, &m.CoreChannel, coreChannels, coreChannelLabel).Shrink(0)
				if ui.Button(c, "检查版本").Icon(IconRefresh).Outline().Small().Loading(checking).Disabled(checking).Shrink(0).Clicked() {
					m.App.FetchCoreReleaseAsync(channel)
				}
			})
			ui.Wrap(c, fmt.Sprintf("GitHub Release · 当前平台 %s/%s · 下载后需手动切换生效", runtime.GOOS, runtime.GOARCH)).FontSize(11).Muted().FillWidth()

			if channel == mihomo.ChannelAlpha {
				ui.Wrap(c, "测试版（Alpha）来自上游 Prerelease-Alpha，仅在你明确需要测试新特性时选择。").FontSize(11).Muted().FillWidth()
			}

			if relErr != "" {
				ui.Wrap(c, "检查失败："+relErr).FontSize(12).Color(theme.Danger).FillWidth()
			}

			if rel != nil {
				ui.Column(c).FillWidth().Pad(10).Gap(6).Radius(8).
					Background(theme.Background).Border(1, theme.Border).
					Children(func() {
						ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
							ui.Text(c, fmt.Sprintf("%s · %s", coreChannelLabel(rel.Channel), rel.Version)).FontSize(13).Bold()
							ui.Text(c, state.FormatBytes(rel.Size)).FontSize(11).Muted().Mono()
							if !rel.PublishedAt.IsZero() {
								ui.Text(c, rel.PublishedAt.Local().Format("2006-01-02 15:04")).FontSize(11).Muted()
							}
							ui.Spacer(c)
							if !m.App.DownloadingCore {
								if ui.Button(c, "下载此版本").Icon(IconDownload).Small().Shrink(0).Clicked() {
									m.App.DownloadCoreAsync(*rel)
								}
							}
						})
						shaShort := rel.SHA256
						if len(shaShort) > 16 {
							shaShort = shaShort[:16] + "..."
						}
						ui.Wrap(c, fmt.Sprintf("产物：%s · SHA-256: %s", rel.AssetName, shaShort)).FontSize(11).Muted().Mono().FillWidth()
					})
			}

			if m.App.DownloadingCore {
				prog := m.App.CoreDownloadProgress
				var frac float32
				if prog.Total > 0 {
					frac = float32(prog.Downloaded) / float32(prog.Total)
					if frac < 0 {
						frac = 0
					}
					if frac > 1 {
						frac = 1
					}
				}
				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text(c, "下载并校验 "+coreChannelLabel(m.App.DownloadingChannel)).FontSize(12).Shrink(0)
					ui.Progress(c, frac).Grow(1)
					ui.Text(c, fmt.Sprintf("%s / %s", state.FormatBytes(prog.Downloaded), state.FormatBytes(prog.Total))).FontSize(11).Muted().Mono().Shrink(0)
					if ui.Button(c, "取消下载").DestructiveOutline().XSmall().Shrink(0).Clicked() {
						m.App.CancelCoreDownload()
					}
				})
			}

			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(c, fmt.Sprintf("本地内核（%d）", len(m.App.InstalledCores))).FontSize(12).Bold()
				ui.Spacer(c)
				if ui.Button(c, "刷新列表").Ghost().XSmall().Shrink(0).Clicked() {
					m.App.RefreshInstalledCores()
				}
			})

			if m.App.Cfg.Core.ExternalMode {
				ui.Wrap(c, "当前为外部控制器模式，切换本地内核需先关闭外部控制器模式。").FontSize(11).Muted().FillWidth()
			}

			if len(m.App.InstalledCores) == 0 {
				ui.Wrap(c, "cores 目录中暂无本地内核。点击「检查版本」下载并校验后，可在此手动切换生效。").FontSize(12).Muted().FillWidth()
			} else {
				for _, core := range m.App.InstalledCores {
					core := core
					ui.Row(c.Key(core.Path)).FillWidth().Pad(10).Gap(10).Items(ui.Center).Radius(8).
						Background(theme.Background).Border(1, theme.Border).
						Children(func() {
							ui.Column(c).Gap(2).Grow(1).Basis(0).Children(func() {
								ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
									ui.Text(c, core.Name).FontSize(12).Bold().Mono().Ellipsis()
									if core.Channel != "" {
										ui.Text(c, coreChannelLabel(core.Channel)).FontSize(10).Muted().Shrink(0)
									}
									if core.Active {
										ui.Text(c, "当前使用").FontSize(10).Bold().Color(theme.Primary).
											PadSides(2, 6, 2, 6).Radius(4).Background(theme.Primary.WithAlpha(0.14)).Shrink(0)
									}
								})
								meta := fmt.Sprintf("大小 %s", state.FormatBytes(core.Size))
								if !core.ModTime.IsZero() {
									meta += " · 更新于 " + core.ModTime.Local().Format("2006-01-02 15:04")
								}
								ui.Text(c, meta).FontSize(11).Muted()
							})
							switchingThis := m.App.SwitchingCorePath != "" && mihomo.SameBinaryPath(m.App.SwitchingCorePath, core.Path)
							switchDisabled := core.Active || m.App.BusyCore || m.App.Cfg.Core.ExternalMode
							if ui.Button(c, "切换并验证").Outline().XSmall().Loading(switchingThis).Disabled(switchDisabled).Shrink(0).Clicked() {
								m.App.SwitchCoreAsync(core.Path)
							}
							deleteDisabled := core.Active || m.App.BusyCore
							if ui.Button(c, "删除").DestructiveOutline().XSmall().Disabled(deleteDisabled).Shrink(0).Clicked() {
								m.App.DeleteInstalledCore(core.Path)
							}
						})
				}
			}
		})
}
