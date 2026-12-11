// settings_storage.go 负责存储空间统计与按时间/范围批量清理逻辑及页面渲染。
package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (a *view) refreshStorageInfo() {
	if (a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil) || a.Settings.StorageLoading {
		return
	}
	a.Settings.StorageLoading = true
	a.Signals.Notify(kit.DomainSettings)
	store, update := a.RT.Data.Store, a.RT.Dispatch
	go func() {
		stats, err := store.StorageInfo(context.Background())
		update(func() {
			a.Settings.StorageLoading = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStorageLoadFailed(err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainSettings)
				return
			}
			a.Settings.StorageStats = stats
			a.Settings.StorageLoaded = true
			a.Signals.Notify(kit.DomainSettings)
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
		if v := a.Views[id]; v != nil {
			if a.host.DisposeSessionView != nil {
				a.host.DisposeSessionView(v)
			}
			delete(a.Views, id)
		}
		delete(a.Drafts, id)
		delete(a.Composer.SessionUIStore, id)
		if a.host.SetSessionActivity != nil {
			a.host.SetSessionActivity(id, state.ActivityNone)
		}
		if a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == id {
			a.CloseSessionMenu()
		}
		if a.Overlays.Confirms.Revert != nil && a.Overlays.Confirms.Revert.SessionID == id {
			a.Overlays.Confirms.Revert = nil
		}
		if a.host.OnSessionArchivedOrDeleted != nil {
			a.host.OnSessionArchivedOrDeleted(id, true, false)
		}
		if a.host.PruneHistorySession != nil {
			a.host.PruneHistorySession(id)
		}
		if a.CurrentID == id {
			currentRemoved = true
		}
	}
	if a.host.RemoveCollapsedThread != nil {
		a.host.RemoveCollapsedThread(ids...)
	}
	kept := a.Sessions[:0]
	for _, item := range a.Sessions {
		if !idSet[item.ID] {
			kept = append(kept, item)
		}
	}
	a.Sessions = kept
	if currentRemoved {
		a.CurrentID = ""
		a.Composer.WelcomeShown++
		if a.host.RestoreDraft != nil {
			a.host.RestoreDraft("")
		}
		if a.host.RestoreSessionPanelState != nil {
			a.host.RestoreSessionPanelState("")
		}
		if a.host.OnWorkspaceChanged != nil {
			a.host.OnWorkspaceChanged()
		}
		if a.host.SyncSessionModelAndEffortOnSwitch != nil {
			a.host.SyncSessionModelAndEffortOnSwitch()
		}
	}
	a.SyncKeepAwake()
	if a.Host.RefreshTray != nil {
		a.Host.RefreshTray()
	}
	a.Signals.Notify(kit.DomainSidebar, kit.DomainChat, kit.DomainSettings, kit.DomainOverlays)
}

func (a *view) purgeSessionsOlderThan(days int) {
	if (a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil) || a.Settings.StoragePurgeBusy {
		return
	}
	a.Settings.StoragePurgeBusy = true
	a.Signals.Notify(kit.DomainSettings)
	cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
	store, update := a.RT.Data.Store, a.RT.Dispatch
	go func() {
		ids, err := store.PurgeBeforeIDs(context.Background(), cutoff)
		update(func() {
			a.Settings.StoragePurgeBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainSettings)
				return
			}
			a.cleanupDeletedSessions(ids)
			if a.host.ForgetSessionScratchAsync != nil {
				a.host.ForgetSessionScratchAsync(ids...)
			}
			if a.host.GarbageCollectMediaAsync != nil {
				a.host.GarbageCollectMediaAsync()
			}
			if a.host.ReloadSessions != nil {
				a.host.ReloadSessions()
			}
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
	if (a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil) || a.Settings.ArchivedClearBusy {
		return
	}
	a.Settings.ArchivedClearBusy = true
	a.Signals.Notify(kit.DomainSettings)
	for _, item := range a.Sessions {
		if item.Archived {
			if v := a.Views[item.ID]; v != nil && v.Cancel != nil {
				v.Cancel()
			}
		}
	}
	store, update := a.RT.Data.Store, a.RT.Dispatch
	go func() {
		ids, err := store.DeleteAllArchived(context.Background())
		update(func() {
			a.Settings.ArchivedClearBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainSettings)
				return
			}
			a.cleanupDeletedSessions(ids)
			if a.host.ForgetSessionScratchAsync != nil {
				a.host.ForgetSessionScratchAsync(ids...)
			}
			if a.host.GarbageCollectMediaAsync != nil {
				a.host.GarbageCollectMediaAsync()
			}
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

type storageStatsKey struct {
	loaded        bool
	path          string
	sizeBytes     int64
	sessionCount  int
	archivedCount int
	messageCount  int
}

func (a *view) buildStoragePage(m locales.Messages) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.DynamicOn(func() storageStatsKey {
		_ = a.Signals.Watch(kit.DomainSettings)
		st := a.Settings.StorageStats
		return storageStatsKey{
			loaded:        a.Settings.StorageLoaded,
			path:          st.Path,
			sizeBytes:     st.SizeBytes,
			sessionCount:  st.SessionCount,
			archivedCount: st.ArchivedCount,
			messageCount:  st.MessageCount,
		}
	}, func(sk storageStatsKey) {
		summary := m.SettingsStorageLoading()
		if sk.loaded {
			summary = m.SettingsStorageSummary(formatBytes(sk.sizeBytes), sk.sessionCount, sk.archivedCount, sk.messageCount)
		}
		kit.SettingsSectionBlock(m.SettingsStorageRecordsGroup(), func() {
			kit.SettingsRow(m.SettingsStorageDatabaseTitle(), sk.path, func() {
				ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					kit.SettingsButton("storage-refresh", m.SettingsStorageRefresh(), a.refreshStorageInfo)
					if sk.path != "" {
						kit.SettingsButton("storage-reveal", m.SettingsRevealInFinder(), func() { mygo.Shell.ShowItemInFolder(sk.path) })
					}
				})
			})
			kit.SettingsRow(m.SettingsStorageUsageTitle(), summary, func() {
				kit.SettingsButton("storage-export-all", m.SettingsStorageExportAll(), func() {
					if a.host.ExportAllSQLite != nil {
						a.host.ExportAllSQLite()
					}
				})
			})
		})
	})

	lastStart := a.Settings.StorageDateStart
	lastEnd := a.Settings.StorageDateEnd
	lastOpen := a.Settings.StorageDatePickerOpen
	startSig := ui.NewSignal(lastStart)
	endSig := ui.NewSignal(lastEnd)
	openSig := ui.NewSignal(lastOpen)
	ui.Watch(startSig.Get, func(v, _ string) {
		a.Settings.StorageDateStart = v
		lastStart = v
	})
	ui.Watch(endSig.Get, func(v, _ string) {
		a.Settings.StorageDateEnd = v
		lastEnd = v
	})
	ui.Watch(openSig.Get, func(v, _ bool) {
		a.Settings.StorageDatePickerOpen = v
		lastOpen = v
	})
	firstSync := true
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		if firstSync {
			firstSync = false
			return
		}
		if a.Settings.StorageDateStart != lastStart {
			lastStart = a.Settings.StorageDateStart
			startSig.Set(lastStart)
		}
		if a.Settings.StorageDateEnd != lastEnd {
			lastEnd = a.Settings.StorageDateEnd
			endSig.Set(lastEnd)
		}
		if a.Settings.StorageDatePickerOpen != lastOpen {
			lastOpen = a.Settings.StorageDatePickerOpen
			openSig.Set(lastOpen)
		}
	})

	kit.SettingsSectionBlock(m.SettingsStoragePurgeGroup(), func() {
		kit.SettingsRow(m.SettingsStoragePurgeTitle(), m.SettingsStoragePurgeDetail(), func() {
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				kit.SettingsDangerButton("purge-90d", m.SettingsStoragePurgeButton(90), func() { a.requestPurgeSessionsOlderThan(90) })
				kit.SettingsDangerButton("purge-30d", m.SettingsStoragePurgeButton(30), func() { a.requestPurgeSessionsOlderThan(30) })
				kit.SettingsDangerButton("purge-7d", m.SettingsStoragePurgeButton(7), func() { a.requestPurgeSessionsOlderThan(7) })
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, theme.Space16), s.Gap(theme.Space12)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(theme.Space16), s.GapY(theme.Space10), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3)).Children(func() {
					ui.Text(m.SettingsStorageCustomRangeTitle()).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					ui.Text(m.SettingsStorageCustomRangeDetail()).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint)).Selectable()
				})
				ui.Box().Style(s.NoShrink(true), s.MaxWidth(s.Percent(100))).Children(func() {
					kit.SettingsDangerButton("purge-range", m.SettingsStorageCustomRangeButton(), a.requestPurgeSessionsInDateRange)
				})
			})
			form.DateRangePicker(form.DateRangeSpec{
				Key:        "storage-date-range",
				Start:      startSig,
				End:        endSig,
				StartLabel: m.SettingsStorageDateStart(),
				EndLabel:   m.SettingsStorageDateEnd(),
				ErrorText: func() string {
					_ = a.Signals.Watch(kit.DomainSettings)
					return a.Settings.StorageDateErr
				},
				Open: openSig,
				OnChange: func() {
					a.Settings.StorageDateErr = ""
					a.Signals.Notify(kit.DomainSettings)
				},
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
	if (a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil) || a.Settings.StorageRangeBusy {
		return
	}
	startMs, endMs, ok := form.ParseDateRange(a.Settings.StorageDateStart, a.Settings.StorageDateEnd)
	if !ok {
		a.Settings.StorageDateErr = locales.SettingsStorageDateInvalid()
		a.Signals.Notify(kit.DomainSettings)
		return
	}
	a.Settings.StorageDateErr = ""
	a.Settings.StorageRangeBusy = true
	a.Signals.Notify(kit.DomainSettings)
	store, update := a.RT.Data.Store, a.RT.Dispatch
	go func() {
		ids, err := store.PurgeBetweenIDs(context.Background(), startMs, endMs)
		update(func() {
			a.Settings.StorageRangeBusy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainSettings)
				return
			}
			a.cleanupDeletedSessions(ids)
			if a.host.ForgetSessionScratchAsync != nil {
				a.host.ForgetSessionScratchAsync(ids...)
			}
			if a.host.GarbageCollectMediaAsync != nil {
				a.host.GarbageCollectMediaAsync()
			}
			if a.host.ReloadSessions != nil {
				a.host.ReloadSessions()
			}
			a.refreshStorageInfo()
			if len(ids) == 0 {
				a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeRangeNone()})
				return
			}
			a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeRangeDone(len(ids)), Type: "success"})
		})
	}()
}
