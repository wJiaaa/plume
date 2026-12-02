package main

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// updater.go 封装基于 mygo.Updater 的应用内自动更新状态机、定时检查与重启应用。

type updateStatus uint8

const (
	updateIdle updateStatus = iota
	updateChecking
	updateUpToDate
	updateAvailable
	updateDownloading
	updateReady
	updateUnsupported
	updateError
)

type updateRelease interface {
	Version() string
	Notes() string
	Install(ctx context.Context, progress func(downloaded, total int64)) error
}

type appUpdater interface {
	Enabled() bool
	Check(ctx context.Context) (updateRelease, error)
	Relaunch()
}

type mygoRelease struct {
	up *mygo.Update
}

func (r mygoRelease) Version() string { return r.up.Version }
func (r mygoRelease) Notes() string   { return r.up.Notes }
func (r mygoRelease) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	return r.up.Install(ctx, progress)
}

type mygoUpdaterAdapter struct{}

func (mygoUpdaterAdapter) Enabled() bool { return mygo.Updater.Enabled() }

func (mygoUpdaterAdapter) Check(ctx context.Context) (updateRelease, error) {
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return mygoRelease{up: up}, nil
}

func (mygoUpdaterAdapter) Relaunch() {
	mygo.App.Relaunch()
}

type updateState struct {
	status     updateStatus
	version    string
	notes      string
	errText    string
	downloaded int64
	total      int64
	checkedAt  time.Time
	release    updateRelease
	cancel     context.CancelFunc
}

func (a *app) appVersionString() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return "0.1.0"
}

func (a *app) hasUpdateIndicator() bool {
	return a.upd.status == updateAvailable || a.upd.status == updateDownloading || a.upd.status == updateReady
}

func (a *app) updateProgressRatio() float32 {
	if a.upd.total <= 0 {
		return 0
	}
	r := float32(a.upd.downloaded) / float32(a.upd.total)
	return min(max(r, 0), 1)
}

func (a *app) openAboutAndCheckUpdates() {
	a.closeTransientPopovers()
	a.cmdKOpen = false
	a.settingsSection = secAbout
	a.settingsOpen = true
	a.checkForUpdates(true)
}

func (a *app) checkForUpdates(manual bool) {
	if a.upd.status == updateChecking || a.upd.status == updateDownloading {
		return
	}
	upd := a.updater
	if upd == nil {
		upd = mygoUpdaterAdapter{}
	}
	if !upd.Enabled() {
		a.upd.status = updateUnsupported
		a.upd.errText = ""
		a.upd.checkedAt = time.Now()
		if manual {
			a.pushToast(ui.Toast{Title: locales.UpdaterUnsupportedToast(), Type: "info"})
		}
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.upd.cancel = cancel
	a.upd.status = updateChecking
	a.upd.errText = ""
	update := a.update

	go func() {
		rel, err := upd.Check(ctx)
		cancel()
		update(func() {
			a.upd.cancel = nil
			a.upd.checkedAt = time.Now()
			if err != nil {
				if errors.Is(err, mygo.ErrUpdatesDisabled) {
					a.upd.status = updateUnsupported
					a.upd.errText = ""
					return
				}
				a.upd.status = updateError
				a.upd.errText = err.Error()
				if manual {
					a.pushToast(ui.Toast{Title: locales.UpdaterCheckFailedToast(err.Error()), Type: "error"})
				}
				return
			}
			if rel == nil {
				a.upd.status = updateUpToDate
				a.upd.release = nil
				a.upd.version = ""
				a.upd.notes = ""
				if manual {
					a.pushToast(ui.Toast{Title: locales.UpdaterUpToDateToast(), Type: "success"})
				}
				return
			}
			a.upd.status = updateAvailable
			a.upd.release = rel
			a.upd.version = rel.Version()
			a.upd.notes = rel.Notes()
			a.upd.downloaded = 0
			a.upd.total = 0
			if manual {
				a.pushToast(ui.Toast{Title: locales.SettingsAboutStatusAvailable(a.upd.version), Type: "info"})
			}
		})
	}()
}

func (a *app) installPendingUpdate() {
	if a.upd.release == nil || a.upd.status == updateDownloading {
		return
	}
	rel := a.upd.release
	ctx, cancel := context.WithCancel(context.Background())
	a.upd.cancel = cancel
	a.upd.status = updateDownloading
	a.upd.errText = ""
	a.upd.downloaded = 0
	a.upd.total = 0
	update := a.update

	go func() {
		var lastTick time.Time
		err := rel.Install(ctx, func(downloaded, total int64) {
			now := time.Now()
			if total > 0 && downloaded < total && now.Sub(lastTick) < 100*time.Millisecond {
				return
			}
			lastTick = now
			d, tot := downloaded, total
			update(func() {
				a.upd.downloaded = d
				a.upd.total = tot
			})
		})
		cancel()
		update(func() {
			a.upd.cancel = nil
			if err != nil {
				// 用户主动取消下载时退回可安装态，不误报下载失败错误。
				if errors.Is(err, context.Canceled) {
					a.upd.status = updateAvailable
					a.upd.errText = ""
					a.upd.downloaded = 0
					return
				}
				a.upd.status = updateError
				a.upd.errText = err.Error()
				a.pushToast(ui.Toast{Title: locales.UpdaterDownloadFailedToast(err.Error()), Type: "error"})
				return
			}
			a.upd.status = updateReady
			if a.upd.total > 0 {
				a.upd.downloaded = a.upd.total
			}
			a.pushToast(ui.Toast{
				Title:    locales.SettingsAboutStatusReady(a.upd.version),
				Type:     "success",
				Action:   locales.SettingsAboutButtonRelaunch(),
				OnAction: func() { a.relaunchForUpdate() },
			})
		})
	}()
}

func (a *app) relaunchForUpdate() {
	upd := a.updater
	if upd == nil {
		upd = mygoUpdaterAdapter{}
	}
	upd.Relaunch()
}

// startAutoUpdateLoop 按偏好周期在后台静默检查更新。
func (a *app) startAutoUpdateLoop(stopCh <-chan struct{}) {
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-timer.C:
			var interval time.Duration
			done := make(chan time.Duration, 1)
			a.update(func() {
				hours := a.prefs.updateCheckHours()
				if hours > 0 && a.upd.status != updateDownloading && a.upd.status != updateReady {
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
			case interval = <-done:
			}
			timer.Reset(interval)
		}
	}
}

// refreshOpenAtLogin 同步查询一次系统开机启动状态并更新缓存，避免每帧渲染重复阻塞主线程。
func (a *app) refreshOpenAtLogin() bool {
	if a.openAtLogin == nil {
		a.openAtLoginState = false
		return false
	}
	a.openAtLoginState = a.openAtLogin()
	a.openAtLoginLoaded = true
	return a.openAtLoginState
}

func (a *app) isOpenAtLogin() bool {
	if a.openAtLogin == nil {
		return false
	}
	if !a.openAtLoginLoaded {
		return a.refreshOpenAtLogin()
	}
	return a.openAtLoginState
}

func (a *app) toggleOpenAtLogin(enabled bool) {
	if a.setOpenAtLogin == nil {
		return
	}
	if err := a.setOpenAtLogin(enabled); err != nil {
		a.refreshOpenAtLogin()
		a.pushToast(ui.Toast{Title: locales.UpdaterLaunchAtLoginFailedToast(err.Error()), Type: "error"})
		return
	}
	a.openAtLoginState = enabled
	a.openAtLoginLoaded = true
	if a.refreshTray != nil {
		a.refreshTray()
	}
}
