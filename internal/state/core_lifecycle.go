package state

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/vivaui/viva/ui"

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

// StartCoreAsync starts or restarts the managed core, or attaches to an external controller.
func (s *AppState) StartCoreAsync() {
	if s.preview {
		s.PushToast("UI Preview", "Use go run . to start or connect to Mihomo.", ui.ToastInfo)
		return
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil || s.coreTask != nil {
		return
	}
	s.BusyCore = true
	s.coreTask = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelCoreStart = cancel
	go s.startCore(ctx)
}

func (s *AppState) startCore(ctx context.Context) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()

	cfg := s.Store.Config()
	ep := mihomo.Endpoint{Addr: cfg.Core.ControllerAddr, Secret: cfg.Core.Secret}
	path := s.Store.RuntimeConfigPath()
	var data, previous []byte
	err := ctx.Err()
	if err == nil && !cfg.Core.ExternalMode {
		if cfg.Core.UseIPC {
			ep.IPCPath = s.Platform.DefaultIPCPath()
		}
		data, err = s.Store.BuildRuntimeConfig(cfg, ep.IPCPath)
		if err == nil {
			previous, err = os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			} else if err != nil {
				err = fmt.Errorf("read previous runtime config: %w", err)
			}
		}
	}

	var cli *mihomo.Client
	var ver mihomo.VersionInfo
	var checkedConfig *mihomo.CoreConfig
	var tunCheckErr error
	wroteConfig := false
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
			startCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			if cfg.Core.ExternalMode {
				cli, ver, err = s.manager.ConnectExternal(startCtx, ep)
			} else if err = s.Store.WriteRuntimeConfig(data); err == nil {
				wroteConfig = true
				bin := mihomo.DetectBinary(cfg.Core.BinaryPath, s.Store.CoresDir())
				if cfg.TUN.Enable {
					cli, ver, err = s.manager.StartSidecarElevated(startCtx, bin, s.Store.WorkDir(), path, ep)
					if err == nil {
						checkCtx, cancelCheck := context.WithTimeout(startCtx, 5*time.Second)
						actual, checkErr := waitForTUNActivation(checkCtx, cli)
						cancelCheck()
						checkedConfig, tunCheckErr = &actual, checkErr
					}
				} else {
					cli, ver, err = s.manager.StartSidecar(startCtx, bin, s.Store.WorkDir(), path, ep)
				}
			}
			cancel()
		}
	}

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	st := s.manager.Status()
	if wroteConfig && (err != nil || ctx.Err() != nil || st.State != mihomo.StateRunning) {
		var restoreErr error
		if previous == nil {
			restoreErr = os.Remove(path)
		} else {
			restoreErr = s.Store.WriteRuntimeConfig(previous)
		}
		if restoreErr != nil {
			s.PushToast("Restore Runtime Config Failed", restoreErr.Error(), ui.ToastError)
		}
	}
	if ctx.Err() != nil {
		// Stop also handles a readiness response that raced with cancellation.
		// Shutdown stops the manager itself after this task completes.
		if s.shutdownDone == nil {
			_ = s.detachCoreLocked()
			if err := s.manager.Stop(); err != nil {
				s.PushToast("Mihomo Stop Failed", err.Error(), ui.ToastError)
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
		if st.LastError != "" {
			toastTitle := "Mihomo Core"
			if errors.Is(err, mihomo.ErrElevationDenied) {
				toastTitle = "TUN Elevation Canceled"
			}
			s.PushToast(toastTitle, st.LastError, ui.ToastError)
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
	s.refreshAllAsync(checkedConfig)
	s.PushToast("Mihomo Ready", fmt.Sprintf("Connected to %s (%s)", ver.Version, st.State), ui.ToastSuccess)
	if checkedConfig != nil && !tunSuperseded {
		s.reportTUNActivation(*checkedConfig, tunCheckErr)
	}
	s.applyRequestedProxyLocked()
	s.finishCoreTaskLocked(s.manager.Status())
}

// StopCoreAsync releases the OS proxy before stopping the managed core.
func (s *AppState) StopCoreAsync() {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil {
		return
	}
	if s.coreTask != nil {
		if s.cancelCoreStart != nil {
			s.cancelCoreStart()
		}
		return
	}
	s.BusyCore = true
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
			s.PushToast("Mihomo Stop Failed", err.Error(), ui.ToastError)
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

func (s *AppState) postCoreStatus(st mihomo.StatusSnapshot, finished bool) {
	s.mu.Lock()
	s.inClearCore = s.inClearCore || finished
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
	s.postCoreStatus(st, false)
	s.PushToast("Mihomo Core Stopped", st.LastError, ui.ToastWarning)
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
	s.stopProfileScheduler()
	s.lifecycleMu.Lock()
	if done := s.shutdownDone; done != nil {
		s.lifecycleMu.Unlock()
		<-done
		return
	}
	done := make(chan struct{})
	s.shutdownDone = done
	s.profilePending, s.profileManual = false, false
	task, profileTask := s.coreTask, s.profileTask
	if s.cancelCoreStart != nil {
		s.cancelCoreStart()
	}
	if err := s.detachCoreLocked(); err != nil {
		log.Printf("shine: system proxy on quit: %v", err)
	}
	s.lifecycleMu.Unlock()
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
