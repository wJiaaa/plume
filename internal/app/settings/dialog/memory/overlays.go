// overlays.go 挂载「设置 › 个性化 › 记忆」的全部子浮层：
// 项目工作区选择 Popover、记忆文件只读查看弹窗与清空/删除指定记忆文件的二次确认弹窗。
package memory

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildMemoryOverlays 挂载记忆管理页当前打开的下拉浮层、只读查看弹窗与二次确认弹窗。
func BuildMemoryOverlays(c *ui.Context, p theme.Palette, st *State, host Host) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	if st.ProjectMenuOpen {
		buildWorkspacePopover(c, p, st, host, lbl, ic)
	}
	if st.ModelMenuOpen {
		buildSummarizeModelPopover(c, p, st, host, lbl, ic)
	}
	if st.Preview != nil {
		buildReadOnlyPreviewDialog(c, p, st, host, lbl, ic)
	}
	if st.ClearTarget != nil {
		buildClearConfirmDialog(c, p, st, host, lbl, ic)
	}
}

func buildWorkspacePopover(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	wsRoot, _ := activeWorkspace(st, host)
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "memory-ws-popover",
		AnchorHandle: st.ProjectAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        300,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.WorkspaceLabel,
		OnClose: func() {
			st.ProjectMenuOpen = false
		},
		Body: func(ui.Element) {
			for _, raw := range host.Projects {
				pr := raw
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "memory-ws-opt-" + pr.ID,
					Title:    pr.Name,
					Subtitle: compactDisplayPath(pr.RootPath),
					Label:    lbl.WorkspaceLabel + " · " + pr.Name,
					Icon:     ic.Folder,
					IconSize: 14,
					Selected: pr.RootPath == wsRoot,
					OnClick: func() {
						st.SelectWorkspace(pr.RootPath)
					},
				})
			}
		},
	})
}

func buildSummarizeModelPopover(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	curID := strings.TrimSpace(st.Settings.SummarizeModel)
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "memory-model-popover",
		AnchorHandle: st.ModelAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        280,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.SummarizeModelTitle,
		OnClose: func() {
			st.ModelMenuOpen = false
		},
		Body: func(ui.Element) {
			overlay.MenuItem(c, p, overlay.MenuItemSpec{
				Key:      "memory-model-opt-default",
				Title:    lbl.SummarizeModelFollowDefault,
				Label:    lbl.SummarizeModelTitle + " · " + lbl.SummarizeModelFollowDefault,
				Icon:     ic.Brain,
				IconSize: 14,
				Selected: curID == "",
				OnClick: func() {
					_ = SelectSummarizeModel(st, host, "") // 错误写入 st.ActionError 横幅。
				},
			})
			matchedSaved := curID == ""
			for _, raw := range host.Models {
				mc := raw
				id := strings.TrimSpace(mc.ID)
				if id == "" {
					continue
				}
				title := strings.TrimSpace(mc.Name)
				if title == "" {
					title = id
				}
				if id == curID {
					matchedSaved = true
				}
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "memory-model-opt-" + id,
					Title:    title,
					Subtitle: strings.TrimSpace(mc.Provider),
					Label:    lbl.SummarizeModelTitle + " · " + title,
					Icon:     ic.Brain,
					IconSize: 14,
					Selected: id == curID,
					OnClick: func() {
						_ = SelectSummarizeModel(st, host, id) // 错误写入 st.ActionError 横幅。
					},
				})
			}
			if !matchedSaved {
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "memory-model-opt-saved",
					Title:    curID,
					Label:    lbl.SummarizeModelTitle + " · " + curID,
					Icon:     ic.Brain,
					IconSize: 14,
					Selected: true,
					OnClick: func() {
						st.ModelMenuOpen = false
					},
				})
			}
		},
	})
}

func buildReadOnlyPreviewDialog(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	pv := st.Preview
	if pv == nil {
		return
	}
	prompted := lbl.LastPromptedPrefix + formatTimestamp(pv.LastPromptedAt, lbl.NeverPrompted)
	bodyText := strings.TrimSpace(pv.Content)
	if bodyText == "" {
		bodyText = lbl.PreviewEmptyContent
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "memory-preview-backdrop",
		DialogKey:   "memory-preview-dialog",
		Label:       pv.Title,
		Width:       600,
		BlockClose:  st.ClearTarget != nil,
		OnClose: func() {
			st.Preview = nil
		},
		Body: func() {
			ui.Column(c.Key("memory-preview-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				// 标题与只读元信息
				ui.Column(c).FillWidth().Shrink(0).Gap(theme.Space4).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
						ui.Icon(c, ic.Eye).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
						ui.Text(c, pv.Title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
						if pv.Badge != "" {
							display.Badge(c, p, display.BadgeSpec{Text: pv.Badge, Tone: display.BadgeInfo})
						}
						display.Badge(c, p, display.BadgeSpec{Text: lbl.CmdReadOnlyBadge, Tone: display.BadgeNeutral})
					})
					ui.Text(c, prompted).FontSize(theme.FontLabel).FontFeatures("tnum").TextColor(p.InkFaint)
					if pv.Path != "" {
						ui.Text(c, pv.Path).Font("monospace").FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Ellipsis("…")
					}
				})

				// 可滚动只读内容区
				ui.Scroll(c.Key("memory-preview-scroll")).FillWidth().Grow(1).MinHeight(180).MaxHeight(400).Children(func() {
					ui.Box(c).FillWidth().Padding(theme.Space12).Radius(p.RBtn).Background(p.Shell).
						Border(1, p.LineSoft).Children(func() {
						ui.Text(c, bodyText).Font("monospace").FontSize(theme.FontSmall).
							LineHeight(1.5).TextColor(p.Ink)
					})
				})

				// 底部按钮区
				ui.Row(c.Key("memory-preview-footer")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					if pv.Path != "" && host.OnOpenPath != nil {
						action.Button(c, p, action.ButtonSpec{
							Key:   "memory-preview-open-file",
							Label: lbl.PreviewOpenFile,
							Icon:  ic.ExternalLink,
							Tone:  action.ToneOutline,
							Size:  action.SizeMD,
							OnClick: func() {
								host.OnOpenPath(pv.Path)
							},
						})
					}
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "memory-preview-close", lbl.Close, overlay.DialogTonePrimary, false, func() {
						st.Preview = nil
					})
				})
			})
		},
	})
}

func buildClearConfirmDialog(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	target := st.ClearTarget
	if target == nil {
		return
	}
	confirmLabel := target.ConfirmText
	if confirmLabel == "" {
		confirmLabel = lbl.ConfirmDelete
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "memory-clear-backdrop",
		DialogKey:    "memory-clear-confirm",
		Icon:         ic.Trash,
		IconColor:    p.Danger,
		Title:        target.Title,
		Detail:       target.Detail,
		CancelKey:    "memory-clear-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "memory-clear-ok",
		ConfirmLabel: confirmLabel,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.ClearTarget = nil
		},
		OnConfirm: func() {
			_ = ExecuteClear(st, host) // 错误写入 st.ActionError 横幅。
		},
	})
}
