package updater

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
)

// updater.go 封装基于 mygo.Updater 的应用内自动更新状态机、定时检查与重启应用。

type mygoRelease struct {
	up *mygo.Update
}

func (r mygoRelease) Version() string { return r.up.Version }
func (r mygoRelease) Notes() string   { return r.up.Notes }
func (r mygoRelease) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	return r.up.Install(ctx, progress)
}

type MygoUpdaterAdapter struct{}

func (MygoUpdaterAdapter) Enabled() bool { return mygo.Updater.Enabled() }

func (MygoUpdaterAdapter) Check(ctx context.Context) (state.UpdateRelease, error) {
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return mygoRelease{up: up}, nil
}

func (MygoUpdaterAdapter) Relaunch() {
	mygo.App.Relaunch()
}

func (a *view) appVersionString() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return "0.1.0"
}

func (a *view) hasUpdateIndicator() bool {
	return a.Upd.Status == state.UpdateAvailable ||
		a.Upd.Status == state.UpdateDownloading ||
		a.Upd.Status == state.UpdatePaused ||
		a.Upd.Status == state.UpdateReady
}

func (a *view) updateProgressRatio() float32 {
	if a.Upd.Total <= 0 {
		return 0
	}
	r := float32(a.Upd.Downloaded) / float32(a.Upd.Total)
	return min(max(r, 0), 1)
}

func (a *view) openAboutAndCheckUpdates() {
	a.CloseTransientPopovers()
	a.CmdKOpen = false
	a.SettingsSection = state.SecAbout
	a.SettingsOpen = true
	a.checkForUpdates(true)
}

func (a *view) checkForUpdates(manual bool) {
	if a.Upd.Status == state.UpdateChecking || a.Upd.Status == state.UpdateDownloading || a.Upd.Status == state.UpdatePaused {
		return
	}
	upd := a.Updater
	if upd == nil {
		upd = MygoUpdaterAdapter{}
	}
	if !upd.Enabled() {
		a.Upd.Status = state.UpdateUnsupported
		a.Upd.ErrText = ""
		a.Upd.CheckedAt = time.Now()
		if manual {
			a.PushToast(ui.Toast{Title: locales.UpdaterUnsupportedToast(), Type: "info"})
		}
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.Upd.OpGen++
	gen := a.Upd.OpGen
	a.Upd.Cancel = cancel
	a.Upd.Status = state.UpdateChecking
	a.Upd.ErrText = ""
	update := a.Update

	go func() {
		rel, err := upd.Check(ctx)
		cancel()
		update(func() {
			if a.Upd.OpGen != gen {
				return
			}
			a.Upd.Cancel = nil
			a.Upd.CheckedAt = time.Now()
			if err != nil {
				if errors.Is(err, mygo.ErrUpdatesDisabled) {
					a.Upd.Status = state.UpdateUnsupported
					a.Upd.ErrText = ""
					return
				}
				a.Upd.Status = state.UpdateError
				a.Upd.ErrText = err.Error()
				if manual {
					a.PushToast(ui.Toast{Title: locales.UpdaterCheckFailedToast(err.Error()), Type: "error"})
				}
				return
			}
			if rel == nil {
				a.Upd.Status = state.UpdateUpToDate
				a.Upd.Release = nil
				a.Upd.Version = ""
				a.Upd.Notes = ""
				if manual {
					a.PushToast(ui.Toast{Title: locales.UpdaterUpToDateToast(), Type: "success"})
				}
				return
			}
			a.Upd.Status = state.UpdateAvailable
			a.Upd.Release = rel
			a.Upd.Version = rel.Version()
			a.Upd.Notes = rel.Notes()
			a.Upd.Downloaded = 0
			a.Upd.Total = 0
			if manual {
				a.PushToast(ui.Toast{Title: locales.SettingsAboutStatusAvailable(a.Upd.Version), Type: "info"})
			}
		})
	}()
}

func (a *view) pausePendingUpdate() {
	if a.Upd.Status != state.UpdateDownloading {
		return
	}
	a.Upd.OpGen++
	a.Upd.Paused = true
	a.Upd.Status = state.UpdatePaused
	if a.Upd.Cancel != nil {
		cancel := a.Upd.Cancel
		a.Upd.Cancel = nil
		cancel()
	}
}

func (a *view) cancelPendingUpdate() {
	if a.Upd.Status != state.UpdateDownloading && a.Upd.Status != state.UpdatePaused {
		return
	}
	a.Upd.OpGen++
	a.Upd.Paused = false
	if a.Upd.Cancel != nil {
		cancel := a.Upd.Cancel
		a.Upd.Cancel = nil
		cancel()
	}
	a.Upd.Status = state.UpdateAvailable
	a.Upd.ErrText = ""
	a.Upd.Downloaded = 0
}

func (a *view) resumePendingUpdate() {
	if a.Upd.Release == nil {
		return
	}
	if a.Upd.Status != state.UpdatePaused && a.Upd.Status != state.UpdateAvailable {
		return
	}
	a.Upd.Paused = false
	a.installPendingUpdate()
}

func (a *view) installPendingUpdate() {
	if a.Upd.Release == nil || a.Upd.Status == state.UpdateDownloading {
		return
	}
	rel := a.Upd.Release
	ctx, cancel := context.WithCancel(context.Background())
	a.Upd.OpGen++
	gen := a.Upd.OpGen
	a.Upd.Cancel = cancel
	a.Upd.Paused = false
	a.Upd.Status = state.UpdateDownloading
	a.Upd.ErrText = ""
	a.Upd.Downloaded = 0
	a.Upd.Total = 0
	update := a.Update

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
				if a.Upd.OpGen != gen {
					return
				}
				a.Upd.Downloaded = d
				a.Upd.Total = tot
			})
		})
		cancel()
		update(func() {
			// 仅当世代号仍匹配时结算，彻底杜绝旧下载协程覆盖新继续/取消后的状态与 Cancel 句柄。
			if a.Upd.OpGen != gen {
				return
			}
			a.Upd.Cancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					if a.Upd.Paused {
						a.Upd.Status = state.UpdatePaused
						a.Upd.ErrText = ""
						return
					}
					a.Upd.Status = state.UpdateAvailable
					a.Upd.ErrText = ""
					a.Upd.Downloaded = 0
					return
				}
				a.Upd.Paused = false
				a.Upd.Status = state.UpdateError
				a.Upd.ErrText = err.Error()
				a.PushToast(ui.Toast{Title: locales.UpdaterDownloadFailedToast(err.Error()), Type: "error"})
				return
			}
			a.Upd.Paused = false
			a.Upd.Status = state.UpdateReady
			if a.Upd.Total > 0 {
				a.Upd.Downloaded = a.Upd.Total
			}
			a.PushToast(ui.Toast{
				Title:    locales.SettingsAboutStatusReady(a.Upd.Version),
				Type:     "success",
				Action:   locales.SettingsAboutButtonRelaunch(),
				OnAction: func() { a.relaunchForUpdate() },
			})
		})
	}()
}

func (a *view) relaunchForUpdate() {
	upd := a.Updater
	if upd == nil {
		upd = MygoUpdaterAdapter{}
	}
	upd.Relaunch()
}

// startAutoUpdateLoop 按偏好周期在后台静默检查更新。
func (a *view) startAutoUpdateLoop(stopCh <-chan struct{}) {
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-timer.C:
			var interval time.Duration
			done := make(chan time.Duration, 1)
			a.Update(func() {
				hours := a.Prefs.ResolvedUpdateCheckHours()
				if hours > 0 && a.Upd.Status != state.UpdateDownloading && a.Upd.Status != state.UpdatePaused && a.Upd.Status != state.UpdateReady {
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
func (a *view) refreshOpenAtLogin() bool {
	if a.OpenAtLogin == nil {
		a.OpenAtLoginState = false
		return false
	}
	a.OpenAtLoginState = a.OpenAtLogin()
	a.OpenAtLoginLoaded = true
	return a.OpenAtLoginState
}

func (a *view) isOpenAtLogin() bool {
	if a.OpenAtLogin == nil {
		return false
	}
	if !a.OpenAtLoginLoaded {
		return a.refreshOpenAtLogin()
	}
	return a.OpenAtLoginState
}

func (a *view) toggleOpenAtLogin(enabled bool) {
	if a.SetOpenAtLogin == nil {
		return
	}
	if err := a.SetOpenAtLogin(enabled); err != nil {
		a.refreshOpenAtLogin()
		a.PushToast(ui.Toast{Title: locales.UpdaterLaunchAtLoginFailedToast(err.Error()), Type: "error"})
		return
	}
	a.OpenAtLoginState = enabled
	a.OpenAtLoginLoaded = true
	if a.RefreshTray != nil {
		a.RefreshTray()
	}
}
