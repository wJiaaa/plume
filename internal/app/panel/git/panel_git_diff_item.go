// panel_git_diff_item.go 渲染改动、历史与分支对比三视图共用的手风琴文件行、内联 Diff 体、状态标与滚动边缘渐隐。
package git

import (
	"fmt"
	"strings"
	"time"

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
func (a *view) buildGitDiffFileItem(c *ui.Context, tabID int, st *state.GitPanelState, item gitutil.DiffItem, open bool, indent float32, showDir, canSplit, commentable bool, onToggle func(), extraActions func(), p theme.Palette) {
	m := locales.In(c.Locale())
	reduced := a.ReduceMotion(c)
	dir, name := splitGitDisplayPath(item.Path)
	isDir := strings.HasSuffix(item.Path, "/")
	deleted := item.Status == 'D'
	renamed := item.OldPath != "" && item.OldPath != item.Path
	fileIcon, fileIconCol := gitFileLookFor(name, isDir, p)

	borderCol := p.LineSoft
	if open {
		borderCol = p.Line
	}
	section := ui.Column(c.Key(fmt.Sprintf("git-df-%d-%s", tabID, item.Key))).FillWidth().
		BorderWidth(0, 0, 1, 0).BorderColor(borderCol)
	section.Children(func() {
		baseBg := p.Shell
		if open {
			baseBg = p.CodeBg
		}
		// 外层 pin 对齐 Electron .plume-diff-pin：承载滚动贴顶与展开态 1px 底分隔线，
		// 保持内层 head 恒定 32px 无边框，确保展开/收起前后头部高度与文字基线零跳动。
		pin := ui.Box(c.Key(fmt.Sprintf("git-df-pin-%d-%s", tabID, item.Key))).FillWidth().Shrink(0).
			Background(baseBg)
		if open {
			pin.Sticky().Top(0).ZIndex(10).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft)
		}
		pin.Children(func() {
			head := ui.Row(c.Key(fmt.Sprintf("git-df-hd-%d-%s", tabID, item.Key))).FillWidth().Height(32).Shrink(0).
				Padding(0, 12, 0, indent).Gap(6).AlignItems(ui.Center)
			copiedUntil := ui.Local(head, "copy-until", func() time.Time { return time.Time{} })
			copied := c.Now().Before(*copiedUntil)
			hovered := head.Hovered()
			bg := baseBg
			if hovered {
				bg = baseBg.MixOklab(p.Ink, 0.055)
			}
			p.Hover(head.Background(bg))

			// 左侧 2px 状态细边：悬停轻亮，展开落成主题强调色（对齐 .plume-diff-head::before）。
			var leftBar ui.Color
			if open {
				leftBar = p.Accent
			} else if hovered {
				leftBar = p.Ink.Alpha(0.26)
			}
			if leftBar.A > 0 {
				head.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, leftBar, 0)
				})
			}

			wide := head.Bounds().W == 0 || head.Bounds().W >= gitWideRowMinW
			showActions := hovered || copied
			showMeta := wide || !showActions

			head.Children(func() {
				chevronCol := anim.ChevronHoverColor(p, head, "git-df-chev-col", hovered || open, p.InkFaint, p.InkMuted)
				tip := item.Path
				if renamed {
					tip = item.OldPath + " → " + item.Path
				}
				toggle := ui.ButtonBase(c.Key(fmt.Sprintf("git-df-tg-%d-%s", tabID, item.Key))).Grow(1).MinWidth(0).
					FillHeight().AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Expanded(open).Label(item.Path).Tooltip(tip)
				toggle.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						anim.RotatingChevron(c, open, 12, chevronCol, 0, reduced)
						ui.Icon(c, fileIcon).Size(13, 13).TextColor(fileIconCol).Shrink(0)
						nameCol := p.Ink
						if deleted {
							nameCol = p.InkMuted
						}
						nameEl := ui.Text(c, name).FontSize(13).FontWeight(500).TextColor(nameCol).SingleLine().Shrink(0)
						if deleted {
							nameEl.Strikethrough()
						}
						switch {
						case renamed:
							ui.Text(c, item.OldPath+" → "+item.Path).FontSize(12).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
						case showDir && dir != "":
							ui.Text(c, dir).FontSize(12).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
						default:
							ui.Spacer(c)
						}
					})
				})
				toggle.OnClick(onToggle)

				if showActions {
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
						copyTip := m.GitDiffCopyPath()
						if copied {
							copyTip = m.GitDiffCopiedPath()
						}
						kit.CopyIconButton(c, p, kit.CopyButtonSpec{
							Key:      fmt.Sprintf("git-df-cp-%d-%s", tabID, item.Key),
							Label:    copyTip,
							Tooltip:  copyTip,
							Text:     item.Path,
							Until:    copiedUntil,
							Size:     22,
							IconSize: 12,
							Radius:   p.RBtn,
						})
						if extraActions != nil {
							extraActions()
						}
					})
				}

				if showMeta {
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
						gitDiffStatRow(c, p, item.Added, item.Removed, true)
						if item.Status != 0 {
							buildGitStatusBadge(c, item.Status, p, m)
						}
					})
				}
			})
		})

		if open {
			a.buildGitDiffFileBody(c, tabID, st, item, canSplit, commentable, p, m)
		}
	})
}

func (a *view) buildGitDiffFileBody(c *ui.Context, tabID int, st *state.GitPanelState, item gitutil.DiffItem, canSplit, commentable bool, p theme.Palette, m locales.Messages) {
	entry := st.DiffCache[item.Key]
	ui.Column(c.Key(fmt.Sprintf("git-df-body-%d-%s", tabID, item.Key))).FillWidth().Background(p.CodeBg).Children(func() {
		switch {
		case entry == nil || entry.Loading:
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, m.GitDiffLoading()).FontSize(12.5).TextColor(p.InkFaint)
			})
		case entry.ErrText != "":
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, entry.ErrText).FontSize(12.5).TextColor(p.Danger)
			})
		case entry.IsDir:
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, m.GitDiffUntrackedDir()).FontSize(12.5).TextColor(p.InkFaint)
			})
		case entry.IsImage:
			a.buildGitImageDiffBody(c, tabID, item, entry, p, m)
		case entry.Binary:
			note := m.GitDiffBinary()
			if entry.SizeBytes > 0 {
				note = m.GitDiffBinarySized(kit.FormatByteSize(entry.SizeBytes))
			}
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, note).FontSize(12.5).TextColor(p.InkFaint)
			})
		case entry.DiffState == nil:
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, m.GitDiffNoLineDiff()).FontSize(12.5).TextColor(p.InkFaint)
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
			entry.DiffState.Theme = a.host.PlumeEditorTheme(p, p.CodeBg)
			entry.DiffState.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
			entry.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
			if commentable {
				a.wireGitDiffComments(c, tabID, st, item, entry, entry.DiffState, p, m)
			} else {
				entry.DiffState.LineSelection = false
				entry.DiffState.OnLineSelection = nil
				entry.DiffState.OnGutterButton = nil
				entry.DiffState.Annotations = nil
				entry.DiffState.RenderAnnotation = nil
			}
			dvKey := fmt.Sprintf("git-dv-%d-%s-%d", tabID, item.Key, entry.Gen)
			if entry.Fit {
				editor.DiffView(c.Key(dvKey), entry.DiffState).FillWidth()
			} else {
				box := ui.Box(c.Key(dvKey + "-box")).FillWidth().Height(420).Clip()
				ds := entry.DiffState
				kit.GuardNestedEditorScroll(c, box, ds.ScrollY)
				box.Children(func() {
					editor.DiffView(c.Key(dvKey), ds).Fill()
				})
			}
		}
	})
}

func (a *view) buildGitImageDiffBody(c *ui.Context, tabID int, item gitutil.DiffItem, entry *state.GitDiffEntry, p theme.Palette, m locales.Messages) {
	if entry.ImageTooLarge && entry.OldImage == nil && entry.NewImage == nil {
		ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
			ui.Text(c, m.GitP8ImageTooLarge()).FontSize(12.5).TextColor(p.InkFaint)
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
	diffstream.ImageDiff(c, p, diffstream.ImageDiffSpec{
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

func gitDiffStatRow(c *ui.Context, p theme.Palette, added, removed int, alignEnd bool) {
	if added <= 0 && removed <= 0 {
		if alignEnd {
			ui.Box(c).MinWidth(44).Shrink(0)
		}
		return
	}
	row := ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(5)
	if alignEnd {
		row.MinWidth(44).Justify(ui.End).Gap(6)
	}
	row.Children(func() {
		if added > 0 {
			ui.Text(c, "+"+formatGitStatCount(added)).Font("monospace").FontSize(12).
				FontFeatures("tnum").TextColor(p.Ok).SingleLine()
		}
		if removed > 0 {
			ui.Text(c, "−"+formatGitStatCount(removed)).Font("monospace").FontSize(12).
				FontFeatures("tnum").TextColor(p.Danger).SingleLine()
		}
	})
}

func buildGitStatusBadge(c *ui.Context, code byte, p theme.Palette, m locales.Messages) {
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
	ui.Box(c).Size(18, 18).Shrink(0).Radius(p.RSM).Background(bg).Center().Tooltip(tip).Children(func() {
		ui.Text(c, glyph).Font("monospace").FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
	})
}

func buildGitScrollFades(c *ui.Context, key string, sc *ui.ScrollState, viewH float32, fadeBg ui.Color, topFade bool) {
	if viewH <= 24 || sc == nil || sc.MaxY <= 1 {
		return
	}
	if topFade && sc.Y > 1 {
		h := min(min(float32(20), viewH/6), sc.Y)
		ui.Box(c.Key(key + "-top")).Absolute().Top(0).Left(0).Right(0).Height(h).
			IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, layout.EdgeFadeGradient(fadeBg, 180), 0)
		})
	}
	if rem := sc.MaxY - sc.Y; rem > 1 {
		h := min(min(float32(24), viewH/6), rem)
		ui.Box(c.Key(key + "-bot")).Absolute().Bottom(0).Left(0).Right(0).Height(h).
			IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, layout.EdgeFadeGradient(fadeBg, 0), 0)
		})
	}
}

func (a *view) buildGitDiffTreeNodes(c *ui.Context, tabID int, st *state.GitPanelState, scopeKey string, nodes []*gitutil.TreeNode, depth int, isOpen func(string) bool, onToggle func(gitutil.DiffItem), actionsFor func(gitutil.DiffItem), canSplit, commentable bool, p theme.Palette) {
	reduced := a.ReduceMotion(c)
	indent := gitTreeIndentBase + float32(depth)*gitTreeIndentStep
	for _, node := range nodes {
		if node.IsFile && node.File != nil {
			f := *node.File
			a.buildGitDiffFileItem(c, tabID, st, f, isOpen(f.Path), indent, false, canSplit, commentable, func() { onToggle(f) }, func() { actionsFor(f) }, p)
			continue
		}
		dirKey := scopeKey + ":" + node.Path
		expanded := !st.CollapsedDirs[dirKey]
		row := ui.ButtonBase(c.Key(fmt.Sprintf("git-tree-dir-%d-%s", tabID, dirKey))).FillWidth().Height(30).
			Padding(0, 12, 0, indent).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).
			Cursor(ui.CursorPointer).Expanded(expanded).Label(node.Name)
		hovered := row.Hovered()
		bg := ui.Transparent
		nameCol := p.InkMuted
		if hovered {
			bg = p.CardHover
			nameCol = p.Ink
		}
		p.Hover(row.Background(bg))
		folderIcon := icons.Folder
		folderCol := p.InkFaint
		if expanded {
			folderIcon = icons.FolderOpen
			folderCol = p.Accent.Alpha(0.80)
		}
		row.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				anim.RotatingChevron(c, expanded, 11, anim.ChevronHoverColor(p, row, "git-dir-chev-col", hovered, p.InkFaint, p.InkMuted), 0, reduced)
				ui.Icon(c, folderIcon).Size(13, 13).TextColor(folderCol).Shrink(0)
				ui.Text(c, node.Name).FontSize(12.5).FontWeight(500).TextColor(nameCol).SingleLine().Grow(1).MinWidth(0)
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
					gitDiffStatRow(c, p, node.Added, node.Removed, true)
					ui.Box(c).Width(18).Shrink(0)
				})
			})
		})
		row.OnClick(func() {
			if st.CollapsedDirs[dirKey] {
				delete(st.CollapsedDirs, dirKey)
			} else {
				st.CollapsedDirs[dirKey] = true
			}
		})
		if expanded {
			a.buildGitDiffTreeNodes(c, tabID, st, scopeKey, node.Children, depth+1, isOpen, onToggle, actionsFor, canSplit, commentable, p)
		}
	}
}

// buildGitSectionBar 渲染通栏分区头（已暂存 / 未暂存），带计数胶囊、分区增删统计与右侧动作按钮。
func buildGitSectionBar(c *ui.Context, key, label string, count, added, removed int, p theme.Palette, actions func()) {
	barBg := p.Shell.MixOklab(p.Card, 0.55)
	ui.Row(c.Key(key)).Shrink(0).FillWidth().Height(32).Padding(0, 10, 0, 12).Gap(6).
		AlignItems(ui.Center).Background(barBg).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.InkMuted).SingleLine().Shrink(0)
		ui.Box(c).MinWidth(18).Height(18).Padding(0, 5).Radius(p.RSM).Background(p.Ink.Alpha(0.06)).Center().Shrink(0).Children(func() {
			ui.Text(c, fmt.Sprintf("%d", count)).FontSize(11.5).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
		})
		if added > 0 || removed > 0 {
			ui.Box(c).Padding(0, 0, 0, 2).Shrink(0).Children(func() {
				gitDiffStatRow(c, p, added, removed, false)
			})
		}
		ui.Spacer(c).MinWidth(4)
		if actions != nil {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(actions)
		}
	})
}
