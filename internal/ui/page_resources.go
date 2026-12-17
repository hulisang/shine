package ui

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"shine/internal/geodata"
	"shine/internal/mihomo"
	"shine/internal/state"
)

func (m *Model) isExternalResourceMode() bool {
	return m.App.CoreStatus.State == mihomo.StateExternal || m.App.Cfg.Core.ExternalMode
}

func (m *Model) geoReadyCount() (ready, total int) {
	total = len(m.App.GeoResources)
	for _, g := range m.App.GeoResources {
		if g.Exists && g.Err == "" {
			ready++
		}
	}
	return ready, total
}

func (m *Model) resourcesSummary() string {
	pCount := len(m.App.ProxyProviders)
	rCount := len(m.App.RuleProviders)
	if pCount > 0 || rCount > 0 {
		return fmt.Sprintf(m.T("%d 代理 · %d 规则", "%d proxies · %d rules"), pCount, rCount)
	}
	if m.isExternalResourceMode() {
		return m.T("外部内核", "External Core")
	}
	ready, total := m.geoReadyCount()
	return fmt.Sprintf("GEO %d/%d", ready, total)
}

func (m *Model) pageResources() {
	theme := ui.PageTheme()
	external := m.isExternalResourceMode()
	coreRunning := m.App.CoreStatus.State == mihomo.StateRunning || m.App.CoreStatus.State == mihomo.StateExternal

	readyGeo, totalGeo := m.geoReadyCount()
	subtitle := fmt.Sprintf(m.T("代理集合 %d · 规则集合 %d · GEO 数据库 %d/%d 就绪", "Proxy Providers %d · Rule Providers %d · GEO %d/%d ready"),
		len(m.App.ProxyProviders), len(m.App.RuleProviders), readyGeo, totalGeo)
	if external {
		subtitle = fmt.Sprintf(m.T("代理集合 %d · 规则集合 %d · 外部内核模式", "Proxy Providers %d · Rule Providers %d · External Core"),
			len(m.App.ProxyProviders), len(m.App.RuleProviders))
	}

	pageHeader(m.T("外部资源", "Resources"), subtitle, func() {
		if m.App.RefreshingResources || m.App.UpdatingGeo {
			ui.Spinner()
		}
		if ui.Button(m.T("刷新状态", "Refresh")).Icon(IconRefresh).Outline().Small().Disabled(m.App.RefreshingResources).Clicked() {
			m.App.RefreshResourcesAsync()
		}
		if ui.Button(m.T("更新 GEO", "Update GEO")).Primary().Icon(IconUpload).Small().Disabled(!coreRunning || m.App.UpdatingGeo).Clicked() {
			m.App.UpdateGeoDatabasesAsync()
		}
	})

	ui.Scroll().Grow(1).FillWidth().Pad(16).Gap(14).Scrollbars().Children(func() {
		m.geoResourcesCard(external, coreRunning)
		m.proxyProvidersCard(coreRunning)
		m.ruleProvidersCard(coreRunning)
	})

	_ = theme
}

func (m *Model) geoResourcesCard(external, coreRunning bool) {
	theme := ui.PageTheme()

	ui.Column().FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(m.T("GEO 数据库（GeoIP / GeoSite / GeoLite / ASN）", "GEO Databases (GeoIP / GeoSite / GeoLite / ASN)")).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				if coreRunning {
					modeText := m.T("MMDB 模式", "MMDB mode")
					if m.App.CoreConfig.GeodataMode {
						modeText = m.T("DAT 模式", "DAT mode")
					}
					ui.Text(modeText).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				}
				if !external {
					if ui.Button(m.T("打开工作目录", "Open Working Directory")).Outline().XSmall().Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.WorkDir())
					}
				}
			})

			if external {
				ui.Wrap(m.T("外部控制器模式下无法直接读取远端内核的工作目录，以下文件状态显示为未知；「更新 GEO」仅触发 POST /configs/geo 更新。", "In external controller mode the remote core's working directory cannot be read, so the file status below shows as unknown. Update GEO only sends POST /configs/geo.")).
					FontSize(11).Muted().FillWidth()
			} else {
				ui.Wrap(m.T("直接检查托管工作目录（", "Checks the local database files in the managed working directory (") + m.App.Store.WorkDir() + m.T("）中的本地数据库文件状态；「更新 GEO」仅向运行中内核触发 POST /configs/geo，不作为状态查询。", "). Update GEO only sends POST /configs/geo to the running core; it is not a status query.")).
					FontSize(11).Muted().FillWidth()
			}

			ui.Grid(220).FillWidth().Gap(8).Children(func() {
				for _, item := range m.App.GeoResources {
					m.geoResourceTile(item, external)
				}
			})
		})
}

func (m *Model) geoResourceTile(item geodata.ResourceStatus, external bool) {
	theme := ui.PageTheme()

	badgeText := m.T("缺失", "Missing")
	badgeBg := theme.Muted
	badgeFg := theme.MutedForeground
	detail := m.T("未找到文件", "File not found")
	if external {
		badgeText = m.T("未知", "Unknown")
		detail = m.T("由外部内核目录管理", "Managed by the external core directory")
	} else if item.Err != "" {
		badgeText = m.T("异常", "Error")
		badgeBg = theme.Danger.WithAlpha(0.16)
		badgeFg = theme.Danger
		detail = item.Err
		if item.Err == "目标路径不是普通文件" {
			detail = m.T(item.Err, "Target path is not a regular file")
		}
	} else if item.Exists {
		badgeText = m.T("已就绪", "Ready")
		badgeBg = theme.Success.WithAlpha(0.16)
		badgeFg = theme.Success
		detail = fmt.Sprintf("%s · %s", state.FormatBytes(item.Size), state.FormatRelativeTime(item.ModTime, m.Lang()))
	}

	ui.Key("geo-" + item.Key)
	ui.Column().Pad(10).Gap(5).Radius(10).
		Background(theme.Background).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(item.Label).FontSize(13).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Text(badgeText).FontSize(10).Bold().Color(badgeFg).
					PadSides(2, 7, 2, 7).Radius(5).Background(badgeBg)
			})
			ui.Text(item.Filename).FontSize(11).Muted().Mono().Ellipsis().FillWidth()
			ui.Text(detail).FontSize(11).Muted().Ellipsis().FillWidth()
		})
}

func (m *Model) proxyProvidersCard(coreRunning bool) {
	theme := ui.PageTheme()

	ui.Column().FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(m.T("代理集合（Proxy Providers）", "Proxy Providers")).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Text(fmt.Sprintf(m.T("%d 个", "%d"), len(m.App.ProxyProviders))).FontSize(11).Muted().
					PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				if ui.Button(m.T("更新全部代理集合", "Update All Proxy Providers")).Outline().XSmall().
					Disabled(!coreRunning || len(m.App.ProxyProviders) == 0).Clicked() {
					m.App.UpdateAllProxyProvidersAsync()
				}
			})

			if len(m.App.ProxyProviders) == 0 {
				msg := m.T("当前配置未包含外部代理集合（Proxy Providers）。", "The current configuration has no proxy providers.")
				if !coreRunning {
					msg = m.T("请先启动或连接 Mihomo 内核以查看代理集合。", "Start or connect to the Mihomo core to see proxy providers.")
				}
				ui.Text(msg).FontSize(12).Muted()
				return
			}

			ui.Grid(290).FillWidth().Gap(10).Children(func() {
				for _, prov := range m.App.ProxyProviders {
					m.proxyProviderTile(prov, coreRunning)
				}
			})
		})
}

func (m *Model) proxyProviderTile(prov mihomo.ProxyProvider, coreRunning bool) {
	theme := ui.PageTheme()
	updating := m.App.IsProxyProviderUpdating(prov.Name)
	inline := strings.EqualFold(prov.VehicleType, "Inline")
	updatedText := m.T("未知更新时间", "Update time unknown")
	if !prov.UpdatedAt.IsZero() {
		updatedText = m.T("更新于 ", "Updated ") + state.FormatRelativeTime(prov.UpdatedAt, m.Lang())
	}

	ui.Key("pprov-" + prov.Name)
	ui.Column().Pad(12).Gap(8).Radius(10).
		Background(theme.Background).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(prov.Name).FontSize(13).Bold().Ellipsis().Grow(1).Basis(0)
				if prov.VehicleType != "" {
					ui.Text(prov.VehicleType).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(5).Background(theme.Muted)
				}
			})

			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(fmt.Sprintf(m.T("%d 个节点", "%d nodes"), len(prov.Proxies))).FontSize(11).Bold().Color(theme.Primary)
				ui.Spacer()
				ui.Text(updatedText).FontSize(11).Muted()
			})

			if prov.SubscriptionInfo.Total > 0 {
				used := prov.SubscriptionInfo.Upload + prov.SubscriptionInfo.Download
				frac := float32(used) / float32(prov.SubscriptionInfo.Total)
				if frac < 0 {
					frac = 0
				}
				if frac > 1 {
					frac = 1
				}
				ui.Column().FillWidth().Gap(4).Children(func() {
					ui.Row().FillWidth().Items(ui.Center).Children(func() {
						ui.Text(fmt.Sprintf("%s / %s", state.FormatBytes(used), state.FormatBytes(prov.SubscriptionInfo.Total))).FontSize(10).Muted()
						ui.Spacer()
						ui.Text(state.FormatExpire(prov.SubscriptionInfo.Expire, m.Lang())).FontSize(10).Muted()
					})
					ui.Progress(frac).FillWidth().Height(5)
				})
			}

			ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Spacer()
				if updating {
					ui.Spinner()
				}
				btn := ui.Button(m.T("更新代理集合 ", "Update proxy provider ") + prov.Name).Outline().XSmall().
					Disabled(!coreRunning || updating || inline).
					Children(func() {
						ui.Text(m.T("更新", "Update")).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				if btn.Clicked() {
					name := prov.Name
					ui.After(func() { m.App.UpdateProxyProviderAsync(name) })
				}
			})
		})
}

func (m *Model) ruleProvidersCard(coreRunning bool) {
	theme := ui.PageTheme()

	ui.Column().FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(m.T("规则集合（Rule Providers）", "Rule Providers")).FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Text(fmt.Sprintf(m.T("%d 个", "%d"), len(m.App.RuleProviders))).FontSize(11).Muted().
					PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				if ui.Button(m.T("更新全部规则集合", "Update All Rule Providers")).Outline().XSmall().
					Disabled(!coreRunning || len(m.App.RuleProviders) == 0).Clicked() {
					m.App.UpdateAllRuleProvidersAsync()
				}
			})

			if len(m.App.RuleProviders) == 0 {
				msg := m.T("当前配置未包含外部规则集合（Rule Providers）。", "The current configuration has no rule providers.")
				if !coreRunning {
					msg = m.T("请先启动或连接 Mihomo 内核以查看规则集合。", "Start or connect to the Mihomo core to see rule providers.")
				}
				ui.Text(msg).FontSize(12).Muted()
				return
			}

			ui.Grid(290).FillWidth().Gap(10).Children(func() {
				for _, prov := range m.App.RuleProviders {
					m.ruleProviderTile(prov, coreRunning)
				}
			})
		})
}

func (m *Model) ruleProviderTile(prov mihomo.RuleProvider, coreRunning bool) {
	theme := ui.PageTheme()
	updating := m.App.IsRuleProviderUpdating(prov.Name)
	inline := strings.EqualFold(prov.VehicleType, "Inline")
	updatedText := m.T("未知更新时间", "Update time unknown")
	if !prov.UpdatedAt.IsZero() {
		updatedText = m.T("更新于 ", "Updated ") + state.FormatRelativeTime(prov.UpdatedAt, m.Lang())
	}

	metaParts := []string{fmt.Sprintf(m.T("%d 条规则", "%d rules"), prov.RuleCount)}
	if prov.Behavior != "" {
		metaParts = append(metaParts, prov.Behavior)
	}
	if prov.Format != "" {
		metaParts = append(metaParts, prov.Format)
	}

	ui.Key("rprov-" + prov.Name)
	ui.Column().Pad(12).Gap(8).Radius(10).
		Background(theme.Background).Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(prov.Name).FontSize(13).Bold().Ellipsis().Grow(1).Basis(0)
				if prov.VehicleType != "" {
					ui.Text(prov.VehicleType).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(5).Background(theme.Muted)
				}
			})

			ui.Text(strings.Join(metaParts, " · ")).FontSize(11).Muted().Ellipsis().FillWidth()

			ui.Row().FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(updatedText).FontSize(11).Muted().Ellipsis().Grow(1).Basis(0)
				if updating {
					ui.Spinner()
				}
				btn := ui.Button(m.T("更新规则集合 ", "Update rule provider ") + prov.Name).Outline().XSmall().
					Disabled(!coreRunning || updating || inline).
					Children(func() {
						ui.Text(m.T("更新", "Update")).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				if btn.Clicked() {
					name := prov.Name
					ui.After(func() { m.App.UpdateRuleProviderAsync(name) })
				}
			})
		})
}
