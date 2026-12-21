// overlays.go 挂载「设置 › 钩子」的全部模态弹窗：新建/编辑钩子模态弹窗以及删除钩子二次确认弹窗。
package hooks

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载钩子设置页的全部响应式模态弹窗。
func BuildOverlays(st *State, host Host) {
	if st == nil {
		return
	}
	st.ensureSignals()
	ic := host.Icons.Resolve()

	ui.Show(st.editorOpenSig, func() {
		ui.DynamicOn(st.editorRev.Get, func(uint64) {
			buildHookEditorDialog(st, host, ic)
		})
	})
	ui.Show(st.deleteOpenSig, func() {
		ui.DynamicOn(st.deleteRev.Get, func(uint64) {
			buildDeleteConfirmDialog(st, host, ic)
		})
	})
}

func buildDeleteConfirmDialog(st *State, host Host, ic Icons) {
	target := st.DeleteTarget
	if target == nil {
		return
	}
	r := theme.Reader()
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "hooks-del-backdrop",
		DialogKey:    "hooks-del-confirm",
		Icon:         ic.Delete,
		IconColor:    r.Peek().Danger,
		Title:        locales.HooksDeleteConfirmTitle(target.Name),
		Detail:       locales.HooksDeleteConfirmDetail(),
		CancelKey:    "hooks-del-cancel",
		CancelLabel:  locales.HooksCancel,
		ConfirmKey:   "hooks-del-ok",
		ConfirmLabel: locales.HooksDeleteConfirmAction(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.setDeleteTarget(nil)
		},
		OnConfirm: func() {
			_ = DeleteConfirmedHook(st, host) // 错误写入 st.ActionError 横幅。
		},
	})
}
