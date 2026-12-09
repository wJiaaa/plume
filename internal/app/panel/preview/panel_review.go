// panel_review.go 实现基于通用 DiffStream 分子组件的隐藏文件审核面板（供轮末文件交付卡「审核」与单文件深入查看打开）。
package preview

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

// openReviewPanel 打开或复用隐藏的「审核变更」面板标签；不加入开始页或「+」菜单。
func (a *view) openReviewPanel(sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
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
	a.Signals.Notify(kit.DomainPanel, kit.DomainLayout)
}

// buildReviewPane 渲染隐藏审核面板的固定 Diff 工具栏与可折叠吸顶文件 Diff 流。
func (a *view) buildReviewPane(tab *state.PanelTab, p theme.Palette) {
	host := ui.Column().Key(fmt.Sprintf("review-host-%d", tab.Id)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	)
	hostSize := host.Size()
	canSplitMemo := ui.NewMemo(func() bool {
		w := hostSize.Get().Width
		return w == 0 || w >= diffstream.SplitMinWidth
	})
	ctxMenu := ui.NewSignal[*reviewCtxMenuState](nil)

	host.Children(func() {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainPanel)
			canSplit := canSplitMemo.Get()
			m := locales.In(ui.Current().Locale())
			st := tab.Review
			if st == nil || len(st.Summary.Files) == 0 {
				kit.PanelPlaceholder(p, kit.PlaceholderSpec{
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
			a.renderReviewContent(tab.Id, st, canSplit, ctxMenu, p, m)
		})
	})

	kit.PopoverHost(p, func() bool { return ctxMenu.Get() != nil }, kit.PopoverHostOptions{}, func() {
		if st := tab.Review; st != nil {
			a.buildReviewContextMenu(tab.Id, st, ctxMenu, p, locales.In(ui.Current().Locale()))
		}
	})
}

func (a *view) renderReviewContent(
	tabID int,
	st *statewf.ReviewPanelState,
	canSplit bool,
	ctxMenu *ui.Signal[*reviewCtxMenuState],
	p theme.Palette,
	m locales.Messages,
) {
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
	wrapEnabled := a.Prefs.DiffWrapEnabled()
	wrapTip := m.GitDiffWrap()
	if wrapEnabled {
		wrapTip = m.GitDiffUnwrap()
	}
	reduced := a.ReduceMotion()

	diffstream.Toolbar(p, diffstream.ToolbarSpec{
		Key: fmt.Sprintf("review-bar-%d", tabID), FileCountText: m.GitDiffFileCount(len(files)),
		TotalAdded: totalAdded, TotalRemoved: totalRemoved, AnyExpanded: anyExpanded,
		CanSplit: canSplit, Split: a.Prefs.DiffSplit, Wrap: wrapEnabled, Reduced: reduced,
		ExpandAllTip: m.GitDiffExpandAll(), CollapseAllTip: m.GitDiffCollapseAll(),
		UnifiedLabel: m.GitDiffUnified(), SplitLabel: m.GitDiffSplit(), WrapTip: wrapTip,
		OnToggleAll: func() {
			next := !anyExpanded
			for _, f := range files {
				st.OpenFiles[f.Path] = next
			}
			a.Signals.Notify(kit.DomainPanel)
		},
		OnSplitChange: func(split bool) { a.Prefs.DiffSplit = split; a.SavePreferences(); a.Signals.Notify(kit.DomainPanel) },
		OnWrapToggle: func() {
			a.Prefs.DiffWrap = state.BoolPtr(!wrapEnabled)
			a.SavePreferences()
			a.Signals.Notify(kit.DomainPanel)
		},
		TailSlot: func() {
			if len(undoableIDs) == 0 || a.host.RequestDeliveryUndo == nil {
				return
			}
			action.Button(p, action.ButtonSpec{
				Key: fmt.Sprintf("review-undo-all-%d", tabID), Label: m.DeliveryUndoButton(),
				Icon: icons.Undo, IconSize: 12, Tone: action.ToneGhost, Size: action.SizeSM, Disabled: st.Undoing,
				OnClick: func() { a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, "", undoableIDs) },
			})
		},
	})

	if len(st.Summary.Warnings) > 0 {
		ui.Row().Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.Gap(6), s.Align(s.Center),
			s.Background(p.Warning.Alpha(0.08)), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
		).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(13), s.Height(13), s.TextColor(p.Warning), s.NoShrink(true))
			ui.Text(strings.Join(st.Summary.Warnings, "；")).Style(s.FontSize(12), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
		})
	}

	layout.NativeScroll(p, fmt.Sprintf("review-scroll-%d", tabID), st.ScrollState(), layout.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    4,
		BottomInset: 4,
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 16, 0)).Children(func() {
			for idx, item := range files {
				f := item
				open := st.OpenFiles[f.Path]
				badge, badgeCol := reviewStatusBadge(f, p)
				rowKey := fmt.Sprintf("review-file-%d-%d", tabID, idx)
				diffstream.FileItem(p, diffstream.FileItemSpec{
					Key: rowKey, Path: f.DisplayPath, Icon: icons.FileCode, IconColor: p.InkMuted,
					Added: f.Added, Removed: f.Removed, StatusBadge: badge, StatusColor: badgeCol,
					Deleted: f.IsDeleted, Open: open, ShowDir: true, CopyTip: m.GitDiffCopyPath(), CopiedTip: m.GitDiffCopiedPath(),
					OnToggle: func() { st.OpenFiles[f.Path] = !open; a.Signals.Notify(kit.DomainPanel) },
					OnCopy:   func(rel string) { ui.Current().WriteClipboard(rel) },
					OnRightClick: func(x, y float32) {
						ctxMenu.Set(&reviewCtxMenuState{
							Point: ui.Point{X: x, Y: y}, Path: f.Path, DisplayPath: f.DisplayPath,
							IsDeleted: f.IsDeleted, CanUndo: f.CanUndo, ChangeIDs: append([]string(nil), f.ChangeIDs...),
						})
					},
					ExtraActions: func() {
						if !f.IsDeleted {
							action.IconButton(p, action.IconSpec{
								Key: rowKey + "-open", Icon: icons.ExternalLink, Label: m.MdContextOpenInFiles(), Tooltip: m.MdContextOpenInFiles(),
								Size: 22, IconSize: 12, Radius: p.RBtn, ShrinkZero: true, OnClick: func() { a.openFilePreview(f.Path) },
							})
						}
						if f.CanUndo && a.host.RequestDeliveryUndo != nil {
							action.IconButton(p, action.IconSpec{
								Key: rowKey + "-undo", Icon: icons.Undo, Label: m.DeliveryUndoButton(), Tooltip: m.DeliveryUndoFileTip(),
								Size: 22, IconSize: 12, Radius: p.RBtn, Disabled: st.Undoing, ShrinkZero: true,
								OnClick: func() { a.host.RequestDeliveryUndo(st.SessionID, st.CWD, st.TurnKey, f.DisplayPath, f.ChangeIDs) },
							})
						}
					},
					Body: func() { a.buildReviewDiffBody(st, f, rowKey, canSplit, wrapEnabled, p, m) },
				})
			}
		})
	})
}

type reviewCtxMenuState struct {
	Point       ui.Point
	Path        string
	DisplayPath string
	IsDeleted   bool
	CanUndo     bool
	ChangeIDs   []string
}

func (a *view) buildReviewContextMenu(tabID int, st *statewf.ReviewPanelState, ctxMenu *ui.Signal[*reviewCtxMenuState], p theme.Palette, m locales.Messages) {
	menu := ctxMenu.Peek()
	if menu == nil {
		return
	}
	closeMenu := func() { ctxMenu.Set(nil) }
	kit.Popover(p, kit.PopoverSpec{
		Key: fmt.Sprintf("review-ctx-%d", tabID), FromPoint: true, Point: menu.Point,
		Placement: kit.PopoverBottom, Align: kit.PopoverAlignStart,
		Width: kit.PopoverWidthCompact, MaxHeight: kit.PopoverMaxHeight,
		Role: ui.RoleMenu, Label: menu.DisplayPath,
		OnClose: closeMenu,
		Body: func(_ ui.Element) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				if !menu.IsDeleted {
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: "rctx-open", Icon: icons.ExternalLink, Title: m.MdContextOpenInFiles(),
						OnClick: func() { closeMenu(); a.openFilePreview(menu.Path) },
					})
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: "rctx-default", Icon: icons.FileCode, Title: m.PreviewOpenDefault(),
						OnClick: func() {
							closeMenu()
							if err := mygo.Shell.OpenPath(menu.Path); err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						},
					})
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: "rctx-reveal", Icon: icons.FolderOpen, Title: m.SettingsRevealInFinder(),
						OnClick: func() { closeMenu(); mygo.Shell.ShowItemInFolder(menu.Path) },
					})
					kit.PopoverMenuSeparator(p)
				}
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key: "rctx-copy-rel", Icon: icons.Copy, Title: m.MdContextCopyRelPath(),
					OnClick: func() { closeMenu(); ui.Current().WriteClipboard(menu.DisplayPath) },
				})
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key: "rctx-copy-abs", Icon: icons.Copy, Title: m.MdContextCopyAbsPath(),
					OnClick: func() { closeMenu(); ui.Current().WriteClipboard(menu.Path) },
				})
				if menu.CanUndo && a.host.RequestDeliveryUndo != nil && !st.Undoing {
					kit.PopoverMenuSeparator(p)
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: "rctx-undo", Icon: icons.Undo, Title: m.DeliveryUndoButton(),
						OnClick: func() {
							closeMenu()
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

func (a *view) buildReviewDiffBody(st *statewf.ReviewPanelState, f filechanges.ChangedFile, rowKey string, canSplit, wrap bool, p theme.Palette, m locales.Messages) {
	ds := st.DiffStates[f.Path]
	if ds == nil {
		oldText, newText := "", ""
		if f.Before != nil {
			oldText = *f.Before
		}
		if f.After != nil {
			newText = *f.After
		}
		oldBuf, newBuf := editor.NewBuffer(oldText), editor.NewBuffer(newText)
		if lang := editor.LanguageFor(filepath.Base(f.Path)); lang != nil {
			oldBuf.SetLanguage(lang)
			newBuf.SetLanguage(lang)
		}
		ds = &editor.DiffState{Old: oldBuf, New: newBuf, Inline: editor.DiffInlineWordAlt, ContextLines: 3, FitContent: true}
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
	ds.Font = editor.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)}
	ds.LineHeight = a.Prefs.CodeLineHeightValue()
	bodyBg := p.Shell
	if ds.Theme != nil && ds.Theme.Background.IsSet() {
		bodyBg = ds.Theme.Background
	}

	ui.Column().Key(rowKey+"-body").Style(s.Width(s.Fill), s.Background(bodyBg)).Children(func() {
		if !f.CanUndo && f.UndoReason != "" {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(4, 12), s.Gap(6), s.Align(s.Center),
				s.Background(p.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
			).Children(func() {
				ui.Icon(icons.TriangleAlert).Style(s.Width(12), s.Height(12), s.TextColor(p.Warning), s.NoShrink(true))
				ui.Text(f.UndoReason).Style(s.FontSize(11.5), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
				if f.Path != "" && !f.IsDeleted {
					action.Button(p, action.ButtonSpec{
						Key: rowKey + "-reveal", Label: m.SettingsRevealInFinder(),
						Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() { mygo.Shell.ShowItemInFolder(f.Path) },
					})
				}
			})
		}
		editor.DiffView(kit.IsolatedDiffState(ds)).Key(rowKey + "-diff").Style(s.Width(s.Fill))
	})
}
