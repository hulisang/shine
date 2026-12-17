package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/mihomo"
)

type coreReleaseUpdate struct {
	channel mihomo.CoreChannel
	info    *mihomo.ReleaseInfo
	err     string
}

type coreDownloadSnapshot struct {
	active   bool
	channel  mihomo.CoreChannel
	progress mihomo.DownloadProgress
}

// RefreshInstalledCores rescans the local cores directory and publishes the updated inventory.
func (s *AppState) RefreshInstalledCores() {
	cores := mihomo.ListInstalledCores(s.Store.CoresDir(), s.Store.Config().Core.BinaryPath)
	s.publishInstalledCores(cores)
}

func (s *AppState) publishInstalledCores(cores []mihomo.InstalledCore) {
	s.mu.Lock()
	s.inInstalledCores = cores
	s.inHasInstalledCores = true
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) publishSwitchingCore(path string) {
	p := path
	s.mu.Lock()
	s.inSwitchingCorePath = &p
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) publishCoreDownload(active bool, channel mihomo.CoreChannel, progress mihomo.DownloadProgress) {
	snap := coreDownloadSnapshot{
		active:   active,
		channel:  channel,
		progress: progress,
	}
	s.mu.Lock()
	s.inCoreDownload = &snap
	s.mu.Unlock()
	s.wake()
}

// FetchCoreReleaseAsync fetches upstream GitHub Release metadata for channel (stable or alpha).
func (s *AppState) FetchCoreReleaseAsync(channel mihomo.CoreChannel) {
	if s.preview {
		s.PushToast(s.T("界面预览", "UI preview"), s.T("请使用 go run . 检查并下载 Mihomo 内核版本。", "Use go run . to check for and download Mihomo core releases."), ui.ToastInfo)
		return
	}
	if channel != mihomo.ChannelStable && channel != mihomo.ChannelAlpha {
		s.PushToast(s.T("无效发布通道", "Invalid release channel"), fmt.Sprintf(s.T("不支持的内核通道：%q", "Unsupported core channel: %q"), channel), ui.ToastError)
		return
	}
	s.mu.Lock()
	if _, busy := s.inFlightCoreReleases[channel]; busy {
		s.mu.Unlock()
		return
	}
	s.inFlightCoreReleases[channel] = struct{}{}
	s.inDirtyCoreReleaseBusy = true
	client := s.coreReleaseClient
	s.mu.Unlock()
	s.wake()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		info, err := client.FetchRelease(ctx, channel)

		s.mu.Lock()
		delete(s.inFlightCoreReleases, channel)
		s.inDirtyCoreReleaseBusy = true
		if err != nil {
			s.inCoreReleases = append(s.inCoreReleases, coreReleaseUpdate{
				channel: channel,
				err:     err.Error(),
			})
		} else {
			cp := info
			s.inCoreReleases = append(s.inCoreReleases, coreReleaseUpdate{
				channel: channel,
				info:    &cp,
			})
		}
		s.mu.Unlock()
		if err != nil {
			s.PushToast(s.T("检查内核版本失败", "Failed to check for core releases"), err.Error(), ui.ToastError)
			return
		}
		s.PushToast(s.T("已获取内核版本", "Core release found"), fmt.Sprintf(s.T("%s（%s）", "%s (%s)"), info.Version, info.AssetName), ui.ToastSuccess)
	}()
}

// DownloadCoreAsync downloads and verifies the selected release into cores/ without activating it.
func (s *AppState) DownloadCoreAsync(rel mihomo.ReleaseInfo) {
	if s.preview {
		s.PushToast(s.T("界面预览", "UI preview"), s.T("请使用 go run . 下载 Mihomo 内核。", "Use go run . to download the Mihomo core."), ui.ToastInfo)
		return
	}
	s.lifecycleMu.Lock()
	shuttingDown := s.shutdownDone != nil
	s.lifecycleMu.Unlock()
	if shuttingDown {
		return
	}

	s.coreDownloadMu.Lock()
	if s.coreDownloadTask != nil {
		s.coreDownloadMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	task := make(chan struct{})
	s.cancelCoreDownload = cancel
	s.coreDownloadTask = task
	client := s.coreReleaseClient
	s.coreDownloadMu.Unlock()

	s.publishCoreDownload(true, rel.Channel, mihomo.DownloadProgress{Downloaded: 0, Total: rel.Size})

	go func() {
		defer func() {
			s.coreDownloadMu.Lock()
			if s.cancelCoreDownload != nil {
				s.cancelCoreDownload()
				s.cancelCoreDownload = nil
			}
			s.coreDownloadTask = nil
			s.coreDownloadMu.Unlock()
			close(task)
		}()

		destPath, err := client.DownloadCore(ctx, rel, s.Store.CoresDir(), func(p mihomo.DownloadProgress) {
			s.publishCoreDownload(true, rel.Channel, p)
		})

		s.publishCoreDownload(false, "", mihomo.DownloadProgress{})
		s.RefreshInstalledCores()

		if err != nil {
			if errors.Is(err, context.Canceled) {
				s.PushToast(s.T("已取消内核下载", "Core download cancelled"), s.T("未保留不完整的临时文件。", "No partial temporary file was kept."), ui.ToastInfo)
				return
			}
			s.PushToast(s.T("下载内核失败", "Failed to download the core"), err.Error(), ui.ToastError)
			return
		}
		s.PushToast(s.T("内核下载完成", "Core downloaded"), fmt.Sprintf(s.T("已校验并保存到 %s，点击「切换并验证」后才会生效。", "Verified and saved to %s; it takes effect after you switch to it and verify."), filepath.Base(destPath)), ui.ToastSuccess)
	}()
}

// CancelCoreDownload cancels an in-flight core download and triggers staging cleanup.
func (s *AppState) CancelCoreDownload() {
	s.coreDownloadMu.Lock()
	cancel := s.cancelCoreDownload
	s.coreDownloadMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *AppState) cancelCoreDownloadAndTakeTask() chan struct{} {
	s.coreDownloadMu.Lock()
	defer s.coreDownloadMu.Unlock()
	if s.cancelCoreDownload != nil {
		s.cancelCoreDownload()
	}
	return s.coreDownloadTask
}

// DeleteInstalledCore removes an unused binary inside the managed cores directory.
func (s *AppState) DeleteInstalledCore(targetPath string) bool {
	if s.preview {
		s.PushToast(s.T("界面预览", "UI preview"), s.T("预览模式不支持删除本地内核文件。", "Preview mode cannot delete local core files."), ui.ToastInfo)
		return false
	}
	cleanTarget, err := filepath.Abs(strings.TrimSpace(targetPath))
	if err != nil {
		s.PushToast(s.T("删除内核失败", "Failed to delete the core"), err.Error(), ui.ToastError)
		return false
	}
	coresDir, err := filepath.Abs(s.Store.CoresDir())
	if err != nil {
		s.PushToast(s.T("删除内核失败", "Failed to delete the core"), err.Error(), ui.ToastError)
		return false
	}
	rel, err := filepath.Rel(coresDir, cleanTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.Contains(rel, string(filepath.Separator)) {
		s.PushToast(s.T("删除内核失败", "Failed to delete the core"), s.T("仅允许删除内核目录中的文件。", "Only files inside the cores directory can be deleted."), ui.ToastError)
		return false
	}
	cfgPath := s.Store.Config().Core.BinaryPath
	runningPath := s.manager.Status().BinaryPath
	if mihomo.SameBinaryPath(cleanTarget, cfgPath) || mihomo.SameBinaryPath(cleanTarget, runningPath) {
		s.PushToast(s.T("无法删除内核", "Cannot delete the core"), s.T("当前正在使用或已配置的内核不能删除，请先切换到其他版本。", "The running or configured core cannot be deleted; switch to another version first."), ui.ToastWarning)
		return false
	}
	if err := os.Remove(cleanTarget); err != nil {
		s.PushToast(s.T("删除内核失败", "Failed to delete the core"), err.Error(), ui.ToastError)
		return false
	}
	s.RefreshInstalledCores()
	s.PushToast(s.T("已删除内核", "Core deleted"), filepath.Base(cleanTarget), ui.ToastInfo)
	return true
}

// SwitchCoreAsync verifies newBinaryPath by starting it and passing the real controller
// readiness check before committing Core.BinaryPath. On failure it preserves the old
// configuration and rolls back to the previous running core when one was active.
func (s *AppState) SwitchCoreAsync(newBinaryPath string) {
	if s.preview {
		s.PushToast(s.T("界面预览", "UI preview"), s.T("请使用 go run . 切换并验证 Mihomo 内核。", "Use go run . to switch and verify the Mihomo core."), ui.ToastInfo)
		return
	}
	candidate := filepath.Clean(strings.TrimSpace(newBinaryPath))
	if candidate == "" {
		s.PushToast(s.T("切换内核失败", "Failed to switch the core"), s.T("内核路径不能为空。", "The core path cannot be empty."), ui.ToastError)
		return
	}
	if info, err := os.Stat(candidate); err != nil || info.IsDir() {
		s.PushToast(s.T("切换内核失败", "Failed to switch the core"), s.T("目标内核文件不存在或不可用。", "The target core file is missing or unusable."), ui.ToastError)
		return
	}
	if s.Store.Config().Core.ExternalMode {
		s.PushToast(s.T("无法切换内核", "Cannot switch the core"), s.T("外部控制器模式下无法切换内置内核，请先关闭外部控制器模式。", "The bundled core cannot be switched in external controller mode; turn external controller mode off first."), ui.ToastWarning)
		return
	}

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.shutdownDone != nil || s.coreTask != nil {
		return
	}
	s.cancelAutoRestartLocked(true)
	s.postCoreBusy(true)
	s.publishSwitchingCore(candidate)
	s.coreTask = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelCoreStart = cancel
	go s.switchCore(ctx, candidate)
}

func (s *AppState) switchCore(ctx context.Context, newBinaryPath string) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	defer s.publishSwitchingCore("")

	oldCfg := s.Store.Config()
	runtimePath := s.Store.RuntimeConfigPath()
	prevRuntimeBytes, readPrevErr := os.ReadFile(runtimePath)
	hadPrevRuntime := readPrevErr == nil

	s.lifecycleMu.Lock()
	prevSt := s.manager.Status()
	wasRunning := prevSt.State == mihomo.StateRunning && prevSt.PID != 0
	oldBinary := prevSt.BinaryPath
	if oldBinary == "" {
		oldBinary = mihomo.DetectBinary(oldCfg.Core.BinaryPath, s.Store.CoresDir())
	}
	s.lifecycleMu.Unlock()

	ep, data, err := s.prepareManagedRuntime(oldCfg)
	if err == nil {
		err = ctx.Err()
	}

	var (
		cli           *mihomo.Client
		ver           mihomo.VersionInfo
		checkedConfig *mihomo.CoreConfig
		tunCheckErr   error
		stoppedOld    bool
	)

	if err == nil {
		if wasRunning {
			s.lifecycleMu.Lock()
			_ = s.detachCoreLocked()
			st := s.manager.Status()
			st.State, st.Version = mihomo.StateStopping, ""
			s.postCoreStatus(st, false)
			s.lifecycleMu.Unlock()

			if stopErr := s.manager.Stop(); stopErr != nil {
				s.lifecycleMu.Lock()
				st := s.manager.Status()
				st.LastError = stopErr.Error()
				s.PushToast(s.T("切换内核失败", "Failed to switch the core"), s.T("停止当前内核失败：", "Failed to stop the current core: ")+stopErr.Error(), ui.ToastError)
				s.finishCoreTaskLocked(st)
				s.lifecycleMu.Unlock()
				return
			}
			stoppedOld = true
		}

		if err = ctx.Err(); err == nil {
			s.postCoreStatus(mihomo.StatusSnapshot{State: mihomo.StateStarting, BinaryPath: newBinaryPath}, false)
			if err = s.Store.WriteRuntimeConfig(data); err == nil {
				cli, ver, checkedConfig, tunCheckErr, err = s.startManagedBinary(ctx, oldCfg, newBinaryPath, ep)
			}
		}
	}

	if err == nil && ctx.Err() == nil {
		st := s.manager.Status()
		if st.State == mihomo.StateRunning {
			commitErr := s.Store.Update(func(c *config.AppConfig) {
				c.Core.BinaryPath = newBinaryPath
			})
			if commitErr == nil {
				s.mu.Lock()
				s.dirtyCfg = true
				s.mu.Unlock()
				s.RefreshInstalledCores()

				s.lifecycleMu.Lock()
				defer s.lifecycleMu.Unlock()
				tunSuperseded := checkedConfig != nil && !s.Store.Config().TUN.Enable
				if tunSuperseded {
					s.profilePending = true
				}
				s.managedSession, s.managedProxyPort, s.managedEndpoint = st.Session, oldCfg.Core.MixedPort, ep
				s.profileApply = appliedProfile(s.Store.Config())
				s.profileApply.Pending = s.profilePending
				s.postProfileApplyLocked()
				s.StartStreams(cli)
				s.syncStartupCoreSettings(oldCfg.Core.Explicit)
				s.refreshAllAsync(checkedConfig)
				s.PushToast(s.T("内核切换成功", "Core switched"), fmt.Sprintf(s.T("已切换至 %s（%s）", "Switched to %s (%s)"), ver.Version, filepath.Base(newBinaryPath)), ui.ToastSuccess)
				if checkedConfig != nil && !tunSuperseded {
					s.reportTUNActivation(*checkedConfig, tunCheckErr)
				}
				s.applyRequestedProxyLocked()
				s.finishCoreTaskLocked(s.manager.Status())
				return
			}
			err = fmt.Errorf(s.T("保存内核配置失败: %w", "Failed to save the core settings: %w"), commitErr)
		} else {
			err = errors.New(s.T("新内核未进入运行状态", "The new core did not reach the running state"))
		}
	}

	// Candidate failed, was cancelled, or commit failed: ensure uncommitted candidate is stopped
	// and preserve/restore the previous core binary & runtime config.
	switchErr := err
	if switchErr == nil {
		switchErr = ctx.Err()
	}

	s.lifecycleMu.Lock()
	shuttingDown := s.shutdownDone != nil
	s.lifecycleMu.Unlock()

	if !shuttingDown {
		_ = s.manager.Stop()
	}

	restorePrevRuntime := func() {
		if hadPrevRuntime {
			_ = s.Store.WriteRuntimeConfig(prevRuntimeBytes)
		} else {
			_ = os.Remove(runtimePath)
		}
	}

	if stoppedOld && ctx.Err() == nil && !shuttingDown && oldBinary != "" {
		rbEP, rbData, rbErr := s.prepareManagedRuntime(oldCfg)
		var (
			rbCli           *mihomo.Client
			rbVer           mihomo.VersionInfo
			rbCheckedConfig *mihomo.CoreConfig
			rbTUNErr        error
		)
		if rbErr == nil {
			s.postCoreStatus(mihomo.StatusSnapshot{State: mihomo.StateStarting, BinaryPath: oldBinary}, false)
			if rbErr = s.Store.WriteRuntimeConfig(rbData); rbErr == nil {
				rbCtx, rbCancel := context.WithTimeout(context.Background(), 10*time.Second)
				rbCli, rbVer, rbCheckedConfig, rbTUNErr, rbErr = s.startManagedBinary(rbCtx, oldCfg, oldBinary, rbEP)
				rbCancel()
			}
		}

		s.RefreshInstalledCores()
		s.lifecycleMu.Lock()
		defer s.lifecycleMu.Unlock()
		st := s.manager.Status()
		if rbErr == nil && st.State == mihomo.StateRunning {
			tunSuperseded := rbCheckedConfig != nil && !s.Store.Config().TUN.Enable
			if tunSuperseded {
				s.profilePending = true
			}
			s.managedSession, s.managedProxyPort, s.managedEndpoint = st.Session, oldCfg.Core.MixedPort, rbEP
			s.profileApply = appliedProfile(oldCfg)
			s.profileApply.Pending = s.profilePending
			s.postProfileApplyLocked()
			s.StartStreams(rbCli)
			s.syncStartupCoreSettings(oldCfg.Core.Explicit)
			s.refreshAllAsync(rbCheckedConfig)
			if rbCheckedConfig != nil && !tunSuperseded {
				s.reportTUNActivation(*rbCheckedConfig, rbTUNErr)
			}
			s.applyRequestedProxyLocked()
			body := fmt.Sprintf(s.T("新内核未能就绪（%v），已回退到旧内核 %s。", "The new core did not become ready (%v); rolled back to the previous core %s."), switchErr, rbVer.Version)
			s.PushToast(s.T("内核切换失败，已回退", "Core switch failed, rolled back"), body, ui.ToastError)
			s.finishCoreTaskLocked(s.manager.Status())
			return
		}
		restorePrevRuntime()
		st = s.manager.Status()
		if st.State == mihomo.StateStopped {
			st.State = mihomo.StateError
		}
		st.LastError = fmt.Sprintf(s.T("切换失败：%v；回退旧内核失败：%v", "Switch failed: %v; rolling back to the previous core failed: %v"), switchErr, rbErr)
		s.PushToast(s.T("内核切换与回退失败", "Core switch and rollback failed"), st.LastError, ui.ToastError)
		s.finishCoreTaskLocked(st)
		return
	}

	restorePrevRuntime()
	s.RefreshInstalledCores()

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	st := s.manager.Status()
	if ctx.Err() != nil {
		s.finishCoreTaskLocked(st)
		return
	}
	if switchErr != nil {
		st.LastError = switchErr.Error()
		if st.State == mihomo.StateStopped {
			st.State = mihomo.StateError
		}
		s.PushToast(s.T("切换内核失败", "Failed to switch the core"), switchErr.Error(), ui.ToastError)
	}
	s.finishCoreTaskLocked(st)
}

func (s *AppState) prepareManagedRuntime(cfg config.AppConfig) (mihomo.Endpoint, []byte, error) {
	ep := mihomo.Endpoint{Addr: cfg.Core.ControllerAddr, Secret: cfg.Core.Secret}
	if ep.Secret == "" {
		ep.Secret = config.NewID() + config.NewID()
		cfg.Core.Secret = ep.Secret
	}
	if cfg.Core.UseIPC {
		ep.IPCPath = sessionIPCPath(s.Platform.DefaultIPCPath())
	}
	data, err := s.Store.BuildRuntimeConfig(cfg, ep.IPCPath)
	return ep, data, err
}

func (s *AppState) startManagedBinary(ctx context.Context, cfg config.AppConfig, binaryPath string, ep mihomo.Endpoint) (*mihomo.Client, mihomo.VersionInfo, *mihomo.CoreConfig, error, error) {
	path := s.Store.RuntimeConfigPath()
	if cfg.TUN.Enable {
		cli, ver, err := s.manager.StartSidecarElevated(ctx, binaryPath, s.Store.WorkDir(), path, ep)
		if err != nil {
			return nil, mihomo.VersionInfo{}, nil, nil, err
		}
		checkCtx, cancelCheck := context.WithTimeout(ctx, 5*time.Second)
		actual, checkErr := waitForTUNActivation(checkCtx, cli)
		cancelCheck()
		return cli, ver, &actual, checkErr, nil
	}
	startCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	cli, ver, err := s.manager.StartSidecar(startCtx, binaryPath, s.Store.WorkDir(), path, ep)
	cancel()
	return cli, ver, nil, nil, err
}
