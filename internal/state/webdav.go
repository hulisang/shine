package state

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/vivaui/viva/ui"

	"shine/internal/config"
	"shine/internal/i18n"
	"shine/internal/webdav"
)

// WebDAVState is the UI-thread snapshot of Shine's WebDAV backup & restore subsystem.
//
// LastStatus/LastError hold the Simplified Chinese text; LastStatusEN/LastErrorEN hold the same
// result in English, so the settings card can show the right one even when the display language
// changes after the operation finished.
type WebDAVState struct {
	Busy         bool
	BusyAction   string
	Backups      []webdav.RemoteBackup
	LastStatus   string
	LastStatusEN string
	LastError    string
	LastErrorEN  string
	LastSynced   time.Time
	RestoreSeq   uint64
	LastSummary  *webdav.RestoreSummary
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
		s.PushToast(s.T("保存 WebDAV 配置失败", "Failed to save WebDAV settings"), s.webdavErrorText(err), ui.ToastError)
		return false
	}
	s.Cfg = s.Store.Config()
	s.ConfigRev++
	s.PushToast(s.T("WebDAV 配置已保存", "WebDAV settings saved"), "", ui.ToastSuccess)
	return true
}

// TestWebDAVAsync tests connectivity and ensures the remote backup folder exists.
func (s *AppState) TestWebDAVAsync(cfg config.WebDAVConfig) {
	if s.preview {
		s.PushToast(s.T("预览模式不可连接 WebDAV", "WebDAV is unavailable in preview mode"), "", ui.ToastInfo)
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err)
		s.PushToast(s.T("WebDAV 配置无效", "Invalid WebDAV settings"), s.webdavErrorText(err), ui.ToastError)
		return
	}
	if !s.beginWebDAVOp("testing") {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := cli.TestConnection(ctx); err != nil {
			s.finishWebDAVError("WebDAV 连接失败", "WebDAV connection failed", err)
			return
		}
		list, listErr := cli.ListBackups(ctx)
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		s.webdavCur.LastErrorEN = ""
		s.webdavCur.LastStatus = "连接成功"
		s.webdavCur.LastStatusEN = "Connected"
		s.webdavCur.LastSynced = time.Now()
		if listErr == nil {
			s.webdavCur.Backups = list
		}
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast(
			s.T("WebDAV 连接成功", "WebDAV connected"),
			fmt.Sprintf(s.T("远端共 %d 份备份", "%d remote backups"), len(snap.Backups)),
			ui.ToastSuccess,
		)
	}()
}

// RefreshWebDAVBackupsAsync refreshes the list of remote backup archives.
func (s *AppState) RefreshWebDAVBackupsAsync(cfg config.WebDAVConfig) {
	if s.preview {
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err)
		s.PushToast(s.T("WebDAV 配置无效", "Invalid WebDAV settings"), s.webdavErrorText(err), ui.ToastError)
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
			s.finishWebDAVError("获取备份列表失败", "Failed to fetch the backup list", err)
			return
		}
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		s.webdavCur.LastErrorEN = ""
		s.webdavCur.Backups = list
		s.webdavCur.LastSynced = time.Now()
		s.webdavCur.LastStatus = fmt.Sprintf("已加载 %d 份远端备份", len(list))
		s.webdavCur.LastStatusEN = fmt.Sprintf("Loaded %d remote backups", len(list))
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
		s.setWebDAVError(err)
		s.PushToast(s.T("WebDAV 配置无效", "Invalid WebDAV settings"), s.webdavErrorText(err), ui.ToastError)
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
			s.finishWebDAVError("生成备份包失败", "Failed to build the backup archive", err)
			return
		}
		name := webdav.DefaultBackupFilename(manifest.CreatedAt)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := cli.UploadBackup(ctx, name, zipBytes); err != nil {
			s.finishWebDAVError("上传备份失败", "Failed to upload the backup", err)
			return
		}
		list, listErr := cli.ListBackups(ctx)
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		s.webdavCur.LastErrorEN = ""
		if listErr == nil {
			s.webdavCur.Backups = list
		}
		s.webdavCur.LastSynced = time.Now()
		size := FormatBytes(int64(len(zipBytes)))
		s.webdavCur.LastStatus = fmt.Sprintf("已备份 %s（%s）", name, size)
		s.webdavCur.LastStatusEN = fmt.Sprintf("Backed up %s (%s)", name, size)
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast(s.T("WebDAV 备份成功", "WebDAV backup succeeded"), name, ui.ToastSuccess)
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
		s.setWebDAVError(err)
		s.PushToast(s.T("WebDAV 配置无效", "Invalid WebDAV settings"), s.webdavErrorText(err), ui.ToastError)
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
			s.finishWebDAVError("下载备份失败", "Failed to download the backup", err)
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
			s.finishWebDAVError("恢复备份被拒绝", "The backup was rejected", err)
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
		s.webdavCur.LastErrorEN = ""
		s.webdavCur.LastSynced = time.Now()
		s.webdavCur.RestoreSeq++
		s.webdavCur.LastSummary = summary
		s.webdavCur.LastStatus = fmt.Sprintf("已恢复 %s（%d 个订阅，%d 个覆写）", name, summary.ProfileCount, summary.OverrideCount)
		s.webdavCur.LastStatusEN = fmt.Sprintf("Restored %s (%d profiles, %d overrides)", name, summary.ProfileCount, summary.OverrideCount)
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.lifecycleMu.Lock()
		if s.shutdownDone == nil && !restoredCfg.SysProxy.Enabled {
			_ = s.releaseSysProxyLocked()
		}
		s.lifecycleMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast(
			s.T("WebDAV 恢复成功", "WebDAV restore succeeded"),
			fmt.Sprintf(s.T("已恢复 %d 个订阅与 %d 个覆写", "Restored %d profiles and %d overrides"), summary.ProfileCount, summary.OverrideCount),
			ui.ToastSuccess,
		)
	}()
}

// DeleteWebDAVBackupAsync removes a remote backup archive and refreshes the listing.
func (s *AppState) DeleteWebDAVBackupAsync(cfg config.WebDAVConfig, name string) {
	if s.preview {
		return
	}
	cli, err := s.buildWebDAVClient(cfg)
	if err != nil {
		s.setWebDAVError(err)
		return
	}
	if !s.beginWebDAVOp("deleting") {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := cli.DeleteBackup(ctx, name); err != nil {
			s.finishWebDAVError("删除远端备份失败", "Failed to delete the remote backup", err)
			return
		}
		list, listErr := cli.ListBackups(ctx)
		s.webdavMu.Lock()
		s.webdavCur.Busy = false
		s.webdavCur.BusyAction = ""
		s.webdavCur.LastError = ""
		s.webdavCur.LastErrorEN = ""
		if listErr == nil {
			s.webdavCur.Backups = list
		}
		s.webdavCur.LastStatus = "已删除 " + name
		s.webdavCur.LastStatusEN = "Deleted " + name
		snap := s.webdavCur.clone()
		s.webdavMu.Unlock()
		s.publishWebDAV(snap)
		s.PushToast(s.T("已删除远端备份", "Remote backup deleted"), name, ui.ToastInfo)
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
	s.webdavCur.LastErrorEN = ""
	snap := s.webdavCur.clone()
	s.webdavMu.Unlock()
	s.publishWebDAV(snap)
	return true
}

// webdavErrorStrings returns err rendered in both supported languages so the snapshot can follow a
// later display-language switch; i18n.Errorf errors carry a translation of their own.
func webdavErrorStrings(err error) (zh, en string) {
	if err == nil {
		return "", ""
	}
	return i18n.ErrorText(err, config.LangZH), i18n.ErrorText(err, config.LangEN)
}

// webdavErrorText renders err for the current display language (safe off the UI thread).
func (s *AppState) webdavErrorText(err error) string {
	return i18n.ErrorText(err, s.Language())
}

func (s *AppState) setWebDAVError(err error) {
	zh, en := webdavErrorStrings(err)
	s.webdavMu.Lock()
	s.webdavCur.LastError = zh
	s.webdavCur.LastErrorEN = en
	snap := s.webdavCur.clone()
	s.webdavMu.Unlock()
	s.publishWebDAV(snap)
}

func (s *AppState) finishWebDAVError(titleZH, titleEN string, err error) {
	zh, en := webdavErrorStrings(err)
	s.webdavMu.Lock()
	s.webdavCur.Busy = false
	s.webdavCur.BusyAction = ""
	s.webdavCur.LastError = zh
	s.webdavCur.LastErrorEN = en
	snap := s.webdavCur.clone()
	s.webdavMu.Unlock()
	s.publishWebDAV(snap)
	s.PushToast(s.T(titleZH, titleEN), s.webdavErrorText(err), ui.ToastError)
}
