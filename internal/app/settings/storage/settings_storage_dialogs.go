// settings_storage_dialogs.go 提供存储页历史清理（按天数/按日期区间）与已归档批量删除的危险确认弹窗。
package storage

import (
	"context"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (a *view) requestPurgeSessionsOlderThan(days int) {
	if (a.RT == nil || a.RT.Store == nil) || a.Settings.StoragePurgeBusy || days <= 0 {
		return
	}
	a.Overlays.StoragePurgeConfirm = &state.StoragePurgeConfirmState{Days: days}
}

func (a *view) requestPurgeSessionsInDateRange() {
	if (a.RT == nil || a.RT.Store == nil) || a.Settings.StorageRangeBusy {
		return
	}
	if _, _, ok := form.ParseDateRange(a.Settings.StorageDateStart, a.Settings.StorageDateEnd); !ok {
		a.Settings.StorageDateErr = locales.SettingsStorageDateInvalid()
		return
	}
	a.Settings.StorageDateErr = ""
	a.Overlays.StoragePurgeConfirm = &state.StoragePurgeConfirmState{
		Start: a.Settings.StorageDateStart,
		End:   a.Settings.StorageDateEnd,
	}
}

func (a *view) confirmBatchDeleteArchivedSessions(ids []string) {
	if len(ids) == 0 {
		return
	}
	if a.RT == nil || a.RT.Store == nil {
		a.cleanupDeletedSessions(ids)
		clear(a.Settings.ArchivedSelected)
		a.Settings.ArchivedSelectMode = false
		return
	}
	store, update := a.RT.Store, a.RT.DispatchFn()
	copied := append([]string(nil), ids...)
	a.cleanupDeletedSessions(copied)
	clear(a.Settings.ArchivedSelected)
	a.Settings.ArchivedSelectMode = false
	go func() {
		var firstErr error
		var deleted []string
		for _, id := range copied {
			if err := store.Delete(context.Background(), id); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				deleted = append(deleted, id)
			}
		}
		if update != nil {
			update(func() {
				if len(deleted) > 0 {
					a.host.ForgetSessionScratchAsync(deleted...)
				}
				if firstErr != nil {
					a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(firstErr.Error()), Type: "error"})
					a.host.ReloadSessions()
				}
				a.host.GarbageCollectMediaAsync()
				a.refreshStorageInfo()
			})
		}
	}()
}

func (a *view) buildStorageAndArchiveConfirmDialogs(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	if pc := a.Overlays.StoragePurgeConfirm; pc != nil {
		detail := m.SettingsStoragePurgeRangeConfirmDetail(pc.Start, pc.End)
		if pc.Days > 0 {
			detail = m.SettingsStoragePurgeDaysConfirmDetail(pc.Days)
		}
		kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
			BackdropKey:  "storage-purge-backdrop",
			DialogKey:    "storage-purge-confirm",
			Width:        400,
			EstHeight:    176,
			Title:        m.SettingsStoragePurgeConfirmTitle(),
			Detail:       detail,
			CancelKey:    "storage-purge-cancel",
			ConfirmKey:   "storage-purge-ok",
			ConfirmLabel: m.SettingsStoragePurgeConfirmAction(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel:     func() { a.Overlays.StoragePurgeConfirm = nil },
			OnConfirm: func() {
				req := a.Overlays.StoragePurgeConfirm
				a.Overlays.StoragePurgeConfirm = nil
				if req == nil {
					return
				}
				if req.Days > 0 {
					a.purgeSessionsOlderThan(req.Days)
				} else {
					a.purgeSessionsInDateRange()
				}
			},
		})
	}
	if len(a.Overlays.ArchivedBatchDeleteIDs) > 0 {
		ids := a.Overlays.ArchivedBatchDeleteIDs
		kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
			BackdropKey:  "arch-bdel-backdrop",
			DialogKey:    "arch-bdel-confirm",
			Width:        400,
			EstHeight:    176,
			Title:        m.SettingsArchivedBatchDeleteConfirmTitle(),
			Detail:       m.SettingsArchivedBatchDeleteConfirmDetail(len(ids)),
			CancelKey:    "arch-bdel-cancel",
			ConfirmKey:   "arch-bdel-ok",
			ConfirmLabel: m.CommonDelete(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel:     func() { a.Overlays.ArchivedBatchDeleteIDs = nil },
			OnConfirm: func() {
				pending := a.Overlays.ArchivedBatchDeleteIDs
				a.Overlays.ArchivedBatchDeleteIDs = nil
				a.confirmBatchDeleteArchivedSessions(pending)
			},
		})
	}
}
