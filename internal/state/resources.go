package state

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/geodata"
	"shine/internal/mihomo"
)

func normalizeProxyProviders(raw map[string]mihomo.ProxyProvider) []mihomo.ProxyProvider {
	if len(raw) == 0 {
		return nil
	}
	out := make([]mihomo.ProxyProvider, 0, len(raw))
	for k, p := range raw {
		if strings.EqualFold(p.VehicleType, "Compatible") {
			continue
		}
		if p.Name == "" {
			p.Name = k
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func normalizeRuleProviders(raw map[string]mihomo.RuleProvider) []mihomo.RuleProvider {
	if len(raw) == 0 {
		return nil
	}
	out := make([]mihomo.RuleProvider, 0, len(raw))
	for k, r := range raw {
		if r.Name == "" {
			r.Name = k
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// InspectGeoResources independently reads on-disk GeoIP/GeoSite/GeoLite/ASN status
// from Shine's managed work directory without calling POST /configs/geo.
func (s *AppState) InspectGeoResources() {
	s.GeoResources = geodata.InspectStatus(s.Store.WorkDir())
}

// RefreshResourcesAsync refreshes provider status from Mihomo (when connected)
// and independently inspects on-disk Geo databases. Never calls POST /configs/geo.
func (s *AppState) RefreshResourcesAsync() {
	s.InspectGeoResources()
	session, cli := s.controllerSession()
	if cli == nil {
		return
	}
	s.RefreshingResources, s.refreshingResSession = true, session
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rawProxyProvs, proxyErr := cli.ProxyProviders(ctx)
		rawRuleProvs, ruleErr := cli.RuleProviders(ctx)
		geoStatus := geodata.InspectStatus(s.Store.WorkDir())

		s.mu.Lock()
		if session != s.streamSession {
			s.mu.Unlock()
			return
		}
		if proxyErr == nil {
			s.inProxyProviders = normalizeProxyProviders(rawProxyProvs)
			s.inHasProxyProviders = true
		}
		if ruleErr == nil {
			s.inRuleProviders = normalizeRuleProviders(rawRuleProvs)
			s.inHasRuleProviders = true
		}
		s.inGeoResources = geoStatus
		s.inHasGeoResources = true
		s.inClearRefreshingRes = true
		if proxyErr != nil || ruleErr != nil {
			errMsg := ""
			if proxyErr != nil {
				errMsg = proxyErr.Error()
			} else {
				errMsg = ruleErr.Error()
			}
			s.inToasts = append(s.inToasts, ToastMsg{
				Title:   s.T("刷新外部资源失败", "Failed to refresh external resources"),
				Body:    errMsg,
				Kind:    ui.ToastError,
				session: session,
			})
		}
		s.mu.Unlock()
		s.wake()
	}()
}

// IsProxyProviderUpdating reports whether a proxy provider currently has an in-flight update.
func (s *AppState) IsProxyProviderUpdating(name string) bool {
	return s.UpdatingProxyProvider[name]
}

// IsRuleProviderUpdating reports whether a rule provider currently has an in-flight update.
func (s *AppState) IsRuleProviderUpdating(name string) bool {
	return s.UpdatingRuleProvider[name]
}

// UpdateProxyProviderAsync triggers PUT /providers/proxies/{name} and refreshes providers/proxies.
func (s *AppState) UpdateProxyProviderAsync(name string) {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast(s.T("内核未运行", "Core not running"), s.T("请先启动或连接 Mihomo 内核", "Start or connect to the Mihomo core first"), ui.ToastWarning)
		return
	}
	s.mu.Lock()
	if session != s.streamSession {
		s.mu.Unlock()
		return
	}
	if _, busy := s.inFlightProxyProviders[name]; busy {
		s.mu.Unlock()
		return
	}
	s.inFlightProxyProviders[name] = struct{}{}
	s.inDirtyProxyProvBusy = true
	s.mu.Unlock()

	s.UpdatingProxyProvider[name] = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := cli.UpdateProxyProvider(ctx, name)

		var rawProvs map[string]mihomo.ProxyProvider
		var provErr error
		if err == nil {
			rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
			rawProvs, provErr = cli.ProxyProviders(rctx)
			rcancel()
		}

		s.mu.Lock()
		if session != s.streamSession {
			s.mu.Unlock()
			return
		}
		delete(s.inFlightProxyProviders, name)
		s.inDirtyProxyProvBusy = true
		if err != nil {
			s.inToasts = append(s.inToasts, ToastMsg{
				Title:   s.T("更新代理集合失败", "Failed to update proxy provider"),
				Body:    name + s.T("：", ": ") + err.Error(),
				Kind:    ui.ToastError,
				session: session,
			})
		} else {
			if provErr == nil {
				s.inProxyProviders = normalizeProxyProviders(rawProvs)
				s.inHasProxyProviders = true
			}
			s.refreshAllLocked(nil)
			s.inToasts = append(s.inToasts, ToastMsg{
				Title:   s.T("代理集合已更新", "Proxy provider updated"),
				Body:    name,
				Kind:    ui.ToastSuccess,
				session: session,
			})
		}
		s.mu.Unlock()
		s.wake()
	}()
}

// UpdateRuleProviderAsync triggers PUT /providers/rules/{name} and refreshes providers/rules.
func (s *AppState) UpdateRuleProviderAsync(name string) {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast(s.T("内核未运行", "Core not running"), s.T("请先启动或连接 Mihomo 内核", "Start or connect to the Mihomo core first"), ui.ToastWarning)
		return
	}
	s.mu.Lock()
	if session != s.streamSession {
		s.mu.Unlock()
		return
	}
	if _, busy := s.inFlightRuleProviders[name]; busy {
		s.mu.Unlock()
		return
	}
	s.inFlightRuleProviders[name] = struct{}{}
	s.inDirtyRuleProvBusy = true
	s.mu.Unlock()

	s.UpdatingRuleProvider[name] = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := cli.UpdateRuleProvider(ctx, name)

		var rawProvs map[string]mihomo.RuleProvider
		var provErr error
		if err == nil {
			rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
			rawProvs, provErr = cli.RuleProviders(rctx)
			rcancel()
		}

		s.mu.Lock()
		if session != s.streamSession {
			s.mu.Unlock()
			return
		}
		delete(s.inFlightRuleProviders, name)
		s.inDirtyRuleProvBusy = true
		if err != nil {
			s.inToasts = append(s.inToasts, ToastMsg{
				Title:   s.T("更新规则集合失败", "Failed to update rule provider"),
				Body:    name + s.T("：", ": ") + err.Error(),
				Kind:    ui.ToastError,
				session: session,
			})
		} else {
			if provErr == nil {
				s.inRuleProviders = normalizeRuleProviders(rawProvs)
				s.inHasRuleProviders = true
			}
			s.refreshAllLocked(nil)
			s.inToasts = append(s.inToasts, ToastMsg{
				Title:   s.T("规则集合已更新", "Rule provider updated"),
				Body:    name,
				Kind:    ui.ToastSuccess,
				session: session,
			})
		}
		s.mu.Unlock()
		s.wake()
	}()
}

// UpdateAllProxyProvidersAsync triggers updates for every refreshable proxy provider.
func (s *AppState) UpdateAllProxyProvidersAsync() {
	for _, p := range s.ProxyProviders {
		if strings.EqualFold(p.VehicleType, "Inline") {
			continue
		}
		s.UpdateProxyProviderAsync(p.Name)
	}
}

// UpdateAllRuleProvidersAsync triggers updates for every refreshable rule provider.
func (s *AppState) UpdateAllRuleProvidersAsync() {
	for _, r := range s.RuleProviders {
		if strings.EqualFold(r.VehicleType, "Inline") {
			continue
		}
		s.UpdateRuleProviderAsync(r.Name)
	}
}

// UpdateGeoDatabasesAsync triggers POST /configs/geo on the running Mihomo controller,
// then independently re-inspects on-disk Geo database status.
func (s *AppState) UpdateGeoDatabasesAsync() {
	session, cli := s.controllerSession()
	if cli == nil {
		s.PushToast(s.T("内核未运行", "Core not running"), s.T("请先启动或连接 Mihomo 内核", "Start or connect to the Mihomo core first"), ui.ToastWarning)
		return
	}
	if s.UpdatingGeo && s.updatingGeoSession == session {
		return
	}
	s.UpdatingGeo, s.updatingGeoSession = true, session

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		err := cli.UpdateGeoDatabases(ctx)
		geoStatus := geodata.InspectStatus(s.Store.WorkDir())

		toast := ToastMsg{
			Title:   s.T("GEO 数据库已更新", "GEO databases updated"),
			Body:    s.T("已触发 Mihomo 更新并重新检查本地文件状态。", "Mihomo was asked to update the databases, and local file status was checked again."),
			Kind:    ui.ToastSuccess,
			session: session,
		}
		if errors.Is(err, mihomo.ErrUnsupported) {
			toast = ToastMsg{
				Title:   s.T("不支持更新 GEO 数据库", "GEO database updates are unsupported"),
				Body:    s.T("当前 Mihomo 内核不支持 POST /configs/geo 接口。", "This Mihomo core does not support the POST /configs/geo endpoint."),
				Kind:    ui.ToastWarning,
				session: session,
			}
		} else if err != nil {
			toast = ToastMsg{
				Title:   s.T("更新 GEO 数据库失败", "Failed to update GEO databases"),
				Body:    err.Error(),
				Kind:    ui.ToastError,
				session: session,
			}
		}

		s.mu.Lock()
		if session != s.streamSession {
			s.mu.Unlock()
			return
		}
		s.inGeoResources = geoStatus
		s.inHasGeoResources = true
		s.inClearUpdatingGeo = true
		s.inToasts = append(s.inToasts, toast)
		s.mu.Unlock()
		s.wake()
	}()
}
