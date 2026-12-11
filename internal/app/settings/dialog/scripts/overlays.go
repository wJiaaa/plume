// overlays.go 挂载项目脚本设置页的全部子浮层：作用域选择 Popover、480px 新建/编辑弹窗、重置全局默认与删除脚本二次确认弹窗。
package scripts

import (
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载项目脚本设置页的全部响应式下拉浮层与模态确认弹窗。
func BuildOverlays(st *statediag.ScriptsSettingsState, host Host) {
	if st == nil {
		return
	}
	sig := bindSignals(st)
	ic := host.Icons.Resolve()

	overlay.PopoverHost(sig.scopeMenuSig.Get, overlay.PopoverHostOptions{}, func() {
		buildScopePopover(st, host, ic)
	})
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

func buildScopePopover(st *statediag.ScriptsSettingsState, host Host, ic Icons) {
	overlay.Popover(overlay.PopoverSpec{
		Key:       "scripts-scope-popover",
		Anchor:    st.ScopeAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     240,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     locales.ScriptsScopeLabel,
		OnClose: func() {
			setScopeMenuOpen(st, false)
		},
		Body: func(ui.Element) {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:              "scripts-scope-global",
				Title:            locales.ScriptsGlobalDefaults(),
				Label:            locales.ScriptsScopeLabel() + " · " + locales.ScriptsGlobalDefaults(),
				Icon:             ic.Global,
				IconSize:         14,
				Selected:         func() bool { return st.Scope == statediag.ScopeGlobal },
				ReserveCheckSlot: true,
				OnClick: func() {
					st.SelectGlobal()
					Notify(st)
				},
			})
			if len(host.Projects) > 0 {
				overlay.MenuSeparator()
				overlay.MenuSection("scripts-scope-projects-head", locales.ScriptsProjectsGroup(), theme.Space4)
				for _, raw := range host.Projects {
					pr := raw
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              "scripts-scope-proj-" + pr.ID,
						Title:            pr.Name,
						Label:            locales.ScriptsScopeLabel() + " · " + pr.Name,
						Icon:             ic.Project,
						IconSize:         14,
						Selected:         func() bool { return st.Scope == statediag.ScopeProject && st.SelectedProjectID == pr.ID },
						ReserveCheckSlot: true,
						OnClick: func() {
							st.SelectProject(pr.ID)
							Notify(st)
						},
					})
				}
			}
		},
	})
}

func buildResetConfirmDialog(st *statediag.ScriptsSettingsState, host Host, ic Icons) {
	proj := selectedProject(st, host.Projects)
	if proj == nil {
		return
	}
	r := theme.Reader()
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "scripts-reset-backdrop",
		DialogKey:    "scripts-reset-confirm",
		Icon:         ic.Reset,
		IconColor:    r.Peek().Warning,
		Title:        locales.ScriptsResetConfirmTitle(proj.Name),
		Detail:       locales.ScriptsResetConfirmDetail(),
		CancelKey:    "scripts-reset-cancel",
		CancelLabel:  locales.ScriptsCancel,
		ConfirmKey:   "scripts-reset-ok",
		ConfirmLabel: locales.ScriptsResetConfirmAction(),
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
	r := theme.Reader()
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "scripts-del-backdrop",
		DialogKey:    "scripts-del-confirm",
		Icon:         ic.Delete,
		IconColor:    r.Peek().Danger,
		Title:        locales.ScriptsDeleteConfirmTitle(target.Name),
		Detail:       locales.ScriptsDeleteConfirmDetail(),
		CancelKey:    "scripts-del-cancel",
		CancelLabel:  locales.ScriptsCancel,
		ConfirmKey:   "scripts-del-ok",
		ConfirmLabel: locales.ScriptsDeleteConfirmAction(),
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
