// settings_storage.go 负责存储空间统计与按时间/范围批量清理逻辑及页面渲染。
package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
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
		ui.Column(c).FillWidth().Padding(14, theme.Space16).Gap(theme.Space12).Children(func() {
			ui.Row(c).FillWidth().Wrap().GapX(theme.Space16).GapY(theme.Space10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(3).Children(func() {
					ui.Text(c, m.SettingsStorageCustomRangeTitle()).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					ui.Text(c, m.SettingsStorageCustomRangeDetail()).FontSize(theme.FontCaption).TextColor(p.InkFaint).Selectable()
				})
				ui.Box(c).Shrink(0).MaxWidthPercent(100).Children(func() {
					kit.SettingsDangerButton(c, "purge-range", m.SettingsStorageCustomRangeButton(), p, a.requestPurgeSessionsInDateRange)
				})
			})
			form.DateRangePicker(c, p, form.DateRangeSpec{
				Key:        "storage-date-range",
				Start:      &a.Settings.StorageDateStart,
				End:        &a.Settings.StorageDateEnd,
				StartLabel: m.SettingsStorageDateStart(),
				EndLabel:   m.SettingsStorageDateEnd(),
				ErrorText:  a.Settings.StorageDateErr,
				Open:       &a.Settings.StorageDatePickerOpen,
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
