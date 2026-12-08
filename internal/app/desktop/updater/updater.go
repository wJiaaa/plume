package updater

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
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
	return a.Host.Upd.Status == state.UpdateAvailable ||
		a.Host.Upd.Status == state.UpdateDownloading ||
		a.Host.Upd.Status == state.UpdatePaused ||
		a.Host.Upd.Status == state.UpdateReady
}

func (a *view) updateProgressRatio() float32 {
	if a.Host.Upd.Total <= 0 {
		return 0
	}
	r := float32(a.Host.Upd.Downloaded) / float32(a.Host.Upd.Total)
	return min(max(r, 0), 1)
}

func (a *view) openAboutAndCheckUpdates() {
	a.CloseTransientPopovers()
	a.Overlays.CmdKOpen = false
	a.Settings.SettingsSection = state.SecAbout
	a.Settings.SettingsOpen = true
	a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	a.checkForUpdates(true)
}

func (a *view) checkForUpdates(manual bool) {
	if a.Host.Upd.Status == state.UpdateChecking || a.Host.Upd.Status == state.UpdateDownloading || a.Host.Upd.Status == state.UpdatePaused {
		return
	}
	upd := a.Host.Updater
	if upd == nil {
		upd = MygoUpdaterAdapter{}
	}
	if !upd.Enabled() {
		a.Host.Upd.Status = state.UpdateUnsupported
		a.Host.Upd.ErrText = ""
		a.Host.Upd.CheckedAt = time.Now()
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
		if manual {
			a.PushToast(ui.Toast{Title: locales.UpdaterUnsupportedToast(), Type: "info"})
		}
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.Host.Upd.OpGen++
	gen := a.Host.Upd.OpGen
	a.Host.Upd.Cancel = cancel
	a.Host.Upd.Status = state.UpdateChecking
	a.Host.Upd.ErrText = ""
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
	rt := a.RT

	go func() {
		rel, err := upd.Check(ctx)
		cancel()
		rt.PostUI(func() {
			if a.Host.Upd.OpGen != gen {
				return
			}
			defer a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
			a.Host.Upd.Cancel = nil
			a.Host.Upd.CheckedAt = time.Now()
			if err != nil {
				if errors.Is(err, mygo.ErrUpdatesDisabled) {
					a.Host.Upd.Status = state.UpdateUnsupported
					a.Host.Upd.ErrText = ""
					return
				}
				a.Host.Upd.Status = state.UpdateError
				a.Host.Upd.ErrText = err.Error()
				if manual {
					a.PushToast(ui.Toast{Title: locales.UpdaterCheckFailedToast(err.Error()), Type: "error"})
				}
				return
			}
			if rel == nil {
				a.Host.Upd.Status = state.UpdateUpToDate
				a.Host.Upd.Release = nil
				a.Host.Upd.Version = ""
				a.Host.Upd.Notes = ""
				if manual {
					a.PushToast(ui.Toast{Title: locales.UpdaterUpToDateToast(), Type: "success"})
				}
				return
			}
			a.Host.Upd.Status = state.UpdateAvailable
			a.Host.Upd.Release = rel
			a.Host.Upd.Version = rel.Version()
			a.Host.Upd.Notes = rel.Notes()
			a.Host.Upd.Downloaded = 0
			a.Host.Upd.Total = 0
			if manual {
				a.PushToast(ui.Toast{Title: locales.SettingsAboutStatusAvailable(a.Host.Upd.Version), Type: "info"})
			}
		})
	}()
}

func (a *view) pausePendingUpdate() {
	if a.Host.Upd.Status != state.UpdateDownloading {
		return
	}
	a.Host.Upd.OpGen++
	a.Host.Upd.Paused = true
	a.Host.Upd.Status = state.UpdatePaused
	if a.Host.Upd.Cancel != nil {
		cancel := a.Host.Upd.Cancel
		a.Host.Upd.Cancel = nil
		cancel()
	}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
}

func (a *view) cancelPendingUpdate() {
	if a.Host.Upd.Status != state.UpdateDownloading && a.Host.Upd.Status != state.UpdatePaused {
		return
	}
	a.Host.Upd.OpGen++
	a.Host.Upd.Paused = false
	if a.Host.Upd.Cancel != nil {
		cancel := a.Host.Upd.Cancel
		a.Host.Upd.Cancel = nil
		cancel()
	}
	a.Host.Upd.Status = state.UpdateAvailable
	a.Host.Upd.ErrText = ""
	a.Host.Upd.Downloaded = 0
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
}

func (a *view) resumePendingUpdate() {
	if a.Host.Upd.Release == nil {
		return
	}
	if a.Host.Upd.Status != state.UpdatePaused && a.Host.Upd.Status != state.UpdateAvailable {
		return
	}
	a.Host.Upd.Paused = false
	a.installPendingUpdate()
}

func (a *view) installPendingUpdate() {
	if a.Host.Upd.Release == nil || a.Host.Upd.Status == state.UpdateDownloading {
		return
	}
	rel := a.Host.Upd.Release
	ctx, cancel := context.WithCancel(context.Background())
	a.Host.Upd.OpGen++
	gen := a.Host.Upd.OpGen
	a.Host.Upd.Cancel = cancel
	a.Host.Upd.Paused = false
	a.Host.Upd.Status = state.UpdateDownloading
	a.Host.Upd.ErrText = ""
	a.Host.Upd.Downloaded = 0
	a.Host.Upd.Total = 0
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
	rt := a.RT

	go func() {
		var lastTick time.Time
		err := rel.Install(ctx, func(downloaded, total int64) {
			now := time.Now()
			if total > 0 && downloaded < total && now.Sub(lastTick) < 100*time.Millisecond {
				return
			}
			lastTick = now
			d, tot := downloaded, total
			rt.PostUI(func() {
				if a.Host.Upd.OpGen != gen {
					return
				}
				a.Host.Upd.Downloaded = d
				a.Host.Upd.Total = tot
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
			})
		})
		cancel()
		rt.PostUI(func() {
			// 仅当世代号仍匹配时结算，彻底杜绝旧下载协程覆盖新继续/取消后的状态与 Cancel 句柄。
			if a.Host.Upd.OpGen != gen {
				return
			}
			defer a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
			a.Host.Upd.Cancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					if a.Host.Upd.Paused {
						a.Host.Upd.Status = state.UpdatePaused
						a.Host.Upd.ErrText = ""
						return
					}
					a.Host.Upd.Status = state.UpdateAvailable
					a.Host.Upd.ErrText = ""
					a.Host.Upd.Downloaded = 0
					return
				}
				a.Host.Upd.Paused = false
				a.Host.Upd.Status = state.UpdateError
				a.Host.Upd.ErrText = err.Error()
				a.PushToast(ui.Toast{Title: locales.UpdaterDownloadFailedToast(err.Error()), Type: "error"})
				return
			}
			a.Host.Upd.Paused = false
			a.Host.Upd.Status = state.UpdateReady
			if a.Host.Upd.Total > 0 {
				a.Host.Upd.Downloaded = a.Host.Upd.Total
			}
			a.PushToast(ui.Toast{
				Title:    locales.SettingsAboutStatusReady(a.Host.Upd.Version),
				Type:     "success",
				Action:   locales.SettingsAboutButtonRelaunch(),
				OnAction: func() { a.relaunchForUpdate() },
			})
		})
	}()
}

func (a *view) relaunchForUpdate() {
	upd := a.Host.Updater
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
			a.RT.Dispatch(func() {
				hours := a.Prefs.ResolvedUpdateCheckHours()
				if hours > 0 && a.Host.Upd.Status != state.UpdateDownloading && a.Host.Upd.Status != state.UpdatePaused && a.Host.Upd.Status != state.UpdateReady {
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
	if a.Host.OpenAtLogin == nil {
		a.Settings.OpenAtLoginState = false
		return false
	}
	a.Settings.OpenAtLoginState = a.Host.OpenAtLogin()
	a.Settings.OpenAtLoginLoaded = true
	return a.Settings.OpenAtLoginState
}

func (a *view) isOpenAtLogin() bool {
	if a.Host.OpenAtLogin == nil {
		return false
	}
	if !a.Settings.OpenAtLoginLoaded {
		return a.refreshOpenAtLogin()
	}
	return a.Settings.OpenAtLoginState
}

func (a *view) toggleOpenAtLogin(enabled bool) {
	if a.Host.SetOpenAtLogin == nil {
		return
	}
	if err := a.Host.SetOpenAtLogin(enabled); err != nil {
		a.refreshOpenAtLogin()
		a.PushToast(ui.Toast{Title: locales.UpdaterLaunchAtLoginFailedToast(err.Error()), Type: "error"})
		return
	}
	a.Settings.OpenAtLoginState = enabled
	a.Settings.OpenAtLoginLoaded = true
	a.Signals.Notify(kit.DomainSettings)
	if a.Host.RefreshTray != nil {
		a.Host.RefreshTray()
	}
}
