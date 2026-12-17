package state

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

const (
	defaultAutoRestartStableWindow = 30 * time.Second
)

var defaultAutoRestartDelays = []time.Duration{
	1 * time.Second,
	3 * time.Second,
	6 * time.Second,
}

type coreAutoRestartSnapshot struct {
	count   int
	pending bool
	halted  bool
}

type coreGCSnapshot struct {
	inFlight  bool
	hasResult bool
	lastAt    time.Time
	lastErr   string
}

func (s *AppState) autoRestartDelay(attempt int) time.Duration {
	delays := s.autoRestartDelays
	if len(delays) == 0 {
		delays = defaultAutoRestartDelays
	}
	if attempt <= 1 {
		return delays[0]
	}
	if attempt-1 < len(delays) {
		return delays[attempt-1]
	}
	return delays[len(delays)-1]
}

func (s *AppState) stableWindow() time.Duration {
	if s.autoRestartStableWindow > 0 {
		return s.autoRestartStableWindow
	}
	return defaultAutoRestartStableWindow
}

func (s *AppState) postAutoRestartStatusLocked() {
	snap := coreAutoRestartSnapshot{
		count:   s.autoRestartCount,
		pending: s.autoRestartPending,
		halted:  s.autoRestartHalted,
	}
	s.mu.Lock()
	s.inAutoRestart = &snap
	s.mu.Unlock()
	s.wake()
}

// cancelAutoRestartLocked stops pending backoff/stability timers.
// When resetState is true, consecutive crash counters and circuit-breaker state are cleared.
func (s *AppState) cancelAutoRestartLocked(resetState bool) {
	s.autoRestartGen++
	if s.autoRestartTimer != nil {
		s.autoRestartTimer.Stop()
		s.autoRestartTimer = nil
	}
	if s.autoRestartStableTimer != nil {
		s.autoRestartStableTimer.Stop()
		s.autoRestartStableTimer = nil
	}
	s.autoRestartPending = false
	if resetState {
		s.autoRestartCount = 0
		s.autoRestartHalted = false
		s.autoRestartDeferredProxy = false
	}
	s.postAutoRestartStatusLocked()
}

// SetAutoRestart persists the crash auto-restart toggle and clears any pending backoff when turned off.
func (s *AppState) SetAutoRestart(enabled bool) bool {
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Core.AutoRestart = enabled
	}); err != nil {
		s.PushToast(s.T("保存运维设置失败", "Failed to save maintenance settings"), err.Error(), ui.ToastError)
		return false
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	if !enabled {
		s.lifecycleMu.Lock()
		s.cancelAutoRestartLocked(true)
		s.lifecycleMu.Unlock()
	}
	return true
}

// SaveCoreOpsSettings persists periodic GC interval and max crash-restart attempts.
func (s *AppState) SaveCoreOpsSettings(autoGCMinutes, autoRestartMax int) bool {
	if autoGCMinutes < 0 {
		s.PushToast(s.T("无效内存回收周期", "Invalid GC interval"), s.T("定时内存回收周期不能小于 0（0 表示关闭）。", "The periodic GC interval cannot be less than 0 (0 disables it)."), ui.ToastError)
		return false
	}
	if autoRestartMax < 1 || autoRestartMax > 10 {
		s.PushToast(s.T("无效重启次数", "Invalid restart limit"), s.T("最大连续重启次数必须在 1 到 10 之间。", "The maximum consecutive restarts must be between 1 and 10."), ui.ToastError)
		return false
	}
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Core.AutoGCMinutes = autoGCMinutes
		c.Core.AutoRestartMax = autoRestartMax
	}); err != nil {
		s.PushToast(s.T("保存运维设置失败", "Failed to save maintenance settings"), err.Error(), ui.ToastError)
		return false
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	s.PushToast(s.T("已保存", "Saved"), s.T("内核运维设置已更新", "Core maintenance settings updated."), ui.ToastSuccess)
	return true
}

func (s *AppState) scheduleAutoRestartLocked(reason string) {
	if s.preview || s.shutdownDone != nil {
		return
	}
	cfg := s.Store.Config()
	if !cfg.Core.AutoRestart || cfg.Core.ExternalMode {
		return
	}
	if cfg.TUN.Enable && !s.Platform.IsElevated() {
		s.PushToast(s.T("Mihomo 内核已停止", "Mihomo core stopped"), s.T("虚拟网卡模式需要手动确认提权，已跳过自动重启。", "TUN mode needs elevation approved by hand, so the automatic restart was skipped."), ui.ToastWarning)
		return
	}

	maxAttempts := cfg.Core.AutoRestartMax
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if s.autoRestartCount >= maxAttempts {
		s.cancelAutoRestartLocked(false)
		s.autoRestartHalted = true
		s.autoRestartDeferredProxy = true
		s.postAutoRestartStatusLocked()
		s.PushToast(s.T("内核自动重启已停止", "Automatic restarts stopped"), fmt.Sprintf(s.T("连续失败已达上限（%d 次），已停止自动重启并保持系统代理释放。", "Reached the limit of %d consecutive failures; automatic restarts are stopped and the system proxy stays released."), maxAttempts), ui.ToastError)
		return
	}

	s.autoRestartCount++
	if s.autoRestartCount >= 2 {
		// Repeated crash within the stability window: defer OS proxy takeover until the restarted core proves stable.
		s.autoRestartDeferredProxy = true
	}
	attempt := s.autoRestartCount
	delay := s.autoRestartDelay(attempt)
	s.autoRestartGen++
	gen := s.autoRestartGen
	if s.autoRestartTimer != nil {
		s.autoRestartTimer.Stop()
	}
	s.autoRestartPending = true
	s.autoRestartTimer = time.AfterFunc(delay, func() {
		s.runScheduledAutoRestart(gen)
	})
	s.postAutoRestartStatusLocked()

	detail := fmt.Sprintf(s.T("将在 %s 后自动重启（第 %d/%d 次）", "Restarting in %s (attempt %d/%d)"), delay, attempt, maxAttempts)
	if reason != "" {
		detail = reason + s.T("；", "; ") + detail
	}
	s.PushToast(s.T("Mihomo 内核意外退出", "Mihomo core exited unexpectedly"), detail, ui.ToastWarning)
}

func (s *AppState) runScheduledAutoRestart(gen uint64) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil || s.autoRestartGen != gen || !s.autoRestartPending || s.coreTask != nil {
		return
	}
	cfg := s.Store.Config()
	if !cfg.Core.AutoRestart || cfg.Core.ExternalMode {
		s.autoRestartPending = false
		s.postAutoRestartStatusLocked()
		return
	}
	s.autoRestartPending = false
	s.autoRestartTimer = nil
	s.postAutoRestartStatusLocked()
	s.postCoreBusy(true)
	s.coreTask = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelCoreStart = cancel
	go s.startCore(ctx, true)
}

func (s *AppState) armAutoRestartStabilityLocked(session uint64) {
	if s.autoRestartStableTimer != nil {
		s.autoRestartStableTimer.Stop()
	}
	gen := s.autoRestartGen
	window := s.stableWindow()
	s.autoRestartStableTimer = time.AfterFunc(window, func() {
		s.lifecycleMu.Lock()
		defer s.lifecycleMu.Unlock()
		if s.shutdownDone != nil || s.autoRestartGen != gen || s.managedSession != session {
			return
		}
		st := s.manager.Status()
		if st.State != mihomo.StateRunning || st.Session != session {
			return
		}
		wasDeferred := s.autoRestartDeferredProxy
		s.autoRestartCount = 0
		s.autoRestartHalted = false
		s.autoRestartDeferredProxy = false
		s.autoRestartStableTimer = nil
		s.postAutoRestartStatusLocked()
		if wasDeferred && s.coreTask == nil {
			s.applyRequestedProxyLocked()
		}
	})
}

// TriggerCoreGCAsync sends PUT /debug/gc to the active Mihomo core.
func (s *AppState) TriggerCoreGCAsync(manual bool) bool {
	if s.preview {
		if manual {
			s.PushToast(s.T("界面预览", "UI preview"), s.T("请使用 go run . 后再执行内核内存回收。", "Use go run . before triggering core memory collection."), ui.ToastInfo)
		}
		return false
	}
	return s.triggerCoreGC(manual, time.Now())
}

// CheckDueCoreGC triggers a scheduled PUT /debug/gc call if AutoGCMinutes has elapsed.
func (s *AppState) CheckDueCoreGC(now time.Time) bool {
	if s.preview {
		return false
	}
	mins := s.Store.Config().Core.AutoGCMinutes
	if mins <= 0 {
		return false
	}
	interval := time.Duration(mins) * time.Minute

	s.mu.Lock()
	session := s.streamSession
	cli := s.streamClient
	inFlight := s.gcInFlightSession == session
	base := s.gcLastAttemptAt
	if base.IsZero() {
		base = s.gcSessionStartedAt
	}
	s.mu.Unlock()

	if cli == nil || session == 0 || inFlight || base.IsZero() {
		return false
	}
	if now.Sub(base) < interval {
		return false
	}
	return s.triggerCoreGC(false, now)
}

func (s *AppState) triggerCoreGC(manual bool, now time.Time) bool {
	s.mu.Lock()
	session := s.streamSession
	cli := s.streamClient
	if cli == nil || session == 0 {
		s.mu.Unlock()
		if manual {
			s.PushToast(s.T("内核未运行", "Core not running"), s.T("请先启动或连接 Mihomo 内核后再回收内存。", "Start or connect to Mihomo before collecting memory."), ui.ToastWarning)
		}
		return false
	}
	if s.gcInFlightSession == session {
		s.mu.Unlock()
		return false
	}
	s.gcInFlightSession = session
	s.gcLastAttemptAt = now
	s.inGCState = &coreGCSnapshot{inFlight: true}
	s.mu.Unlock()
	s.wake()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := cli.TriggerGC(ctx)
		cancel()

		doneAt := time.Now()
		s.mu.Lock()
		if s.streamSession != session {
			s.mu.Unlock()
			return
		}
		s.gcInFlightSession = 0
		snap := coreGCSnapshot{inFlight: false, hasResult: true}
		if err == nil {
			snap.lastAt = doneAt
			s.appendLog(mihomo.LogEntry{
				Time:    doneAt,
				Type:    "info",
				Payload: "[ops] 已触发内核内存回收（PUT /debug/gc）",
			})
		} else {
			if errors.Is(err, mihomo.ErrUnsupported) {
				snap.lastErr = s.T("当前内核未启用 /debug/gc 接口（需将日志等级设为「调试」并重启内核）", "This core does not expose /debug/gc (set the log level to debug and restart the core).")
			} else {
				snap.lastErr = err.Error()
			}
			s.appendLog(mihomo.LogEntry{
				Time:    doneAt,
				Type:    "warning",
				Payload: "[ops] 内核内存回收失败：" + snap.lastErr,
			})
		}
		s.inGCState = &snap
		if manual {
			if err == nil {
				s.inToasts = append(s.inToasts, ToastMsg{
					Title:   s.T("内存回收完成", "Memory collection done"),
					Body:    s.T("已通知 Mihomo 内核执行内存回收。", "Asked the Mihomo core to collect memory."),
					Kind:    ui.ToastSuccess,
					session: session,
				})
			} else {
				kind := ui.ToastError
				if errors.Is(err, mihomo.ErrUnsupported) {
					kind = ui.ToastWarning
				}
				s.inToasts = append(s.inToasts, ToastMsg{
					Title:   s.T("内存回收失败", "Memory collection failed"),
					Body:    snap.lastErr,
					Kind:    kind,
					session: session,
				})
			}
		}
		s.mu.Unlock()
		s.wake()
	}()
	return true
}
