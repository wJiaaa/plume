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
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) refreshStorageInfo() {
	if (a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil) || a.app.Settings.StorageLoading {
		return
	}
	a.app.Settings.StorageLoading = true
	a.app.Settings.BumpStorageRev()
	store, update := a.app.RT.Data.Store, a.app.RT.Dispatch
	go func() {
		stats, err := store.StorageInfo(context.Background())
		update(func() {
			a.app.Settings.StorageLoading = false
			if err != nil {
				a.app.PushToast(ui.Toast{Title: locales.SettingsStorageLoadFailed(err.Error()), Type: "error"})
				a.app.Settings.BumpStorageRev()
				return
			}
			a.app.Settings.StorageStats = stats
			a.app.Settings.StorageLoaded = true
			a.app.Settings.BumpStorageRev()
		})
	}()
}

func (a *view) canPurgeSessions() bool {
	return a.host.CleanupDeletedSessions != nil && a.app.RT != nil && a.app.RT.Data != nil && a.app.RT.Data.Store != nil
}

func (a *view) cancelRunningViews(ids []string) {
	for _, id := range ids {
		if v := a.app.Views[id]; v != nil && v.Cancel != nil {
			v.Cancel()
		}
	}
}

// executePurgeSessions 按「后台只读预览 → 主线程先停跑命中会话 → DBWriter FIFO 按冻结顶层 ID 级联删库 → 主线程收尾」顺序执行清理。
func (a *view) executePurgeSessions(
	busyPtr *bool,
	useCutoff bool,
	cutoffMs, startMs, endMs int64,
	noneToast func() string,
	doneToast func(int) string,
) {
	if !a.canPurgeSessions() || *busyPtr {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	*busyPtr = true
	a.app.Settings.BumpStorageRev()
	store := a.app.RT.Data.Store
	go func() {
		var (
			rootIDs  []string
			childIDs []string
			err      error
		)
		if useCutoff {
			prev, perr := store.PreviewPurgeBefore(context.Background(), cutoffMs)
			rootIDs, childIDs, err = prev.RootIDs, prev.ChildIDs, perr
		} else {
			prev, perr := store.PreviewPurgeBetween(context.Background(), startMs, endMs)
			rootIDs, childIDs, err = prev.RootIDs, prev.ChildIDs, perr
		}
		update(func() {
			if err != nil {
				*busyPtr = false
				a.app.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				a.app.Settings.BumpStorageRev()
				return
			}
			if len(rootIDs) == 0 {
				*busyPtr = false
				a.app.Settings.BumpStorageRev()
				a.app.PushToast(ui.Toast{Title: noneToast()})
				return
			}
			// 因为写库会直接移除会话记录，所以必须先在主线程停掉命中的顶层与子会话，避免边跑边删库竞态。
			a.cancelRunningViews(rootIDs)
			a.cancelRunningViews(childIDs)
			frozenRoots := append([]string(nil), rootIDs...)
			accepted := state.SubmitSessionWrite(a.app.RT, func() ([]string, error) {
				return store.DeleteSessionsByIDs(context.Background(), frozenRoots)
			}, func(ids []string, derr error) {
				*busyPtr = false
				if derr != nil {
					a.app.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(derr.Error()), Type: "error"})
					a.app.Settings.BumpStorageRev()
					return
				}
				a.host.CleanupDeletedSessions(ids)
				if a.host.ForgetSessionScratchAsync != nil {
					a.host.ForgetSessionScratchAsync(ids...)
				}
				if a.host.GarbageCollectMediaAsync != nil {
					a.host.GarbageCollectMediaAsync()
				}
				// 删库提交完成后发起权威重读，使删除前已发出的在途重读快照失效。
				if a.host.ReloadSessions != nil {
					a.host.ReloadSessions()
				}
				a.app.Settings.BumpStorageRev()
				a.refreshStorageInfo()
				if len(ids) == 0 {
					a.app.PushToast(ui.Toast{Title: noneToast()})
					return
				}
				a.app.PushToast(ui.Toast{Title: doneToast(len(ids)), Type: "success"})
			})
			if !accepted {
				*busyPtr = false
				a.app.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(context.Canceled.Error()), Type: "error"})
				a.app.Settings.BumpStorageRev()
			}
		})
	}()
}

func (a *view) purgeSessionsOlderThan(days int, cutoffMs int64) {
	if cutoffMs <= 0 {
		cutoffMs = time.Now().AddDate(0, 0, -days).UnixMilli()
	}
	a.executePurgeSessions(
		&a.app.Settings.StoragePurgeBusy,
		true, cutoffMs, 0, 0,
		func() string { return locales.SettingsStoragePurgeNone(days) },
		locales.SettingsStoragePurgeDone,
	)
}

func (a *view) deleteAllArchivedSessions() {
	if !a.canPurgeSessions() || a.app.Settings.ArchivedClearBusy {
		return
	}
	a.app.Settings.ArchivedClearBusy = true
	a.app.Settings.BumpArchivedRev()
	archivedSet := make(map[string]bool)
	for _, item := range a.app.Sessions {
		if item.Archived {
			archivedSet[item.ID] = true
		}
	}
	for _, item := range a.app.Sessions {
		if archivedSet[item.ID] || archivedSet[item.ParentSessionID] || (item.IsChild() && archivedSet[item.ParentID()]) {
			if v := a.app.Views[item.ID]; v != nil && v.Cancel != nil {
				v.Cancel()
			}
		}
	}
	store := a.app.RT.Data.Store
	finish := func(ids []string, err error) {
		a.app.Settings.ArchivedClearBusy = false
		if err != nil {
			a.app.PushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(err.Error()), Type: "error"})
			a.app.Settings.BumpArchivedRev()
			return
		}
		a.host.CleanupDeletedSessions(ids)
		if a.host.ForgetSessionScratchAsync != nil {
			a.host.ForgetSessionScratchAsync(ids...)
		}
		if a.host.GarbageCollectMediaAsync != nil {
			a.host.GarbageCollectMediaAsync()
		}
		a.app.Settings.ArchivedSelectMode = false
		clear(a.app.Settings.ArchivedSelected)
		// 删库提交完成后发起权威重读，覆盖删除前已发出的在途旧快照（含已不在内存的记录）。
		if a.host.ReloadSessions != nil {
			a.host.ReloadSessions()
		}
		a.app.Settings.BumpArchivedRev()
		a.refreshStorageInfo()
		if len(ids) > 0 {
			a.app.PushToast(ui.Toast{Title: locales.SettingsArchivedClearDone(len(ids)), Type: "success"})
		}
	}
	accepted := state.SubmitSessionWrite(a.app.RT, func() ([]string, error) {
		return store.DeleteAllArchived(context.Background())
	}, finish)
	if !accepted {
		a.app.Settings.ArchivedClearBusy = false
		a.app.PushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(context.Canceled.Error()), Type: "error"})
		a.app.Settings.BumpArchivedRev()
	}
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

func (a *view) buildStoragePage() {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	kit.SettingsPageHeader(table.PageHeaderSpec{
		Key:      "storage-header",
		Icon:     icons.HardDrive,
		Title:    locales.SettingsNavStorage,
		Subtitle: locales.SettingsStorageSubtitle,
	})

	ui.DynamicOn(func() storageStatsKey {
		_ = a.app.Settings.WatchStorageRev()
		st := a.app.Settings.StorageStats
		return storageStatsKey{
			loaded:        a.app.Settings.StorageLoaded,
			path:          st.Path,
			sizeBytes:     st.SizeBytes,
			sessionCount:  st.SessionCount,
			archivedCount: st.ArchivedCount,
			messageCount:  st.MessageCount,
		}
	}, func(sk storageStatsKey) {
		summaryFn := func() string {
			if sk.loaded {
				return locales.SettingsStorageSummary(formatBytes(sk.sizeBytes), sk.sessionCount, sk.archivedCount, sk.messageCount)
			}
			return locales.SettingsStorageLoading()
		}
		var pathFn func() string
		if sk.path != "" {
			pathFn = func() string { return sk.path }
		}
		table.SectionBlock(locales.SettingsStorageRecordsGroup, nil, func() {
			table.SettingRow(icons.Database, locales.SettingsStorageDatabaseTitle, pathFn, func() {
				ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					action.Button(action.ButtonSpec{
						Key:     "storage-refresh",
						Label:   locales.SettingsStorageRefresh,
						Tone:    action.ToneOutline,
						Size:    action.SizeMD,
						OnClick: a.refreshStorageInfo,
					})
					if sk.path != "" {
						action.Button(action.ButtonSpec{
							Key:     "storage-reveal",
							Label:   locales.SettingsRevealInFinder,
							Tone:    action.ToneOutline,
							Size:    action.SizeMD,
							OnClick: func() { mygo.Shell.ShowItemInFolder(sk.path) },
						})
					}
				})
			})
			table.SettingRow(icons.HardDrive, locales.SettingsStorageUsageTitle, summaryFn, func() {
				action.Button(action.ButtonSpec{
					Key:   "storage-export-all",
					Label: locales.SettingsStorageExportAll,
					Tone:  action.ToneOutline,
					Size:  action.SizeMD,
					OnClick: func() {
						if a.host.ExportAllSQLite != nil {
							a.host.ExportAllSQLite()
						}
					},
				})
			})
		})
	})

	lastStart := a.app.Settings.StorageDateStart
	lastEnd := a.app.Settings.StorageDateEnd
	lastOpen := a.app.Settings.StorageDatePickerOpen
	startSig := ui.NewSignal(lastStart)
	endSig := ui.NewSignal(lastEnd)
	openSig := ui.NewSignal(lastOpen)
	ui.Watch(startSig.Get, func(v, _ string) {
		a.app.Settings.StorageDateStart = v
		lastStart = v
	})
	ui.Watch(endSig.Get, func(v, _ string) {
		a.app.Settings.StorageDateEnd = v
		lastEnd = v
	})
	firstOpenWrite := true
	ui.Watch(openSig.Get, func(v, _ bool) {
		lastOpen = v
		if firstOpenWrite {
			firstOpenWrite = false
			a.app.Settings.StorageDatePickerOpen = v
			return
		}
		a.app.Settings.SetStorageDatePickerOpen(v)
	})
	firstSync := true
	ui.Watch(a.app.Settings.WatchStorageRev, func(_, _ uint64) {
		if firstSync {
			firstSync = false
			return
		}
		if a.app.Settings.StorageDateStart != lastStart {
			lastStart = a.app.Settings.StorageDateStart
			startSig.Set(lastStart)
		}
		if a.app.Settings.StorageDateEnd != lastEnd {
			lastEnd = a.app.Settings.StorageDateEnd
			endSig.Set(lastEnd)
		}
	})
	firstOpenSync := true
	ui.Watch(a.app.Settings.WatchStorageDatePickerOpen, func(nextOpen, _ bool) {
		if firstOpenSync {
			firstOpenSync = false
			return
		}
		if nextOpen != lastOpen {
			lastOpen = nextOpen
			openSig.Set(nextOpen)
		}
	})

	table.SectionBlock(locales.SettingsStoragePurgeGroup, nil, func() {
		table.SettingRow(icons.Trash2, locales.SettingsStoragePurgeTitle, locales.SettingsStoragePurgeDetail, func() {
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				action.Button(action.ButtonSpec{
					Key:     "purge-90d",
					Label:   func() string { return locales.SettingsStoragePurgeButton(90) },
					Tone:    action.ToneDangerOutline,
					Size:    action.SizeMD,
					OnClick: func() { a.requestPurgeSessionsOlderThan(90) },
				})
				action.Button(action.ButtonSpec{
					Key:     "purge-30d",
					Label:   func() string { return locales.SettingsStoragePurgeButton(30) },
					Tone:    action.ToneDangerOutline,
					Size:    action.SizeMD,
					OnClick: func() { a.requestPurgeSessionsOlderThan(30) },
				})
				action.Button(action.ButtonSpec{
					Key:     "purge-7d",
					Label:   func() string { return locales.SettingsStoragePurgeButton(7) },
					Tone:    action.ToneDangerOutline,
					Size:    action.SizeMD,
					OnClick: func() { a.requestPurgeSessionsOlderThan(7) },
				})
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, theme.Space16), s.Gap(theme.Space12)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(theme.Space16), s.GapY(theme.Space10), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3)).Children(func() {
					ui.Text(locales.SettingsStorageCustomRangeTitle).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
					ui.Text(locales.SettingsStorageCustomRangeDetail).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint)).Selectable()
				})
				ui.Box().Style(s.NoShrink(true), s.MaxWidth(s.Percent(100))).Children(func() {
					action.Button(action.ButtonSpec{
						Key:     "purge-range",
						Label:   locales.SettingsStorageCustomRangeButton,
						Tone:    action.ToneDangerOutline,
						Size:    action.SizeMD,
						OnClick: a.requestPurgeSessionsInDateRange,
					})
				})
			})
			form.DateRangePicker(form.DateRangeSpec{
				Key:        "storage-date-range",
				Start:      startSig,
				End:        endSig,
				StartLabel: locales.SettingsStorageDateStart(),
				EndLabel:   locales.SettingsStorageDateEnd(),
				ErrorText: func() string {
					_ = a.app.Settings.WatchStorageRev()
					return a.app.Settings.StorageDateErr
				},
				Open: openSig,
				OnChange: func() {
					a.app.Settings.StorageDateErr = ""
					a.app.Settings.BumpStorageRev()
				},
				Presets: []form.DateRangePreset{
					{Key: "7d", Label: locales.SettingsStorageDatePreset(7), Days: 7},
					{Key: "30d", Label: locales.SettingsStorageDatePreset(30), Days: 30},
					{Key: "90d", Label: locales.SettingsStorageDatePreset(90), Days: 90},
				},
			})
		})
	})
}

func (a *view) purgeSessionsInDateRange(startMs, endMs int64) {
	if startMs <= 0 || endMs <= 0 {
		parsedStart, parsedEnd, ok := form.ParseDateRange(a.app.Settings.StorageDateStart, a.app.Settings.StorageDateEnd)
		if !ok {
			a.app.Settings.StorageDateErr = locales.SettingsStorageDateInvalid()
			a.app.Settings.BumpStorageRev()
			return
		}
		startMs, endMs = parsedStart, parsedEnd
	}
	a.app.Settings.StorageDateErr = ""
	a.executePurgeSessions(
		&a.app.Settings.StorageRangeBusy,
		false, 0, startMs, endMs,
		locales.SettingsStoragePurgeRangeNone,
		locales.SettingsStoragePurgeRangeDone,
	)
}
