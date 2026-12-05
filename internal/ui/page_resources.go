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

func (m *Model) pageResources(c ui.C) {
	theme := c.Theme()
	external := m.isExternalResourceMode()
	coreRunning := m.App.CoreStatus.State == mihomo.StateRunning || m.App.CoreStatus.State == mihomo.StateExternal

	readyGeo, totalGeo := m.geoReadyCount()
	subtitle := fmt.Sprintf(m.T("代理集合 %d · 规则集合 %d · GEO 数据库 %d/%d 就绪", "Proxy Providers %d · Rule Providers %d · GEO %d/%d ready"),
		len(m.App.ProxyProviders), len(m.App.RuleProviders), readyGeo, totalGeo)
	if external {
		subtitle = fmt.Sprintf(m.T("代理集合 %d · 规则集合 %d · 外部内核模式", "Proxy Providers %d · Rule Providers %d · External Core"),
			len(m.App.ProxyProviders), len(m.App.RuleProviders))
	}

	pageHeader(c, m.T("外部资源", "Resources"), subtitle, func() {
		if m.App.RefreshingResources || m.App.UpdatingGeo {
			ui.Spinner(c)
		}
		if ui.Button(c, m.T("刷新状态", "Refresh")).Icon(IconRefresh).Outline().Small().Disabled(m.App.RefreshingResources).Clicked() {
			m.App.RefreshResourcesAsync()
		}
		if ui.Button(c, m.T("更新 GEO", "Update GEO")).Icon(IconUpload).Small().Disabled(!coreRunning || m.App.UpdatingGeo).Clicked() {
			m.App.UpdateGeoDatabasesAsync()
		}
	})

	ui.Scroll(c).Grow(1).FillWidth().Pad(16).Gap(14).Scrollbars().Children(func() {
		m.geoResourcesCard(c, external, coreRunning)
		m.proxyProvidersCard(c, coreRunning)
		m.ruleProvidersCard(c, coreRunning)
	})

	_ = theme
}

func (m *Model) geoResourcesCard(c ui.C, external, coreRunning bool) {
	theme := c.Theme()

	ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "GEO 数据库（GeoIP / GeoSite / GeoLite / ASN）").FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				if coreRunning {
					modeText := "MMDB 模式"
					if m.App.CoreConfig.GeodataMode {
						modeText = "DAT 模式"
					}
					ui.Text(c, modeText).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				}
				if !external {
					if ui.Button(c, "打开工作目录").Outline().XSmall().Clicked() {
						_ = m.App.Platform.OpenFolder(m.App.Store.WorkDir())
					}
				}
			})

			if external {
				ui.Wrap(c, "外部控制器模式下无法直接读取远端内核的工作目录，以下文件状态显示为未知；「更新 GEO」仅触发 POST /configs/geo 更新。").
					FontSize(11).Muted().FillWidth()
			} else {
				ui.Wrap(c, "直接检查托管工作目录（"+m.App.Store.WorkDir()+"）中的本地数据库文件状态；「更新 GEO」仅向运行中内核触发 POST /configs/geo，不作为状态查询。").
					FontSize(11).Muted().FillWidth()
			}

			ui.Grid(c, 220).FillWidth().Gap(8).Children(func() {
				for _, item := range m.App.GeoResources {
					m.geoResourceTile(c, item, external)
				}
			})
		})
}

func (m *Model) geoResourceTile(c ui.C, item geodata.ResourceStatus, external bool) {
	theme := c.Theme()

	badgeText := "缺失"
	badgeBg := theme.Muted
	badgeFg := theme.MutedForeground
	detail := "未找到文件"
	if external {
		badgeText = "未知"
		detail = "由外部内核目录管理"
	} else if item.Err != "" {
		badgeText = "异常"
		badgeBg = theme.Danger.WithAlpha(0.16)
		badgeFg = theme.Danger
		detail = item.Err
	} else if item.Exists {
		badgeText = "已就绪"
		badgeBg = theme.Success.WithAlpha(0.16)
		badgeFg = theme.Success
		detail = fmt.Sprintf("%s · %s", state.FormatBytes(item.Size), state.FormatRelativeTime(item.ModTime))
	}

	ui.Column(c.Key("geo-"+item.Key)).Pad(10).Gap(5).Radius(10).
		Background(theme.Background).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, item.Label).FontSize(13).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Text(c, badgeText).FontSize(10).Bold().Color(badgeFg).
					PadSides(2, 7, 2, 7).Radius(5).Background(badgeBg)
			})
			ui.Text(c, item.Filename).FontSize(11).Muted().Mono().Ellipsis().FillWidth()
			ui.Text(c, detail).FontSize(11).Muted().Ellipsis().FillWidth()
		})
}

func (m *Model) proxyProvidersCard(c ui.C, coreRunning bool) {
	theme := c.Theme()

	ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "代理集合（Proxy Providers）").FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Text(c, fmt.Sprintf("%d 个", len(m.App.ProxyProviders))).FontSize(11).Muted().
					PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				if ui.Button(c, "更新全部代理集合").Outline().XSmall().
					Disabled(!coreRunning || len(m.App.ProxyProviders) == 0).Clicked() {
					m.App.UpdateAllProxyProvidersAsync()
				}
			})

			if len(m.App.ProxyProviders) == 0 {
				msg := "当前配置未包含外部代理集合（Proxy Providers）。"
				if !coreRunning {
					msg = "请先启动或连接 Mihomo 内核以查看代理集合。"
				}
				ui.Text(c, msg).FontSize(12).Muted()
				return
			}

			ui.Grid(c, 290).FillWidth().Gap(10).Children(func() {
				for _, prov := range m.App.ProxyProviders {
					m.proxyProviderTile(c, prov, coreRunning)
				}
			})
		})
}

func (m *Model) proxyProviderTile(c ui.C, prov mihomo.ProxyProvider, coreRunning bool) {
	theme := c.Theme()
	updating := m.App.IsProxyProviderUpdating(prov.Name)
	inline := strings.EqualFold(prov.VehicleType, "Inline")
	updatedText := "未知更新时间"
	if !prov.UpdatedAt.IsZero() {
		updatedText = "更新于 " + state.FormatRelativeTime(prov.UpdatedAt)
	}

	ui.Column(c.Key("pprov-"+prov.Name)).Pad(12).Gap(8).Radius(10).
		Background(theme.Background).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, prov.Name).FontSize(13).Bold().Ellipsis().Grow(1).Basis(0)
				if prov.VehicleType != "" {
					ui.Text(c, prov.VehicleType).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(5).Background(theme.Muted)
				}
			})

			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("%d 个节点", len(prov.Proxies))).FontSize(11).Bold().Color(theme.Primary)
				ui.Spacer(c)
				ui.Text(c, updatedText).FontSize(11).Muted()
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
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("%s / %s", state.FormatBytes(used), state.FormatBytes(prov.SubscriptionInfo.Total))).FontSize(10).Muted()
						ui.Spacer(c)
						ui.Text(c, state.FormatExpire(prov.SubscriptionInfo.Expire)).FontSize(10).Muted()
					})
					ui.Progress(c, frac).FillWidth().Height(5)
				})
			}

			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Spacer(c)
				if updating {
					ui.Spinner(c)
				}
				btn := ui.Button(c, "更新代理集合 "+prov.Name).Outline().XSmall().
					Disabled(!coreRunning || updating || inline).
					Children(func() {
						ui.Text(c, "更新").FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				if btn.Clicked() {
					name := prov.Name
					c.After(func() { m.App.UpdateProxyProviderAsync(name) })
				}
			})
		})
}

func (m *Model) ruleProvidersCard(c ui.C, coreRunning bool) {
	theme := c.Theme()

	ui.Column(c).FillWidth().Pad(14).Gap(10).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "规则集合（Rule Providers）").FontSize(14).Bold().Ellipsis().Grow(1).Basis(0)
				ui.Text(c, fmt.Sprintf("%d 个", len(m.App.RuleProviders))).FontSize(11).Muted().
					PadSides(2, 7, 2, 7).Radius(6).Background(theme.Muted)
				if ui.Button(c, "更新全部规则集合").Outline().XSmall().
					Disabled(!coreRunning || len(m.App.RuleProviders) == 0).Clicked() {
					m.App.UpdateAllRuleProvidersAsync()
				}
			})

			if len(m.App.RuleProviders) == 0 {
				msg := "当前配置未包含外部规则集合（Rule Providers）。"
				if !coreRunning {
					msg = "请先启动或连接 Mihomo 内核以查看规则集合。"
				}
				ui.Text(c, msg).FontSize(12).Muted()
				return
			}

			ui.Grid(c, 290).FillWidth().Gap(10).Children(func() {
				for _, prov := range m.App.RuleProviders {
					m.ruleProviderTile(c, prov, coreRunning)
				}
			})
		})
}

func (m *Model) ruleProviderTile(c ui.C, prov mihomo.RuleProvider, coreRunning bool) {
	theme := c.Theme()
	updating := m.App.IsRuleProviderUpdating(prov.Name)
	inline := strings.EqualFold(prov.VehicleType, "Inline")
	updatedText := "未知更新时间"
	if !prov.UpdatedAt.IsZero() {
		updatedText = "更新于 " + state.FormatRelativeTime(prov.UpdatedAt)
	}

	metaParts := []string{fmt.Sprintf("%d 条规则", prov.RuleCount)}
	if prov.Behavior != "" {
		metaParts = append(metaParts, prov.Behavior)
	}
	if prov.Format != "" {
		metaParts = append(metaParts, prov.Format)
	}

	ui.Column(c.Key("rprov-"+prov.Name)).Pad(12).Gap(8).Radius(10).
		Background(theme.Background).Border(1, theme.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, prov.Name).FontSize(13).Bold().Ellipsis().Grow(1).Basis(0)
				if prov.VehicleType != "" {
					ui.Text(c, prov.VehicleType).FontSize(10).Muted().
						PadSides(2, 7, 2, 7).Radius(5).Background(theme.Muted)
				}
			})

			ui.Text(c, strings.Join(metaParts, " · ")).FontSize(11).Muted().Ellipsis().FillWidth()

			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, updatedText).FontSize(11).Muted().Ellipsis().Grow(1).Basis(0)
				if updating {
					ui.Spinner(c)
				}
				btn := ui.Button(c, "更新规则集合 "+prov.Name).Outline().XSmall().
					Disabled(!coreRunning || updating || inline).
					Children(func() {
						ui.Text(c, "更新").FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium)
					})
				if btn.Clicked() {
					name := prov.Name
					c.After(func() { m.App.UpdateRuleProviderAsync(name) })
				}
			})
		})
}
