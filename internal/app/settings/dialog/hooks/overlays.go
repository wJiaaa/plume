// overlays.go 挂载「设置 › 钩子」的全部子浮层：项目工作区选择 Popover、新建/编辑钩子模态弹窗以及删除钩子二次确认弹窗。
package hooks

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载钩子设置页的全部响应式下拉浮层与模态弹窗。
func BuildOverlays(st *State, host Host) {
	if st == nil {
		return
	}
	st.ensureSignals()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	overlay.PopoverHost(st.projectMenuSig.Get, overlay.PopoverHostOptions{}, func() {
		buildProjectPopover(st, host, lbl, ic)
	})
	ui.Show(st.editorOpenSig, func() {
		ui.DynamicOn(st.editorRev.Get, func(uint64) {
			buildHookEditorDialog(st, host, lbl, ic)
		})
	})
	ui.Show(st.deleteOpenSig, func() {
		ui.DynamicOn(st.deleteRev.Get, func(uint64) {
			buildDeleteConfirmDialog(st, host, lbl, ic)
		})
	})
}

func buildProjectPopover(st *State, host Host, lbl Labels, ic Icons) {
	overlay.Popover(overlay.PopoverSpec{
		Key:       "hooks-project-popover",
		Anchor:    st.ProjectAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     240,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     func() string { return lbl.ProjectsGroup },
		OnClose: func() {
			st.setProjectMenuOpen(false)
		},
		Body: func(ui.Element) {
			for _, raw := range host.Projects {
				pr := raw
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:              "hooks-project-opt-" + pr.ID,
					Title:            pr.Name,
					Label:            lbl.ProjectsGroup + " · " + pr.Name,
					Icon:             ic.Project,
					IconSize:         14,
					Selected:         func() bool { return st.SelectedProjectID == pr.ID },
					ReserveCheckSlot: true,
					OnClick: func() {
						st.SelectProject(pr.ID)
						Reload(st, host)
					},
				})
			}
		},
	})
}

func buildDeleteConfirmDialog(st *State, host Host, lbl Labels, ic Icons) {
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
		Title:        lbl.DeleteConfirmTitle(target.Name),
		Detail:       lbl.DeleteConfirmDetail,
		CancelKey:    "hooks-del-cancel",
		CancelLabel:  func() string { return lbl.Cancel },
		ConfirmKey:   "hooks-del-ok",
		ConfirmLabel: lbl.DeleteConfirmAction,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.setDeleteTarget(nil)
		},
		OnConfirm: func() {
			_ = DeleteConfirmedHook(st, host) // 错误写入 st.ActionError 横幅。
		},
	})
}
