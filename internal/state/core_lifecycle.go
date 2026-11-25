package state

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

type coreManager interface {
	Status() mihomo.StatusSnapshot
	Client() *mihomo.Client
	StartSidecar(context.Context, string, string, string, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error)
	ConnectExternal(context.Context, mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, error)
	Stop()
}

// StartCoreAsync starts or restarts the managed core, or attaches to an external controller.
func (s *AppState) StartCoreAsync() {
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
	s.lifecycleMu.Lock()
	_ = s.detachCoreLocked()
	s.lifecycleMu.Unlock()

	// Reloads and starts share the runtime path and may reuse the control endpoint.
	s.runtimeMu.Lock()
	cfg := s.Store.Config()
	var cli *mihomo.Client
	var ver mihomo.VersionInfo
	err := ctx.Err()
	if err == nil {
		startCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		cli, ver, err = s.startConfiguredCore(startCtx, cfg)
		cancel()
	}
	s.runtimeMu.Unlock()

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if ctx.Err() != nil {
		// Stop also handles a readiness response that raced with cancellation.
		// Shutdown stops the manager itself after this task completes.
		if s.shutdownDone == nil {
			s.manager.Stop()
		}
		s.finishCoreTaskLocked(s.manager.Status())
		return
	}
	st := s.manager.Status()
	if err != nil || (st.State != mihomo.StateRunning && st.State != mihomo.StateExternal) {
		if err != nil {
			st.LastError = err.Error()
		}
		if st.LastError != "" {
			s.PushToast("Mihomo Core", st.LastError, ui.ToastError)
		}
		s.finishCoreTaskLocked(st)
		return
	}
	if st.State == mihomo.StateRunning {
		s.managedSession = st.Session
		s.managedProxyPort = cfg.Core.MixedPort
	}
	s.StartStreams(cli)
	s.RefreshAllAsync()
	s.PushToast("Mihomo Ready", fmt.Sprintf("Connected to %s (%s)", ver.Version, st.State), ui.ToastSuccess)
	s.applyRequestedProxyLocked()
	s.finishCoreTaskLocked(s.manager.Status())
}

func (s *AppState) startConfiguredCore(ctx context.Context, cfg config.AppConfig) (*mihomo.Client, mihomo.VersionInfo, error) {
	ep := mihomo.Endpoint{Addr: cfg.Core.ControllerAddr, Secret: cfg.Core.Secret}
	if cfg.Core.ExternalMode {
		return s.manager.ConnectExternal(ctx, ep)
	}
	if cfg.Core.UseIPC {
		ep.IPCPath = s.Platform.DefaultIPCPath()
	}
	path, err := s.Store.GenerateRuntimeConfig(cfg, ep.IPCPath)
	if err != nil {
		s.manager.Stop()
		return nil, mihomo.VersionInfo{}, err
	}
	bin := mihomo.DetectBinary(cfg.Core.BinaryPath, s.Store.CoresDir())
	return s.manager.StartSidecar(ctx, bin, s.Store.WorkDir(), path, ep)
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
		defer s.lifecycleMu.Unlock()
		_ = s.detachCoreLocked()
		s.manager.Stop()
		s.finishCoreTaskLocked(s.manager.Status())
	}()
}

func (s *AppState) finishCoreTaskLocked(st mihomo.StatusSnapshot) {
	if s.cancelCoreStart != nil {
		s.cancelCoreStart()
		s.cancelCoreStart = nil
	}
	close(s.coreTask)
	s.coreTask = nil
	s.mu.Lock()
	s.inClearCore = true
	s.inCoreStatus = &st
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) coreExited(st mihomo.StatusSnapshot) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.managedSession == 0 || st.Session != s.managedSession {
		return
	}
	_ = s.detachCoreLocked()
	s.mu.Lock()
	s.inCoreStatus = &st
	s.mu.Unlock()
	s.PushToast("Mihomo Core Stopped", st.LastError, ui.ToastWarning)
}

func (s *AppState) detachCoreLocked() error {
	s.managedSession, s.managedProxyPort = 0, 0
	err := s.releaseSysProxyLocked()
	s.StopStreams()
	return err
}

// Shutdown fences queued starts and restores the OS proxy without changing the user's preference.
func (s *AppState) Shutdown() {
	s.lifecycleMu.Lock()
	if done := s.shutdownDone; done != nil {
		s.lifecycleMu.Unlock()
		<-done
		return
	}
	done := make(chan struct{})
	s.shutdownDone = done
	task := s.coreTask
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
	s.manager.Stop()
	close(done)
}
