// panel_files_row.go 渲染虚拟化文件树列表、内联重命名输入行与单行节点（悬停动作/多源头/旋转箭头）。
package files

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildFilesTreeList(tab *state.PanelTab, st *state.FilesPanelState, panelRev *ui.Signal[uint64], p theme.Palette, m locales.Messages) {
	c := ui.Current()
	reduced := a.ReduceMotion()
	rowEls := map[string]ui.Element{}

	rowsMemo := ui.NewMemoFunc(func() []FlatFileRow {
		_ = panelRev.Get()
		rows, needLoad := collectFlatTreeRows(st, m, false)
		if len(needLoad) > 0 {
			c.Post(func() {
				for _, dir := range needLoad {
					if dir.Open && !dir.Loaded && !dir.Loading {
						a.loadFileTreeDir(st, dir, nil)
					}
				}
			})
		}
		return rows
	}, slices.Equal)
	rowsPeek := func() []FlatFileRow { return rowsMemo.Peek() }

	scrollSt := kit.EnsureScroll(&st.TreeScroll)
	treeWrap := ui.Box().Key(fmt.Sprintf("files-tree-wrap-%d", tab.Id)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
	)
	treeWrap.Children(func() {
		listEl := ui.List(rowsMemo, func(r FlatFileRow) string { return r.Key }, func(r FlatFileRow, _ ui.ListRow) {
			switch r.Kind {
			case flatFileLoading:
				ui.Text(r.Text).Style(s.FontSize(11.5), s.TextColor(p.InkFaint), s.Padding(2, 8, 2, 26+14*float32(r.Depth)))
				return
			case flatFileErr:
				ui.Text(r.Text).Style(s.FontSize(11.5), s.TextColor(p.Danger), s.Padding(2, 8, 2, 26+14*float32(r.Depth)))
				return
			}
			nodePath := r.Node.Path
			ui.DynamicOn(func() bool {
				_ = panelRev.Get()
				return st.RenamingPath == nodePath
			}, func(renaming bool) {
				if renaming {
					a.buildFileTreeInlineRenameRow(st, r, p)
					return
				}
				a.buildFileTreeNodeRow(st, rowsPeek, rowEls, r, panelRev, reduced, p)
			})
		})
		listEl.Key(fmt.Sprintf("files-tree-list-%d", tab.Id))
		listEl.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(6, 6, 12, 6), s.Gap(1))
		listEl.TrackScroll(scrollSt).Scrollbars(false).Role(ui.RoleTree)
		st.TreeScrollTo = func(i int) { listEl.ScrollTo(i, s.Center) }
		ui.OnCleanup(func() { st.TreeScrollTo = nil })
		anim.AttachNativeListPhysics(p, fmt.Sprintf("files-tree-list-%d", tab.Id), treeWrap, listEl.Element, scrollSt, anim.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    4,
			BottomInset: 4,
		})
	})
}

func (a *view) buildFileTreeInlineRenameRow(st *state.FilesPanelState, r FlatFileRow, p theme.Palette) {
	draftSig := ui.NewSignal(st.RenameDraft)
	st.RenameFocusPending = false
	ui.Row().Key("ftree-rename-"+r.Node.Path).Style(
		s.Width(s.Fill), s.Height(28), s.Padding(0, 6, 0, 8+14*float32(r.Depth)), s.Align(s.Center),
	).Children(func() {
		box, _ := form.TextField(p, form.TextFieldSpec{
			InputKey:  "ftree-rename-in",
			Value:     draftSig,
			Ref:       &st.RenameInput,
			Label:     locales.In(ui.Current().Locale()).FilesRenameLabel(),
			Height:    24,
			FontSize:  12.5,
			AutoFocus: true,
			OnChange:  func(v string) { st.RenameDraft = v },
			OnTextKey: func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEnter {
					st.RenameDraft = k.Text()
					a.commitFilesRename(st)
					return true
				}
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					st.RenamingPath = ""
					st.RenameDraft = ""
					a.Signals.Notify(kit.DomainPanel)
					return true
				}
				return false
			},
		})
		box.Style(s.Grow(1), s.MinWidth(0))
	})
}

func (a *view) buildFileTreeNodeRow(
	st *state.FilesPanelState,
	rowsFn func() []FlatFileRow,
	rowEls map[string]ui.Element,
	r FlatFileRow,
	panelRev *ui.Signal[uint64],
	reduced bool,
	p theme.Palette,
) {
	c := ui.Current()
	m := locales.In(c.Locale())
	n := r.Node
	multiRoot := len(st.Roots) > 1
	h := float32(26)
	if multiRoot && r.IsRoot {
		h = 28
	}
	hoveredSig := ui.NewSignal(false)
	var dragSuppressed bool

	row := ui.ButtonBase().Key("ftree-"+n.Path).Group().
		Role(ui.RoleTreeItem).Label(n.Name).
		Style(
			s.Width(s.Fill), s.Height(h),
			s.Padding(0, 6, 0, 8+14*float32(r.Depth)), s.Radius(p.RSM),
			s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				_ = panelRev.Get()
				hov := hoveredSig.Get()
				selected := st.SelectedPath == n.Path || (st.SelectedPaths != nil && st.SelectedPaths[n.Path])
				dropTarget := len(st.DragSourcePaths) > 0 && st.DragHoverDir == n.Path
				bg := s.Transparent
				if dropTarget {
					bg = p.Accent.Alpha(0.14)
				} else if selected {
					bg = p.CardHover
				} else if multiRoot && r.IsRoot {
					bg = p.Card.Alpha(0.75)
				} else if hov {
					bg = p.CardHover.Alpha(0.65)
				}
				return s.Background(bg)
			}),
			s.FocusVisible(s.Background(p.CardHover.Alpha(0.65))),
			theme.HoverAttr(p.Animating),
		)

	rowEls[n.Path] = row
	ui.OnCleanup(func() {
		if cur, ok := rowEls[n.Path]; ok && cur == row {
			delete(rowEls, n.Path)
		}
	})

	focusIfPending := func() {
		if st.PendingFocusPath == n.Path {
			st.PendingFocusPath = ""
			st.FocusHandle = row
			row.Focus()
		}
	}
	if st.PendingFocusPath == n.Path {
		c.Post(focusIfPending)
	}
	ui.Watch(panelRev.Get, func(_, _ uint64) { focusIfPending() })

	isOpen := func() bool { _ = panelRev.Get(); return n.Open }
	if n.IsDir {
		row.Expanded(isOpen)
	}
	row.OnHover(func(in bool) { hoveredSig.Set(in) })
	a.bindFileTreeShortcuts(st, rowsFn, n, row)
	a.attachFileTreeContextMenu(st, n, r.IsRoot, row)
	a.bindFileTreeRowDrag(st, rowsFn, rowEls, n, r.IsRoot, row, &dragSuppressed)

	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
			if n.IsDir {
				anim.RotatingChevron(isOpen, 11, p.InkFaint, 0, reduced).Style(
					s.GroupHover(s.TextColor(p.InkMuted)), theme.HoverAttr(p.Animating),
				)
				ui.Icon(func() *ui.SVG {
					_ = panelRev.Get()
					return icons.FileLookFor(n.Name, true, n.Open).Icon
				}).Style(
					s.Width(13.5), s.Height(13.5), s.NoShrink(true),
					s.TextColor(icons.FileLookFor(n.Name, true, n.Open).Color(p.DarkMix)),
				)
			} else {
				ui.Box().Style(s.Width(11), s.NoShrink(true))
				look := icons.FileLookFor(n.Name, false, false)
				ui.Icon(look.Icon).Style(s.Width(13.5), s.Height(13.5), s.TextColor(look.Color(p.DarkMix)), s.NoShrink(true))
			}
			nameCol := p.Ink
			if strings.HasPrefix(n.Name, ".") {
				nameCol = p.InkMuted
			}
			nameAttrs := []s.Attr{s.FontSize(12.5), s.TextColor(nameCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0)}
			if multiRoot && r.IsRoot {
				nameAttrs = append(nameAttrs, s.FontWeight(theme.WeightSemibold))
			}
			ui.Text(n.Name).Style(nameAttrs...)

			if multiRoot && r.IsRoot {
				ui.Show(func() bool { return !hoveredSig.Get() }, func() {
					ui.Text(kit.ShortenHomePath(n.Path)).Style(
						s.FontSize(10.5), s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(1),
					)
				})
			}
			ui.Show(hoveredSig, func() {
				nodePath := n.Path
				kit.MiniActionButton("ft-cp-"+nodePath, icons.Copy, m.SettingsModelsCopyPath(), p, func() {
					c.WriteClipboard(nodePath)
					a.PushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
				})
				kit.MiniActionButton("ft-rev-"+nodePath, icons.ExternalLink, m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(nodePath)
				})
			})
		})
	})

	row.OnClick(func() {
		if dragSuppressed {
			dragSuppressed = false
			return
		}
		rows := rowsFn()
		idx := findFlatRowIndex(rows, n.Path)
		if idx < 0 {
			return
		}
		mods := c.Modifiers()
		a.selectFileTreeNode(st, rows, idx, mods)
		if mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
			if n.IsDir {
				n.Open = !n.Open
				if n.Open && !n.Loaded && !n.Loading {
					a.loadFileTreeDir(st, n, nil)
				}
			} else if a.host.OpenFilePreview != nil {
				a.host.OpenFilePreview(n.Path)
			}
		}
		a.Signals.Notify(kit.DomainPanel)
	})
}
