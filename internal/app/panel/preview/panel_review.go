// panel_review.go 实现基于通用 DiffStream 分子组件的隐藏文件审核面板（供轮末文件交付卡「审核」与单文件深入查看打开）。
package preview

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// openReviewPanel 打开或复用隐藏的「审核变更」面板标签；不加入开始页或「+」菜单。
func (a *view) openReviewPanel(sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
	a.closePanelAddMenu()
	if a.host.OpenReviewTab == nil {
		return
	}
	a.host.OpenReviewTab(func(ref statewf.PanelTabRef, _ bool) error {
		openFiles := map[string]bool{}
		applyDefaultReviewOpenFiles(openFiles, sum.Files, singleFile)
		a.app.AgentRuntime.Workflow.EnsureInit()
		undoing := false
		if turnKey != "" && a.app.AgentRuntime.Workflow.Delivery != nil {
			if de, ok := a.app.AgentRuntime.Workflow.Delivery.Entries[turnKey]; ok && de != nil {
				undoing = de.Undoing
			}
		}
		owner := ref.Owner.Normalized()
		if owner.SessionID == "" && sessionID != "" {
			owner.SessionID = sessionID
		}
		st := &ReviewTabState{
			Owner: owner, Visible: true,
			SessionID: sessionID, CWD: cwd, Title: title, SingleFile: singleFile, TurnKey: turnKey,
			Summary: sum, OpenFiles: openFiles, DiffDocs: map[string]*statewf.DiffDocument{}, Undoing: undoing,
		}
		a.host.setReviewState(ref.ID, st)
		st.bumpRev()
		a.host.bumpReview()
		return nil
	})
}

type reviewStructKey struct {
	st                      *ReviewTabState
	fileCount, warningCount int
	singleFile              string
}
type reviewToolbarKey struct {
	anyExpanded, canSplit, split, wrap, undoing, reduced bool
}

// buildReviewPane 渲染隐藏审核面板的固定 Diff 工具栏与可折叠吸顶文件 Diff 流（外壳常驻，单文件独立 ui.Show 展开不重建其他 DiffView）。
func (a *view) buildReviewPane(ref statewf.PanelTabRef) {
	if !ref.Valid() {
		return
	}
	tabID := ref.ID
	host := ui.Column().Key(fmt.Sprintf("review-host-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	hostSize := host.Size()
	canSplitMemo := ui.NewMemo(func() bool {
		w := hostSize.Get().Width
		if w <= 0 && a.host.PanelBoundsWidth != nil {
			w = a.host.PanelBoundsWidth()
		}
		// 因为首帧尚未测宽时若默认放行分栏，窄面板会先按分栏挂载再立刻回切，未测出有效宽度一律先走统一视图。
		return w >= diffstream.SplitMinWidth
	})
	ctxMenu := ui.NewSignal[*reviewCtxMenuState](nil)

	// 审核面板使用独立 reviewRev/st.rev 信号，与普通文件预览 PreviewRev 解耦，避免无关预览波动触发审核重算。
	structKeyMemo := ui.NewMemo(func() reviewStructKey {
		_ = a.host.watchReview()
		st := a.host.reviewState(tabID)
		if st == nil {
			return reviewStructKey{}
		}
		_ = st.watchRev()
		if len(st.Summary.Files) == 0 {
			return reviewStructKey{}
		}
		return reviewStructKey{st: st, fileCount: len(st.Summary.Files), singleFile: st.SingleFile, warningCount: len(st.Summary.Warnings)}
	})

	host.Children(func() {
		ui.DynamicOn(structKeyMemo.Get, func(sk reviewStructKey) {
			st := sk.st
			if st == nil || sk.fileCount == 0 {
				feedback.EmptyState(feedback.EmptySpec{
					Key:       fmt.Sprintf("review-empty-%d", tabID),
					Icon:      icons.Check,
					IconSize:  28,
					Title:     locales.DeliveryReviewEmpty,
					PadBottom: 20,
				})
				return
			}
			if st.OpenFiles == nil {
				st.OpenFiles = map[string]bool{}
			}
			if st.DiffDocs == nil {
				st.DiffDocs = map[string]*statewf.DiffDocument{}
			}
			a.renderReviewContent(tabID, st, canSplitMemo, ctxMenu)
		})
	})

	overlay.PopoverHost(func() bool { return ctxMenu.Get() != nil }, func() {
		if st := a.host.reviewState(tabID); st != nil {
			a.buildReviewContextMenu(tabID, st, ctxMenu)
		}
	})
}

func (a *view) renderReviewContent(tabID int, st *ReviewTabState, canSplitMemo *ui.Memo[bool], ctxMenu *ui.Signal[*reviewCtxMenuState]) {
	pal := theme.Reader()
	files := filterReviewFiles(st)
	totalAdded, totalRemoved := 0, 0
	var undoableIDs []string
	for _, f := range files {
		totalAdded += f.Added
		totalRemoved += f.Removed
		if f.CanUndo {
			undoableIDs = append(undoableIDs, f.ChangeIDs...)
		}
	}

	toolbarKeyMemo := ui.NewMemo(func() reviewToolbarKey {
		_ = st.watchRev()
		anyExpanded := false
		for _, f := range files {
			if st.OpenFiles[f.Path] {
				anyExpanded = true
				break
			}
		}
		return reviewToolbarKey{
			anyExpanded: anyExpanded, canSplit: canSplitMemo.Get(), split: a.app.Prefs.DiffSplit(),
			wrap: a.app.Prefs.DiffWrapEnabled(), undoing: st.Undoing, reduced: a.app.ReduceMotion() || pal.Get().Reduced,
		}
	})

	ui.DynamicOn(toolbarKeyMemo.Get, func(tk reviewToolbarKey) {
		wrapTip := locales.GitDiffWrap
		if tk.wrap {
			wrapTip = locales.GitDiffUnwrap
		}
		diffstream.Toolbar(diffstream.ToolbarSpec{
			Key:            fmt.Sprintf("review-bar-%d", tabID),
			FileCountText:  func() string { return locales.GitDiffFileCount(len(files)) },
			TotalAdded:     totalAdded,
			TotalRemoved:   totalRemoved,
			AnyExpanded:    tk.anyExpanded,
			CanSplit:       tk.canSplit,
			Split:          func() bool { return tk.split },
			Wrap:           tk.wrap,
			Reduced:        tk.reduced,
			ExpandAllTip:   locales.GitDiffExpandAll,
			CollapseAllTip: locales.GitDiffCollapseAll,
			UnifiedLabel:   locales.GitDiffUnified,
			SplitLabel:     locales.GitDiffSplit,
			WrapTip:        wrapTip,
			OnToggleAll: func() {
				next := !tk.anyExpanded
				for _, f := range files {
					st.OpenFiles[f.Path] = next
				}
				st.bumpRev()
			},
			OnSplitChange: func(split bool) {
				a.app.Prefs.SetDiffSplit(split)
				a.app.SavePreferences()
				st.bumpRev()
			},
			OnWrapToggle: func() {
				a.app.Prefs.SetDiffWrap(prefs.BoolPtr(!a.app.Prefs.DiffWrapEnabled()))
				a.app.SavePreferences()
				st.bumpRev()
			},
			TailSlot: func() {
				if len(undoableIDs) == 0 || a.host.RequestDeliveryUndo == nil {
					return
				}
				action.Button(action.ButtonSpec{
					Key:      fmt.Sprintf("review-undo-all-%d", tabID),
					Label:    locales.DeliveryUndoButton,
					Icon:     icons.Undo,
					IconSize: 12,
					Tone:     action.ToneGhost,
					Size:     action.SizeSM,
					Disabled: func() bool { return tk.undoing },
					OnClick:  func() { a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, "", undoableIDs) },
				})
			},
		})
	})

	if len(st.Summary.Warnings) > 0 {
		ui.Row().Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(cur.Warning.Alpha(0.08)), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(s.Palette.Warning))
			ui.Text(strings.Join(st.Summary.Warnings, "；")).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.TextMuted),
				s.Grow(1), s.MinWidth(0),
			)
		})
	}

	undoingMemo := ui.NewMemo(func() bool {
		_ = st.watchRev()
		return st.Undoing
	})
	layout.NativeScroll(fmt.Sprintf("review-scroll-%d", tabID), st.ScrollState(), layout.NativeScrollOptions{
		TopInset: 4, BottomInset: func() float32 { return 4 },
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 16, 0)).Children(func() {
			for idx, item := range files {
				f, rowKey := item, fmt.Sprintf("review-file-%d-%d", tabID, idx)
				openMemo := ui.NewMemo(func() bool {
					_ = st.watchRev()
					return st.OpenFiles[f.Path]
				})
				ui.Column().Key(rowKey + "-sec").Style(s.Width(s.Fill)).Children(func() {
					ui.Box().Key(rowKey+"-stick").Style(
						s.Width(s.Fill), s.NoShrink(true), s.When(openMemo.Get, s.Position(s.Sticky), s.Top(0), s.ZIndex(10)),
					).Children(func() {
						ui.DynamicOn(openMemo.Get, func(open bool) {
							curP := pal.Peek()
							badge, badgeCol := reviewStatusBadge(f, curP)
							diffstream.FileItem(diffstream.FileItemSpec{
								Key: rowKey, Path: f.DisplayPath, Icon: icons.FileCode, IconColor: curP.InkMuted,
								Added: f.Added, Removed: f.Removed, StatusBadge: badge, StatusColor: badgeCol,
								Deleted: f.IsDeleted, Open: open, ShowDir: true, CopyTip: locales.GitDiffCopyPath, CopiedTip: locales.GitDiffCopiedPath,
								OnToggle: func() {
									st.OpenFiles[f.Path] = !st.OpenFiles[f.Path]
									st.bumpRev()
								},
								OnCopy: func(rel string) { ui.Current().WriteClipboard(rel) },
								OnRightClick: func(x, y float32) {
									ctxMenu.Set(&reviewCtxMenuState{
										Point: ui.Point{X: x, Y: y}, Path: f.Path, DisplayPath: f.DisplayPath,
										IsDeleted: f.IsDeleted, CanUndo: f.CanUndo, ChangeIDs: append([]string(nil), f.ChangeIDs...),
									})
								},
								ExtraActions: func() {
									if !f.IsDeleted {
										action.IconButton(action.IconSpec{
											Key:        rowKey + "-open",
											Icon:       icons.ExternalLink,
											Label:      locales.MdContextOpenInFiles,
											Tooltip:    locales.MdContextOpenInFiles,
											Size:       22,
											IconSize:   12,
											Radius:     curP.RBtn,
											ShrinkZero: true,
											OnClick:    func() { a.openFilePreview(f.Path) },
										})
									}
									if f.CanUndo && a.host.RequestDeliveryUndo != nil {
										action.IconButton(action.IconSpec{
											Key:        rowKey + "-undo",
											Icon:       icons.Undo,
											Label:      locales.DeliveryUndoButton,
											Tooltip:    locales.DeliveryUndoFileTip,
											Size:       22,
											IconSize:   12,
											Radius:     curP.RBtn,
											Disabled:   undoingMemo.Get,
											ShrinkZero: true,
											OnClick:    func() { a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, f.DisplayPath, f.ChangeIDs) },
										})
									}
								},
							})
						})
					})
					ui.Show(openMemo.Get, func() { a.buildReviewDiffBody(tabID, st, f, rowKey, canSplitMemo) })
				})
			}
		})
	})
}

type reviewCtxMenuState struct {
	Point              ui.Point
	Path, DisplayPath  string
	IsDeleted, CanUndo bool
	ChangeIDs          []string
}

func (a *view) buildReviewContextMenu(tabID int, st *ReviewTabState, ctxMenu *ui.Signal[*reviewCtxMenuState]) {
	menu := ctxMenu.Peek()
	if menu == nil {
		return
	}
	closeMenu := func() { ctxMenu.Set(nil) }
	overlay.Popover(overlay.PopoverSpec{
		Key:       fmt.Sprintf("review-ctx-%d", tabID),
		FromPoint: true,
		Point:     menu.Point,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     overlay.PopoverWidthCompact,
		MaxHeight: overlay.PopoverMaxHeight,
		Role:      ui.RoleMenu,
		Label:     func() string { return menu.DisplayPath },
		OnClose:   closeMenu,
		Body: func(_ ui.Element) {
			addItem := func(key string, icon *ui.SVG, title func() string, run func()) {
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:   key,
					Icon:  icon,
					Title: title,
					OnClick: func() {
						closeMenu()
						run()
					},
				})
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				if !menu.IsDeleted {
					addItem("rctx-open", icons.ExternalLink, locales.MdContextOpenInFiles, func() {
						a.openFilePreview(menu.Path)
					})
					addItem("rctx-default", icons.FileCode, locales.PreviewOpenDefault, func() {
						a.app.OpenLocalPath(menu.Path)
					})
					addItem("rctx-reveal", icons.FolderOpen, locales.SettingsRevealInFinder, func() {
						mygo.Shell.ShowItemInFolder(menu.Path)
					})
					overlay.MenuSeparator()
				}
				addItem("rctx-copy-rel", icons.Copy, locales.MdContextCopyRelPath, func() {
					ui.Current().WriteClipboard(menu.DisplayPath)
				})
				addItem("rctx-copy-abs", icons.Copy, locales.MdContextCopyAbsPath, func() {
					ui.Current().WriteClipboard(menu.Path)
				})
				if menu.CanUndo && a.host.RequestDeliveryUndo != nil && !st.Undoing {
					overlay.MenuSeparator()
					addItem("rctx-undo", icons.Undo, locales.DeliveryUndoButton, func() {
						a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, menu.DisplayPath, menu.ChangeIDs)
					})
				}
			})
		},
	})
}

func filterReviewFiles(st *ReviewTabState) []filechanges.ChangedFile {
	if st.SingleFile == "" {
		return st.Summary.Files
	}
	var out []filechanges.ChangedFile
	for _, f := range st.Summary.Files {
		if f.Path == st.SingleFile || f.DisplayPath == st.SingleFile {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return st.Summary.Files
	}
	return out
}

func reviewStatusBadge(f filechanges.ChangedFile, p theme.Palette) (string, s.Color) {
	switch {
	case f.IsNew:
		return "A", p.Ok
	case f.IsDeleted:
		return "D", p.Danger
	default:
		return "M", p.Accent
	}
}
