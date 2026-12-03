// settings_storage_dialogs.go 提供存储页历史清理（按天数/按日期区间）与已归档批量删除的危险确认弹窗。
package main

import (
	"context"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
)

type storagePurgeConfirmState struct {
	days  int
	start string
	end   string
}

func (a *app) requestPurgeSessionsOlderThan(days int) {
	if a.store == nil || a.storagePurgeBusy || days <= 0 {
		return
	}
	a.storagePurgeConfirm = &storagePurgeConfirmState{days: days}
}

func (a *app) requestPurgeSessionsInDateRange() {
	if a.store == nil || a.storageRangeBusy {
		return
	}
	if _, _, ok := form.ParseDateRange(a.storageDateStart, a.storageDateEnd); !ok {
		a.storageDateErr = locales.SettingsStorageDateInvalid()
		return
	}
	a.storageDateErr = ""
	a.storagePurgeConfirm = &storagePurgeConfirmState{
		start: a.storageDateStart,
		end:   a.storageDateEnd,
	}
}

func (a *app) confirmBatchDeleteArchivedSessions(ids []string) {
	if len(ids) == 0 {
		return
	}
	if a.store == nil {
		a.cleanupDeletedSessions(ids)
		clear(a.archivedSelected)
		a.archivedSelectMode = false
		return
	}
	store, update := a.store, a.update
	copied := append([]string(nil), ids...)
	a.cleanupDeletedSessions(copied)
	clear(a.archivedSelected)
	a.archivedSelectMode = false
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
					a.forgetSessionScratchAsync(deleted...)
				}
				if firstErr != nil {
					a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(firstErr.Error()), Type: "error"})
					a.reloadSessions()
				}
				a.garbageCollectMediaAsync()
				a.refreshStorageInfo()
			})
		}
	}()
}

func (a *app) buildStorageAndArchiveConfirmDialogs(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	if pc := a.storagePurgeConfirm; pc != nil {
		detail := m.SettingsStoragePurgeRangeConfirmDetail(pc.start, pc.end)
		if pc.days > 0 {
			detail = m.SettingsStoragePurgeDaysConfirmDetail(pc.days)
		}
		a.buildConfirmDialog(c, p, confirmDialogSpec{
			backdropKey:  "storage-purge-backdrop",
			dialogKey:    "storage-purge-confirm",
			width:        400,
			estHeight:    176,
			title:        m.SettingsStoragePurgeConfirmTitle(),
			detail:       detail,
			cancelKey:    "storage-purge-cancel",
			confirmKey:   "storage-purge-ok",
			confirmLabel: m.SettingsStoragePurgeConfirmAction(),
			confirmTone:  dialogToneDanger,
			onCancel:     func() { a.storagePurgeConfirm = nil },
			onConfirm: func() {
				req := a.storagePurgeConfirm
				a.storagePurgeConfirm = nil
				if req == nil {
					return
				}
				if req.days > 0 {
					a.purgeSessionsOlderThan(req.days)
				} else {
					a.purgeSessionsInDateRange()
				}
			},
		})
	}
	if len(a.archivedBatchDeleteIDs) > 0 {
		ids := a.archivedBatchDeleteIDs
		a.buildConfirmDialog(c, p, confirmDialogSpec{
			backdropKey:  "arch-bdel-backdrop",
			dialogKey:    "arch-bdel-confirm",
			width:        400,
			estHeight:    176,
			title:        m.SettingsArchivedBatchDeleteConfirmTitle(),
			detail:       m.SettingsArchivedBatchDeleteConfirmDetail(len(ids)),
			cancelKey:    "arch-bdel-cancel",
			confirmKey:   "arch-bdel-ok",
			confirmLabel: m.CommonDelete(),
			confirmTone:  dialogToneDanger,
			onCancel:     func() { a.archivedBatchDeleteIDs = nil },
			onConfirm: func() {
				pending := a.archivedBatchDeleteIDs
				a.archivedBatchDeleteIDs = nil
				a.confirmBatchDeleteArchivedSessions(pending)
			},
		})
	}
}
