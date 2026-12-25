// overlays.go 挂载项目脚本设置页的全部模态弹窗：480px 新建/编辑弹窗、重置全局默认与删除脚本二次确认弹窗。
package scripts

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载项目脚本设置页的全部响应式模态编辑与确认弹窗。
func BuildOverlays(st *statediag.ScriptsSettingsState, host Host) {
	if st == nil {
		return
	}
	sig := bindSignals(st)
	ic := host.Icons.Resolve()

	ui.Show(sig.editorOpenSig, func() {
		ui.DynamicOn(sig.editorRev.Get, func(uint64) {
			buildScriptEditorDialog(st, sig, host, ic)
		})
	})
	ui.Show(sig.resetOpenSig, func() {
		buildResetConfirmDialog(st, host, ic)
	})
	ui.Show(sig.deleteOpenSig, func() {
		ui.DynamicOn(sig.deleteRev.Get, func(uint64) {
			buildDeleteConfirmDialog(st, host, ic)
		})
	})
}

func buildResetConfirmDialog(st *statediag.ScriptsSettingsState, host Host, ic Icons) {
	proj := selectedProject(st, host.Projects)
	if proj == nil {
		return
	}
	projName := proj.Name
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "scripts-reset-backdrop",
		DialogKey:    "scripts-reset-confirm",
		Icon:         ic.Reset,
		IconColor:    func(cur theme.Palette) s.Color { return cur.Warning },
		Title:        func() string { return locales.ScriptsResetConfirmTitle(projName) },
		Detail:       locales.ScriptsResetConfirmDetail,
		CancelKey:    "scripts-reset-cancel",
		CancelLabel:  locales.ScriptsCancel,
		ConfirmKey:   "scripts-reset-ok",
		ConfirmLabel: locales.ScriptsResetConfirmAction,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			setConfirmReset(st, false)
		},
		OnConfirm: func() {
			_ = ResetProjectScope(st, host) // 错误写入 st.ActionError 横幅。
		},
	})
}

func buildDeleteConfirmDialog(st *statediag.ScriptsSettingsState, host Host, ic Icons) {
	target := st.DeleteTarget
	if target == nil {
		return
	}
	targetName := target.Name
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "scripts-del-backdrop",
		DialogKey:    "scripts-del-confirm",
		Icon:         ic.Delete,
		Title:        func() string { return locales.ScriptsDeleteConfirmTitle(targetName) },
		Detail:       locales.ScriptsDeleteConfirmDetail,
		CancelKey:    "scripts-del-cancel",
		CancelLabel:  locales.ScriptsCancel,
		ConfirmKey:   "scripts-del-ok",
		ConfirmLabel: locales.ScriptsDeleteConfirmAction,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.DeleteTarget = nil
			setDeleteTarget(st, false)
		},
		OnConfirm: func() {
			id := target.ID
			st.DeleteTarget = nil
			setDeleteTarget(st, false)
			if err := DeleteScopeScript(st, host, id); err == nil && st.Editor.Open && st.Editor.EditingID == id {
				closeEditor(st)
			}
		},
	})
}
