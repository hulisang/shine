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

func (m *Model) pageMihomo() {
	theme := ui.PageTheme()
	st := m.App.CoreStatus
	subtitle := fmt.Sprintf(m.T("状态：%s", "Status: %s"), m.coreStateText(st.State))
	if st.Version != "" {
		subtitle += " · " + st.Version
	}
	if m.App.MemoryInuse > 0 {
		subtitle += m.T(" · 内存 ", " · Mem ") + state.FormatBytes(m.App.MemoryInuse)
	}

	pageHeader(m.T("内核设置", "Mihomo Core"), subtitle, func() {
		if m.App.BusyCore {
			ui.Spinner()
		}
		running := st.State == mihomo.StateRunning || st.State == mihomo.StateExternal
		if running {
			if ui.Button(m.T("重启内核", "Restart")).Icon(IconRefresh).Outline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StartCoreAsync()
			}
			if ui.Button(m.T("停止内核", "Stop")).DangerOutline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StopCoreAsync()
			}
		} else if st.State == mihomo.StateStarting && m.App.BusyCore {
			if ui.Button(m.T("取消启动", "Cancel")).Outline().Small().Clicked() {
				m.App.StopCoreAsync()
			}
		} else if st.State == mihomo.StateStopping {
			if ui.Button(m.T("重试停止", "Retry Stop")).DangerOutline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StopCoreAsync()
			}
		} else {
			startLabel := m.T("启动内核", "Start Core")
			if m.App.Cfg.Core.ExternalMode {
				startLabel = m.T("连接外部内核", "Connect Core")
			}
			if ui.Button(startLabel).Primary().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StartCoreAsync()
			}
		}
	})

	ui.Scroll().Grow(1).FillWidth().Pad(16).Gap(12).Scrollbars().Children(func() {
		// Status banner card
		ui.Column().FillWidth().Pad(14).Gap(6).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(m.T("内核运行状态", "Core Status")).FontSize(14).Bold()
					ui.Spacer()
					if st.PID > 0 {
						ui.Text(fmt.Sprintf("PID %d", st.PID)).FontSize(11).Muted().Mono()
					}
					if ui.Button(m.T("打开内核目录", "Open Cores Folder")).Outline().XSmall().Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.CoresDir())
					}
				})
				if st.Endpoint.IPCPath != "" {
					ui.Text(m.T("IPC 通道：", "IPC Path: ") + st.Endpoint.IPCPath).FontSize(12).Muted().Mono()
				} else {
					ui.Text(m.T("控制器地址：http://", "Controller: http://") + m.App.Cfg.Core.ControllerAddr).FontSize(12).Muted().Mono()
				}
				if st.LastError != "" {
					ui.Wrap(m.T("最近错误：", "Last error: ") + st.LastError).FontSize(12).Color(theme.Danger)
				}
				if st.StopMethod != "" {
					ui.Text(m.T("停止方式：", "Stop method: ") + string(st.StopMethod)).FontSize(12).Muted()
				}
			})

		// Core download & safe switching card
		m.pageMihomoVersionsCard()

		// Mode & Sidecar / External Controller config
		ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text("进程与外部控制器").FontSize(14).Bold()

				ui.Row().FillWidth().Items(ui.Center).Children(func() {
					ui.Column().Gap(2).Grow(1).Children(func() {
						ui.Text("外部控制器模式").FontSize(13)
						ui.Text("连接到已在运行的 Mihomo API，而不启动内置内核进程。").FontSize(11).Muted()
					})
					ext := m.App.Cfg.Core.ExternalMode
					if ui.Switch(&ext, "").Label("外部控制器模式").Changed() {
						m.updateConfig("保存内核设置失败", func(cfg *config.AppConfig) { cfg.Core.ExternalMode = ext })
					}
				})

				ui.Row().FillWidth().Items(ui.Center).Children(func() {
					ui.Column().Gap(2).Grow(1).Children(func() {
						ui.Text("优先使用原生 IPC（命名管道 / Unix Socket）").FontSize(13)
						ui.Text("通过 " + m.App.Platform.DefaultIPCPath() + " 与内置 Mihomo 内核通信。").FontSize(11).Muted()
					})
					useIPC := m.App.Cfg.Core.UseIPC
					if ui.Switch(&useIPC, "").Label("优先使用原生 IPC").Changed() {
						m.updateConfig("保存内核设置失败", func(cfg *config.AppConfig) { cfg.Core.UseIPC = useIPC })
					}
				})

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text("内核路径").FontSize(13).Width(110).Shrink(0)
					ui.TextField(&m.CoreBinPath, "Mihomo 内核路径", "自动检测 cores/mihomo.exe 或系统 PATH").Grow(1).Basis(0)
					if ui.Button("自动检测").Outline().Small().Shrink(0).Clicked() {
						found := mihomo.DetectBinary("", m.App.Store.CoresDir())
						if found == "" {
							m.Toaster.Show("未找到内核", "请将 mihomo.exe 放入 "+m.App.Store.CoresDir(), ui.ToastWarning)
						} else {
							m.CoreBinPath = found
							m.Toaster.Show("已检测到内核", found, ui.ToastSuccess)
						}
					}
				})

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text("监听地址").FontSize(13).Width(110)
					ui.TextField(&m.CoreController, "监听地址", "127.0.0.1:9090").Width(220)
					ui.Text("访问密钥").FontSize(13).Width(64)
					ui.TextField(&m.CoreSecret, "访问密钥", "可选的 Bearer 密钥").Secure().Grow(1)
				})
			})

		// Inbound, Listen & Authentication parameters
		ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text("端口、监听与认证").FontSize(14).Bold()

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text("混合端口").FontSize(13).Width(88).Shrink(0)
					ui.TextField(&m.CoreMixedPort, "混合端口", "7890").Width(96)
					ui.Text("日志等级").FontSize(13).Width(64).Shrink(0)
					lvl := m.App.EffectiveLogLevel()
					if ui.Select(&lvl, logLevelSettings, logLevelLabel).Placeholder("日志等级").Label("日志等级").Width(108).Changed() {
						m.App.SetLogLevel(lvl)
					}
					ui.Text("绑定地址").FontSize(13).Width(64).Shrink(0)
					ui.TextField(&m.CoreBindAddress, "绑定地址", "* 或 127.0.0.1").Grow(1).Basis(0)
				})

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text("HTTP 端口").FontSize(13).Width(88).Shrink(0)
					ui.TextField(&m.CoreHTTPPort, "HTTP 端口", "留空继承，0 禁用").Grow(1).Basis(0)
					ui.Text("SOCKS 端口").FontSize(13).Width(84).Shrink(0)
					ui.TextField(&m.CoreSocksPort, "SOCKS 端口", "留空继承，0 禁用").Grow(1).Basis(0)
				})

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text("Redir 端口").FontSize(13).Width(88).Shrink(0)
					ui.TextField(&m.CoreRedirPort, "Redir 端口", "留空继承，0 禁用").Grow(1).Basis(0)
					ui.Text("TProxy 端口").FontSize(13).Width(84).Shrink(0)
					ui.TextField(&m.CoreTProxyPort, "TProxy 端口", "留空继承，0 禁用").Grow(1).Basis(0)
				})

				ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text("测速链接").FontSize(13).Width(88).Shrink(0)
					ui.TextField(&m.CoreDelayURL, "测速链接", "https://www.gstatic.com/generate_204").Grow(1).Basis(0)
				})

				ui.Column().FillWidth().Gap(4).Children(func() {
					ui.Text("代理认证凭据（authentication）").FontSize(13)
					ui.TextArea(&m.CoreAuth, "代理认证凭据", "每行一条 user:pass，留空继承配置").FillWidth().Height(64)
					ui.Wrap("独立端口填 0 表示显式禁用、留空继承订阅与覆写；认证凭据在生效配置差异视图中默认遮盖。").FontSize(11).Muted().FillWidth()
				})

				ui.Row().FillWidth().Gap(24).Items(ui.Center).Children(func() {
					allowLAN := m.App.EffectiveAllowLAN()
					if ui.Switch(&allowLAN, "允许局域网连接").Changed() {
						m.App.SetAllowLAN(allowLAN)
					}
					ipv6 := m.App.EffectiveIPv6()
					if ui.Switch(&ipv6, "IPv6").Changed() {
						m.App.SetIPv6(ipv6)
					}
				})

				ui.Row().FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button("保存内核设置").Primary().Clicked() {
						m.saveMihomoCoreSettings()
					}
				})
			})

		// Core Operations card (periodic GC & optional crash auto-restart)
		m.pageMihomoOpsCard()
	})
}

func (m *Model) pageMihomoVersionsCard() {
	theme := ui.PageTheme()
	channel := m.CoreChannel
	if channel != mihomo.ChannelAlpha {
		channel = mihomo.ChannelStable
	}
	checking := m.App.CheckingCoreRelease[channel]
	rel := m.App.CoreReleases[channel]
	relErr := m.App.CoreReleaseErrors[channel]

	ui.Column().FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text("内核下载与切换").FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Choice(&m.CoreChannel, coreChannels, coreChannelLabel).Shrink(0)
				if ui.Button("检查版本").Icon(IconRefresh).Outline().Small().Loading(checking).Disabled(checking).Shrink(0).Clicked() {
					m.App.FetchCoreReleaseAsync(channel)
				}
			})
			ui.Wrap(fmt.Sprintf("GitHub Release · 当前平台 %s/%s · 下载后需手动切换生效", runtime.GOOS, runtime.GOARCH)).FontSize(11).Muted().FillWidth()

			if channel == mihomo.ChannelAlpha {
				ui.Wrap("测试版（Alpha）来自上游 Prerelease-Alpha，仅在你明确需要测试新特性时选择。").FontSize(11).Muted().FillWidth()
			}

			if relErr != "" {
				ui.Wrap("检查失败：" + relErr).FontSize(12).Color(theme.Danger).FillWidth()
			}

			if rel != nil {
				ui.Column().FillWidth().Pad(10).Gap(6).Radius(8).
					Background(theme.Background).Border(1, theme.Border).
					Children(func() {
						ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
							ui.Text(fmt.Sprintf("%s · %s", coreChannelLabel(rel.Channel), rel.Version)).FontSize(13).Bold()
							ui.Text(state.FormatBytes(rel.Size)).FontSize(11).Muted().Mono()
							if !rel.PublishedAt.IsZero() {
								ui.Text(rel.PublishedAt.Local().Format("2006-01-02 15:04")).FontSize(11).Muted()
							}
							ui.Spacer()
							if !m.App.DownloadingCore {
								if ui.Button("下载此版本").Primary().Icon(IconDownload).Small().Shrink(0).Clicked() {
									m.App.DownloadCoreAsync(*rel)
								}
							}
						})
						shaShort := rel.SHA256
						if len(shaShort) > 16 {
							shaShort = shaShort[:16] + "..."
						}
						ui.Wrap(fmt.Sprintf("产物：%s · SHA-256: %s", rel.AssetName, shaShort)).FontSize(11).Muted().Mono().FillWidth()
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
				ui.Row().FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text("下载并校验 " + coreChannelLabel(m.App.DownloadingChannel)).FontSize(12).Shrink(0)
					ui.Progress(frac).Grow(1)
					ui.Text(fmt.Sprintf("%s / %s", state.FormatBytes(prog.Downloaded), state.FormatBytes(prog.Total))).FontSize(11).Muted().Mono().Shrink(0)
					if ui.Button("取消下载").DangerOutline().XSmall().Shrink(0).Clicked() {
						m.App.CancelCoreDownload()
					}
				})
			}

			ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(fmt.Sprintf("本地内核（%d）", len(m.App.InstalledCores))).FontSize(12).Bold()
				ui.Spacer()
				if ui.Button("刷新列表").Ghost().XSmall().Shrink(0).Clicked() {
					m.App.RefreshInstalledCores()
				}
			})

			if m.App.Cfg.Core.ExternalMode {
				ui.Wrap("当前为外部控制器模式，切换本地内核需先关闭外部控制器模式。").FontSize(11).Muted().FillWidth()
			}

			if len(m.App.InstalledCores) == 0 {
				ui.Wrap("cores 目录中暂无本地内核。点击「检查版本」下载并校验后，可在此手动切换生效。").FontSize(12).Muted().FillWidth()
			} else {
				for _, core := range m.App.InstalledCores {
					core := core
					ui.Key(core.Path)
					ui.Row().FillWidth().Pad(10).Gap(10).Items(ui.Center).Radius(8).
						Background(theme.Background).Border(1, theme.Border).
						Children(func() {
							ui.Column().Gap(2).Grow(1).Basis(0).Children(func() {
								ui.Row().FillWidth().Items(ui.Center).Gap(6).Children(func() {
									ui.Text(core.Name).FontSize(12).Bold().Mono().Ellipsis()
									if core.Channel != "" {
										ui.Text(coreChannelLabel(core.Channel)).FontSize(10).Muted().Shrink(0)
									}
									if core.Active {
										ui.Text("当前使用").FontSize(10).Bold().Color(theme.Primary).
											PadSides(2, 6, 2, 6).Radius(4).Background(theme.Primary.WithAlpha(0.14)).Shrink(0)
									}
								})
								meta := fmt.Sprintf("大小 %s", state.FormatBytes(core.Size))
								if !core.ModTime.IsZero() {
									meta += " · 更新于 " + core.ModTime.Local().Format("2006-01-02 15:04")
								}
								ui.Text(meta).FontSize(11).Muted()
							})
							switchingThis := m.App.SwitchingCorePath != "" && mihomo.SameBinaryPath(m.App.SwitchingCorePath, core.Path)
							switchDisabled := core.Active || m.App.BusyCore || m.App.Cfg.Core.ExternalMode
							if ui.Button("切换并验证").Outline().XSmall().Loading(switchingThis).Disabled(switchDisabled).Shrink(0).Clicked() {
								m.App.SwitchCoreAsync(core.Path)
							}
							deleteDisabled := core.Active || m.App.BusyCore
							if ui.Button("删除").DangerOutline().XSmall().Disabled(deleteDisabled).Shrink(0).Clicked() {
								m.App.DeleteInstalledCore(core.Path)
							}
						})
				}
			}
		})
}

func parseOptionalPortField(raw, label string) (port int, set bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false, nil
	}
	v, convErr := strconv.Atoi(trimmed)
	if convErr != nil || v < 0 || v > 65535 {
		return 0, false, fmt.Errorf("%s 必须在 0 到 65535 之间（留空继承）", label)
	}
	return v, true, nil
}

func (m *Model) saveMihomoCoreSettings() {
	mixedPort, err := strconv.Atoi(strings.TrimSpace(m.CoreMixedPort))
	if err != nil || mixedPort < 1 || mixedPort > 65535 {
		m.Toaster.Show("无效端口", "混合端口必须在 1 到 65535 之间", ui.ToastError)
		return
	}
	httpPort, httpSet, err := parseOptionalPortField(m.CoreHTTPPort, "HTTP 端口")
	if err != nil {
		m.Toaster.Show("无效端口", err.Error(), ui.ToastError)
		return
	}
	socksPort, socksSet, err := parseOptionalPortField(m.CoreSocksPort, "SOCKS 端口")
	if err != nil {
		m.Toaster.Show("无效端口", err.Error(), ui.ToastError)
		return
	}
	redirPort, redirSet, err := parseOptionalPortField(m.CoreRedirPort, "Redir 端口")
	if err != nil {
		m.Toaster.Show("无效端口", err.Error(), ui.ToastError)
		return
	}
	tproxyPort, tproxySet, err := parseOptionalPortField(m.CoreTProxyPort, "TProxy 端口")
	if err != nil {
		m.Toaster.Show("无效端口", err.Error(), ui.ToastError)
		return
	}

	authLines := parseLines(m.CoreAuth)
	// Report the line only: ValidateAuthEntry quotes the entry it rejects, and an entry
	// carries the password.
	for i, raw := range strings.Split(m.CoreAuth, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || config.ValidateAuthEntry(line) == nil {
			continue
		}
		m.Toaster.Show(m.T("无效认证凭据", "Invalid Credentials"),
			fmt.Sprintf(m.T("第 %d 行的格式有误：每行需为 user:pass 格式，用户名与密码都不能为空。", "Line %d is malformed: each line must be user:pass, with a non-empty username and password."), i+1),
			ui.ToastError)
		return
	}

	prevMixedPort := m.App.Cfg.Core.MixedPort
	bindAddr := strings.TrimSpace(m.CoreBindAddress)
	if !m.updateConfig("保存内核设置失败", func(cfg *config.AppConfig) {
		cfg.Core.BinaryPath = strings.TrimSpace(m.CoreBinPath)
		cfg.Core.ControllerAddr = strings.TrimSpace(m.CoreController)
		cfg.Core.Secret = strings.TrimSpace(m.CoreSecret)
		cfg.Core.MixedPort = mixedPort
		cfg.Core.DelayTestURL = strings.TrimSpace(m.CoreDelayURL)
		if httpSet {
			cfg.Core.SetHTTPPort(httpPort)
		} else {
			cfg.Core.ClearHTTPPort()
		}
		if socksSet {
			cfg.Core.SetSocksPort(socksPort)
		} else {
			cfg.Core.ClearSocksPort()
		}
		if redirSet {
			cfg.Core.SetRedirPort(redirPort)
		} else {
			cfg.Core.ClearRedirPort()
		}
		if tproxySet {
			cfg.Core.SetTProxyPort(tproxyPort)
		} else {
			cfg.Core.ClearTProxyPort()
		}
		if bindAddr != "" {
			cfg.Core.SetBindAddress(bindAddr)
		} else {
			cfg.Core.ClearBindAddress()
		}
		if len(authLines) > 0 {
			cfg.Core.SetAuthentication(authLines)
		} else {
			cfg.Core.ClearAuthentication()
		}
	}) {
		return
	}
	m.syncedCoreBinPath = m.App.Cfg.Core.BinaryPath
	m.App.RefreshInstalledCores()
	if m.App.CoreStatus.State == mihomo.StateRunning {
		m.App.ReloadActiveProfileAsync()
		if mixedPort != prevMixedPort {
			m.Toaster.Show("已保存", "端口与认证已重载；混合端口变更需重启内核生效", ui.ToastSuccess)
			return
		}
	}
	m.Toaster.Show("已保存", "内核设置已更新", ui.ToastSuccess)
}

func (m *Model) pageMihomoOpsCard() {
	theme := ui.PageTheme()
	st := m.App.CoreStatus
	coreRunning := st.State == mihomo.StateRunning || st.State == mihomo.StateExternal

	ui.Column().FillWidth().Pad(14).Gap(12).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text("内核运维").FontSize(14).Bold()
				ui.Spacer()
				if ui.Button("立即回收内存").Icon(IconRefresh).Outline().Small().
					Loading(m.App.GCInFlight).Disabled(!coreRunning || m.App.GCInFlight).Shrink(0).Clicked() {
					m.App.TriggerCoreGCAsync(true)
				}
			})

			ui.Row().FillWidth().Items(ui.Center).Gap(10).Children(func() {
				ui.Column().Gap(2).Grow(1).Basis(0).Children(func() {
					ui.Text("崩溃自动重启").FontSize(13)
					ui.Wrap("托管内核意外退出时按退避间隔自动拉起；连续失败达上限后自动熔断，避免反复接管系统代理。").FontSize(11).Muted().FillWidth()
				})
				autoRestart := m.App.Cfg.Core.AutoRestart
				if ui.Switch(&autoRestart, "").Label("崩溃自动重启").Shrink(0).Changed() {
					m.App.SetAutoRestart(autoRestart)
				}
			})

			ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
				ui.Text("定时回收(分)").FontSize(13).Width(88).Shrink(0)
				ui.TextField(&m.CoreAutoGCMinutes, "定时内存回收周期", "0 = 关闭").Width(80)
				ui.Text("最大重试次数").FontSize(13).Width(88).Shrink(0)
				ui.TextField(&m.CoreAutoRestartMax, "最大连续重启次数", "3").Width(64)
				ui.Spacer()
				if ui.Button("保存运维设置").Outline().Small().Shrink(0).Clicked() {
					gcMins, err := strconv.Atoi(strings.TrimSpace(m.CoreAutoGCMinutes))
					if err != nil || gcMins < 0 {
						m.Toaster.Show("无效回收周期", "定时内存回收周期必须为大于等于 0 的整数分钟数", ui.ToastError)
						return
					}
					maxTries, err := strconv.Atoi(strings.TrimSpace(m.CoreAutoRestartMax))
					if err != nil || maxTries < 1 || maxTries > 10 {
						m.Toaster.Show("无效重试次数", "最大连续重启次数必须在 1 到 10 之间", ui.ToastError)
						return
					}
					m.App.SaveCoreOpsSettings(gcMins, maxTries)
				}
			})

			if !m.App.LastGCAt.IsZero() {
				ui.Text("上次内存回收：" + m.App.LastGCAt.Local().Format("2006-01-02 15:04:05")).FontSize(11).Muted()
			}
			if m.App.LastGCError != "" {
				ui.Wrap("最近回收失败：" + m.App.LastGCError).FontSize(11).Color(theme.Danger).FillWidth()
			}
			if m.App.AutoRestartPending {
				ui.Wrap(fmt.Sprintf("内核异常退出，正在等待退避重启（第 %d/%d 次）...", m.App.AutoRestartCount, m.App.Cfg.Core.AutoRestartMax)).
					FontSize(12).Color(theme.Primary).FillWidth()
			}
			if m.App.AutoRestartHalted {
				ui.Wrap(fmt.Sprintf("内核连续失败已达上限（%d 次），已停止自动重启并保持系统代理释放；请检查日志后手动启动。", m.App.Cfg.Core.AutoRestartMax)).
					FontSize(12).Color(theme.Danger).FillWidth()
			}
		})
}
