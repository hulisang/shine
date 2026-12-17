package state

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/webdav"
)

// WebDAVState is the UI-thread snapshot of Shine's WebDAV backup & restore subsystem.
type WebDAVState struct {
	Busy        bool
	BusyAction  string
	Backups     []webdav.RemoteBackup
	LastStatus  string
	LastError   string
	LastSynced  time.Time
	RestoreSeq  uint64
	LastSummary *webdav.RestoreSummary
}

func (st WebDAVState) clone() WebDAVState {
	cp := st
	if len(st.Backups) > 0 {
		cp.Backups = append([]webdav.RemoteBackup(nil), st.Backups...)
	}
	if st.LastSummary != nil {
		s := *st.LastSummary
		cp.LastSummary = &s
	}
	return cp
}

// SetWebDAVHTTPClient overrides the HTTP client used by WebDAV operations (for TLS tests).
func (s *AppState) SetWebDAVHTTPClient(cli *http.Client) {
	s.webdavMu.Lock()
	s.webdavHTTP = cli
	s.webdavMu.Unlock()
}

func (s *AppState) publishWebDAV(st WebDAVState) {
	cp := st.clone()
	s.mu.Lock()
	s.inWebDAV = &cp
	s.mu.Unlock()
	s.wake()
}

func (s *AppState) buildWebDAVClient(cfg config.WebDAVConfig) (*webdav.Client, error) {
	s.webdavMu.Lock()
	httpCli := s.webdavHTTP
	s.webdavMu.Unlock()
	return webdav.NewClient(webdav.ClientConfig{
		BaseURL:  cfg.URL,
		Username: cfg.Username,
		Password: cfg.Password,
		Dir:      cfg.Dir,
		HTTP:     httpCli,
	})
}

// SaveWebDAVConfig validates and persists WebDAV connection & sensitive-field preferences.
func (s *AppState) SaveWebDAVConfig(cfg config.WebDAVConfig) bool {
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.WebDAV = cfg
	}); err != nil {
		s.PushToast("保存 WebDAV 配置失败", err.Error(), ui.ToastError)
		return false
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	s.PushToast("WebDAV 配置已保存", "", ui.ToastSuccess)
	return true
}

// TestWebDAVAsync tests connectivity and ensures the remote backup folder exists.
func (s *AppState) TestWebDAVAsync(cfg config.WebDAVConfig) {
	if s.preview {
		s.PushToast("预览模式不可连接 WebDAV", "", ui.ToastInfo)
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err.Error())
		s.PushToast("WebDAV 配置无效", err.Error(), ui.ToastError)
		return
	}
	if !s.beginWebDAVOp("testing") {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := cli.TestConnection(ctx); err != nil {
			s.finishWebDAVError("WebDAV 连接失败", err.Error())
			return
		}
		list, listErr := cli.ListBackups(ctx)
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		s.webdavCur.LastStatus = "连接成功"
		s.webdavCur.LastSynced = time.Now()
		if listErr == nil {
			s.webdavCur.Backups = list
		}
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast("WebDAV 连接成功", fmt.Sprintf("远端共 %d 份备份", len(snap.Backups)), ui.ToastSuccess)
	}()
}

// RefreshWebDAVBackupsAsync refreshes the list of remote backup archives.
func (s *AppState) RefreshWebDAVBackupsAsync(cfg config.WebDAVConfig) {
	if s.preview {
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err.Error())
		s.PushToast("WebDAV 配置无效", err.Error(), ui.ToastError)
		return
	}
	if !s.beginWebDAVOp("listing") {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		list, err := cli.ListBackups(ctx)
		if err != nil {
			s.finishWebDAVError("获取备份列表失败", err.Error())
			return
		}
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		s.webdavCur.Backups = list
		s.webdavCur.LastSynced = time.Now()
		s.webdavCur.LastStatus = fmt.Sprintf("已加载 %d 份远端备份", len(list))
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.publishWebDAV(snap)
	}()
}

// UploadWebDAVBackupAsync builds a validated backup archive and uploads it to WebDAV.
func (s *AppState) UploadWebDAVBackupAsync(cfg config.WebDAVConfig) {
	if s.preview {
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err.Error())
		s.PushToast("WebDAV 配置无效", err.Error(), ui.ToastError)
		return
	}
	if !s.beginWebDAVOp("uploading") {
		return
	}

	go func() {
		zipBytes, manifest, err := webdav.BuildBackup(s.Store, webdav.BackupOptions{
			IncludeSecrets: cfg.IncludeSecrets,
		})
		if err != nil {
			s.finishWebDAVError("生成备份包失败", err.Error())
			return
		}
		name := webdav.DefaultBackupFilename(manifest.CreatedAt)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := cli.UploadBackup(ctx, name, zipBytes); err != nil {
			s.finishWebDAVError("上传备份失败", err.Error())
			return
		}
		list, listErr := cli.ListBackups(ctx)
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		if listErr == nil {
			s.webdavCur.Backups = list
		}
		s.webdavCur.LastSynced = time.Now()
		s.webdavCur.LastStatus = fmt.Sprintf("已备份 %s（%s）", name, FormatBytes(int64(len(zipBytes))))
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast("WebDAV 备份成功", name, ui.ToastSuccess)
	}()
}

// RestoreWebDAVBackupAsync downloads, strictly validates, and atomically restores a remote backup.
// Corrupted or invalid backups are rejected without modifying local config, profiles, or overrides.
func (s *AppState) RestoreWebDAVBackupAsync(cfg config.WebDAVConfig, name string) {
	if s.preview {
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err.Error())
		s.PushToast("WebDAV 配置无效", err.Error(), ui.ToastError)
		return
	}
	if !s.beginWebDAVOp("restoring") {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		zipBytes, err := cli.DownloadBackup(ctx, name)
		if err != nil {
			s.finishWebDAVError("下载备份失败", err.Error())
			return
		}
		s.runtimeMu.Lock()
		s.lifecycleMu.Lock()
		shuttingDown := s.shutdownDone != nil
		s.lifecycleMu.Unlock()
		if shuttingDown {
			s.runtimeMu.Unlock()
			return
		}
		summary, err := webdav.RestoreBackup(s.Store, zipBytes)
		s.runtimeMu.Unlock()
		if err != nil {
			s.finishWebDAVError("恢复备份被拒绝", err.Error())
			return
		}

		// Mark config dirty so UI thread reloads AppConfig, drafts, and theme cleanly.
		s.mu.Lock()
		s.dirtyCfg = true
		s.inReapplyShortcuts = true
		s.mu.Unlock()

		// Re-apply restored shortcuts and reload core if currently running.
		restoredCfg := s.Store.Config()
		if _, activeCli := s.controllerSession(); activeCli != nil {
			s.ReloadActiveProfileAsync()
		}

		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		s.webdavCur.LastSynced = time.Now()
		s.webdavCur.RestoreSeq++
		s.webdavCur.LastSummary = summary
		s.webdavCur.LastStatus = fmt.Sprintf("已恢复 %s（%d 个订阅，%d 个覆写）", name, summary.ProfileCount, summary.OverrideCount)
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.lifecycleMu.Lock()
		if s.shutdownDone == nil && !restoredCfg.SysProxy.Enabled {
			_ = s.releaseSysProxyLocked()
		}
		s.lifecycleMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast("WebDAV 恢复成功", fmt.Sprintf("已恢复 %d 个订阅与 %d 个覆写", summary.ProfileCount, summary.OverrideCount), ui.ToastSuccess)
	}()
}

// DeleteWebDAVBackupAsync removes a remote backup archive and refreshes the listing.
func (s *AppState) DeleteWebDAVBackupAsync(cfg config.WebDAVConfig, name string) {
	if s.preview {
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err.Error())
		return
	}
	if !s.beginWebDAVOp("deleting") {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := cli.DeleteBackup(ctx, name); err != nil {
			s.finishWebDAVError("删除远端备份失败", err.Error())
			return
		}
		list, listErr := cli.ListBackups(ctx)
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		if listErr == nil {
			s.webdavCur.Backups = list
		}
		s.webdavCur.LastStatus = "已删除 " + name
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast("已删除远端备份", name, ui.ToastInfo)
	}()
}

func (s *AppState) beginWebDAVOp(action string) bool {
	s.webdavMu.Lock()
	if s.webdavCur.Busy {
		s.webdavMu.Unlock()
		return false
	}
	s.webdavCur.Busy = true
	s.webdavCur.BusyAction = action
	s.webdavCur.LastError = ""
	snap := s.webdavCur.clone()
	s.webdavMu.Unlock()
	s.publishWebDAV(snap)
	return true
}

func (s *AppState) setWebDAVError(msg string) {
	s.webdavMu.Lock()
	s.webdavCur.LastError = msg
	snap := s.webdavCur.clone()
	s.webdavMu.Unlock()
	s.publishWebDAV(snap)
}

func (s *AppState) finishWebDAVError(toastTitle, msg string) {
	s.webdavMu.Lock()
	s.webdavCur.Busy = false
	s.webdavCur.BusyAction = ""
	s.webdavCur.LastError = msg
	snap := s.webdavCur.clone()
	s.webdavMu.Unlock()
	s.publishWebDAV(snap)
	s.PushToast(toastTitle, msg, ui.ToastError)
}
