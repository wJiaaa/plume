// panel_git_diff_item.go 渲染改动、历史与分支对比三视图共用的手风琴文件行、内联 Diff 体、状态标与滚动边缘渐隐。
package git

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildGitDiffFileItem 是改动、历史提交与分支对比三视图共用的手风琴文件行（对齐 Electron DiffFileItem）。
func (a *view) buildGitDiffFileItem(tabID int, st *state.GitPanelState, item gitutil.DiffItem, open bool, indent float32, showDir, canSplit, commentable bool, onToggle func(), extraActions func(), p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	reduced := a.ReduceMotion() || p.Reduced
	dir, name := splitGitDisplayPath(item.Path)
	isDir := strings.HasSuffix(item.Path, "/")
	deleted := item.Status == 'D'
	renamed := item.OldPath != "" && item.OldPath != item.Path
	fileIcon, fileIconCol := gitFileLookFor(name, isDir, p)

	borderCol := p.LineSoft
	if open {
		borderCol = p.Line
	}
	section := ui.Column().Key(fmt.Sprintf("git-df-%d-%s", tabID, item.Key)).Style(
		s.Width(s.Fill), s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderCol),
	)
	section.Children(func() {
		baseBg := p.Shell
		if open {
			baseBg = p.CodeBg
		}
		pinAttrs := []s.Attr{s.Width(s.Fill), s.NoShrink(true), s.Background(baseBg)}
		if open {
			pinAttrs = append(pinAttrs, s.Position(s.Sticky), s.Top(0), s.ZIndex(10), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft))
		}
		pin := ui.Box().Key(fmt.Sprintf("git-df-pin-%d-%s", tabID, item.Key)).Style(pinAttrs...)
		pin.Children(func() {
			hovered := ui.NewSignal(false)
			copied := ui.NewSignal(false)

			head := ui.Row().Key(fmt.Sprintf("git-df-hd-%d-%s", tabID, item.Key)).Group().Style(
				s.Width(s.Fill), s.Height(32), s.NoShrink(true),
				s.Padding(0, 12, 0, indent), s.Gap(6), s.Align(s.Center),
				s.Background(baseBg),
				s.Hover(s.Background(baseBg.MixOklab(p.Ink, 0.055))),
				theme.HoverAttr(p.Animating),
			)
			head.OnHover(func(in bool) { hovered.Set(in) })
			headSize := head.Size()

			// 左侧 2px 状态细边：悬停轻亮，展开落成主题强调色（对齐 .plume-diff-head::before）。
			head.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				var leftBar s.Color
				if open {
					leftBar = p.Accent
				} else if painter.Hovered() {
					leftBar = p.Ink.Alpha(0.26)
				}
				if leftBar.A > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, leftBar, 0)
				}
			})

			showActions := func() bool { return hovered.Get() || copied.Get() }
			showMeta := func() bool {
				w := headSize.Get().Width
				return w == 0 || w >= gitWideRowMinW || !showActions()
			}

			head.Children(func() {
				tip := item.Path
				if renamed {
					tip = item.OldPath + " → " + item.Path
				}
				toggle := ui.ButtonBase().Key(fmt.Sprintf("git-df-tg-%d-%s", tabID, item.Key)).Style(
					s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Cursor(s.CursorPointer),
				).Expanded(open).Label(item.Path).Tooltip(tip)
				toggle.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						chevBase := p.InkFaint
						if open {
							chevBase = p.InkMuted
						}
						anim.RotatingChevron(open, 12, chevBase, 0, reduced).Style(s.GroupHover(s.TextColor(p.InkMuted)))
						ui.Icon(fileIcon).Style(s.Width(13), s.Height(13), s.TextColor(fileIconCol), s.NoShrink(true))
						nameAttrs := []s.Attr{s.FontSize(13), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true)}
						if deleted {
							nameAttrs = append(nameAttrs, s.TextColor(p.InkMuted), s.Strikethrough(true))
						} else {
							nameAttrs = append(nameAttrs, s.TextColor(p.Ink))
						}
						ui.Text(name).Style(nameAttrs...)
						switch {
						case renamed:
							ui.Text(item.OldPath+" → "+item.Path).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						case showDir && dir != "":
							ui.Text(dir).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						default:
							ui.Spacer()
						}
					})
				})
				toggle.OnClick(onToggle)

				ui.Show(showActions, func() {
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
						copyTip := func() string {
							if copied.Get() {
								return m.GitDiffCopiedPath()
							}
							return m.GitDiffCopyPath()
						}
						btn, _ := kit.CopyIconButton(p, kit.CopyButtonSpec{
							Key:      fmt.Sprintf("git-df-cp-%d-%s", tabID, item.Key),
							Label:    m.GitDiffCopyPath(),
							Text:     item.Path,
							Copied:   copied,
							Size:     22,
							IconSize: 12,
							Radius:   p.RBtn,
						})
						btn.Tooltip(copyTip)
						if extraActions != nil {
							extraActions()
						}
					})
				})

				ui.Show(showMeta, func() {
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
						gitDiffStatRow(p, item.Added, item.Removed, true)
						if item.Status != 0 {
							buildGitStatusBadge(item.Status, p, m)
						}
					})
				})
			})
		})

		if open {
			a.buildGitDiffFileBody(tabID, st, item, canSplit, commentable, p, m)
		}
	})
}

func (a *view) buildGitDiffFileBody(tabID int, st *state.GitPanelState, item gitutil.DiffItem, canSplit, commentable bool, p theme.Palette, m locales.Messages) {
	entry := st.DiffCache[item.Key]
	ui.Column().Key(fmt.Sprintf("git-df-body-%d-%s", tabID, item.Key)).Style(s.Width(s.Fill), s.Background(p.CodeBg)).Children(func() {
		switch {
		case entry == nil || entry.Loading:
			ui.Box().Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(m.GitDiffLoading()).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
			})
		case entry.ErrText != "":
			ui.Box().Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(entry.ErrText).Style(s.FontSize(12.5), s.TextColor(p.Danger))
			})
		case entry.IsDir:
			ui.Box().Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(m.GitDiffUntrackedDir()).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
			})
		case entry.IsImage:
			a.buildGitImageDiffBody(tabID, item, entry, p, m)
		case entry.Binary:
			note := m.GitDiffBinary()
			if entry.SizeBytes > 0 {
				note = m.GitDiffBinarySized(kit.FormatByteSize(entry.SizeBytes))
			}
			ui.Box().Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(note).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
			})
		case entry.DiffState == nil:
			ui.Box().Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(m.GitDiffNoLineDiff()).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
			})
		default:
			// 纯新增或纯删除文件在分栏模式下自动通栏单列，不留半边空白（对齐 Electron FileDiff）。
			useSplit := canSplit && a.Prefs.DiffSplit && !entry.OldEmpty && !entry.NewEmpty
			if useSplit {
				entry.DiffState.Layout = editor.DiffSplit
			} else {
				entry.DiffState.Layout = editor.DiffUnified
			}
			entry.DiffState.Wrap = a.Prefs.DiffWrapEnabled()
			entry.DiffState.Indicators = a.Prefs.DiffIndicators()
			if a.host.PlumeEditorTheme != nil {
				entry.DiffState.Theme = a.host.PlumeEditorTheme(p, p.CodeBg)
			}
			entry.DiffState.Font = editor.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
			entry.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
			if commentable {
				a.wireGitDiffComments(tabID, st, item, entry, entry.DiffState, p, m)
			} else {
				entry.DiffState.LineSelection = false
				entry.DiffState.OnLineSelection = nil
				entry.DiffState.OnGutterButton = nil
				entry.DiffState.Annotations = nil
				entry.DiffState.RenderAnnotation = nil
			}
			dvKey := fmt.Sprintf("git-dv-%d-%s-%d", tabID, item.Key, entry.Gen)
			ds := kit.IsolatedDiffState(entry.DiffState)
			entry.DiffState = ds
			if entry.Fit {
				editor.DiffView(ds).Key(dvKey).Style(s.Width(s.Fill))
			} else {
				box := ui.Box().Key(dvKey+"-box").Style(s.Width(s.Fill), s.Height(420), s.Overflow(s.Clip))
				kit.GuardNestedEditorScroll(box, ds.ScrollY)
				box.Children(func() {
					editor.DiffView(ds).Key(dvKey).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}
		}
	})
}

func (a *view) buildGitImageDiffBody(tabID int, item gitutil.DiffItem, entry *state.GitDiffEntry, p theme.Palette, m locales.Messages) {
	if entry.ImageTooLarge && entry.OldImage == nil && entry.NewImage == nil {
		ui.Box().Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(m.GitP8ImageTooLarge()).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
		})
		return
	}
	mode := diffstream.ImageDiffSideBySide
	switch item.Status {
	case 'A', '?':
		mode = diffstream.ImageDiffAfterOnly
	case 'D':
		mode = diffstream.ImageDiffBeforeOnly
	}
	fallback := m.GitDiffBinary()
	sz := entry.SizeBytes
	if sz <= 0 {
		sz = max(entry.NewSizeBytes, entry.OldSizeBytes)
	}
	if sz > 0 {
		fallback = m.GitDiffBinarySized(kit.FormatByteSize(sz))
	}
	diffstream.ImageDiff(p, diffstream.ImageDiffSpec{
		Key:                fmt.Sprintf("git-img-%d-%s-%d", tabID, item.Key, entry.Gen),
		Mode:               mode,
		OldBmp:             entry.OldImage,
		OldWidth:           entry.OldImgW,
		OldHeight:          entry.OldImgH,
		OldSizeBytes:       entry.OldSizeBytes,
		NewBmp:             entry.NewImage,
		NewWidth:           entry.NewImgW,
		NewHeight:          entry.NewImgH,
		NewSizeBytes:       entry.NewSizeBytes,
		BeforeLabel:        m.GitP8ImageBefore(),
		AfterLabel:         m.GitP8ImageAfter(),
		EmptyLabel:         m.GitP8ImageEmpty(),
		BinaryFallbackText: fallback,
	})
}

func gitDiffStatRow(p theme.Palette, added, removed int, alignEnd bool) {
	diffstream.StatRow(p, added, removed, alignEnd)
}

func buildGitStatusBadge(code byte, p theme.Palette, m locales.Messages) {
	glyph, tip := "M", m.GitDiffStatusModified()
	bg, fg := p.Accent.Alpha(0.12), p.Accent
	switch code {
	case 'A':
		glyph, tip = "A", m.GitDiffStatusAdded()
		bg, fg = p.Ok.Alpha(0.12), p.Ok
	case '?':
		glyph, tip = "U", m.GitDiffStatusUntracked()
		bg, fg = p.Ok.Alpha(0.12), p.Ok
	case 'D':
		glyph, tip = "D", m.GitDiffStatusDeleted()
		bg, fg = p.Danger.Alpha(0.12), p.Danger
	case 'R':
		glyph, tip = "R", m.GitDiffStatusRenamed()
		bg, fg = p.Violet.Alpha(0.14), p.Violet
	}
	ui.Box().Style(
		s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(p.RSM), s.Background(bg),
		s.Align(s.Center), s.Justify(s.Center),
	).Tooltip(tip).Children(func() {
		ui.Text(glyph).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
	})
}

func buildGitScrollFades(key string, sc *ui.ScrollState, wrapSize ui.Reader[ui.Size], fadeBg s.Color, topFade bool) {
	if sc == nil || wrapSize == nil {
		return
	}
	if topFade {
		ui.Show(func() bool { return wrapSize.Get().Height > 24 && sc.MaxY() > 1 && sc.Y() > 1 }, func() {
			ui.Box().Key(key+"-top").Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(10),
				s.Height(func() s.Length { return s.Px(min(min(float32(20), wrapSize.Get().Height/6), sc.Y())) }),
			).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, layout.EdgeFadeGradient(fadeBg, 180), 0)
			})
		})
	}
	ui.Show(func() bool { return wrapSize.Get().Height > 24 && sc.MaxY() > 1 && sc.MaxY()-sc.Y() > 1 }, func() {
		ui.Box().Key(key+"-bot").Style(
			s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(10),
			s.Height(func() s.Length {
				return s.Px(min(min(float32(24), wrapSize.Get().Height/6), max(float32(0), sc.MaxY()-sc.Y())))
			}),
		).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, layout.EdgeFadeGradient(fadeBg, 0), 0)
		})
	})
}

func (a *view) buildGitDiffTreeNodes(tabID int, st *state.GitPanelState, scopeKey string, nodes []*gitutil.TreeNode, depth int, isOpen func(string) bool, onToggle func(gitutil.DiffItem), actionsFor func(gitutil.DiffItem), canSplit, commentable bool, p theme.Palette) {
	reduced := a.ReduceMotion() || p.Reduced
	indent := gitTreeIndentBase + float32(depth)*gitTreeIndentStep
	for _, node := range nodes {
		if node.IsFile && node.File != nil {
			f := *node.File
			a.buildGitDiffFileItem(tabID, st, f, isOpen(f.Path), indent, false, canSplit, commentable, func() { onToggle(f) }, func() { actionsFor(f) }, p)
			continue
		}
		dirKey := scopeKey + ":" + node.Path
		expanded := !st.CollapsedDirs[dirKey]
		row := ui.ButtonBase().Key(fmt.Sprintf("git-tree-dir-%d-%s", tabID, dirKey)).Group().Style(
			s.Width(s.Fill), s.Height(30), s.Padding(0, 12, 0, indent),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
		).Expanded(expanded).Label(node.Name)
		folderIcon, folderCol := icons.Folder, p.InkFaint
		if expanded {
			folderIcon, folderCol = icons.FolderOpen, p.Accent.Alpha(0.80)
		}
		row.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				anim.RotatingChevron(expanded, 11, p.InkFaint, 0, reduced).Style(s.GroupHover(s.TextColor(p.InkMuted)))
				ui.Icon(folderIcon).Style(s.Width(13), s.Height(13), s.TextColor(folderCol), s.NoShrink(true))
				ui.Text(node.Name).Style(
					s.FontSize(12.5), s.FontWeight(500), s.TextColor(p.InkMuted), s.GroupHover(s.TextColor(p.Ink)),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
					gitDiffStatRow(p, node.Added, node.Removed, true)
					ui.Box().Style(s.Width(18), s.NoShrink(true))
				})
			})
		})
		row.OnClick(func() {
			if st.CollapsedDirs[dirKey] {
				delete(st.CollapsedDirs, dirKey)
			} else {
				st.CollapsedDirs[dirKey] = true
			}
			a.Signals.Notify(kit.DomainPanel)
		})
		if expanded {
			a.buildGitDiffTreeNodes(tabID, st, scopeKey, node.Children, depth+1, isOpen, onToggle, actionsFor, canSplit, commentable, p)
		}
	}
}

// buildGitSectionBar 渲染通栏分区头（已暂存 / 未暂存），带计数胶囊、分区增删统计与右侧动作按钮。
func buildGitSectionBar(key, label string, count, added, removed int, p theme.Palette, actions func()) {
	barBg := p.Shell.MixOklab(p.Card, 0.55)
	ui.Row().Key(key).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Height(32), s.Padding(0, 10, 0, 12), s.Gap(6),
		s.Align(s.Center), s.Background(barBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
		ui.Box().Style(
			s.MinWidth(18), s.Height(18), s.Padding(0, 5), s.Radius(p.RSM), s.Background(p.Ink.Alpha(0.06)),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Text(fmt.Sprintf("%d", count)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(p.InkFaint), s.SingleLine(true))
		})
		if added > 0 || removed > 0 {
			ui.Box().Style(s.Padding(0, 0, 0, 2), s.NoShrink(true)).Children(func() {
				gitDiffStatRow(p, added, removed, false)
			})
		}
		ui.Spacer().Style(s.MinWidth(4))
		if actions != nil {
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(actions)
		}
	})
}
