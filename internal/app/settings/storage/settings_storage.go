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
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (a *view) refreshStorageInfo() {
	if (a.RT == nil || a.RT.Store == nil) || a.Settings.StorageLoading {
		return
	}
	a.Settings.StorageLoading = true
	store, update := a.RT.Store, a.RT.Dispatch
	go func() {
		stats, err := store.StorageInfo(context.Background())
		update(func() {
			a.Settings.StorageLoading = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStorageLoadFailed(err.Error()), Type: "error"})
				return
			}
			a.Settings.StorageStats = stats
			a.Settings.StorageLoaded = true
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
			a.host.DisposeSessionView(view)
			delete(a.Views, id)
		}
		delete(a.Drafts, id)
		delete(a.Composer.SessionUIStore, id)
		a.host.SetSessionActivity(id, state.ActivityNone)
		if a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == id {
			a.CloseSessionMenu()
		}
		if a.Overlays.RevertConfirm != nil && a.Overlays.RevertConfirm.SessionID == id {
			a.Overlays.RevertConfirm = nil
		}
		a.host.OnSessionArchivedOrDeleted(id, true, false)
		a.host.PruneHistorySession(id)
		if a.CurrentID == id {
			currentRemoved = true
		}
	}
	a.host.RemoveCollapsedThread(ids...)
	kept := a.Sessions[:0]
	for _, s := range a.Sessions {
		if !idSet[s.ID] {
			kept = append(kept, s)
		}
	}
	a.Sessions = kept
	if currentRemoved {
		a.CurrentID = ""
		a.Composer.WelcomeShown++
		a.host.RestoreDraft("")
		a.host.RestoreSessionPanelState("")
		a.host.OnWorkspaceChanged()
		a.host.SyncSessionModelAndEffortOnSwitch()
	}
	a.SyncKeepAwake()
	if a.Host.RefreshTray != nil {
		a.Host.RefreshTray()
	}
}

func (a *view) purgeSessionsOlderThan(days int) {
	if (a.RT == nil || a.RT.Store == nil) || a.Settings.StoragePurgeBusy {
		return
	}
	a.Settings.StoragePurgeBusy = true
	cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
	store, update := a.RT.Store, a.RT.Dispatch
	go func() {
		ids, err := store.PurgeBeforeIDs(context.Background(), cutoff)
		update(func() {
			a.Settings.StoragePurgeBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.host.ForgetSessionScratchAsync(ids...)
			a.host.GarbageCollectMediaAsync()
			a.host.ReloadSessions()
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
	if (a.RT == nil || a.RT.Store == nil) || a.Settings.ArchivedClearBusy {
		return
	}
	a.Settings.ArchivedClearBusy = true
	for _, s := range a.Sessions {
		if s.Archived {
			if view := a.Views[s.ID]; view != nil && view.Cancel != nil {
				view.Cancel()
			}
		}
	}
	store, update := a.RT.Store, a.RT.Dispatch
	go func() {
		ids, err := store.DeleteAllArchived(context.Background())
		update(func() {
			a.Settings.ArchivedClearBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.host.ForgetSessionScratchAsync(ids...)
			a.host.GarbageCollectMediaAsync()
			a.Settings.ArchivedSelectMode = false
			clear(a.Settings.ArchivedSelected)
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
	stats := a.Settings.StorageStats
	summary := m.SettingsStorageLoading()
	if a.Settings.StorageLoaded {
		summary = m.SettingsStorageSummary(formatBytes(stats.SizeBytes), stats.SessionCount, stats.ArchivedCount, stats.MessageCount)
	}
	kit.SettingsSectionBlock(c, m.SettingsStorageRecordsGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsStorageDatabaseTitle(), stats.Path, p, func() {
			ui.Row(c).Wrap().Gap(6).Children(func() {
				kit.SettingsButton(c, "storage-refresh", m.SettingsStorageRefresh(), p, a.refreshStorageInfo)
				if stats.Path != "" {
					kit.SettingsButton(c, "storage-reveal", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(stats.Path) })
				}
			})
		})
		kit.SettingsRow(c, m.SettingsStorageUsageTitle(), summary, p, func() {
			kit.SettingsButton(c, "storage-export-all", m.SettingsStorageExportAll(), p, a.host.ExportAllSQLite)
		})
	})

	kit.SettingsSectionBlock(c, m.SettingsStoragePurgeGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsStoragePurgeTitle(), m.SettingsStoragePurgeDetail(), p, func() {
			ui.Row(c).Wrap().Gap(6).Children(func() {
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
				Start:      &a.Settings.StorageDateStart,
				End:        &a.Settings.StorageDateEnd,
				StartLabel: m.SettingsStorageDateStart(),
				EndLabel:   m.SettingsStorageDateEnd(),
				ErrorText:  a.Settings.StorageDateErr,
				OnChange:   func() { a.Settings.StorageDateErr = "" },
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
	if (a.RT == nil || a.RT.Store == nil) || a.Settings.StorageRangeBusy {
		return
	}
	startMs, endMs, ok := form.ParseDateRange(a.Settings.StorageDateStart, a.Settings.StorageDateEnd)
	if !ok {
		a.Settings.StorageDateErr = locales.SettingsStorageDateInvalid()
		return
	}
	a.Settings.StorageDateErr = ""
	a.Settings.StorageRangeBusy = true
	store, update := a.RT.Store, a.RT.Dispatch
	go func() {
		ids, err := store.PurgeBetweenIDs(context.Background(), startMs, endMs)
		update(func() {
			a.Settings.StorageRangeBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.host.ForgetSessionScratchAsync(ids...)
			a.host.GarbageCollectMediaAsync()
			a.host.ReloadSessions()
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
	curVersion := a.host.AppVersionString()
	statusDesc := m.SettingsAboutVersionBase(curVersion)
	switch a.Host.Upd.Status {
	case state.UpdateChecking:
		statusDesc += " · " + m.SettingsAboutStatusChecking()
	case state.UpdateUpToDate:
		statusDesc += " · " + m.SettingsAboutStatusUpToDate()
	case state.UpdateAvailable:
		statusDesc += " · " + m.SettingsAboutStatusAvailable(a.Host.Upd.Version)
	case state.UpdateDownloading:
		pct := int(math.Round(float64(a.host.UpdateProgressRatio() * 100)))
		statusDesc += " · " + m.SettingsAboutStatusDownloading(a.Host.Upd.Version, pct)
	case state.UpdateReady:
		statusDesc += " · " + m.SettingsAboutStatusReady(a.Host.Upd.Version)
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
			switch a.Host.Upd.Status {
			case state.UpdateChecking:
				kit.SettingsButton(c, "update-checking", m.SettingsAboutButtonChecking(), p, func() {})
			case state.UpdateAvailable:
				kit.SettingsButton(c, "update-install", m.SettingsAboutButtonInstall(), p, a.host.InstallPendingUpdate)
			case state.UpdateDownloading:
				kit.SettingsButton(c, "update-cancel", m.SettingsAboutButtonCancel(), p, func() {
					if a.Host.Upd.Cancel != nil {
						a.Host.Upd.Cancel()
					}
				})
			case state.UpdateReady:
				kit.SettingsButton(c, "update-relaunch", m.SettingsAboutButtonRelaunch(), p, a.host.RelaunchForUpdate)
			default:
				kit.SettingsButton(c, "update-check", m.SettingsAboutButtonCheck(), p, func() { a.host.CheckForUpdates(true) })
			}
		})

		if a.Host.Upd.Status == state.UpdateDownloading {
			ratio := a.host.UpdateProgressRatio()
			ui.Box(c.Key("update-progress-track")).FillWidth().Height(4).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, p.LineSoft, 2)
				if ratio > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, p.Accent, 2)
				}
			})
		}
		if a.Host.Upd.Status == state.UpdateError && a.Host.Upd.ErrText != "" {
			ui.Text(c, a.Host.Upd.ErrText).FontSize(12).TextColor(p.Danger)
		}
		if a.Host.Upd.Notes != "" && (a.Host.Upd.Status == state.UpdateAvailable || a.Host.Upd.Status == state.UpdateDownloading || a.Host.Upd.Status == state.UpdateReady) {
			localizedNotes := SelectAboutReleaseNotes(a.Host.Upd.Notes, c.Locale())
			ui.Column(c.Key("update-notes")).FillWidth().Padding(10, 12).Gap(4).Radius(p.RBtn).
				Background(p.Card).Border(1, p.LineSoft).Children(func() {
				ui.Text(c, m.SettingsAboutNotesTitle(a.Host.Upd.Version)).FontSize(12.5).FontWeight(600).TextColor(p.Ink)
				ui.Text(c, localizedNotes).FontSize(12).LineHeight(1.5).TextColor(p.InkMuted)
			})
		}

		freqHours := []int{0, 1, 4, 6, 8, 12, 24}
		freqLabels := []string{
			m.SettingsAboutUpdateFreqManual(),
			m.SettingsAboutUpdateFreqHours(1),
			m.SettingsAboutUpdateFreqHours(4),
			m.SettingsAboutUpdateFreqHours(6),
			m.SettingsAboutUpdateFreqHours(8),
			m.SettingsAboutUpdateFreqHours(12),
			m.SettingsAboutUpdateFreqHours(24),
		}
		curHours := a.Prefs.ResolvedUpdateCheckHours()
		freqIdx := 3
		for i, h := range freqHours {
			if h == curHours {
				freqIdx = i
				break
			}
		}
		kit.SettingsRow(c, m.SettingsAboutUpdateFreqTitle(), m.SettingsAboutUpdateFreqDetail(), p, func() {
			sel := form.Select(c, p, form.SelectSpec{
				Key:   "set-update-freq",
				Label: m.SettingsAboutUpdateFreqTitle(),
				Value: freqLabels[freqIdx],
				Width: 148,
			})
			sel.Menu(func(menu *ui.Menu) {
				for i, lbl := range freqLabels {
					hours := freqHours[i]
					if menu.Item(lbl).Checked(i == freqIdx).Chosen() {
						a.Prefs.UpdateCheckHours = state.IntPtr(hours)
						a.SavePreferences()
					}
				}
			})
		})

		kit.SettingsRow(c, m.SettingsAboutReleasesTitle(), m.SettingsAboutReleasesDetail(), p, func() {
			kit.SettingsButton(c, "open-releases", m.SettingsAboutReleasesButton(), p, func() {
				if err := mygo.Shell.OpenExternal("https://github.com/wJiaaa/plume/releases"); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
		})

		kit.SettingsRow(c, m.SettingsAboutRuntimeTitle(), fmt.Sprintf("%s · %s/%s · MyGo v0.10.0", runtime.Version(), runtime.GOOS, runtime.GOARCH), p, nil)
		kit.SettingsRow(c, m.SettingsAboutDataDirTitle(), a.DataDir, p, func() {
			kit.SettingsButton(c, "show-data-dir", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(a.DataDir) })
		})
	})

	a.buildCurrentVersionNotesSection(c, curVersion, p, m)
}
