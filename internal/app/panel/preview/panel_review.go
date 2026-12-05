// panel_review.go 实现基于通用 DiffStream 分子组件的隐藏文件审核面板（供轮末文件交付卡「审核」与单文件深入查看打开）。
package preview

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// OpenReviewPanel 打开或复用隐藏的「审核变更」面板标签；不加入开始页或「+」菜单。
func (a *view) openReviewPanel(c *ui.Context, sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
	a.ClosePanelAddMenu()
	a.Panels.PanelOpen = true
	openFiles := map[string]bool{}
	for _, f := range sum.Files {
		if singleFile == "" || f.Path == singleFile || f.DisplayPath == singleFile {
			openFiles[f.Path] = true
		}
	}
	a.AgentRuntime.Workflow.EnsureInit()
	undoing := false
	if turnKey != "" && a.AgentRuntime.Workflow.Delivery != nil {
		if de, ok := a.AgentRuntime.Workflow.Delivery.Entries[turnKey]; ok && de != nil {
			undoing = de.Undoing
		}
	}
	st := &statewf.ReviewPanelState{
		SessionID:  sessionID,
		CWD:        cwd,
		Title:      title,
		SingleFile: singleFile,
		TurnKey:    turnKey,
		Summary:    sum,
		OpenFiles:  openFiles,
		DiffStates: map[string]*editor.DiffState{},
		Undoing:    undoing,
	}
	if existing := a.FindPanelTabByKind(state.PanelReview); existing != nil {
		a.DropActiveStartTab()
		existing.Review = st
		a.Panels.ActivePanelTabID = existing.Id
	} else {
		a.Panels.NextPanelTabID++
		a.InsertPanelTab(&state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: state.PanelReview, Review: st})
	}
	if a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
	if c != nil {
		c.Invalidate()
	}
}

// buildReviewPane 渲染隐藏审核面板的固定 Diff 工具栏与可折叠吸顶文件 Diff 流。
func (a *view) buildReviewPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	m := locales.In(c.Locale())
	st := tab.Review
	if st == nil || len(st.Summary.Files) == 0 {
		kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
			Key:       fmt.Sprintf("review-empty-%d", tab.Id),
			Icon:      icons.Check,
			IconSize:  28,
			IconColor: p.InkFaint,
			Title:     m.DeliveryReviewEmpty(),
			PadBottom: 20,
		})
		return
	}
	if st.OpenFiles == nil {
		st.OpenFiles = map[string]bool{}
	}
	if st.DiffStates == nil {
		st.DiffStates = map[string]*editor.DiffState{}
	}

	files := filterReviewFiles(st)
	totalAdded, totalRemoved := 0, 0
	anyExpanded := false
	var undoableIDs []string
	for _, f := range files {
		totalAdded += f.Added
		totalRemoved += f.Removed
		if st.OpenFiles[f.Path] {
			anyExpanded = true
		}
		if f.CanUndo {
			undoableIDs = append(undoableIDs, f.ChangeIDs...)
		}
	}

	host := ui.Column(c.Key(fmt.Sprintf("review-host-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth()
	ctxMenu := ui.Local(host, "review-ctx-menu", func() reviewCtxMenuState { return reviewCtxMenuState{} })
	hostW := host.Bounds().W
	canSplit := hostW == 0 || hostW >= diffstream.SplitMinWidth
	wrapEnabled := a.Prefs.DiffWrapEnabled()
	wrapTip := m.GitDiffWrap()
	if wrapEnabled {
		wrapTip = m.GitDiffUnwrap()
	}
	reduced := a.ReduceMotion(c)

	host.Children(func() {
		diffstream.Toolbar(c, p, diffstream.ToolbarSpec{
			Key:            fmt.Sprintf("review-bar-%d", tab.Id),
			FileCountText:  m.GitDiffFileCount(len(files)),
			TotalAdded:     totalAdded,
			TotalRemoved:   totalRemoved,
			AnyExpanded:    anyExpanded,
			CanSplit:       canSplit,
			Split:          a.Prefs.DiffSplit,
			Wrap:           wrapEnabled,
			Reduced:        reduced,
			ExpandAllTip:   m.GitDiffExpandAll(),
			CollapseAllTip: m.GitDiffCollapseAll(),
			UnifiedLabel:   m.GitDiffUnified(),
			SplitLabel:     m.GitDiffSplit(),
			WrapTip:        wrapTip,
			OnToggleAll: func() {
				next := !anyExpanded
				for _, f := range files {
					st.OpenFiles[f.Path] = next
				}
			},
			OnSplitChange: func(split bool) {
				a.Prefs.DiffSplit = split
				a.SavePreferences()
			},
			OnWrapToggle: func() {
				a.Prefs.DiffWrap = state.BoolPtr(!wrapEnabled)
				a.SavePreferences()
			},
			TailSlot: func() {
				if len(undoableIDs) == 0 || a.host.RequestDeliveryUndo == nil {
					return
				}
				action.Button(c, p, action.ButtonSpec{
					Key:      fmt.Sprintf("review-undo-all-%d", tab.Id),
					Label:    m.DeliveryUndoButton(),
					Icon:     icons.Undo,
					IconSize: 12,
					Tone:     action.ToneGhost,
					Size:     action.SizeSM,
					Disabled: st.Undoing,
					OnClick: func() {
						a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, "", undoableIDs)
					},
				})
			},
		})

		if len(st.Summary.Warnings) > 0 {
			ui.Row(c).Shrink(0).FillWidth().Padding(6, 12).Gap(6).AlignItems(ui.Center).
				Background(p.Warning.Alpha(0.08)).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(13, 13).TextColor(p.Warning).Shrink(0)
				ui.Text(c, strings.Join(st.Summary.Warnings, "；")).FontSize(12).TextColor(p.InkMuted).Grow(1).MinWidth(0)
			})
		}

		scroll := ui.Scroll(c.Key(fmt.Sprintf("review-scroll-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().
			TrackScroll(&st.Scroll).ScrollbarStyle(layout.ScrollbarStyle(p))
		scroll.Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 16, 0).Children(func() {
				for idx, item := range files {
					f := item
					open := st.OpenFiles[f.Path]
					badge, badgeCol := reviewStatusBadge(f, p)
					rowKey := fmt.Sprintf("review-file-%d-%d", tab.Id, idx)
					diffstream.FileItem(c, p, diffstream.FileItemSpec{
						Key:         rowKey,
						Path:        f.DisplayPath,
						Icon:        icons.FileCode,
						IconColor:   p.InkMuted,
						Added:       f.Added,
						Removed:     f.Removed,
						StatusBadge: badge,
						StatusColor: badgeCol,
						Deleted:     f.IsDeleted,
						Open:        open,
						ShowDir:     true,
						CopyTip:     m.GitDiffCopyPath(),
						CopiedTip:   m.GitDiffCopiedPath(),
						OnToggle: func() {
							st.OpenFiles[f.Path] = !open
						},
						OnCopy: func(rel string) {
							c.Services().WriteClipboard(rel)
						},
						OnRightClick: func(x, y float32) {
							*ctxMenu = reviewCtxMenuState{
								Open: true, Point: ui.Point{X: x, Y: y},
								Path: f.Path, DisplayPath: f.DisplayPath,
								IsDeleted: f.IsDeleted, CanUndo: f.CanUndo,
								ChangeIDs: append([]string(nil), f.ChangeIDs...),
							}
						},
						ExtraActions: func() {
							if !f.IsDeleted {
								action.IconButton(c, p, action.IconSpec{
									Key: rowKey + "-open", Icon: icons.ExternalLink,
									Label: m.MdContextOpenInFiles(), Tooltip: m.MdContextOpenInFiles(),
									Size: 22, IconSize: 12, Radius: p.RBtn, ShrinkZero: true,
									OnClick: func() { a.openFilePreview(c, f.Path) },
								})
							}
							if f.CanUndo && a.host.RequestDeliveryUndo != nil {
								action.IconButton(c, p, action.IconSpec{
									Key: rowKey + "-undo", Icon: icons.Undo,
									Label: m.DeliveryUndoButton(), Tooltip: m.DeliveryUndoFileTip(),
									Size: 22, IconSize: 12, Radius: p.RBtn, Disabled: st.Undoing, ShrinkZero: true,
									OnClick: func() { a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, f.DisplayPath, f.ChangeIDs) },
								})
							}
						},
						Body: func() {
							a.buildReviewDiffBody(c, st, f, rowKey, canSplit, wrapEnabled, p, m)
						},
					})
				}
			})
		})
	})
	if ctxMenu.Open {
		a.buildReviewContextMenu(c, tab.Id, st, ctxMenu, p, m)
	}
}

type reviewCtxMenuState struct {
	Open        bool
	Point       ui.Point
	Path        string
	DisplayPath string
	IsDeleted   bool
	CanUndo     bool
	ChangeIDs   []string
}

func (a *view) buildReviewContextMenu(c *ui.Context, tabID int, st *statewf.ReviewPanelState, menu *reviewCtxMenuState, p theme.Palette, m locales.Messages) {
	kit.Popover(c, p, kit.PopoverSpec{
		Key: fmt.Sprintf("review-ctx-%d", tabID), FromPoint: true, Point: menu.Point,
		Placement: kit.PopoverBottom, Align: kit.PopoverAlignStart,
		Width: kit.PopoverWidthCompact, MaxHeight: kit.PopoverMaxHeight,
		Role: ui.RoleMenu, Label: menu.DisplayPath,
		OnClose: func() { menu.Open = false },
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if !menu.IsDeleted {
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key: "rctx-open", Icon: icons.ExternalLink, Title: m.MdContextOpenInFiles(),
						OnClick: func() { menu.Open = false; a.openFilePreview(c, menu.Path) },
					})
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key: "rctx-default", Icon: icons.FileCode, Title: m.PreviewOpenDefault(),
						OnClick: func() {
							menu.Open = false
							if err := mygo.Shell.OpenPath(menu.Path); err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						},
					})
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key: "rctx-reveal", Icon: icons.FolderOpen, Title: m.SettingsRevealInFinder(),
						OnClick: func() { menu.Open = false; mygo.Shell.ShowItemInFolder(menu.Path) },
					})
					kit.PopoverMenuSeparator(c, p)
				}
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key: "rctx-copy-rel", Icon: icons.Copy, Title: m.MdContextCopyRelPath(),
					OnClick: func() { menu.Open = false; c.Services().WriteClipboard(menu.DisplayPath) },
				})
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key: "rctx-copy-abs", Icon: icons.Copy, Title: m.MdContextCopyAbsPath(),
					OnClick: func() { menu.Open = false; c.Services().WriteClipboard(menu.Path) },
				})
				if menu.CanUndo && a.host.RequestDeliveryUndo != nil && !st.Undoing {
					kit.PopoverMenuSeparator(c, p)
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key: "rctx-undo", Icon: icons.Undo, Title: m.DeliveryUndoButton(),
						OnClick: func() {
							menu.Open = false
							a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, menu.DisplayPath, menu.ChangeIDs)
						},
					})
				}
			})
		},
	})
}

func filterReviewFiles(st *statewf.ReviewPanelState) []filechanges.ChangedFile {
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

func reviewStatusBadge(f filechanges.ChangedFile, p theme.Palette) (string, ui.Color) {
	switch {
	case f.IsNew:
		return "A", p.Ok
	case f.IsDeleted:
		return "D", p.Danger
	default:
		return "M", p.Accent
	}
}

func (a *view) buildReviewDiffBody(c *ui.Context, st *statewf.ReviewPanelState, f filechanges.ChangedFile, rowKey string, canSplit, wrap bool, p theme.Palette, m locales.Messages) {
	ds := st.DiffStates[f.Path]
	if ds == nil {
		oldText, newText := "", ""
		if f.Before != nil {
			oldText = *f.Before
		}
		if f.After != nil {
			newText = *f.After
		}
		oldBuf := editor.NewBuffer(oldText)
		newBuf := editor.NewBuffer(newText)
		if lang := editor.LanguageFor(filepath.Base(f.Path)); lang != nil {
			oldBuf.SetLanguage(lang)
			newBuf.SetLanguage(lang)
		}
		ds = &editor.DiffState{
			Old:          oldBuf,
			New:          newBuf,
			Inline:       editor.DiffInlineWordAlt,
			ContextLines: 3,
			FitContent:   true,
		}
		st.DiffStates[f.Path] = ds
	}
	if canSplit && a.Prefs.DiffSplit {
		ds.Layout = editor.DiffSplit
	} else {
		ds.Layout = editor.DiffUnified
	}
	ds.Wrap = wrap
	ds.Indicators = a.Prefs.DiffIndicators()
	if a.host.PlumeEditorTheme != nil {
		ds.Theme = a.host.PlumeEditorTheme(p, p.Shell)
	}
	ds.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)}
	ds.LineHeight = a.Prefs.CodeLineHeightValue()
	bodyBg := ds.Theme.Background
	if bodyBg == (ui.Color{}) {
		bodyBg = p.Shell
	}

	ui.Column(c.Key(rowKey + "-body")).FillWidth().Background(bodyBg).Children(func() {
		if !f.CanUndo && f.UndoReason != "" {
			ui.Row(c).FillWidth().Padding(4, 12).Gap(6).AlignItems(ui.Center).
				Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(p.Warning).Shrink(0)
				ui.Text(c, f.UndoReason).FontSize(11.5).TextColor(p.InkMuted).Grow(1).MinWidth(0)
				if f.Path != "" && !f.IsDeleted {
					action.Button(c, p, action.ButtonSpec{
						Key:   rowKey + "-reveal",
						Label: m.SettingsRevealInFinder(),
						Tone:  action.ToneGhost,
						Size:  action.SizeSM,
						OnClick: func() {
							mygo.Shell.ShowItemInFolder(f.Path)
						},
					})
				}
			})
		}
		editor.DiffView(c.Key(rowKey+"-diff"), ds).FillWidth()
	})
}
