// settings_storage.go 负责存储空间统计清理与关于页（含 Plume 品牌 Logo 与应用更新状态）。
package main

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/assets"
	"plume/internal/locales"
	"plume/internal/ui/form"
)

func (a *app) refreshStorageInfo() {
	if a.store == nil || a.storageLoading {
		return
	}
	a.storageLoading = true
	store, update := a.store, a.update
	go func() {
		stats, err := store.StorageInfo(context.Background())
		update(func() {
			a.storageLoading = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.SettingsStorageLoadFailed(err.Error()), Type: "error"})
				return
			}
			a.storageStats = stats
			a.storageLoaded = true
		})
	}()
}

// cleanupDeletedSessions 统一清理已被批量删除的会话状态（停任务、关独立窗与面板、清缓存并同步当前会话）。
func (a *app) cleanupDeletedSessions(ids []string) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]bool, len(ids))
	currentRemoved := false
	for _, id := range ids {
		idSet[id] = true
		if view := a.views[id]; view != nil {
			if view.cancel != nil {
				view.cancel()
			}
			delete(a.views, id)
		}
		delete(a.drafts, id)
		delete(a.sessionUIStore, id)
		a.setSessionActivity(id, activityNone)
		if a.sessionList.menu != nil && a.sessionList.menu.sessionID == id {
			a.closeSessionMenu()
		}
		if a.revertConfirm != nil && a.revertConfirm.sessionID == id {
			a.revertConfirm = nil
		}
		a.onSessionArchivedOrDeleted(id, true, false)
		a.pruneHistorySession(id)
		if a.currentID == id {
			currentRemoved = true
		}
	}
	a.removeCollapsedThread(ids...)
	kept := a.sessions[:0]
	for _, s := range a.sessions {
		if !idSet[s.ID] {
			kept = append(kept, s)
		}
	}
	a.sessions = kept
	if currentRemoved {
		a.currentID = ""
		a.welcomeShown++
		a.restoreDraft("")
		a.restoreSessionPanelState("")
		a.onWorkspaceChanged()
		a.syncSessionModelAndEffortOnSwitch()
	}
	a.syncKeepAwake()
	if a.refreshTray != nil {
		a.refreshTray()
	}
}

func (a *app) purgeSessionsOlderThan(days int) {
	if a.store == nil || a.storagePurgeBusy {
		return
	}
	a.storagePurgeBusy = true
	cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
	store, update := a.store, a.update
	go func() {
		ids, err := store.PurgeBeforeIDs(context.Background(), cutoff)
		update(func() {
			a.storagePurgeBusy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.forgetSessionScratchAsync(ids...)
			a.garbageCollectMediaAsync()
			a.reloadSessions()
			a.refreshStorageInfo()
			if len(ids) == 0 {
				a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeNone(days)})
				return
			}
			a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeDone(len(ids)), Type: "success"})
		})
	}()
}

func (a *app) deleteAllArchivedSessions() {
	if a.store == nil || a.archivedClearBusy {
		return
	}
	a.archivedClearBusy = true
	for _, s := range a.sessions {
		if s.Archived {
			if view := a.views[s.ID]; view != nil && view.cancel != nil {
				view.cancel()
			}
		}
	}
	store, update := a.store, a.update
	go func() {
		ids, err := store.DeleteAllArchived(context.Background())
		update(func() {
			a.archivedClearBusy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.forgetSessionScratchAsync(ids...)
			a.garbageCollectMediaAsync()
			a.archivedSelectMode = false
			clear(a.archivedSelected)
			a.refreshStorageInfo()
			if len(ids) > 0 {
				a.pushToast(ui.Toast{Title: locales.SettingsArchivedClearDone(len(ids)), Type: "success"})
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

func (a *app) buildStoragePage(c *ui.Context, p palette, m locales.Messages) {
	stats := a.storageStats
	summary := m.SettingsStorageLoading()
	if a.storageLoaded {
		summary = m.SettingsStorageSummary(formatBytes(stats.SizeBytes), stats.SessionCount, stats.ArchivedCount, stats.MessageCount)
	}
	a.settingsSectionBlock(c, m.SettingsStorageRecordsGroup(), p, func() {
		a.settingsRow(c, m.SettingsStorageDatabaseTitle(), stats.Path, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsButton(c, "storage-refresh", m.SettingsStorageRefresh(), p, a.refreshStorageInfo)
				if stats.Path != "" {
					a.settingsButton(c, "storage-reveal", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(stats.Path) })
				}
			})
		})
		a.settingsRow(c, m.SettingsStorageUsageTitle(), summary, p, func() {
			a.settingsButton(c, "storage-export-all", m.SettingsStorageExportAll(), p, a.exportAllSQLite)
		})
	})

	a.settingsSectionBlock(c, m.SettingsStoragePurgeGroup(), p, func() {
		a.settingsRow(c, m.SettingsStoragePurgeTitle(), m.SettingsStoragePurgeDetail(), p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsDangerButton(c, "purge-90d", m.SettingsStoragePurgeButton(90), p, func() { a.requestPurgeSessionsOlderThan(90) })
				a.settingsDangerButton(c, "purge-30d", m.SettingsStoragePurgeButton(30), p, func() { a.requestPurgeSessionsOlderThan(30) })
				a.settingsDangerButton(c, "purge-7d", m.SettingsStoragePurgeButton(7), p, func() { a.requestPurgeSessionsOlderThan(7) })
			})
		})
		a.settingsRow(c, m.SettingsStorageCustomRangeTitle(), m.SettingsStorageCustomRangeDetail(), p, func() {
			a.settingsDangerButton(c, "purge-range", m.SettingsStorageCustomRangeButton(), p, a.requestPurgeSessionsInDateRange)
		})
		ui.Box(c).FillWidth().Padding(0, 16, 14, 16).Children(func() {
			form.DateRangePicker(c, p.core, form.DateRangeSpec{
				Key:        "storage-date-range",
				Start:      &a.storageDateStart,
				End:        &a.storageDateEnd,
				StartLabel: m.SettingsStorageDateStart(),
				EndLabel:   m.SettingsStorageDateEnd(),
				ErrorText:  a.storageDateErr,
				OnChange:   func() { a.storageDateErr = "" },
				Presets: []form.DateRangePreset{
					{Key: "7d", Label: m.SettingsStorageDatePreset(7), Days: 7},
					{Key: "30d", Label: m.SettingsStorageDatePreset(30), Days: 30},
					{Key: "90d", Label: m.SettingsStorageDatePreset(90), Days: 90},
				},
			})
		})
	})
}

func (a *app) purgeSessionsInDateRange() {
	if a.store == nil || a.storageRangeBusy {
		return
	}
	startMs, endMs, ok := form.ParseDateRange(a.storageDateStart, a.storageDateEnd)
	if !ok {
		a.storageDateErr = locales.SettingsStorageDateInvalid()
		return
	}
	a.storageDateErr = ""
	a.storageRangeBusy = true
	store, update := a.store, a.update
	go func() {
		ids, err := store.PurgeBetweenIDs(context.Background(), startMs, endMs)
		update(func() {
			a.storageRangeBusy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				return
			}
			a.cleanupDeletedSessions(ids)
			a.forgetSessionScratchAsync(ids...)
			a.garbageCollectMediaAsync()
			a.reloadSessions()
			a.refreshStorageInfo()
			if len(ids) == 0 {
				a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeRangeNone()})
				return
			}
			a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeRangeDone(len(ids)), Type: "success"})
		})
	}()
}

var (
	aboutBrandLogoOnce sync.Once
	aboutBrandLogo     *ui.Bitmap
)

func aboutBrandLogoBitmap() *ui.Bitmap {
	aboutBrandLogoOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG()); err == nil {
			aboutBrandLogo = bmp
		}
	})
	return aboutBrandLogo
}

func (a *app) buildAboutPage(c *ui.Context, p palette, m locales.Messages) {
	statusDesc := m.SettingsAboutVersionBase(a.appVersionString())
	switch a.upd.status {
	case updateChecking:
		statusDesc += " · " + m.SettingsAboutStatusChecking()
	case updateUpToDate:
		statusDesc += " · " + m.SettingsAboutStatusUpToDate()
	case updateAvailable:
		statusDesc += " · " + m.SettingsAboutStatusAvailable(a.upd.version)
	case updateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		statusDesc += " · " + m.SettingsAboutStatusDownloading(a.upd.version, pct)
	case updateReady:
		statusDesc += " · " + m.SettingsAboutStatusReady(a.upd.version)
	case updateUnsupported:
		statusDesc += " · " + m.SettingsAboutStatusUnsupported()
	case updateError:
		statusDesc += " · " + m.SettingsAboutStatusError()
	}

	a.settingsSectionBlock(c, "Plume", p, func() {
		ui.Row(c.Key("about-brand-row")).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			if logo := aboutBrandLogoBitmap(); logo != nil {
				ui.Image(c.Key("about-brand-logo"), logo).Size(36, 36).Radius(p.rBtn).Fit(ui.Contain).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "Plume").FontSize(14.5).FontWeight(600).TextColor(p.ink)
				ui.Text(c, m.SettingsAboutBrandTagline()).FontSize(12).TextColor(p.inkFaint)
			})
		})
		a.settingsRow(c, m.SettingsAboutVersionTitle(), statusDesc, p, func() {
			switch a.upd.status {
			case updateChecking:
				a.settingsButton(c, "update-checking", m.SettingsAboutButtonChecking(), p, func() {})
			case updateAvailable:
				a.settingsButton(c, "update-install", m.SettingsAboutButtonInstall(), p, a.installPendingUpdate)
			case updateDownloading:
				a.settingsButton(c, "update-cancel", m.SettingsAboutButtonCancel(), p, func() {
					if a.upd.cancel != nil {
						a.upd.cancel()
					}
				})
			case updateReady:
				a.settingsButton(c, "update-relaunch", m.SettingsAboutButtonRelaunch(), p, a.relaunchForUpdate)
			default:
				a.settingsButton(c, "update-check", m.SettingsAboutButtonCheck(), p, func() { a.checkForUpdates(true) })
			}
		})

		if a.upd.status == updateDownloading {
			ratio := a.updateProgressRatio()
			ui.Box(c.Key("update-progress-track")).FillWidth().Height(4).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, p.lineSoft, 2)
				if ratio > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, p.accent, 2)
				}
			})
		}
		if a.upd.status == updateError && a.upd.errText != "" {
			ui.Text(c, a.upd.errText).FontSize(12).TextColor(p.danger)
		}
		if a.upd.notes != "" && (a.upd.status == updateAvailable || a.upd.status == updateDownloading || a.upd.status == updateReady) {
			ui.Column(c.Key("update-notes")).FillWidth().Padding(10, 12).Gap(4).Radius(p.rBtn).
				Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Text(c, m.SettingsAboutNotesTitle(a.upd.version)).FontSize(12.5).FontWeight(600).TextColor(p.ink)
				ui.Text(c, a.upd.notes).FontSize(12).LineHeight(1.5).TextColor(p.inkMuted)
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
		curHours := a.prefs.updateCheckHours()
		freqIdx := 3
		for i, h := range freqHours {
			if h == curHours {
				freqIdx = i
				break
			}
		}
		a.settingsRow(c, m.SettingsAboutUpdateFreqTitle(), m.SettingsAboutUpdateFreqDetail(), p, func() {
			if plumeSegmented(c, "set-update-freq", &freqIdx, freqLabels, false, a.reduceMotion(c), p) {
				a.prefs.UpdateCheckHours = intPtr(freqHours[freqIdx])
				a.savePreferences()
			}
		})

		a.settingsRow(c, m.SettingsAboutReleasesTitle(), m.SettingsAboutReleasesDetail(), p, func() {
			a.settingsButton(c, "open-releases", m.SettingsAboutReleasesButton(), p, func() {
				if err := mygo.Shell.OpenExternal("https://github.com/wJiaaa/plume/releases"); err != nil {
					a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
		})

		a.settingsRow(c, m.SettingsAboutRuntimeTitle(), fmt.Sprintf("%s · %s/%s · MyGo v0.10.0", runtime.Version(), runtime.GOOS, runtime.GOARCH), p, func() {})
		a.settingsRow(c, m.SettingsAboutDataDirTitle(), a.dataDir, p, func() {
			a.settingsButton(c, "show-data-dir", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(a.dataDir) })
		})
	})
}
