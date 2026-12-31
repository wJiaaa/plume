// lifecycle.go 承载更新器的应用生命周期任务：周期性后台静默巡检、退出安全刷盘、启动残留清理与系统开机自启。
package updater

import (
	"log"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/tokens/theme"
)

// shutdownAndFlush 在应用退出时安全取消正在进行的 OTA 下载并限时等待 .part/.meta 刷盘落位。
func (a *view) shutdownAndFlush(timeout time.Duration) {
	if timeout <= 0 {
		timeout = DefaultShutdownFlushTimeout
	}
	cancel := a.app.HostRuntime.Upd.Cancel
	done := a.app.HostRuntime.Upd.ActiveDone
	if a.app.HostRuntime.Upd.Status == stateupd.UpdateDownloading {
		a.app.HostRuntime.Upd.Paused = true
	}
	a.app.HostRuntime.Upd.Cancel = nil
	if cancel != nil {
		cancel()
	}
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// cleanupOldFilesAsync 在应用启动期非阻塞清理上次原子安装残留的 .old / .prev 备份文件；
// 上次退出后替换没做成的，提示用户一次。
func (a *view) cleanupOldFilesAsync() {
	upd := a.app.Host.Updater
	workDir := ""
	if a.app.DataDir != "" {
		workDir = filepath.Join(a.app.DataDir, "ota-cache")
	}
	run := func() {
		var err error
		if cleaner, ok := upd.(stateupd.CleanupAppUpdater); ok {
			err = cleaner.CleanupOldFiles()
		} else if target := ResolveCurrentAppPath(); target != "" {
			err = ota.NewPlatformInstaller().CleanupPendingOldFiles(target)
		}
		if err != nil {
			log.Printf("plume: ota startup cleanup warning: %v", err)
		}
		if a.app.RT != nil && ota.ConsumeSwapFailure(workDir) {
			a.app.RT.Dispatch(func() {
				a.app.PushToast(ui.Toast{Title: locales.UpdaterSwapFailedToast(), Type: "error"})
			})
		}
	}
	if a.app.RT != nil {
		a.app.RT.Spawn(run)
		return
	}
	go run()
}

// startAutoUpdateLoop 按偏好周期（默认每 6 小时）在后台静默检查更新，并绑定应用生命周期通道确保零协程泄漏。
func (a *view) startAutoUpdateLoop(stopCh <-chan struct{}) {
	var lifeDone <-chan struct{}
	if a.app.RT != nil && a.app.RT.LifeCtx != nil {
		lifeDone = a.app.RT.LifeCtx.Done()
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-lifeDone:
			return
		case <-timer.C:
			var interval time.Duration
			done := make(chan time.Duration, 1)
			a.app.RT.Dispatch(func() {
				hours := a.app.Prefs.ResolvedUpdateCheckHours()
				status := a.app.HostRuntime.Upd.Status
				if hours > 0 && status != stateupd.UpdateDownloading && status != stateupd.UpdatePaused && status != stateupd.UpdateReady {
					a.checkForUpdates(false)
				}
				if hours <= 0 {
					done <- time.Hour
				} else {
					done <- time.Duration(hours) * time.Hour
				}
			})
			select {
			case <-stopCh:
				return
			case <-lifeDone:
				return
			case interval = <-done:
			}
			timer.Reset(interval)
		}
	}
}

// refreshOpenAtLogin 同步查询一次系统开机启动状态并更新缓存，避免每帧渲染重复阻塞主线程。
func (a *view) refreshOpenAtLogin() bool {
	if a.app.Host.OpenAtLogin == nil {
		a.app.Settings.SetOpenAtLogin(false)
		return false
	}
	a.app.Settings.SetOpenAtLogin(a.app.Host.OpenAtLogin())
	a.app.Settings.SetOpenAtLoginLoaded(true)
	return a.app.Settings.OpenAtLogin()
}

func (a *view) isOpenAtLogin() bool {
	if a.app.Host.OpenAtLogin == nil {
		return false
	}
	if !a.app.Settings.OpenAtLoginLoaded() {
		val := a.app.Host.OpenAtLogin()
		if c := theme.TryCurrentUI(); c != nil {
			// 因为 isOpenAtLogin 既可能在 Application.Ready 托盘冷启动（窗外）调用，也可能在常规页或预热的构建期（窗内）被惰性调用，
			// 所以必须用主线程安全的 TryCurrentUI() 区分有窗/无窗，避免窗外调 ui.Current() 直接 panic，同时窗内经 c.Post 对齐 openAtLoginSig 避免 OwnedWrites。
			a.app.Settings.CacheOpenAtLoginQuiet(val)
			c.Post(func() {
				a.app.Settings.SetOpenAtLogin(a.app.Settings.OpenAtLogin())
			})
		} else {
			a.app.Settings.SetOpenAtLogin(val)
			a.app.Settings.SetOpenAtLoginLoaded(true)
		}
	}
	return a.app.Settings.OpenAtLogin()
}

func (a *view) toggleOpenAtLogin(enabled bool) {
	if a.app.Host.SetOpenAtLogin == nil {
		return
	}
	if err := a.app.Host.SetOpenAtLogin(enabled); err != nil {
		a.refreshOpenAtLogin()
		a.app.PushToast(ui.Toast{Title: locales.UpdaterLaunchAtLoginFailedToast(err.Error()), Type: "error"})
		return
	}
	a.app.Settings.SetOpenAtLogin(enabled)
	a.app.Settings.SetOpenAtLoginLoaded(true)
}
