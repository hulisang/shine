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
	subtitle := fmt.Sprintf("State: %s", coreStateLabel(st.State))
	if st.Version != "" {
		subtitle += " · " + st.Version
	}
	if m.App.MemoryInuse > 0 {
		subtitle += " · Memory " + state.FormatBytes(m.App.MemoryInuse)
	}

	pageHeader(c, "Mihomo Core", subtitle, func() {
		if m.App.BusyCore {
			ui.Spinner(c)
		}
		running := st.State == mihomo.StateRunning || st.State == mihomo.StateExternal
		if running {
			if ui.Button(c, "Restart Core").Icon(IconRefresh).Outline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StartCoreAsync()
			}
			if ui.Button(c, "Stop Core").DestructiveOutline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StopCoreAsync()
			}
		} else if st.State == mihomo.StateStarting && m.App.BusyCore {
			if ui.Button(c, "Cancel Start").Outline().Small().Clicked() {
				m.App.StopCoreAsync()
			}
		} else if st.State == mihomo.StateStopping {
			if ui.Button(c, "Retry Stop").DestructiveOutline().Small().Disabled(m.App.BusyCore).Clicked() {
				m.App.StopCoreAsync()
			}
		} else {
			startLabel := "Start Core"
			if m.App.Cfg.Core.ExternalMode {
				startLabel = "Connect External"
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
					ui.Text(c, "Core Runtime").FontSize(14).Bold()
					ui.Spacer(c)
					if st.PID > 0 {
						ui.Text(c, fmt.Sprintf("PID %d", st.PID)).FontSize(11).Muted().Mono()
					}
					if ui.Button(c, "Open Cores Folder").Outline().XSmall().Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.CoresDir())
					}
				})
				if st.Endpoint.IPCPath != "" {
					ui.Text(c, "IPC: "+st.Endpoint.IPCPath).FontSize(12).Muted().Mono()
				} else {
					ui.Text(c, "Controller: http://"+m.App.Cfg.Core.ControllerAddr).FontSize(12).Muted().Mono()
				}
				if st.LastError != "" {
					ui.Wrap(c, "Last error: "+st.LastError).FontSize(12).Color(theme.Danger)
				}
				if st.StopMethod != "" {
					ui.Text(c, "Stop method: "+string(st.StopMethod)).FontSize(12).Muted()
				}
			})

		// Mode & Sidecar / External Controller config
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "Process & Controller").FontSize(14).Bold()

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "External Controller Mode").FontSize(13)
						ui.Text(c, "Attach to an already running Mihomo API instead of launching a sidecar process.").FontSize(11).Muted()
					})
					ext := m.App.Cfg.Core.ExternalMode
					if ui.Switch(c, &ext, "").Label("External controller mode").Changed() {
						_ = m.App.Store.Update(func(cfg *config.AppConfig) { cfg.Core.ExternalMode = ext })
						m.App.Cfg = m.App.Store.Config()
					}
				})

				ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Children(func() {
						ui.Text(c, "Prefer Native IPC (Named Pipe / Unix Socket)").FontSize(13)
						ui.Text(c, "Communicate with sidecar Mihomo over "+m.App.Platform.DefaultIPCPath()).FontSize(11).Muted()
					})
					useIPC := m.App.Cfg.Core.UseIPC
					if ui.Switch(c, &useIPC, "").Label("Prefer Native IPC").Changed() {
						_ = m.App.Store.Update(func(cfg *config.AppConfig) { cfg.Core.UseIPC = useIPC })
						m.App.Cfg = m.App.Store.Config()
					}
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "Binary Path").FontSize(13).Width(130)
					ui.TextField(c, &m.CoreBinPath, "Mihomo Binary Path", "Auto-detect cores/mihomo.exe or PATH").Grow(1)
					if ui.Button(c, "Auto Detect").Outline().Small().Clicked() {
						found := mihomo.DetectBinary("", m.App.Store.CoresDir())
						if found == "" {
							m.Toaster.Show("Not Found", "Place mihomo.exe into "+m.App.Store.CoresDir(), ui.ToastWarning)
						} else {
							m.CoreBinPath = found
							m.Toaster.Show("Detected", found, ui.ToastSuccess)
						}
					}
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "Controller Addr").FontSize(13).Width(130)
					ui.TextField(c, &m.CoreController, "Controller Address", "127.0.0.1:9090").Width(220)
					ui.Text(c, "Secret").FontSize(13).Width(56)
					ui.TextField(c, &m.CoreSecret, "Controller Secret", "Optional bearer secret").Secure().Grow(1)
				})
			})

		// Inbound & Network parameters
		ui.Column(c).FillWidth().Pad(14).Gap(12).Radius(12).
			Background(theme.Card).Border(1, theme.Border).
			Children(func() {
				ui.Text(c, "Inbound & Network").FontSize(14).Bold()

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "Mixed Port").FontSize(13).Width(130)
					ui.TextField(c, &m.CoreMixedPort, "Mixed Port", "7890").Width(120)
					ui.Text(c, "Log Level").FontSize(13).Width(70)
					lvl := m.App.EffectiveLogLevel()
					if ui.Select(c, &lvl, logLevelSettings, nil).Placeholder("Log Level").Label("Log Level").Width(130).Changed() {
						_ = m.App.Store.Update(func(cfg *config.AppConfig) { cfg.Core.SetLogLevel(lvl) })
						m.App.Cfg = m.App.Store.Config()
					}
				})

				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, "Delay Test URL").FontSize(13).Width(130)
					ui.TextField(c, &m.CoreDelayURL, "Delay Test URL", "https://www.gstatic.com/generate_204").Grow(1)
				})

				ui.Row(c).FillWidth().Gap(24).Items(ui.Center).Children(func() {
					allowLAN := m.App.EffectiveAllowLAN()
					if ui.Switch(c, &allowLAN, "Allow LAN").Changed() {
						_ = m.App.Store.Update(func(cfg *config.AppConfig) { cfg.Core.SetAllowLAN(allowLAN) })
						m.App.Cfg = m.App.Store.Config()
					}
					ipv6 := m.App.EffectiveIPv6()
					if ui.Switch(c, &ipv6, "IPv6").Changed() {
						_ = m.App.Store.Update(func(cfg *config.AppConfig) { cfg.Core.SetIPv6(ipv6) })
						m.App.Cfg = m.App.Store.Config()
					}
				})

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, "Save Core Settings").Clicked() {
						port, err := strconv.Atoi(strings.TrimSpace(m.CoreMixedPort))
						if err != nil || port < 1 || port > 65535 {
							m.Toaster.Show("Invalid Port", "Mixed port must be between 1 and 65535", ui.ToastError)
							return
						}
						_ = m.App.Store.Update(func(cfg *config.AppConfig) {
							cfg.Core.BinaryPath = strings.TrimSpace(m.CoreBinPath)
							cfg.Core.ControllerAddr = strings.TrimSpace(m.CoreController)
							cfg.Core.Secret = strings.TrimSpace(m.CoreSecret)
							cfg.Core.MixedPort = port
							cfg.Core.DelayTestURL = strings.TrimSpace(m.CoreDelayURL)
						})
						m.App.Cfg = m.App.Store.Config()
						m.Toaster.Show("Saved", "Core settings updated", ui.ToastSuccess)
					}
				})
			})
	})
}
