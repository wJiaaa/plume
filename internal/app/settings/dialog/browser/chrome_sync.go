// chrome_sync.go 封装浏览器设置页的 Chrome Cookie 单向同步流程、站点数据清理
// 与 macOS 全盘访问权限（FDA）一次性自动引导防死循环状态机。
package browser

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/plugins/permissionflow"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
)

type fdaGuideFunc func(context.Context, permissionflow.Permission, permissionflow.GuideOptions) (permissionflow.Status, error)

var fdaGuideRunner atomic.Pointer[fdaGuideFunc]

func loadFDAGuideRunner() fdaGuideFunc {
	if fn := fdaGuideRunner.Load(); fn != nil && *fn != nil {
		return *fn
	}
	return permissionflow.Guide
}

func setFDAGuideRunnerForTest(fn fdaGuideFunc) fdaGuideFunc {
	var prev fdaGuideFunc
	if cur := fdaGuideRunner.Load(); cur != nil {
		prev = *cur
	}
	if fn == nil {
		fdaGuideRunner.Store(nil)
		return prev
	}
	cp := fn
	fdaGuideRunner.Store(&cp)
	return prev
}

func (st *settingsViewState) chromeSyncSupported() bool {
	if st.snap.ChromeSync != nil {
		return st.snap.ChromeSync.Supported
	}
	return runtime.GOOS == "darwin"
}

func (st *settingsViewState) selectedProfileDisplayLabel() string {
	dir := strings.TrimSpace(st.chromeProfileSig.Get())
	_ = st.revSig.Get()
	if dir == "" {
		return locales.BrowserSettingsChromeProfileAuto()
	}
	for _, prof := range st.snap.ChromeProfiles {
		if prof.Dir == dir {
			return firstNonEmpty(prof.DisplayName, prof.Dir)
		}
	}
	return dir
}

func (st *settingsViewState) currentChromeLastSyncAt() int64 {
	if st.snap.ChromeSync == nil {
		return 0
	}
	return st.snap.ChromeSync.LastSyncAtUnix
}

func (st *settingsViewState) armAutoFDAGuide() {
	st.pendingAutoFDAGuide = true
	st.pendingFDABaselineSyncAt = st.currentChromeLastSyncAt()
}

func (st *settingsViewState) consumePendingAutoFDAGuide(norm Snapshot) bool {
	if !st.pendingAutoFDAGuide {
		return false
	}
	if !norm.Settings.ChromeCookieSync || !norm.Settings.ChromeSyncConfirmed {
		st.pendingAutoFDAGuide = false
		return false
	}
	status := norm.ChromeSync
	if status == nil {
		return false
	}
	if status.NeedsFDA {
		st.pendingAutoFDAGuide = false
		return true
	}
	if status.Paused || status.LastSyncAtUnix > st.pendingFDABaselineSyncAt {
		st.pendingAutoFDAGuide = false
	}
	return false
}

func (st *settingsViewState) confirmEnableChromeSync() {
	st.setSyncConfirmOpen(false)
	// 开启同步后登记一次性意向，仅在首次探测返回 NeedsFDA 时自动拉起系统设置授权引导。
	st.armAutoFDAGuide()
	next := st.snap.Settings.Clone()
	next.ChromeCookieSync = true
	next.ChromeSyncConfirmed = true
	st.saveSettings(next, nil, func(saveErr error) {
		st.pendingAutoFDAGuide = false
		st.chromeSyncSig.Set(false)
		st.setNotice(feedback.NoticeDanger, saveErr.Error())
	})
}

func (st *settingsViewState) disableChromeSync() {
	st.setSyncConfirmOpen(false)
	st.pendingAutoFDAGuide = false
	next := st.snap.Settings.Clone()
	next.ChromeCookieSync = false
	next.ChromeSyncConfirmed = false
	st.saveSettings(next, nil, nil)
}

func (st *settingsViewState) syncChromeNow() {
	st.runChromeSync(true)
}

func (st *settingsViewState) syncChromeAfterGuide() {
	st.runChromeSync(false)
}

func (st *settingsViewState) runChromeSync(guideOnFDA bool) {
	if !st.snap.Settings.ChromeSyncConfirmed {
		st.setSyncConfirmOpen(true)
		return
	}
	if st.host.SyncChromeNow == nil {
		return
	}
	st.pendingAutoFDAGuide = false
	st.clearNotice()
	st.runSettingsOp(st.host.SyncChromeNow, func(got Snapshot) {
		st.applyAuthoritative(got)
		if len(st.snap.ChromeProfiles) == 0 && st.chromeSyncSupported() {
			st.loadProfiles(false)
		}
	}, func(syncErr error) {
		st.handleChromeSyncError(syncErr, guideOnFDA)
	})
}

func (st *settingsViewState) handleChromeSyncError(syncErr error, guideOnFDA bool) {
	if isChromeSyncFDAError(syncErr) {
		st.applyChromeSyncFDAFailure(guideOnFDA)
		st.loadSnapshot(false)
		return
	}
	if st.host.LoadSnapshot == nil {
		st.setNotice(feedback.NoticeWarning, formatChromeSyncErrorNotice(syncErr))
		return
	}
	st.runSettingsOp(st.host.LoadSnapshot, func(got Snapshot) {
		st.applyAuthoritative(got)
		if got.ChromeSync != nil && got.ChromeSync.NeedsFDA {
			st.applyChromeSyncFDAFailure(guideOnFDA)
			return
		}
		st.setNotice(feedback.NoticeWarning, formatChromeSyncErrorNotice(syncErr))
	}, func(_ error) {
		st.setNotice(feedback.NoticeWarning, formatChromeSyncErrorNotice(syncErr))
	})
}

func (st *settingsViewState) applyChromeSyncFDAFailure(guideOnFDA bool) {
	if guideOnFDA {
		st.clearNotice()
		st.openFDAGuide()
		return
	}
	st.setNotice(feedback.NoticeWarning, locales.BrowserSettingsChromePaused())
}

func isChromeSyncFDAError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "full disk access")
}

func formatChromeSyncErrorNotice(err error) string {
	if err == nil {
		return ""
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "full disk access"):
		return locales.BrowserSettingsChromeFdaNeeded()
	case strings.Contains(lower, "only supported on macos"):
		return locales.BrowserSettingsChromeSyncUnsupported()
	default:
		// 统一收敛底层系统/权限报错为本地化暂停提示，严禁裸露英文协议前缀。
		return locales.BrowserSettingsChromePaused()
	}
}

func (st *settingsViewState) confirmClearSiteData() {
	st.setClearConfirmOpen(false)
	if st.host.ClearSiteData == nil {
		return
	}
	st.clearNotice()
	st.runSettingsOp(st.host.ClearSiteData, func(got Snapshot) {
		st.applyAuthoritative(got)
		st.setNotice(feedback.NoticeSuccess, locales.BrowserSettingsClearDataDone())
	}, func(clearErr error) {
		st.setNotice(feedback.NoticeDanger, clearErr.Error())
	})
}

func (st *settingsViewState) openFDAGuide() {
	st.startFDAGuide(true)
}

func (st *settingsViewState) openFDAGuideIfIdle() {
	st.startFDAGuide(false)
}

func (st *settingsViewState) startFDAGuide(force bool) {
	if st.disposed {
		return
	}
	if !force && st.fdaGuideActive {
		return
	}
	st.pendingAutoFDAGuide = false
	st.fdaGuideGen++
	gen := st.fdaGuideGen
	runCtx := st.lifeCtx
	uiCtx := st.uiCtx
	st.fdaGuideActive = uiCtx != nil
	guideFn := loadFDAGuideRunner()
	// 因为 permissionflow.Guide 会阻塞等待系统授权界面返回，所以必须放后台协程并经 uiCtx.Post 回传主线程。
	go func() {
		status, err := guideFn(runCtx, permissionflow.FullDiskAccess, permissionflow.GuideOptions{Name: "Plume"})
		if uiCtx != nil {
			uiCtx.Post(func() {
				st.finishFDAGuide(gen, status, err)
			})
		}
	}()
}

func (st *settingsViewState) finishFDAGuide(gen uint64, status permissionflow.Status, err error) {
	if st.disposed || gen != st.fdaGuideGen {
		return
	}
	st.fdaGuideActive = false
	if err != nil {
		if st.lifeCtx.Err() == nil {
			st.setNotice(feedback.NoticeWarning, locales.BrowserSettingsChromePaused())
		}
		return
	}
	if status == permissionflow.Granted && st.snap.Settings.ChromeCookieSync && st.snap.Settings.ChromeSyncConfirmed {
		// 授权完成后自动触发一次重试同步；若仍缺权限则不再循环拉起系统设置。
		st.syncChromeAfterGuide()
	}
}
