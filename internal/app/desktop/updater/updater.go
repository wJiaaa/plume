// updater.go 封装应用内在线增量更新状态机、真断点续传暂停/继续、差分回退全量、周期性后台巡检、小包预下载与退出刷盘。
package updater

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/ota"
)

const (
	// AutoPreDownloadMaxBytes 限制后台静默预下载自动触发的最大增量补丁体积（16 MiB）。
	AutoPreDownloadMaxBytes int64 = 16 << 20
	// DefaultShutdownFlushTimeout 是应用退出时等待下载协程刷盘 .part/.meta 的默认上限。
	DefaultShutdownFlushTimeout = 1500 * time.Millisecond
)

type mygoRelease struct {
	up *mygo.Update
}

func (r mygoRelease) Version() string { return r.up.Version }
func (r mygoRelease) Notes() string   { return r.up.Notes }
func (r mygoRelease) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	return r.up.Install(ctx, progress)
}

// MygoUpdaterAdapter 适配 MyGo 内置更新器，作为未注入独立 OTA 清单时的兼容回退实现。
type MygoUpdaterAdapter struct{}

func (MygoUpdaterAdapter) Enabled() bool { return mygo.Updater.Enabled() }

func (MygoUpdaterAdapter) Check(ctx context.Context) (stateupd.UpdateRelease, error) {
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return mygoRelease{up: up}, nil
}

func (MygoUpdaterAdapter) Relaunch() {
	mygo.App.Relaunch()
}

func (a *view) resolvedUpdater() stateupd.AppUpdater {
	if a.app.Host.Updater != nil {
		return a.app.Host.Updater
	}
	return MygoUpdaterAdapter{}
}

func (a *view) lifecycleContext() context.Context {
	if a.app.RT != nil && a.app.RT.LifeCtx != nil {
		return a.app.RT.LifeCtx
	}
	return context.Background()
}

func (a *view) appVersionString() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return "0.3.27"
}

func (a *view) hasUpdateIndicator() bool {
	return a.app.HostRuntime.Upd.Status == stateupd.UpdateAvailable ||
		a.app.HostRuntime.Upd.Status == stateupd.UpdateDownloading ||
		a.app.HostRuntime.Upd.Status == stateupd.UpdatePaused ||
		a.app.HostRuntime.Upd.Status == stateupd.UpdateReady
}

func (a *view) hasHeaderUpdatePill() bool {
	if a.hasUpdateIndicator() {
		return true
	}
	// 已发现新版本并在下载或安装阶段出错时保留顶栏胶囊与轻浮层供一键重试；
	// 后台静默检查更新本身失败（无已知新版本）时保持隐藏，避免静默打扰。
	return a.app.HostRuntime.Upd.Status == stateupd.UpdateError &&
		(a.app.HostRuntime.Upd.Release != nil || strings.TrimSpace(a.app.HostRuntime.Upd.Version) != "")
}

func (a *view) updateProgressRatio() float32 {
	total := a.app.HostRuntime.Upd.EffectiveTotalBytes()
	if total <= 0 {
		return 0
	}
	r := float32(a.app.HostRuntime.Upd.Downloaded) / float32(total)
	return min(max(r, 0), 1)
}

func (a *view) openAboutAndCheckUpdates() {
	a.app.OpenSettings(statenav.SecAbout)
	a.checkForUpdates(true)
}

func (a *view) setUpdateChannel(channel string) {
	norm := string(ota.NormalizeChannel(channel))
	prev := a.app.Prefs.ResolvedUpdateChannel()
	a.app.Prefs.SetUpdateChannel(norm)
	a.app.HostRuntime.Upd.Channel = norm
	a.app.SavePreferences()

	if prev == norm {
		a.app.BumpUpd()
		return
	}
	// 正在下载或暂停中切换渠道时先持久化偏好，避免强行中断用户当前下载。
	if a.app.HostRuntime.Upd.Status == stateupd.UpdateDownloading || a.app.HostRuntime.Upd.Status == stateupd.UpdatePaused {
		a.app.BumpUpd()
		return
	}
	a.app.HostRuntime.Upd.OpGen++
	if a.app.HostRuntime.Upd.Cancel != nil {
		cancel := a.app.HostRuntime.Upd.Cancel
		a.app.HostRuntime.Upd.Cancel = nil
		cancel()
	}
	a.clearDiscoveredReleaseState()
	a.app.HostRuntime.Upd.Status = stateupd.UpdateIdle
	a.app.BumpUpd()

	if a.resolvedUpdater().Enabled() {
		a.checkForUpdates(false)
	}
}

func (a *view) clearDiscoveredReleaseState() {
	u := &a.app.HostRuntime.Upd
	u.Release = nil
	u.Version = ""
	u.Notes = ""
	u.ErrText = ""
	u.Phase = stateupd.UpdatePhaseNone
	u.Downloaded = 0
	u.Total = 0
	u.SpeedBytesPerSec = 0
	u.IsDelta = false
	u.FullSize = 0
	u.DeltaSize = 0
	u.SavedBytes = 0
	u.SavedPercent = 0
	u.Resumed = false
	u.FallbackUsed = false
	u.FallbackReason = ""
	u.PreDownloaded = false
	u.AutoPreDownload = false
	u.Paused = false
}

func (a *view) checkForUpdates(manual bool) {
	st := a.app.HostRuntime.Upd.Status
	if st == stateupd.UpdateChecking ||
		st == stateupd.UpdateDownloading ||
		st == stateupd.UpdatePaused {
		return
	}
	upd := a.resolvedUpdater()
	channel := a.app.Prefs.ResolvedUpdateChannel()
	a.app.HostRuntime.Upd.Channel = channel
	if !upd.Enabled() {
		a.app.HostRuntime.Upd.Status = stateupd.UpdateUnsupported
		a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseNone
		a.app.HostRuntime.Upd.ErrText = ""
		a.app.HostRuntime.Upd.CheckedAt = time.Now()
		a.app.BumpUpd()
		if manual {
			a.app.PushToast(ui.Toast{Title: locales.UpdaterUnsupportedToast(), Type: "info"})
		}
		return
	}

	ctx, cancel := context.WithTimeout(a.lifecycleContext(), 30*time.Second)
	a.app.HostRuntime.Upd.OpGen++
	gen := a.app.HostRuntime.Upd.OpGen
	a.app.HostRuntime.Upd.Cancel = cancel
	a.app.HostRuntime.Upd.Status = stateupd.UpdateChecking
	a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseChecking
	a.app.HostRuntime.Upd.ErrText = ""
	a.app.BumpUpd()
	rt := a.app.RT

	go func() {
		var (
			rel stateupd.UpdateRelease
			err error
		)
		if chUpd, ok := upd.(stateupd.ChannelAppUpdater); ok {
			rel, err = chUpd.CheckForChannel(ctx, channel)
		} else {
			rel, err = upd.Check(ctx)
		}
		cancel()
		rt.PostUI(func() {
			if a.app.HostRuntime.Upd.OpGen != gen {
				return
			}
			defer a.app.BumpUpd()
			a.app.HostRuntime.Upd.Cancel = nil
			a.app.HostRuntime.Upd.CheckedAt = time.Now()
			if err != nil {
				if errors.Is(err, context.Canceled) {
					a.app.HostRuntime.Upd.Status = stateupd.UpdateIdle
					a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseNone
					return
				}
				if errors.Is(err, mygo.ErrUpdatesDisabled) {
					a.app.HostRuntime.Upd.Status = stateupd.UpdateUnsupported
					a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseNone
					a.app.HostRuntime.Upd.ErrText = ""
					return
				}
				m := a.currentMessages()
				friendly := FormatFriendlyUpdateError(m, err)
				a.app.HostRuntime.Upd.Status = stateupd.UpdateError
				a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseNone
				a.app.HostRuntime.Upd.ErrText = friendly
				a.app.HostRuntime.Upd.ManualInstall = false
				if manual {
					a.app.PushToast(ui.Toast{Title: m.UpdaterCheckFailedToast(friendly), Type: "error"})
				}
				return
			}
			if rel == nil {
				a.clearDiscoveredReleaseState()
				a.app.HostRuntime.Upd.Status = stateupd.UpdateUpToDate
				if manual {
					a.app.PushToast(ui.Toast{Title: locales.UpdaterUpToDateToast(), Type: "success"})
				}
				return
			}
			a.applyDiscoveredRelease(rel, manual)
		})
	}()
}

func (a *view) applyDiscoveredRelease(rel stateupd.UpdateRelease, manual bool) {
	u := &a.app.HostRuntime.Upd
	sameVersion := u.Version != "" && u.Version == rel.Version()
	if sameVersion && u.Status == stateupd.UpdateReady {
		u.Phase = stateupd.UpdatePhaseReady
		return
	}

	var meta stateupd.UpdateReleaseMeta
	if deltaRel, ok := rel.(stateupd.DeltaUpdateRelease); ok {
		meta = deltaRel.Metadata()
	}

	u.Status = stateupd.UpdateAvailable
	u.Phase = stateupd.UpdatePhaseNone
	u.Release = rel
	u.Version = rel.Version()
	u.Notes = rel.Notes()
	u.ErrText = ""
	if meta.Channel != "" {
		u.Channel = meta.Channel
	}
	u.IsDelta = meta.IsDelta
	u.FullSize = meta.FullSize
	u.DeltaSize = meta.DeltaSize
	u.SavedBytes = meta.SavedBytes
	u.SavedPercent = meta.SavedPercent

	if !sameVersion {
		u.Downloaded = 0
		u.SpeedBytesPerSec = 0
		u.Resumed = false
		u.FallbackUsed = false
		u.FallbackReason = ""
		u.PreDownloaded = false
		u.AutoPreDownload = false
	}
	if u.IsDelta && u.DeltaSize > 0 {
		u.Total = u.DeltaSize
	} else if u.FullSize > 0 {
		u.Total = u.FullSize
	} else if !sameVersion {
		u.Total = 0
	}

	// 后台静默巡检命中轻量增量补丁时自动静默预下载，完成后非打扰提示用户重启即可生效。
	if !manual && u.IsDelta && u.DeltaSize > 0 && u.DeltaSize <= AutoPreDownloadMaxBytes {
		a.startPendingDownload(u.Downloaded > 0, true)
		return
	}
	if manual {
		a.app.PushToast(ui.Toast{Title: locales.SettingsAboutStatusAvailable(u.Version), Type: "info"})
	}
}

func (a *view) pausePendingUpdate() {
	if a.app.HostRuntime.Upd.Status != stateupd.UpdateDownloading {
		return
	}
	a.app.HostRuntime.Upd.OpGen++
	a.app.HostRuntime.Upd.Paused = true
	a.app.HostRuntime.Upd.Status = stateupd.UpdatePaused
	a.app.HostRuntime.Upd.SpeedBytesPerSec = 0
	if a.app.HostRuntime.Upd.Cancel != nil {
		cancel := a.app.HostRuntime.Upd.Cancel
		a.app.HostRuntime.Upd.Cancel = nil
		cancel()
	}
	a.app.BumpUpd()
}

func (a *view) cancelPendingUpdate() {
	if a.app.HostRuntime.Upd.Status != stateupd.UpdateDownloading && a.app.HostRuntime.Upd.Status != stateupd.UpdatePaused {
		return
	}
	a.app.HostRuntime.Upd.OpGen++
	cancelGen := a.app.HostRuntime.Upd.OpGen
	prevDone := a.app.HostRuntime.Upd.ActiveDone
	rel := a.app.HostRuntime.Upd.Release

	a.app.HostRuntime.Upd.Paused = false
	a.app.HostRuntime.Upd.AutoPreDownload = false
	a.app.HostRuntime.Upd.PreDownloaded = false
	if a.app.HostRuntime.Upd.Cancel != nil {
		cancel := a.app.HostRuntime.Upd.Cancel
		a.app.HostRuntime.Upd.Cancel = nil
		cancel()
	}
	a.app.HostRuntime.Upd.Status = stateupd.UpdateAvailable
	a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseNone
	a.app.HostRuntime.Upd.ErrText = ""
	a.app.HostRuntime.Upd.Downloaded = 0
	a.app.HostRuntime.Upd.SpeedBytesPerSec = 0
	a.app.HostRuntime.Upd.Resumed = false
	a.app.HostRuntime.Upd.FallbackUsed = false
	a.app.HostRuntime.Upd.FallbackReason = ""
	if a.app.HostRuntime.Upd.DeltaSize > 0 {
		a.app.HostRuntime.Upd.IsDelta = true
		a.app.HostRuntime.Upd.Total = a.app.HostRuntime.Upd.DeltaSize
	} else if a.app.HostRuntime.Upd.FullSize > 0 {
		a.app.HostRuntime.Upd.Total = a.app.HostRuntime.Upd.FullSize
	}
	a.app.BumpUpd()

	// 用户显式取消后，在旧下载协程完全退出且无新下载覆盖时清理暂存 .part/.meta 分片。
	if deltaRel, ok := rel.(stateupd.DeltaUpdateRelease); ok {
		rt := a.app.RT
		go func() {
			if prevDone != nil {
				select {
				case <-prevDone:
				case <-time.After(time.Second):
				}
			}
			shouldReset := true
			if rt != nil {
				shouldReset = false
				ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
				rt.CallUI(ctx, func() {
					shouldReset = a.app.HostRuntime.Upd.OpGen == cancelGen
				})
				cancel()
			}
			if shouldReset {
				_ = deltaRel.ResetDownloadState()
			}
		}()
	}
}

func (a *view) resumePendingUpdate() {
	if a.app.HostRuntime.Upd.Release == nil {
		return
	}
	if a.app.HostRuntime.Upd.Status != stateupd.UpdatePaused && a.app.HostRuntime.Upd.Status != stateupd.UpdateAvailable {
		return
	}
	a.app.HostRuntime.Upd.Paused = false
	a.startPendingDownload(true, false)
}

func (a *view) installPendingUpdate() {
	if a.app.HostRuntime.Upd.Release == nil || a.app.HostRuntime.Upd.Status == stateupd.UpdateDownloading {
		return
	}
	resume := a.app.HostRuntime.Upd.Status == stateupd.UpdatePaused || a.app.HostRuntime.Upd.Downloaded > 0
	a.startPendingDownload(resume, false)
}

func (a *view) startPendingDownload(resume, background bool) {
	if a.app.HostRuntime.Upd.Release == nil || a.app.HostRuntime.Upd.Status == stateupd.UpdateDownloading {
		return
	}
	rel := a.app.HostRuntime.Upd.Release
	prevDone := a.app.HostRuntime.Upd.ActiveDone
	ctx, cancel := context.WithCancel(a.lifecycleContext())
	done := make(chan struct{})

	a.app.HostRuntime.Upd.OpGen++
	gen := a.app.HostRuntime.Upd.OpGen
	a.app.HostRuntime.Upd.Cancel = cancel
	a.app.HostRuntime.Upd.ActiveDone = done
	a.app.HostRuntime.Upd.Paused = false
	a.app.HostRuntime.Upd.Status = stateupd.UpdateDownloading
	a.app.HostRuntime.Upd.ErrText = ""
	a.app.HostRuntime.Upd.SpeedBytesPerSec = 0
	a.app.HostRuntime.Upd.AutoPreDownload = background
	if !resume {
		a.app.HostRuntime.Upd.Downloaded = 0
		a.app.HostRuntime.Upd.Resumed = false
		a.app.HostRuntime.Upd.FallbackUsed = false
		a.app.HostRuntime.Upd.FallbackReason = ""
		a.app.HostRuntime.Upd.PreDownloaded = false
		if a.app.HostRuntime.Upd.IsDelta && a.app.HostRuntime.Upd.DeltaSize > 0 {
			a.app.HostRuntime.Upd.Total = a.app.HostRuntime.Upd.DeltaSize
			a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseDownloadingPatch
		} else {
			if a.app.HostRuntime.Upd.FullSize > 0 {
				a.app.HostRuntime.Upd.Total = a.app.HostRuntime.Upd.FullSize
			} else {
				a.app.HostRuntime.Upd.Total = 0
			}
			a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseDownloadingFull
		}
	} else if a.app.HostRuntime.Upd.Phase == stateupd.UpdatePhaseNone {
		if a.app.HostRuntime.Upd.IsDelta && !a.app.HostRuntime.Upd.FallbackUsed {
			a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseDownloadingPatch
		} else {
			a.app.HostRuntime.Upd.Phase = stateupd.UpdatePhaseDownloadingFull
		}
	}
	a.app.BumpUpd()
	rt := a.app.RT

	go func() {
		defer close(done)
		// 若刚执行过暂停并立即继续，等待上一个取消中的下载协程完成 .part/.meta 刷盘，避免并发操作同一分片文件。
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-ctx.Done():
				cancel()
				return
			case <-time.After(time.Second):
			}
		}

		var (
			lastTick  time.Time
			lastPhase stateupd.UpdatePhase
			hadBytes  bool
			err       error
		)
		emitProgress := func(p stateupd.UpdateProgress) {
			now := time.Now()
			if p.Phase == stateupd.UpdatePhaseFallbackFull {
				hadBytes = false
			}
			firstBytes := !hadBytes && p.Downloaded > 0
			phaseChanged := p.Phase != lastPhase || p.FallbackUsed
			finished := p.Total > 0 && p.Downloaded >= p.Total
			if !firstBytes && !phaseChanged && !finished && now.Sub(lastTick) < 80*time.Millisecond {
				return
			}
			lastTick = now
			lastPhase = p.Phase
			if p.Downloaded > 0 {
				hadBytes = true
			}
			snap := p
			rt.PostUI(func() {
				if a.app.HostRuntime.Upd.OpGen != gen {
					return
				}
				a.applyProgressUpdate(snap)
			})
		}

		if deltaRel, ok := rel.(stateupd.DeltaUpdateRelease); ok {
			err = deltaRel.PrepareWithProgress(ctx, emitProgress)
		} else {
			err = rel.Install(ctx, func(downloaded, total int64) {
				emitProgress(stateupd.UpdateProgress{
					Phase:      stateupd.UpdatePhaseDownloadingFull,
					Downloaded: downloaded,
					Total:      total,
				})
			})
		}
		cancel()
		rt.PostUI(func() {
			if a.app.HostRuntime.Upd.ActiveDone == done {
				a.app.HostRuntime.Upd.ActiveDone = nil
			}
			// 仅当世代号仍匹配时结算，彻底杜绝旧下载协程覆盖新继续/取消后的状态与 Cancel 句柄。
			if a.app.HostRuntime.Upd.OpGen != gen {
				return
			}
			a.finishPendingDownload(err, background)
		})
	}()
}

func (a *view) applyProgressUpdate(p stateupd.UpdateProgress) {
	u := &a.app.HostRuntime.Upd
	if p.Phase != stateupd.UpdatePhaseNone {
		u.Phase = p.Phase
	}
	if p.FallbackUsed {
		u.FallbackUsed = true
		if p.FallbackReason != "" {
			u.FallbackReason = p.FallbackReason
		}
		u.IsDelta = false
		if p.Total > 0 {
			u.Total = p.Total
		}
		if p.Phase == stateupd.UpdatePhaseFallbackFull {
			u.Downloaded = p.Downloaded
			u.SpeedBytesPerSec = 0
		} else {
			if p.Downloaded > 0 || u.Downloaded == 0 {
				u.Downloaded = p.Downloaded
			}
			u.SpeedBytesPerSec = p.BytesPerSec
		}
	} else {
		if p.Total > 0 {
			u.Total = p.Total
		}
		// 续传首帧 L0 引擎会发送 Downloaded=0 的阶段启动事件，此时保留已下载偏移避免进度闪烁归零。
		if p.Downloaded > 0 || u.Downloaded == 0 {
			u.Downloaded = p.Downloaded
		}
		u.SpeedBytesPerSec = p.BytesPerSec
	}
	if p.Resumed {
		u.Resumed = true
	}
	if p.SavedBytes > 0 {
		u.SavedBytes = p.SavedBytes
	}
	if p.SavedPercent > 0 {
		u.SavedPercent = p.SavedPercent
	}
	a.app.BumpUpd()
}

func (a *view) finishPendingDownload(err error, background bool) {
	defer a.app.BumpUpd()
	u := &a.app.HostRuntime.Upd
	u.Cancel = nil
	u.SpeedBytesPerSec = 0
	if err != nil {
		if errors.Is(err, context.Canceled) {
			if u.Paused {
				u.Status = stateupd.UpdatePaused
				u.ErrText = ""
				return
			}
			u.Status = stateupd.UpdateAvailable
			u.Phase = stateupd.UpdatePhaseNone
			u.ErrText = ""
			return
		}
		u.Paused = false
		u.AutoPreDownload = false
		if background {
			// 后台静默预下载偶发网络失败时不打扰用户，静默回落为可手动下载状态。
			u.Status = stateupd.UpdateAvailable
			u.Phase = stateupd.UpdatePhaseNone
			u.ErrText = ""
			return
		}
		m := a.currentMessages()
		friendly := FormatFriendlyUpdateError(m, err)
		u.Status = stateupd.UpdateError
		u.Phase = stateupd.UpdatePhaseNone
		u.ErrText = friendly
		u.ManualInstall = errors.Is(err, ota.ErrManualInstall)
		a.app.PushToast(ui.Toast{Title: m.UpdaterDownloadFailedToast(friendly), Type: "error"})
		return
	}
	u.Paused = false
	u.Status = stateupd.UpdateReady
	u.Phase = stateupd.UpdatePhaseReady
	u.PreDownloaded = background
	u.AutoPreDownload = false
	if total := u.EffectiveTotalBytes(); total > 0 {
		u.Total = total
		u.Downloaded = total
	}
	if background {
		a.app.PushToast(ui.Toast{
			Title:    locales.UpdaterPreDownloadedToast(u.Version),
			Type:     "success",
			Action:   locales.UpdaterButtonRelaunchApply(),
			OnAction: func() { a.relaunchForUpdate() },
		})
		return
	}
	a.app.PushToast(ui.Toast{
		Title:    locales.SettingsAboutStatusReady(u.Version),
		Type:     "success",
		Action:   locales.SettingsAboutButtonRelaunch(),
		OnAction: func() { a.relaunchForUpdate() },
	})
}

func (a *view) relaunchForUpdate() {
	a.requestRelaunchConfirm()
}
