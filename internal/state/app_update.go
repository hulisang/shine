package state

import (
	"context"
	"path/filepath"
	"time"

	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/update"

	"shine/internal/appupdate"
)

// AvailableAppUpdate holds verified release metadata and optional downloaded artifact path.
type AvailableAppUpdate struct {
	Version      string
	Date         time.Time
	NotesURL     string
	Asset        update.Asset
	DownloadPath string
}

// AppUpdateState is the UI-thread snapshot of Shine's self-update subsystem.
type AppUpdateState struct {
	CurrentVersion     string
	InstallKind        appupdate.InstallKind
	Configured         bool
	UnconfiguredReason string
	FeedURL            string
	Checking           bool
	Downloading        bool
	Installing         bool
	UpToDate           bool
	DownloadedBytes    int64
	TotalBytes         int64
	InstallStep        string
	Available          *AvailableAppUpdate
	LastChecked        time.Time
	LastError          string
}

func initialAppUpdateState() AppUpdateState {
	configured, reason := appupdate.Configured()
	return AppUpdateState{
		CurrentVersion:     appupdate.CurrentVersion(),
		InstallKind:        appupdate.DetectInstallKind(""),
		Configured:         configured,
		UnconfiguredReason: reason,
		FeedURL:            appupdate.FeedURL(),
	}
}

func (st AppUpdateState) clone() AppUpdateState {
	cp := st
	if st.Available != nil {
		av := *st.Available
		cp.Available = &av
	}
	return cp
}

// SetAppUpdateService overrides the default Ed25519-backed update service (primarily for tests).
func (s *AppState) SetAppUpdateService(svc *appupdate.Service, kind appupdate.InstallKind, version, feedURL string) {
	s.appUpdateMu.Lock()
	s.appUpdateSvc = svc
	if kind != "" {
		s.appUpdateCur.InstallKind = kind
	}
	if version != "" {
		s.appUpdateCur.CurrentVersion = version
	}
	if feedURL != "" {
		s.appUpdateCur.FeedURL = feedURL
	}
	s.appUpdateCur.Configured = svc != nil
	if svc != nil {
		s.appUpdateCur.UnconfiguredReason = ""
	}
	snap := s.appUpdateCur.clone()
	s.appUpdateMu.Unlock()

	s.AppUpdate = snap
	s.publishAppUpdate(snap)
}

// SetAppQuitHandler attaches the clean application exit callback used when handing off an update.
func (s *AppState) SetAppQuitHandler(fn func()) {
	s.appUpdateMu.Lock()
	s.appQuitFn = fn
	s.appUpdateMu.Unlock()
}

func (s *AppState) ensureAppUpdateServiceLocked() (*appupdate.Service, error) {
	if s.appUpdateSvc != nil {
		return s.appUpdateSvc, nil
	}
	svc, err := appupdate.NewDefaultService()
	if err != nil {
		return nil, err
	}
	s.appUpdateSvc = svc
	return svc, nil
}

func (s *AppState) publishAppUpdate(st AppUpdateState) {
	cp := st.clone()
	s.mu.Lock()
	s.inAppUpdate = &cp
	s.mu.Unlock()
	s.wake()
}

// CheckAppUpdateAsync fetches and verifies latest.json + latest.json.sig in the background.
func (s *AppState) CheckAppUpdateAsync() {
	if s.preview {
		s.PushToast("预览模式不可检查更新", "请运行完整版 Shine 后重试", ui.ToastInfo)
		return
	}
	s.appUpdateMu.Lock()
	if s.appUpdateCur.Checking || s.appUpdateCur.Downloading || s.appUpdateCur.Installing {
		s.appUpdateMu.Unlock()
		return
	}
	svc, err := s.ensureAppUpdateServiceLocked()
	if err != nil {
		s.appUpdateCur.LastError = appupdate.DescribeError(err, false)
		snap := s.appUpdateCur.clone()
		s.appUpdateMu.Unlock()
		s.publishAppUpdate(snap)
		s.PushToast("无法检查更新", snap.LastError, ui.ToastWarning)
		return
	}
	s.appUpdateCur.Checking = true
	s.appUpdateCur.LastError = ""
	s.appUpdateCur.UpToDate = false
	snap := s.appUpdateCur.clone()
	s.appUpdateMu.Unlock()
	s.publishAppUpdate(snap)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := svc.Check(ctx)

		s.appUpdateMu.Lock()
		s.appUpdateCur.Checking = false
		s.appUpdateCur.LastChecked = time.Now()
		if err != nil {
			s.appUpdateCur.LastError = appupdate.DescribeError(err, false)
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast("检查更新失败", snap.LastError, ui.ToastError)
			return
		}
		if !res.Available {
			s.appUpdateCur.UpToDate = true
			s.appUpdateCur.Available = nil
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast("已是最新版本", "v"+snap.CurrentVersion, ui.ToastSuccess)
			return
		}
		prevPath := ""
		if s.appUpdateCur.Available != nil &&
			s.appUpdateCur.Available.Version == res.Release.Version &&
			s.appUpdateCur.Available.Asset.SHA256 == res.Asset.SHA256 {
			prevPath = s.appUpdateCur.Available.DownloadPath
		}
		s.appUpdateCur.UpToDate = false
		s.appUpdateCur.Available = &AvailableAppUpdate{
			Version:      res.Release.Version,
			Date:         res.Release.Date,
			NotesURL:     res.Release.NotesURL,
			Asset:        res.Asset,
			DownloadPath: prevPath,
		}
		snap := s.appUpdateCur.clone()
		s.appUpdateMu.Unlock()
		s.publishAppUpdate(snap)
		s.PushToast("发现新版本 v"+res.Release.Version, "签名校验通过，可下载安装", ui.ToastInfo)
	}()
}

// DownloadAppUpdateAsync downloads and verifies the selected release archive (exact size + SHA-256).
func (s *AppState) DownloadAppUpdateAsync() {
	if s.preview {
		return
	}
	s.appUpdateMu.Lock()
	if s.appUpdateCur.Downloading || s.appUpdateCur.Installing || s.appUpdateCur.Available == nil {
		s.appUpdateMu.Unlock()
		return
	}
	svc, err := s.ensureAppUpdateServiceLocked()
	if err != nil {
		s.appUpdateMu.Unlock()
		return
	}
	asset := s.appUpdateCur.Available.Asset
	version := s.appUpdateCur.Available.Version
	ctx, cancel := context.WithCancel(context.Background())
	s.appUpdateCancel = cancel
	s.appUpdateCur.Downloading = true
	s.appUpdateCur.LastError = ""
	s.appUpdateCur.DownloadedBytes = 0
	s.appUpdateCur.TotalBytes = asset.Size
	snap := s.appUpdateCur.clone()
	s.appUpdateMu.Unlock()
	s.publishAppUpdate(snap)

	dlDir := filepath.Join(s.Store.DataDir(), "updates")

	go func() {
		defer cancel()
		var lastReport time.Time
		path, err := svc.Download(ctx, asset, dlDir, func(done, total int64) {
			now := time.Now()
			if done < total && now.Sub(lastReport) < 120*time.Millisecond {
				return
			}
			lastReport = now
			s.appUpdateMu.Lock()
			s.appUpdateCur.DownloadedBytes = done
			s.appUpdateCur.TotalBytes = total
			pSnap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(pSnap)
		})

		s.appUpdateMu.Lock()
		s.appUpdateCancel = nil
		s.appUpdateCur.Downloading = false
		if err != nil {
			s.appUpdateCur.LastError = appupdate.DescribeError(err, false)
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast("下载更新失败", snap.LastError, ui.ToastError)
			return
		}
		if s.appUpdateCur.Available != nil && s.appUpdateCur.Available.Version == version {
			s.appUpdateCur.Available.DownloadPath = path
			s.appUpdateCur.DownloadedBytes = asset.Size
			s.appUpdateCur.TotalBytes = asset.Size
		}
		snap := s.appUpdateCur.clone()
		s.appUpdateMu.Unlock()
		s.publishAppUpdate(snap)
		s.PushToast("更新包已验证就绪", "v"+version+" · SHA-256 校验通过", ui.ToastSuccess)
	}()
}

// CancelAppUpdateDownload cancels an in-flight application update download (partial bytes remain resumable).
func (s *AppState) CancelAppUpdateDownload() {
	s.appUpdateMu.Lock()
	cancel := s.appUpdateCancel
	s.appUpdateMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// InstallAppUpdateAsync hands the verified installer or portable archive to viva/update.Install
// and shuts down Shine cleanly once the helper is running.
func (s *AppState) InstallAppUpdateAsync() {
	if s.preview {
		return
	}
	s.appUpdateMu.Lock()
	if s.appUpdateCur.Installing || s.appUpdateCur.Downloading || s.appUpdateCur.Available == nil || s.appUpdateCur.Available.DownloadPath == "" {
		s.appUpdateMu.Unlock()
		return
	}
	svc, err := s.ensureAppUpdateServiceLocked()
	if err != nil {
		s.appUpdateMu.Unlock()
		return
	}
	av := *s.appUpdateCur.Available
	quitFn := s.appQuitFn
	if quitFn == nil {
		s.appUpdateCur.LastError = "当前运行环境不支持自动退出安装"
		snap := s.appUpdateCur.clone()
		s.appUpdateMu.Unlock()
		s.publishAppUpdate(snap)
		return
	}
	s.appUpdateCur.Installing = true
	s.appUpdateCur.LastError = ""
	s.appUpdateCur.InstallStep = "准备安装..."
	snap := s.appUpdateCur.clone()
	s.appUpdateMu.Unlock()
	s.publishAppUpdate(snap)

	go func() {
		err := svc.Install(av.DownloadPath, av.Asset, av.Version, quitFn, func(step string) {
			s.appUpdateMu.Lock()
			s.appUpdateCur.InstallStep = step
			pSnap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(pSnap)
		})
		if err != nil {
			s.appUpdateMu.Lock()
			s.appUpdateCur.Installing = false
			s.appUpdateCur.InstallStep = ""
			s.appUpdateCur.LastError = appupdate.DescribeError(err, false)
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast("启动更新安装失败", snap.LastError, ui.ToastError)
		}
	}()
}
