// overlays.go 挂载项目脚本设置页的全部子浮层：作用域选择 Popover、480px 新建/编辑弹窗、重置全局默认与删除脚本二次确认弹窗。
package scripts

import (
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载项目脚本设置页的全部响应式下拉浮层与模态确认弹窗。
func BuildOverlays(p theme.Palette, st *statediag.ScriptsSettingsState, host Host) {
	if st == nil {
		return
	}
	sig := bindSignals(st)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	overlay.PopoverHost(p, sig.scopeMenuSig.Get, overlay.PopoverHostOptions{}, func() {
		buildScopePopover(p, st, host, lbl, ic)
	})
	ui.Show(sig.editorOpenSig, func() {
		ui.DynamicOn(sig.editorRev.Get, func(uint64) {
			buildScriptEditorDialog(p, st, sig, host, lbl, ic)
		})
	})
	ui.Show(sig.resetOpenSig, func() {
		buildResetConfirmDialog(p, st, host, lbl, ic)
	})
	ui.Show(sig.deleteOpenSig, func() {
		ui.DynamicOn(sig.deleteRev.Get, func(uint64) {
			buildDeleteConfirmDialog(p, st, host, lbl, ic)
		})
	})
}

func buildScopePopover(p theme.Palette, st *statediag.ScriptsSettingsState, host Host, lbl Labels, ic Icons) {
	overlay.Popover(p, overlay.PopoverSpec{
		Key:       "scripts-scope-popover",
		Anchor:    st.ScopeAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     240,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     lbl.ScopeLabel,
		OnClose: func() {
			setScopeMenuOpen(st, false)
		},
		Body: func(ui.Element) {
			overlay.MenuItem(p, overlay.MenuItemSpec{
				Key:              "scripts-scope-global",
				Title:            lbl.GlobalDefaults,
				Label:            lbl.ScopeLabel + " · " + lbl.GlobalDefaults,
				Icon:             ic.Global,
				IconSize:         14,
				Selected:         st.Scope == statediag.ScopeGlobal,
				ReserveCheckSlot: true,
				OnClick: func() {
					st.SelectGlobal()
					Notify(st)
				},
			})
			if len(host.Projects) > 0 {
				overlay.MenuSeparator(p)
				overlay.MenuSection(p, "scripts-scope-projects-head", lbl.ProjectsGroup, theme.Space4)
				for _, raw := range host.Projects {
					pr := raw
					overlay.MenuItem(p, overlay.MenuItemSpec{
						Key:              "scripts-scope-proj-" + pr.ID,
						Title:            pr.Name,
						Label:            lbl.ScopeLabel + " · " + pr.Name,
						Icon:             ic.Project,
						IconSize:         14,
						Selected:         st.Scope == statediag.ScopeProject && st.SelectedProjectID == pr.ID,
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

func buildResetConfirmDialog(p theme.Palette, st *statediag.ScriptsSettingsState, host Host, lbl Labels, ic Icons) {
	proj := selectedProject(st, host.Projects)
	if proj == nil {
		return
	}
	overlay.ConfirmDialog(p, overlay.ConfirmDialogSpec{
		BackdropKey:  "scripts-reset-backdrop",
		DialogKey:    "scripts-reset-confirm",
		Icon:         ic.Reset,
		IconColor:    p.Warning,
		Title:        lbl.ResetConfirmTitle(proj.Name),
		Detail:       lbl.ResetConfirmDetail,
		CancelKey:    "scripts-reset-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "scripts-reset-ok",
		ConfirmLabel: lbl.ResetConfirmAction,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			setConfirmReset(st, false)
		},
		OnConfirm: func() {
			_ = ResetProjectScope(st, host) // 错误写入 st.ActionError 横幅。
		},
	})
}

func buildDeleteConfirmDialog(p theme.Palette, st *statediag.ScriptsSettingsState, host Host, lbl Labels, ic Icons) {
	target := st.DeleteTarget
	if target == nil {
		return
	}
	overlay.ConfirmDialog(p, overlay.ConfirmDialogSpec{
		BackdropKey:  "scripts-del-backdrop",
		DialogKey:    "scripts-del-confirm",
		Icon:         ic.Delete,
		IconColor:    p.Danger,
		Title:        lbl.DeleteConfirmTitle(target.Name),
		Detail:       lbl.DeleteConfirmDetail,
		CancelKey:    "scripts-del-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "scripts-del-ok",
		ConfirmLabel: lbl.DeleteConfirmAction,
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
