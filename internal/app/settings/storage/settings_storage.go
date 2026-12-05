// settings_storage.go 负责存储空间统计清理与关于页（含 Plume 品牌 Logo 与应用更新状态）。
package storage

import (
	"context"
	"fmt"
	"math"
	"plume/internal/app/state/kit"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (a *view) refreshStorageInfo() {
	if a.Store == nil || a.StorageLoading {
		return
	}
	a.StorageLoading = true
	store, update := a.Store, a.Update
	go func() {
		stats, err := store.StorageInfo(context.Background())
		update(func() {
			a.StorageLoading = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStorageLoadFailed(err.Error()), Type: "error"})
				return
			}
			a.StorageStats = stats
			a.StorageLoaded = true
		})
	}()
}

// cleanupDeletedSessions 统一清理已被批量删除的会话状态（停任务、关独立窗与面板、清缓存并同步当前会话）。
func (a *view) cleanupDeletedSessions(ids []string) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]bool, len(ids))
	currentRemoved := false
	for _, id := range ids {
		idSet[id] = true
		if view := a.Views[id]; view != nil {
			a.Bus.DisposeSessionView(view)
			delete(a.Views, id)
		}
		delete(a.Drafts, id)
		delete(a.SessionUIStore, id)
		a.Bus.SetSessionActivity(id, state.ActivityNone)
		if a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == id {
			a.CloseSessionMenu()
		}
		if a.RevertConfirm != nil && a.RevertConfirm.SessionID == id {
			a.RevertConfirm = nil
		}
		a.Bus.OnSessionArchivedOrDeleted(id, true, false)
		a.Bus.PruneHistorySession(id)
		if a.CurrentID == id {
			currentRemoved = true
		}
	}
	a.Bus.RemoveCollapsedThread(ids...)
	kept := a.Sessions[:0]
	for _, s := range a.Sessions {
		if !idSet[s.ID] {
			kept = append(kept, s)
		}
	}
	a.Sessions = kept
	if currentRemoved {
		a.CurrentID = ""
		a.WelcomeShown++
		a.Bus.RestoreDraft("")
		a.Bus.RestoreSessionPanelState("")
		a.Bus.OnWorkspaceChanged()
		a.Bus.SyncSessionModelAndEffortOnSwitch()
	}
	a.SyncKeepAwake()
	if a.RefreshTray != nil {
		a.RefreshTray()
	}
}

func (a *view) purgeSessionsOlderThan(days int) {
	if a.Store == nil || a.StoragePurgeBusy {
		return
	}
	a.StoragePurgeBusy = true
	cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
	store, update := a.Store, a.Update
	go func() {
		ids, err := store.PurgeBeforeIDs(context.Background(), cutoff)
		update(func() {
			a.StoragePurgeBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.Bus.ForgetSessionScratchAsync(ids...)
			a.Bus.GarbageCollectMediaAsync()
			a.Bus.ReloadSessions()
			a.refreshStorageInfo()
			if len(ids) == 0 {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeNone(days)})
				return
			}
			a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeDone(len(ids)), Type: "success"})
		})
	}()
}

func (a *view) deleteAllArchivedSessions() {
	if a.Store == nil || a.ArchivedClearBusy {
		return
	}
	a.ArchivedClearBusy = true
	for _, s := range a.Sessions {
		if s.Archived {
			if view := a.Views[s.ID]; view != nil && view.Cancel != nil {
				view.Cancel()
			}
		}
	}
	store, update := a.Store, a.Update
	go func() {
		ids, err := store.DeleteAllArchived(context.Background())
		update(func() {
			a.ArchivedClearBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.Bus.ForgetSessionScratchAsync(ids...)
			a.Bus.GarbageCollectMediaAsync()
			a.ArchivedSelectMode = false
			clear(a.ArchivedSelected)
			a.refreshStorageInfo()
			if len(ids) > 0 {
				a.PushToast(ui.Toast{Title: locales.SettingsArchivedClearDone(len(ids)), Type: "success"})
			}
		})
	}()
}

func formatBytes(n int64) string {
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (a *view) buildStoragePage(c *ui.Context, p theme.Palette, m locales.Messages) {
	stats := a.StorageStats
	summary := m.SettingsStorageLoading()
	if a.StorageLoaded {
		summary = m.SettingsStorageSummary(formatBytes(stats.SizeBytes), stats.SessionCount, stats.ArchivedCount, stats.MessageCount)
	}
	kit.SettingsSectionBlock(c, m.SettingsStorageRecordsGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsStorageDatabaseTitle(), stats.Path, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				kit.SettingsButton(c, "storage-refresh", m.SettingsStorageRefresh(), p, a.refreshStorageInfo)
				if stats.Path != "" {
					kit.SettingsButton(c, "storage-reveal", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(stats.Path) })
				}
			})
		})
		kit.SettingsRow(c, m.SettingsStorageUsageTitle(), summary, p, func() {
			kit.SettingsButton(c, "storage-export-all", m.SettingsStorageExportAll(), p, a.Bus.ExportAllSQLite)
		})
	})

	kit.SettingsSectionBlock(c, m.SettingsStoragePurgeGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsStoragePurgeTitle(), m.SettingsStoragePurgeDetail(), p, func() {
			ui.Row(c).Gap(6).Children(func() {
				kit.SettingsDangerButton(c, "purge-90d", m.SettingsStoragePurgeButton(90), p, func() { a.requestPurgeSessionsOlderThan(90) })
				kit.SettingsDangerButton(c, "purge-30d", m.SettingsStoragePurgeButton(30), p, func() { a.requestPurgeSessionsOlderThan(30) })
				kit.SettingsDangerButton(c, "purge-7d", m.SettingsStoragePurgeButton(7), p, func() { a.requestPurgeSessionsOlderThan(7) })
			})
		})
		kit.SettingsRow(c, m.SettingsStorageCustomRangeTitle(), m.SettingsStorageCustomRangeDetail(), p, func() {
			kit.SettingsDangerButton(c, "purge-range", m.SettingsStorageCustomRangeButton(), p, a.requestPurgeSessionsInDateRange)
		})
		ui.Box(c).FillWidth().Padding(0, 16, 14, 16).Children(func() {
			form.DateRangePicker(c, p, form.DateRangeSpec{
				Key:        "storage-date-range",
				Start:      &a.StorageDateStart,
				End:        &a.StorageDateEnd,
				StartLabel: m.SettingsStorageDateStart(),
				EndLabel:   m.SettingsStorageDateEnd(),
				ErrorText:  a.StorageDateErr,
				OnChange:   func() { a.StorageDateErr = "" },
				Presets: []form.DateRangePreset{
					{Key: "7d", Label: m.SettingsStorageDatePreset(7), Days: 7},
					{Key: "30d", Label: m.SettingsStorageDatePreset(30), Days: 30},
					{Key: "90d", Label: m.SettingsStorageDatePreset(90), Days: 90},
				},
			})
		})
	})
}

func (a *view) purgeSessionsInDateRange() {
	if a.Store == nil || a.StorageRangeBusy {
		return
	}
	startMs, endMs, ok := form.ParseDateRange(a.StorageDateStart, a.StorageDateEnd)
	if !ok {
		a.StorageDateErr = locales.SettingsStorageDateInvalid()
		return
	}
	a.StorageDateErr = ""
	a.StorageRangeBusy = true
	store, update := a.Store, a.Update
	go func() {
		ids, err := store.PurgeBetweenIDs(context.Background(), startMs, endMs)
		update(func() {
			a.StorageRangeBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.Bus.ForgetSessionScratchAsync(ids...)
			a.Bus.GarbageCollectMediaAsync()
			a.Bus.ReloadSessions()
			a.refreshStorageInfo()
			if len(ids) == 0 {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeRangeNone()})
				return
			}
			a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeRangeDone(len(ids)), Type: "success"})
		})
	}()
}

var (
	aboutBrandLogoOnce sync.Once
	aboutBrandLogo     *ui.Bitmap
)

func AboutBrandLogoBitmap() *ui.Bitmap {
	aboutBrandLogoOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG()); err == nil {
			aboutBrandLogo = bmp
		}
	})
	return aboutBrandLogo
}

func (a *view) buildAboutPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	statusDesc := m.SettingsAboutVersionBase(a.Bus.AppVersionString())
	switch a.Upd.Status {
	case state.UpdateChecking:
		statusDesc += " · " + m.SettingsAboutStatusChecking()
	case state.UpdateUpToDate:
		statusDesc += " · " + m.SettingsAboutStatusUpToDate()
	case state.UpdateAvailable:
		statusDesc += " · " + m.SettingsAboutStatusAvailable(a.Upd.Version)
	case state.UpdateDownloading:
		pct := int(math.Round(float64(a.Bus.UpdateProgressRatio() * 100)))
		statusDesc += " · " + m.SettingsAboutStatusDownloading(a.Upd.Version, pct)
	case state.UpdatePaused:
		pct := int(math.Round(float64(a.Bus.UpdateProgressRatio() * 100)))
		statusDesc += fmt.Sprintf(" · 已暂停下载 v%s（%d%%）", a.Upd.Version, pct)
	case state.UpdateReady:
		statusDesc += " · " + m.SettingsAboutStatusReady(a.Upd.Version)
	case state.UpdateUnsupported:
		statusDesc += " · " + m.SettingsAboutStatusUnsupported()
	case state.UpdateError:
		statusDesc += " · " + m.SettingsAboutStatusError()
	}

	kit.SettingsSectionBlock(c, "Plume", p, func() {
		ui.Row(c.Key("about-brand-row")).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			if logo := AboutBrandLogoBitmap(); logo != nil {
				ui.Image(c.Key("about-brand-logo"), logo).Size(36, 36).Radius(p.RBtn).Fit(ui.Contain).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "Plume").FontSize(14.5).FontWeight(600).TextColor(p.Ink)
				ui.Text(c, m.SettingsAboutBrandTagline()).FontSize(12).TextColor(p.InkFaint)
			})
		})
		kit.SettingsRow(c, m.SettingsAboutVersionTitle(), statusDesc, p, func() {
			switch a.Upd.Status {
			case state.UpdateChecking:
				kit.SettingsButton(c, "update-checking", m.SettingsAboutButtonChecking(), p, func() {})
			case state.UpdateAvailable:
				kit.SettingsButton(c, "update-install", m.SettingsAboutButtonInstall(), p, a.Bus.InstallPendingUpdate)
			case state.UpdateDownloading:
				ui.Row(c).Gap(6).Children(func() {
					if a.Bus.PausePendingUpdate != nil {
						kit.SettingsButton(c, "update-pause", "暂停", p, a.Bus.PausePendingUpdate)
					}
					kit.SettingsButton(c, "update-cancel", m.SettingsAboutButtonCancel(), p, func() {
						a.Upd.Paused = false
						if a.Upd.Cancel != nil {
							a.Upd.Cancel()
						}
					})
				})
			case state.UpdatePaused:
				ui.Row(c).Gap(6).Children(func() {
					if a.Bus.ResumePendingUpdate != nil {
						kit.SettingsButton(c, "update-resume", "继续", p, a.Bus.ResumePendingUpdate)
					}
					kit.SettingsButton(c, "update-cancel-paused", m.SettingsAboutButtonCancel(), p, func() {
						a.Upd.Paused = false
						a.Upd.Status = state.UpdateAvailable
						a.Upd.Downloaded = 0
					})
				})
			case state.UpdateReady:
				kit.SettingsButton(c, "update-relaunch", m.SettingsAboutButtonRelaunch(), p, a.Bus.RelaunchForUpdate)
			default:
				kit.SettingsButton(c, "update-check", m.SettingsAboutButtonCheck(), p, func() { a.Bus.CheckForUpdates(true) })
			}
		})

		if a.Upd.Status == state.UpdateDownloading || a.Upd.Status == state.UpdatePaused {
			ratio := a.Bus.UpdateProgressRatio()
			barCol := p.Accent
			if a.Upd.Status == state.UpdatePaused {
				barCol = p.Warning
			}
			ui.Box(c.Key("update-progress-track")).FillWidth().Height(4).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, p.LineSoft, 2)
				if ratio > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, barCol, 2)
				}
			})
		}
		if a.Upd.Status == state.UpdateError && a.Upd.ErrText != "" {
			ui.Text(c, a.Upd.ErrText).FontSize(12).TextColor(p.Danger)
		}
		if a.Upd.Notes != "" && (a.Upd.Status == state.UpdateAvailable || a.Upd.Status == state.UpdateDownloading || a.Upd.Status == state.UpdatePaused || a.Upd.Status == state.UpdateReady) {
			notesText := a.Upd.Notes
			if a.Bus.LocalizedUpdateNotes != nil {
				notesText = a.Bus.LocalizedUpdateNotes(a.Upd.Notes, c.Locale())
			}
			ui.Column(c.Key("update-notes")).FillWidth().Padding(10, 12).Gap(4).Radius(p.RBtn).
				Background(p.Card).Border(1, p.LineSoft).Children(func() {
				ui.Text(c, m.SettingsAboutNotesTitle(a.Upd.Version)).FontSize(12.5).FontWeight(600).TextColor(p.Ink)
				ui.Text(c, notesText).FontSize(12).LineHeight(1.5).TextColor(p.InkMuted)
			})
		}

		freqHours := []int{0, 1, 4, 6, 8, 12, 24}
		freqLabels := []string{
			m.SettingsAboutUpdateFreqManual(), m.SettingsAboutUpdateFreqHours(1),
			m.SettingsAboutUpdateFreqHours(4), m.SettingsAboutUpdateFreqHours(6),
			m.SettingsAboutUpdateFreqHours(8), m.SettingsAboutUpdateFreqHours(12),
			m.SettingsAboutUpdateFreqHours(24),
		}
		curHours, freqIdx := a.Prefs.ResolvedUpdateCheckHours(), 3
		for i, h := range freqHours {
			if h == curHours {
				freqIdx = i
				break
			}
		}
		kit.SettingsRow(c, m.SettingsAboutUpdateFreqTitle(), m.SettingsAboutUpdateFreqDetail(), p, func() {
			if anim.PlumeSegmented(c, "set-update-freq", &freqIdx, freqLabels, false, a.ReduceMotion(c), p) {
				a.Prefs.UpdateCheckHours = state.IntPtr(freqHours[freqIdx])
				a.SavePreferences()
			}
		})

		kit.SettingsRow(c, m.SettingsAboutReleasesTitle(), m.SettingsAboutReleasesDetail(), p, func() {
			kit.SettingsButton(c, "open-releases", m.SettingsAboutReleasesButton(), p, func() {
				if err := mygo.Shell.OpenExternal("https://github.com/wJiaaa/plume/releases"); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
		})

		kit.SettingsRow(c, m.SettingsAboutRuntimeTitle(), fmt.Sprintf("%s · %s/%s · MyGo v0.10.0", runtime.Version(), runtime.GOOS, runtime.GOARCH), p, func() {})
		kit.SettingsRow(c, m.SettingsAboutDataDirTitle(), a.DataDir, p, func() {
			kit.SettingsButton(c, "show-data-dir", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(a.DataDir) })
		})
	})
}
