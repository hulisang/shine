package state

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

type coreManager interface {
	Status() mihomo.StatusSnapshot
	Client() *mihomo.Client
	StartSidecar(context.Context, string, string, string, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error)
	StartSidecarElevated(context.Context, string, string, string, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error)
	ConnectExternal(context.Context, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error)
	Stop() error
}

func sessionIPCPath(base string) string {
	if base == "" {
		return ""
	}
	id := config.NewID()
	if strings.HasPrefix(base, `\\.\pipe\`) {
		return base + "-" + id
	}
	ext := filepath.Ext(base)
	return strings.TrimSuffix(base, ext) + "-" + id + ext
}

// StartCoreAsync starts or restarts the managed core, or attaches to an external controller.
func (s *AppState) StartCoreAsync() {
	if s.preview {
		s.PushToast(s.T("界面预览", "UI preview"), s.T("请使用 go run . 启动或连接 Mihomo 内核。", "Use go run . to start or connect the Mihomo core."), ui.ToastInfo)
		return
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil || s.coreTask != nil {
		return
	}
	s.cancelAutoRestartLocked(true)
	s.postCoreBusy(true)
	s.coreTask = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelCoreStart = cancel
	go s.startCore(ctx, false)
}

func (s *AppState) startCore(ctx context.Context, fromAutoRestart bool) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()

	cfg := s.Store.Config()
	ep := mihomo.Endpoint{Addr: cfg.Core.ControllerAddr, Secret: cfg.Core.Secret}
	path := s.Store.RuntimeConfigPath()
	var data []byte
	err := ctx.Err()
	if err == nil && !cfg.Core.ExternalMode {
		if ep.Secret == "" {
			ep.Secret = config.NewID() + config.NewID()
			cfg.Core.Secret = ep.Secret
		}
		if cfg.Core.UseIPC {
			ep.IPCPath = sessionIPCPath(s.Platform.DefaultIPCPath())
		}
		data, err = s.Store.BuildRuntimeConfig(cfg, ep.IPCPath)
	}

	var cli *mihomo.Client
	var ver mihomo.VersionInfo
	var checkedConfig *mihomo.CoreConfig
	var tunCheckErr error
	if err == nil && ctx.Err() == nil {
		s.lifecycleMu.Lock()
		_ = s.detachCoreLocked()
		st := s.manager.Status()
		stopPrevious := st.PID != 0 || st.State == mihomo.StateExternal
		if stopPrevious {
			st.State, st.Version = mihomo.StateStopping, ""
			s.postCoreStatus(st, false)
		} else {
			s.postCoreStatus(mihomo.StatusSnapshot{State: mihomo.StateStarting}, false)
		}
		s.lifecycleMu.Unlock()

		if stopPrevious {
			err = s.manager.Stop()
			if err == nil && ctx.Err() == nil {
				s.postCoreStatus(mihomo.StatusSnapshot{State: mihomo.StateStarting}, false)
			}
		}
		if err == nil && ctx.Err() == nil {
			if cfg.Core.ExternalMode {
				startCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				cli, ver, err = s.manager.ConnectExternal(startCtx, ep)
				cancel()
			} else {
				err = s.Store.WriteRuntimeConfig(data)
				if err == nil {
					bin := mihomo.DetectBinary(cfg.Core.BinaryPath, s.Store.CoresDir())
					if cfg.TUN.Enable {
						// The manager starts its readiness timeout after Windows returns from the UAC prompt.
						cli, ver, err = s.manager.StartSidecarElevated(ctx, bin, s.Store.WorkDir(), path, ep)
						if err == nil {
							checkCtx, cancelCheck := context.WithTimeout(ctx, 5*time.Second)
							actual, checkErr := waitForTUNActivation(checkCtx, cli)
							cancelCheck()
							checkedConfig, tunCheckErr = &actual, checkErr
						}
					} else {
						startCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
						cli, ver, err = s.manager.StartSidecar(startCtx, bin, s.Store.WorkDir(), path, ep)
						cancel()
					}
				}
			}
		}
	}

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	st := s.manager.Status()
	if ctx.Err() != nil {
		// Stop also handles a readiness response that raced with cancellation.
		// Shutdown stops the manager itself after this task completes.
		if s.shutdownDone == nil {
			_ = s.detachCoreLocked()
			if err := s.manager.Stop(); err != nil {
				s.PushToast(s.T("停止内核失败", "Failed to stop the core"), err.Error(), ui.ToastError)
			}
		}
		s.finishCoreTaskLocked(s.manager.Status())
		return
	}
	if err != nil || (st.State != mihomo.StateRunning && st.State != mihomo.StateExternal) {
		if err != nil {
			st.LastError = err.Error()
			if st.State == mihomo.StateStopped {
				st.State = mihomo.StateError
			}
			if cfg.TUN.Enable && s.Store.Config().TUN.Enable {
				s.setTUNLastError(err.Error())
			}
		}
		if st.LastError != "" && !fromAutoRestart {
			toastTitle := s.T("Mihomo 内核", "Mihomo core")
			if errors.Is(err, mihomo.ErrElevationDenied) {
				toastTitle = s.T("已取消虚拟网卡提权", "TUN elevation cancelled")
			}
			s.PushToast(toastTitle, st.LastError, ui.ToastError)
		}
		if fromAutoRestart && s.shutdownDone == nil {
			s.scheduleAutoRestartLocked(st.LastError)
		}
		s.finishCoreTaskLocked(st)
		return
	}
	tunSuperseded := false
	if st.State == mihomo.StateRunning {
		tunSuperseded = checkedConfig != nil && !s.Store.Config().TUN.Enable
		if tunSuperseded {
			s.profilePending = true
		}
		s.managedSession, s.managedProxyPort, s.managedEndpoint = st.Session, cfg.Core.MixedPort, ep
		s.profileApply = appliedProfile(cfg)
		s.profileApply.Pending = s.profilePending
		s.postProfileApplyLocked()
	}
	s.StartStreams(cli)
	s.syncStartupCoreSettings(cfg.Core.Explicit)
	s.refreshAllAsync(checkedConfig)
	stateText := s.T("运行中", "Running")
	if st.State == mihomo.StateExternal {
		stateText = s.T("外部内核", "External core")
	}
	s.PushToast(s.T("内核已就绪", "Core ready"), fmt.Sprintf(s.T("已连接到 %s（%s）", "Connected to %s (%s)"), ver.Version, stateText), ui.ToastSuccess)
	if checkedConfig != nil && !tunSuperseded {
		s.reportTUNActivation(*checkedConfig, tunCheckErr)
	}
	if !fromAutoRestart || !s.autoRestartDeferredProxy {
		s.applyRequestedProxyLocked()
	}
	if fromAutoRestart && st.State == mihomo.StateRunning {
		s.armAutoRestartStabilityLocked(st.Session)
	}
	s.finishCoreTaskLocked(s.manager.Status())
}

// StopCoreAsync releases the OS proxy before stopping the managed core.
func (s *AppState) StopCoreAsync() {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil {
		return
	}
	s.cancelAutoRestartLocked(true)
	if s.coreTask != nil {
		if s.cancelCoreStart != nil {
			s.cancelCoreStart()
		}
		return
	}
	s.postCoreBusy(true)
	s.coreTask = make(chan struct{})
	go func() {
		s.lifecycleMu.Lock()
		_ = s.detachCoreLocked()
		st := s.manager.Status()
		if st.PID != 0 {
			st.State, st.Version = mihomo.StateStopping, ""
			s.postCoreStatus(st, false)
		}
		s.lifecycleMu.Unlock()
		s.runtimeMu.Lock()
		defer s.runtimeMu.Unlock()
		if err := s.manager.Stop(); err != nil {
			s.PushToast(s.T("停止内核失败", "Failed to stop the core"), err.Error(), ui.ToastError)
		}
		s.lifecycleMu.Lock()
		s.finishCoreTaskLocked(s.manager.Status())
		s.lifecycleMu.Unlock()
	}()
}

func (s *AppState) finishCoreTaskLocked(st mihomo.StatusSnapshot) {
	if s.cancelCoreStart != nil {
		s.cancelCoreStart()
		s.cancelCoreStart = nil
	}
	close(s.coreTask)
	s.coreTask = nil
	s.postCoreStatus(st, true)
	s.startProfileTaskLocked()
}

func (s *AppState) postCoreBusy(busy bool) {
	s.mu.Lock()
	s.inBusyCore = &busy
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) postCoreStatus(st mihomo.StatusSnapshot, finished bool) {
	s.mu.Lock()
	if finished {
		v := false
		s.inBusyCore = &v
	}
	s.inCoreStatus = &st
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) coreExited(st mihomo.StatusSnapshot) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil || s.manager.Status().Session != st.Session {
		return
	}
	if s.managedSession == 0 || st.Session != s.managedSession {
		if s.coreTask == nil && st.State == mihomo.StateStopped && st.StopMethod != "" {
			s.postCoreStatus(st, false) // a stop previously reported as unconfirmed has completed
		}
		return
	}
	_ = s.detachCoreLocked()
	if s.autoRestartStableTimer != nil {
		s.autoRestartStableTimer.Stop()
		s.autoRestartStableTimer = nil
	}
	s.postCoreStatus(st, false)
	cfg := s.Store.Config()
	if !s.preview && s.coreTask == nil && cfg.Core.AutoRestart && !cfg.Core.ExternalMode {
		s.scheduleAutoRestartLocked(st.LastError)
		return
	}
	s.PushToast(s.T("Mihomo 内核已停止", "Mihomo core stopped"), st.LastError, ui.ToastWarning)
}

func (s *AppState) detachCoreLocked() error {
	s.managedSession, s.managedProxyPort, s.managedEndpoint = 0, 0, mihomo.Endpoint{}
	s.profileApply = ProfileApplySnapshot{Pending: s.profilePending}
	s.postProfileApplyLocked()
	s.StopStreams()
	return s.releaseSysProxyLocked()
}

// Shutdown fences queued starts and restores the OS proxy without changing the user's preference.
func (s *AppState) Shutdown() {
	s.CancelAppUpdateDownload()
	s.StopGlobalShortcuts()
	s.stopProfileScheduler()
	downloadTask := s.cancelCoreDownloadAndTakeTask()
	s.lifecycleMu.Lock()
	if done := s.shutdownDone; done != nil {
		s.lifecycleMu.Unlock()
		<-done
		return
	}
	done := make(chan struct{})
	s.shutdownDone = done
	s.cancelAutoRestartLocked(true)
	s.profilePending, s.profileManual = false, false
	task, profileTask := s.coreTask, s.profileTask
	if s.cancelCoreStart != nil {
		s.cancelCoreStart()
	}
	if err := s.detachCoreLocked(); err != nil {
		log.Printf("shine: system proxy on quit: %v", err)
	}
	s.lifecycleMu.Unlock()
	if downloadTask != nil {
		<-downloadTask
	}
	if task != nil {
		<-task
	}
	if profileTask != nil {
		<-profileTask
	}
	if err := s.manager.Stop(); err != nil {
		log.Printf("shine: mihomo on quit: %v", err)
	}
	close(done)
}
