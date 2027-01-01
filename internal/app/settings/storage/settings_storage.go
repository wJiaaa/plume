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
	st := a.uiState()
	rt := a.app.RT
	if rt == nil || !rt.HasDispatch() {
		if st.StorageLoading {
			st.StorageLoading = false
			st.BumpStorageRev()
		}
		return
	}
	if rt.Data == nil || rt.Data.Store == nil || st.StorageLoading {
		return
	}
	st.StorageLoading = true
	st.BumpStorageRev()
	store := rt.Data.Store
	parentCtx := rt.LifeContext()
	if !rt.TrySpawn(func() {
		stats, err := store.StorageInfo(parentCtx)
		if parentCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			st.StorageLoading = false
			if err != nil {
				a.app.PushToast(ui.Toast{Title: locales.SettingsStorageLoadFailed(err.Error()), Type: "error"})
				st.BumpStorageRev()
				return
			}
			st.StorageStats = stats
			st.StorageLoaded = true
			st.BumpStorageRev()
		})
	}) {
		st.StorageLoading = false
		st.BumpStorageRev()
	}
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
	rt := a.app.RT
	if rt == nil || !rt.HasDispatch() {
		return
	}
	st := a.uiState()
	*busyPtr = true
	st.BumpStorageRev()
	store := rt.Data.Store
	parentCtx := rt.LifeContext()
	if !rt.TrySpawn(func() {
		var (
			rootIDs  []string
			childIDs []string
			err      error
		)
		if useCutoff {
			prev, perr := store.PreviewPurgeBefore(parentCtx, cutoffMs)
			rootIDs, childIDs, err = prev.RootIDs, prev.ChildIDs, perr
		} else {
			prev, perr := store.PreviewPurgeBetween(parentCtx, startMs, endMs)
			rootIDs, childIDs, err = prev.RootIDs, prev.ChildIDs, perr
		}
		if parentCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			if err != nil {
				*busyPtr = false
				a.app.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				st.BumpStorageRev()
				return
			}
			if len(rootIDs) == 0 {
				*busyPtr = false
				st.BumpStorageRev()
				a.app.PushToast(ui.Toast{Title: noneToast()})
				return
			}
			// 因为写库会直接移除会话记录，所以必须先在主线程停掉命中的顶层与子会话，避免边跑边删库竞态。
			a.cancelRunningViews(rootIDs)
			a.cancelRunningViews(childIDs)
			frozenRoots := append([]string(nil), rootIDs...)
			accepted := state.SubmitSessionWrite(rt, func() ([]string, error) {
				return store.DeleteSessionsByIDs(context.Background(), frozenRoots)
			}, func(ids []string, derr error) {
				*busyPtr = false
				if derr != nil {
					a.app.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(derr.Error()), Type: "error"})
					st.BumpStorageRev()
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
				st.BumpStorageRev()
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
				st.BumpStorageRev()
			}
		})
	}) {
		*busyPtr = false
		st.BumpStorageRev()
	}
}

func (a *view) purgeSessionsOlderThan(days int, cutoffMs int64) {
	if cutoffMs <= 0 {
		cutoffMs = time.Now().AddDate(0, 0, -days).UnixMilli()
	}
	a.executePurgeSessions(
		&a.uiState().StoragePurgeBusy,
		true, cutoffMs, 0, 0,
		func() string { return locales.SettingsStoragePurgeNone(days) },
		locales.SettingsStoragePurgeDone,
	)
}

func (a *view) deleteAllArchivedSessions() {
	st := a.uiState()
	if !a.canPurgeSessions() || st.ArchivedClearBusy {
		return
	}
	st.ArchivedClearBusy = true
	st.BumpArchivedRev()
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
		st.ArchivedClearBusy = false
		if err != nil {
			a.app.PushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(err.Error()), Type: "error"})
			st.BumpArchivedRev()
			return
		}
		a.host.CleanupDeletedSessions(ids)
		if a.host.ForgetSessionScratchAsync != nil {
			a.host.ForgetSessionScratchAsync(ids...)
		}
		if a.host.GarbageCollectMediaAsync != nil {
			a.host.GarbageCollectMediaAsync()
		}
		st.ArchivedSelectMode = false
		clear(st.ArchivedSelected)
		// 删库提交完成后发起权威重读，覆盖删除前已发出的在途旧快照（含已不在内存的记录）。
		if a.host.ReloadSessions != nil {
			a.host.ReloadSessions()
		}
		st.BumpArchivedRev()
		a.refreshStorageInfo()
		if len(ids) > 0 {
			a.app.PushToast(ui.Toast{Title: locales.SettingsArchivedClearDone(len(ids)), Type: "success"})
		}
	}
	accepted := state.SubmitSessionWrite(a.app.RT, func() ([]string, error) {
		return store.DeleteAllArchived(context.Background())
	}, finish)
	if !accepted {
		st.ArchivedClearBusy = false
		a.app.PushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(context.Canceled.Error()), Type: "error"})
		st.BumpArchivedRev()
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
	uiSt := a.uiState()
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	table.PageHeader(table.PageHeaderSpec{
		Key:      "storage-header",
		Icon:     icons.HardDrive,
		Title:    locales.SettingsNavStorage,
		Subtitle: locales.SettingsStorageSubtitle,
	})

	ui.DynamicOn(func() storageStatsKey {
		_ = uiSt.WatchStorageRev()
		st := uiSt.StorageStats
		return storageStatsKey{
			loaded:        uiSt.StorageLoaded,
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

	lastStart := uiSt.StorageDateStart
	lastEnd := uiSt.StorageDateEnd
	lastOpen := uiSt.IsStorageDatePickerOpen()
	startSig := ui.NewSignal(lastStart)
	endSig := ui.NewSignal(lastEnd)
	openSig := ui.NewSignal(lastOpen)
	ui.Watch(startSig.Get, func(v, _ string) {
		uiSt.StorageDateStart = v
		lastStart = v
	})
	ui.Watch(endSig.Get, func(v, _ string) {
		uiSt.StorageDateEnd = v
		lastEnd = v
	})
	firstOpenWrite := true
	ui.Watch(openSig.Get, func(v, _ bool) {
		lastOpen = v
		if firstOpenWrite {
			firstOpenWrite = false
			return
		}
		uiSt.SetStorageDatePickerOpen(v)
	})
	firstSync := true
	ui.Watch(uiSt.WatchStorageRev, func(_, _ uint64) {
		if firstSync {
			firstSync = false
			return
		}
		if uiSt.StorageDateStart != lastStart {
			lastStart = uiSt.StorageDateStart
			startSig.Set(lastStart)
		}
		if uiSt.StorageDateEnd != lastEnd {
			lastEnd = uiSt.StorageDateEnd
			endSig.Set(lastEnd)
		}
	})
	firstOpenSync := true
	ui.Watch(uiSt.WatchStorageDatePickerOpen, func(nextOpen, _ bool) {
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
				Key:            "storage-date-range",
				Start:          startSig,
				End:            endSig,
				StartLabel:     locales.SettingsStorageDateStart,
				EndLabel:       locales.SettingsStorageDateEnd,
				CalendarLabels: kit.DateRangeCalendarLabels,
				ErrorText: func() string {
					_ = uiSt.WatchStorageRev()
					return uiSt.StorageDateErr
				},
				Open: openSig,
				OnChange: func() {
					uiSt.StorageDateErr = ""
					uiSt.BumpStorageRev()
				},
				Presets: []form.DateRangePreset{
					{Key: "7d", Label: func() string { return locales.SettingsStorageDatePreset(7) }, Days: 7},
					{Key: "30d", Label: func() string { return locales.SettingsStorageDatePreset(30) }, Days: 30},
					{Key: "90d", Label: func() string { return locales.SettingsStorageDatePreset(90) }, Days: 90},
				},
			})
		})
	})
}

func (a *view) purgeSessionsInDateRange(startMs, endMs int64) {
	st := a.uiState()
	if startMs <= 0 || endMs <= 0 {
		parsedStart, parsedEnd, ok := form.ParseDateRange(st.StorageDateStart, st.StorageDateEnd)
		if !ok {
			st.StorageDateErr = locales.SettingsStorageDateInvalid()
			st.BumpStorageRev()
			return
		}
		startMs, endMs = parsedStart, parsedEnd
	}
	st.StorageDateErr = ""
	a.executePurgeSessions(
		&st.StorageRangeBusy,
		false, 0, startMs, endMs,
		locales.SettingsStoragePurgeRangeNone,
		locales.SettingsStoragePurgeRangeDone,
	)
}
