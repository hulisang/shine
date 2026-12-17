package state

import (
	"context"
	"path/filepath"
	"time"

	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/update"

	"shine/internal/appupdate"
	"shine/internal/config"
	"shine/internal/i18n"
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

	// Language-aware sources of UnconfiguredReason, InstallStep and LastError. They are kept so the
	// window can re-render the same content in the other language after a switch.
	configErr      error
	lastErr        error
	installStepRaw string
}

// installStepPreparing is Shine's own token for the handoff preparation step.
const installStepPreparing = "preparing"

// appUpdateInstallSteps maps install step tokens (Shine's own plus the ones viva/update reports)
// to their Simplified Chinese and English text.
var appUpdateInstallSteps = map[string][2]string{
	installStepPreparing:              {"准备安装...", "Preparing install..."},
	appupdate.StepUnpackingPortable:   {"解压便携版更新包...", "Unpacking portable archive..."},
	"verifying installer":             {"校验安装程序签名...", "Verifying installer signature..."},
	"checking install directory":      {"检查安装目录权限...", "Checking install directory permissions..."},
	"starting installer":              {"启动安装程序...", "Starting installer..."},
	"unpacking":                       {"解压更新包...", "Unpacking update package..."},
	"staging":                         {"暂存新版本文件...", "Staging new version files..."},
	"copying the patched executable":  {"复制新版本可执行文件...", "Copying patched executable..."},
	"copying the patched application": {"复制新版本应用...", "Copying patched application..."},
	"checking signature":              {"校验应用签名...", "Checking application signature..."},
	"replacing":                       {"替换程序文件...", "Replacing application files..."},
}

// localizeInstallStep renders an install step token in lang, falling back to the raw token when
// viva/update reports one Shine does not know.
func localizeInstallStep(step string, lang config.LanguageMode) string {
	if pair, ok := appUpdateInstallSteps[step]; ok {
		return i18n.T(lang, pair[0], pair[1])
	}
	return step
}

func initialAppUpdateState() AppUpdateState {
	configErr := appupdate.ConfigureError()
	return AppUpdateState{
		CurrentVersion:     appupdate.CurrentVersion(),
		InstallKind:        appupdate.DetectInstallKind(""),
		Configured:         configErr == nil,
		UnconfiguredReason: i18n.ErrorText(configErr, config.LangZH),
		FeedURL:            appupdate.FeedURL(),
		configErr:          configErr,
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

// AppUpdateUnconfiguredReason returns why self-update is unavailable in the active language,
// so the settings page re-renders it after the display language changes.
func (s *AppState) AppUpdateUnconfiguredReason() string {
	if text := i18n.ErrorText(s.AppUpdate.configErr, s.Language()); text != "" {
		return text
	}
	return s.AppUpdate.UnconfiguredReason
}

// AppUpdateLastError returns the pending self-update failure in the active language.
func (s *AppState) AppUpdateLastError() string {
	if text := i18n.ErrorText(s.AppUpdate.lastErr, s.Language()); text != "" {
		return text
	}
	return s.AppUpdate.LastError
}

// AppUpdateInstallStepText returns the current install step in the active language.
func (s *AppState) AppUpdateInstallStepText() string {
	if raw := s.AppUpdate.installStepRaw; raw != "" {
		return localizeInstallStep(raw, s.Language())
	}
	return s.AppUpdate.InstallStep
}

// setAppUpdateFailureLocked records err as both a language-aware error and the string the UI reads.
// The caller must hold appUpdateMu.
func (s *AppState) setAppUpdateFailureLocked(err error) string {
	localized := appupdate.LocalizeError(err)
	s.appUpdateCur.lastErr = localized
	s.appUpdateCur.LastError = i18n.ErrorText(localized, s.Language())
	return s.appUpdateCur.LastError
}

// clearAppUpdateFailureLocked drops a previous failure. The caller must hold appUpdateMu.
func (s *AppState) clearAppUpdateFailureLocked() {
	s.appUpdateCur.lastErr = nil
	s.appUpdateCur.LastError = ""
}

// setAppUpdateInstallStepLocked stores an install step token in both raw and display form.
// The caller must hold appUpdateMu.
func (s *AppState) setAppUpdateInstallStepLocked(step string) {
	s.appUpdateCur.installStepRaw = step
	s.appUpdateCur.InstallStep = localizeInstallStep(step, s.Language())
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
		s.appUpdateCur.configErr = nil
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
		s.PushToast(s.T("预览模式不可检查更新", "Update check is unavailable in preview mode"),
			s.T("请运行完整版 Shine 后重试", "Run the full Shine build and try again"), ui.ToastInfo)
		return
	}
	s.appUpdateMu.Lock()
	if s.appUpdateCur.Checking || s.appUpdateCur.Downloading || s.appUpdateCur.Installing {
		s.appUpdateMu.Unlock()
		return
	}
	svc, err := s.ensureAppUpdateServiceLocked()
	if err != nil {
		text := s.setAppUpdateFailureLocked(err)
		snap := s.appUpdateCur.clone()
		s.appUpdateMu.Unlock()
		s.publishAppUpdate(snap)
		s.PushToast(s.T("无法检查更新", "Update check unavailable"), text, ui.ToastWarning)
		return
	}
	s.appUpdateCur.Checking = true
	s.clearAppUpdateFailureLocked()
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
			text := s.setAppUpdateFailureLocked(err)
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast(s.T("检查更新失败", "Update check failed"), text, ui.ToastError)
			return
		}
		if !res.Available {
			s.appUpdateCur.UpToDate = true
			s.appUpdateCur.Available = nil
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast(s.T("已是最新版本", "Already up to date"), "v"+snap.CurrentVersion, ui.ToastSuccess)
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
		s.PushToast(s.T("发现新版本 v", "New version available: v")+res.Release.Version,
			s.T("签名校验通过，可下载安装", "Signature verified, ready to download and install"), ui.ToastInfo)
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
	s.clearAppUpdateFailureLocked()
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
			text := s.setAppUpdateFailureLocked(err)
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast(s.T("下载更新失败", "Update download failed"), text, ui.ToastError)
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
		s.PushToast(s.T("更新包已验证就绪", "Update package verified and ready"),
			"v"+version+s.T(" · SHA-256 校验通过", " · SHA-256 verified"), ui.ToastSuccess)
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
		s.setAppUpdateFailureLocked(i18n.Errorf("当前运行环境不支持自动退出安装", "Automatic quit-and-install is not supported in this environment"))
		snap := s.appUpdateCur.clone()
		s.appUpdateMu.Unlock()
		s.publishAppUpdate(snap)
		return
	}
	s.appUpdateCur.Installing = true
	s.clearAppUpdateFailureLocked()
	s.setAppUpdateInstallStepLocked(installStepPreparing)
	snap := s.appUpdateCur.clone()
	s.appUpdateMu.Unlock()
	s.publishAppUpdate(snap)

	go func() {
		err := svc.Install(av.DownloadPath, av.Asset, av.Version, quitFn, func(step string) {
			s.appUpdateMu.Lock()
			s.setAppUpdateInstallStepLocked(step)
			pSnap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(pSnap)
		})
		if err != nil {
			s.appUpdateMu.Lock()
			s.appUpdateCur.Installing = false
			s.setAppUpdateInstallStepLocked("")
			text := s.setAppUpdateFailureLocked(err)
			snap := s.appUpdateCur.clone()
			s.appUpdateMu.Unlock()
			s.publishAppUpdate(snap)
			s.PushToast(s.T("启动更新安装失败", "Failed to start the update installer"), text, ui.ToastError)
		}
	}()
}
