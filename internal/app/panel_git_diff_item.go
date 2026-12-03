// panel_git_diff_item.go 渲染改动、历史与分支对比三视图共用的手风琴文件行、内联 Diff 体、状态标与滚动边缘渐隐。
package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/layout"
)

// buildGitDiffFileItem 是改动、历史提交与分支对比三视图共用的手风琴文件行（对齐 Electron DiffFileItem）。
func (a *app) buildGitDiffFileItem(c *ui.Context, tabID int, st *gitPanelState, item gitutil.DiffItem, open bool, indent float32, showDir, canSplit bool, onToggle func(), extraActions func(), p palette) {
	m := locales.In(c.Locale())
	reduced := a.reduceMotion(c)
	dir, name := splitGitDisplayPath(item.Path)
	isDir := strings.HasSuffix(item.Path, "/")
	deleted := item.Status == 'D'
	fileIcon, fileIconCol := gitFileLookFor(name, isDir, p)

	borderCol := p.lineSoft
	if open {
		borderCol = p.line
	}
	section := ui.Column(c.Key(fmt.Sprintf("git-df-%d-%s", tabID, item.Key))).FillWidth().
		BorderWidth(0, 0, 1, 0).BorderColor(borderCol)
	section.Children(func() {
		baseBg := p.shell
		if open {
			baseBg = p.codeBg
		}
		// 外层 pin 对齐 Electron .plume-diff-pin：承载滚动贴顶与展开态 1px 底分隔线，
		// 保持内层 head 恒定 32px 无边框，确保展开/收起前后头部高度与文字基线零跳动。
		pin := ui.Box(c.Key(fmt.Sprintf("git-df-pin-%d-%s", tabID, item.Key))).FillWidth().Shrink(0).
			Background(baseBg)
		if open {
			pin.Sticky().Top(0).ZIndex(10).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft)
		}
		pin.Children(func() {
			head := ui.Row(c.Key(fmt.Sprintf("git-df-hd-%d-%s", tabID, item.Key))).FillWidth().Height(32).Shrink(0).
				Padding(0, 12, 0, indent).Gap(6).AlignItems(ui.Center)
			copiedUntil := ui.Local(head, "copy-until", func() time.Time { return time.Time{} })
			copied := c.Now().Before(*copiedUntil)
			hovered := head.Hovered()
			bg := baseBg
			if hovered {
				bg = baseBg.MixOklab(p.ink, 0.055)
			}
			p.hover(head.Background(bg))

			// 左侧 2px 状态细边：悬停轻亮，展开落成主题强调色（对齐 .plume-diff-head::before）。
			var leftBar ui.Color
			if open {
				leftBar = p.accent
			} else if hovered {
				leftBar = p.ink.Alpha(0.26)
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
				chevronCol := p.inkFaint
				if hovered || open {
					chevronCol = p.inkMuted
				}
				toggle := ui.ButtonBase(c.Key(fmt.Sprintf("git-df-tg-%d-%s", tabID, item.Key))).Grow(1).MinWidth(0).
					FillHeight().AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Expanded(open).Label(item.Path).Tooltip(item.Path)
				toggle.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						rotatingChevron(c, open, 12, chevronCol, 0, reduced)
						ui.Icon(c, fileIcon).Size(13, 13).TextColor(fileIconCol).Shrink(0)
						nameCol := p.ink
						if deleted {
							nameCol = p.inkMuted
						}
						nameEl := ui.Text(c, name).FontSize(13).FontWeight(500).TextColor(nameCol).SingleLine().Shrink(0)
						if deleted {
							nameEl.Strikethrough()
						}
						if showDir && dir != "" {
							ui.Text(c, dir).FontSize(12).TextColor(p.inkFaint).SingleLine().Grow(1).MinWidth(0)
						} else {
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
						copyIconButton(c, p, copyButtonSpec{
							key:      fmt.Sprintf("git-df-cp-%d-%s", tabID, item.Key),
							label:    copyTip,
							tooltip:  copyTip,
							text:     item.Path,
							until:    copiedUntil,
							size:     22,
							iconSize: 12,
							radius:   p.rBtn,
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
			a.buildGitDiffFileBody(c, tabID, st, item, canSplit, p, m)
		}
	})
}

func (a *app) buildGitDiffFileBody(c *ui.Context, tabID int, st *gitPanelState, item gitutil.DiffItem, canSplit bool, p palette, m locales.Messages) {
	entry := st.diffCache[item.Key]
	ui.Column(c.Key(fmt.Sprintf("git-df-body-%d-%s", tabID, item.Key))).FillWidth().Background(p.codeBg).Children(func() {
		switch {
		case entry == nil || entry.loading:
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, m.GitDiffLoading()).FontSize(12.5).TextColor(p.inkFaint)
			})
		case entry.errText != "":
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, entry.errText).FontSize(12.5).TextColor(p.danger)
			})
		case entry.isDir:
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, m.GitDiffUntrackedDir()).FontSize(12.5).TextColor(p.inkFaint)
			})
		case entry.binary:
			note := m.GitDiffBinary()
			if entry.sizeBytes > 0 {
				note = m.GitDiffBinarySized(formatByteSize(entry.sizeBytes))
			}
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, note).FontSize(12.5).TextColor(p.inkFaint)
			})
		case entry.diffState == nil:
			ui.Box(c).FillWidth().Padding(14, 12).Center().Children(func() {
				ui.Text(c, m.GitDiffNoLineDiff()).FontSize(12.5).TextColor(p.inkFaint)
			})
		default:
			// 纯新增或纯删除文件在分栏模式下自动通栏单列，不留半边空白（对齐 Electron FileDiff）。
			useSplit := canSplit && a.prefs.DiffSplit && !entry.oldEmpty && !entry.newEmpty
			if useSplit {
				entry.diffState.Layout = editor.DiffSplit
			} else {
				entry.diffState.Layout = editor.DiffUnified
			}
			entry.diffState.Wrap = a.prefs.diffWrapEnabled()
			entry.diffState.Indicators = a.prefs.diffIndicators()
			entry.diffState.Theme = a.plumeEditorTheme(p, p.codeBg)
			entry.diffState.Font = ui.Font{Family: a.resolvedCodeFont(), Size: a.prefs.codeFontSizeValue()}
			entry.diffState.LineHeight = a.prefs.codeLineHeightValue()
			dvKey := fmt.Sprintf("git-dv-%d-%s-%d", tabID, item.Key, entry.gen)
			if entry.fit {
				editor.DiffView(c.Key(dvKey), entry.diffState).FillWidth()
			} else {
				box := ui.Box(c.Key(dvKey + "-box")).FillWidth().Height(420).Clip()
				ds := entry.diffState
				guardNestedEditorScroll(c, box, ds.ScrollY)
				box.Children(func() {
					editor.DiffView(c.Key(dvKey), ds).Fill()
				})
			}
		}
	})
}

func gitDiffStatRow(c *ui.Context, p palette, added, removed int, alignEnd bool) {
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
				FontFeatures("tnum").TextColor(p.ok).SingleLine()
		}
		if removed > 0 {
			ui.Text(c, "−"+formatGitStatCount(removed)).Font("monospace").FontSize(12).
				FontFeatures("tnum").TextColor(p.danger).SingleLine()
		}
	})
}

func buildGitStatusBadge(c *ui.Context, code byte, p palette, m locales.Messages) {
	glyph, tip := "M", m.GitDiffStatusModified()
	bg, fg := p.accent.Alpha(0.12), p.accent
	switch code {
	case 'A':
		glyph, tip = "A", m.GitDiffStatusAdded()
		bg, fg = p.ok.Alpha(0.12), p.ok
	case '?':
		glyph, tip = "U", m.GitDiffStatusUntracked()
		bg, fg = p.ok.Alpha(0.12), p.ok
	case 'D':
		glyph, tip = "D", m.GitDiffStatusDeleted()
		bg, fg = p.danger.Alpha(0.12), p.danger
	case 'R':
		glyph, tip = "R", m.GitDiffStatusRenamed()
		bg, fg = p.violet.Alpha(0.14), p.violet
	}
	ui.Box(c).Size(18, 18).Shrink(0).Radius(p.rSM).Background(bg).Center().Tooltip(tip).Children(func() {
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

func (a *app) buildGitDiffTreeNodes(c *ui.Context, tabID int, st *gitPanelState, scopeKey string, nodes []*gitutil.TreeNode, depth int, isOpen func(string) bool, onToggle func(gitutil.DiffItem), actionsFor func(gitutil.DiffItem), canSplit bool, p palette) {
	reduced := a.reduceMotion(c)
	indent := gitTreeIndentBase + float32(depth)*gitTreeIndentStep
	for _, node := range nodes {
		if node.IsFile && node.File != nil {
			f := *node.File
			a.buildGitDiffFileItem(c, tabID, st, f, isOpen(f.Path), indent, false, canSplit, func() { onToggle(f) }, func() { actionsFor(f) }, p)
			continue
		}
		dirKey := scopeKey + ":" + node.Path
		expanded := !st.collapsedDirs[dirKey]
		row := ui.ButtonBase(c.Key(fmt.Sprintf("git-tree-dir-%d-%s", tabID, dirKey))).FillWidth().Height(30).
			Padding(0, 12, 0, indent).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).
			Cursor(ui.CursorPointer).Expanded(expanded).Label(node.Name)
		hovered := row.Hovered()
		bg := ui.Transparent
		nameCol := p.inkMuted
		if hovered {
			bg = p.cardHover
			nameCol = p.ink
		}
		p.hover(row.Background(bg))
		folderIcon := iconFolder
		folderCol := p.inkFaint
		if expanded {
			folderIcon = iconFolderOpen
			folderCol = p.accent.Alpha(0.80)
		}
		row.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				rotatingChevron(c, expanded, 11, p.inkFaint, 0, reduced)
				ui.Icon(c, folderIcon).Size(13, 13).TextColor(folderCol).Shrink(0)
				ui.Text(c, node.Name).FontSize(12.5).FontWeight(500).TextColor(nameCol).SingleLine().Grow(1).MinWidth(0)
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
					gitDiffStatRow(c, p, node.Added, node.Removed, true)
					ui.Box(c).Width(18).Shrink(0)
				})
			})
		})
		row.OnClick(func() {
			if st.collapsedDirs[dirKey] {
				delete(st.collapsedDirs, dirKey)
			} else {
				st.collapsedDirs[dirKey] = true
			}
		})
		if expanded {
			a.buildGitDiffTreeNodes(c, tabID, st, scopeKey, node.Children, depth+1, isOpen, onToggle, actionsFor, canSplit, p)
		}
	}
}

// buildGitSectionBar 渲染通栏分区头（已暂存 / 未暂存），带计数胶囊、分区增删统计与右侧动作按钮。
func buildGitSectionBar(c *ui.Context, key, label string, count, added, removed int, p palette, actions func()) {
	barBg := p.shell.MixOklab(p.card, 0.55)
	ui.Row(c.Key(key)).Shrink(0).FillWidth().Height(32).Padding(0, 10, 0, 12).Gap(6).
		AlignItems(ui.Center).Background(barBg).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.inkMuted).SingleLine().Shrink(0)
		ui.Box(c).MinWidth(18).Height(18).Padding(0, 5).Radius(p.rSM).Background(p.ink.Alpha(0.06)).Center().Shrink(0).Children(func() {
			ui.Text(c, fmt.Sprintf("%d", count)).FontSize(11.5).FontFeatures("tnum").TextColor(p.inkFaint).SingleLine()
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
