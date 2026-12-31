// panel_git_diff_item.go 渲染改动、历史与分支对比三视图共用的手风琴文件行、内联 Diff 体、状态标与滚动边缘渐隐。
package git

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

// gitDiffFileItemSpec 描述改动、历史提交与分支对比共用的文件行渲染参数。
type gitDiffFileItemSpec struct {
	tabID        int
	st           *TabState
	rowKey       string                  // 稳定行身份键（改动视图为 repo + section + path，历史/对比为 keyPrefix + path）
	diffKey      string                  // DiffCache 键（s:<path> / u:<path> / c:<sha>:<path> / r:<base>..<head>:<path>）
	path         string                  // 稳定文件路径
	readItem     func() gitutil.DiffItem // 响应式读取当前快照的最新 DiffItem（增删统计、状态标、重命名旧路径）
	openFn       func() bool
	indent       float32
	showDir      bool
	canSplitFn   func() bool
	commentable  bool
	onToggle     func()
	onEnsureLoad func()
	extraActions func()
}

// refFileDiffItem 将提交或分支对比的 RefFileChange 转换为统一手风琴 DiffItem。
func refFileDiffItem(keyPrefix string, fc gitutil.RefFileChange) gitutil.DiffItem {
	return gitutil.DiffItem{
		Key:     keyPrefix + fc.Path,
		Path:    fc.Path,
		OldPath: fc.OldPath,
		Status:  fc.Status,
		Added:   fc.Added,
		Removed: fc.Removed,
		Binary:  fc.Binary,
	}
}

// buildGitDiffFileItem 是改动、历史提交与分支对比三视图共用的手风琴文件行（行头统计与徽章响应式更新，单文件独立 ui.Show 展开不重建兄弟行）。
func (a *view) buildGitDiffFileItem(spec gitDiffFileItemSpec) {
	tabID := spec.tabID
	st := spec.st
	rowKey := spec.rowKey
	diffKey := spec.diffKey
	path := spec.path
	openFn := spec.openFn
	indent := spec.indent
	showDir := spec.showDir
	canSplitFn := spec.canSplitFn
	commentable := spec.commentable
	onToggle := spec.onToggle
	onEnsureLoad := spec.onEnsureLoad
	extraActions := spec.extraActions

	pal := theme.Reader()
	openMemo := ui.NewMemo(openFn)
	itemMemo := ui.NewMemo(spec.readItem)
	dir, name := splitGitDisplayPath(path)
	isDir := strings.HasSuffix(path, "/")
	baseBgOf := func(cur theme.Palette, open bool) s.Color {
		if open {
			return cur.CodeBg
		}
		return cur.Shell
	}
	ui.Column().Key(fmt.Sprintf("git-df-%d-%s", tabID, rowKey)).Style(
		s.Width(s.Fill), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(func() s.Color {
			cur := pal.Get()
			if openMemo.Get() {
				return cur.Line
			}
			return cur.LineSoft
		}),
	).Children(func() {
		ui.Box().Key(fmt.Sprintf("git-df-pin-%d-%s", tabID, rowKey)).Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Background(func() s.Color { return baseBgOf(pal.Get(), openMemo.Get()) }),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
			s.When(openMemo.Get, s.Position(s.Sticky), s.Top(0), s.ZIndex(10), s.BorderWidth(0, 0, 1, 0)),
		).Children(func() {
			hovered, copied := ui.NewSignal(false), ui.NewSignal(false)
			head := ui.Row().Key(fmt.Sprintf("git-df-hd-%d-%s", tabID, rowKey)).Group().Style(
				s.Width(s.Fill), s.Height(32), s.NoShrink(true), s.Padding(0, 12, 0, indent), s.Gap(6), s.Align(s.Center),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					bg := baseBgOf(cur, openMemo.Get())
					return s.Of(s.Background(bg), s.Hover(s.Background(bg.MixOklab(cur.Ink, 0.055))), theme.HoverAttr(cur.Animating))
				}),
			)
			head.OnHover(hovered.Set)
			headSize, firstOpen := head.Size(), true
			ui.Watch(openMemo.Get, func(_, _ bool) {
				if firstOpen {
					firstOpen = false
					return
				}
				if head.Valid() {
					head.Repaint()
				}
			})
			theme.RepaintOn(head, pal)
			head.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				cur := pal.Peek()
				if openMemo.Peek() {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, cur.Accent, 0)
				} else if painter.Hovered() {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, cur.Ink.Alpha(0.26), 0)
				}
			})
			showActions := func() bool { return hovered.Get() || copied.Get() }
			showMeta := func() bool {
				w := headSize.Get().Width
				return w == 0 || w >= gitWideRowMinW || !showActions()
			}

			head.Children(func() {
				tipFn := func() string {
					cur := itemMemo.Get()
					if cur.OldPath != "" && cur.OldPath != cur.Path {
						return cur.OldPath + " → " + cur.Path
					}
					return path
				}
				subTextFn := func() string {
					cur := itemMemo.Get()
					if cur.OldPath != "" && cur.OldPath != cur.Path {
						return cur.OldPath + " → " + cur.Path
					}
					if showDir && dir != "" {
						return dir
					}
					return ""
				}
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        fmt.Sprintf("git-df-tg-%d-%s", tabID, rowKey),
					Label:      func() string { return path },
					Tooltip:    tipFn,
					Tone:       primitive.ToneBare,
					Align:      s.Center,
					Expanded:   openMemo.Get,
					ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0), s.Height(s.Fill)},
					OnClick:    onToggle,
					Children: func(primitive.InteractiveState) {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
							anim.RotatingChevron(openMemo.Get, 12, func() s.Color {
								cur := pal.Get()
								if openMemo.Get() {
									return cur.InkMuted
								}
								return cur.InkFaint
							}, 0, false).Style(theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.GroupHover(s.TextColor(cur.InkMuted)) }))
							fileIcon, _ := gitFileLookFor(name, isDir, pal.Peek())
							ui.Icon(fileIcon).Style(
								s.Width(13), s.Height(13), s.NoShrink(true),
								s.TextColor(func() s.Color {
									_, col := gitFileLookFor(name, isDir, pal.Get())
									return col
								}),
							)
							ui.Text(name).Style(
								s.FontSize(13), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									if itemMemo.Get().Status == 'D' {
										return s.Of(s.TextColor(s.Palette.TextMuted), s.Strikethrough(true))
									}
									return s.TextColor(s.Palette.Text)
								}),
							)
							faint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
							ui.Show(func() bool { return subTextFn() != "" }, func() {
								ui.Text(subTextFn).Style(s.FontSize(12), s.TextColor(faint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							}, func() {
								ui.Spacer()
							})
						})
					},
				})
				ui.Show(showActions, func() {
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
						kit.CopyIconButton(action.CopySpec{
							Key:           fmt.Sprintf("git-df-cp-%d-%s", tabID, rowKey),
							Label:         locales.GitDiffCopyPath,
							Tooltip:       locales.GitDiffCopyPath,
							CopiedTooltip: locales.GitDiffCopiedPath,
							Text:          func() string { return path },
							Copied:        copied,
							Size:          22,
							IconSize:      12,
							Radius:        pal.Peek().RBtn,
						})
						if extraActions != nil {
							extraActions()
						}
					})
				})
				ui.Show(showMeta, func() {
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
						buildGitReactiveStatRow(func() (int, int) {
							cur := itemMemo.Get()
							return cur.Added, cur.Removed
						}, true)
						buildGitStatusBadge(func() byte { return itemMemo.Get().Status })
					})
				})
			})
		})
		ui.Show(openMemo.Get, func() {
			a.buildGitDiffFileBody(tabID, st, rowKey, diffKey, path, itemMemo, openFn, canSplitFn, commentable, onEnsureLoad)
		})
	})
}

type gitDiffBodyKey struct {
	kind   uint8
	gen    int
	errTxt string
	size   int64
}

type gitDiffSyncKey struct {
	pal         theme.Palette // 仅非动画态保存完整色板；过渡期置零并按量化 DarkMix 步进
	darkMix     float32
	animating   bool
	canSplit    bool
	split       bool
	wrap        bool
	indicators  editor.DiffIndicators
	codeFont    editor.Font
	lineHeight  float32
	codeLight   string
	codeDark    string
	commentRev  uint64
	rawComRev   uint64
	activeDraft *diffCommentDraft
}

func buildGitDiffBodyKey(e *DiffEntry) gitDiffBodyKey {
	switch {
	case e == nil || e.Loading:
		return gitDiffBodyKey{kind: 0}
	case e.ErrText != "":
		return gitDiffBodyKey{kind: 1, gen: e.Gen, errTxt: e.ErrText}
	case e.IsDir:
		return gitDiffBodyKey{kind: 2, gen: e.Gen}
	case e.IsImage:
		return gitDiffBodyKey{kind: 3, gen: e.Gen, size: e.SizeBytes}
	case e.Binary:
		return gitDiffBodyKey{kind: 4, gen: e.Gen, size: e.SizeBytes}
	case e.DiffDoc == nil:
		return gitDiffBodyKey{kind: 5, gen: e.Gen}
	default:
		return gitDiffBodyKey{kind: 6, gen: e.Gen}
	}
}

func sameGitDiffSyncInputs(a, b gitDiffSyncKey) bool {
	a.pal, b.pal = theme.Palette{}, theme.Palette{}
	a.animating, b.animating = false, false
	return a == b
}

func (a *view) buildGitDiffFileBody(
	tabID int,
	st *TabState,
	rowKey, diffKey, path string,
	itemMemo *ui.Memo[gitutil.DiffItem],
	openFn func() bool,
	canSplitFn func() bool,
	commentable bool,
	onEnsureLoad func(),
) {
	pal := theme.Reader()
	panelRev := a.app.PanelSignals().GitRev
	bodyKeyMemo := ui.NewMemo(watchRev(panelRev, func() gitDiffBodyKey {
		return buildGitDiffBodyKey(st.DiffCache[diffKey])
	}))
	ui.Column().Key(fmt.Sprintf("git-df-body-%d-%s", tabID, rowKey)).Style(
		s.Width(s.Fill), s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.CodeBg })),
	).Children(func() {
		ui.DynamicOn(bodyKeyMemo.Get, func(bk gitDiffBodyKey) {
			entry := st.DiffCache[diffKey]
			if bk.kind == 0 && entry == nil && onEnsureLoad != nil {
				// 当已展开文件的 DiffCache 条目被 LRU 淘汰后再次滑入视口时，延后到 c.Post 按需自动重载，避免永久停在「加载中…」。
				a.scheduleGitDiffAutoReload(st, diffKey, openFn, onEnsureLoad)
			}
			if bk.kind == 3 && entry != nil {
				a.buildGitImageDiffBody(tabID, diffKey, itemMemo, entry)
				return
			}
			if bk.kind != 6 {
				buildGitDiffPlaceholderBody(bk, pal)
				return
			}
			if entry == nil || entry.DiffDoc == nil {
				return
			}
			a.mountGitDiffEditor(tabID, st, rowKey, diffKey, path, itemMemo, canSplitFn, commentable, entry)
		})
	})
}

func (a *view) scheduleGitDiffAutoReload(st *TabState, diffKey string, openFn func() bool, onEnsureLoad func()) {
	c := ui.Current()
	if c == nil {
		return
	}
	c.Post(func() {
		if st.disposed || !ui.Untrack(openFn) || st.DiffCache[diffKey] != nil {
			return
		}
		onEnsureLoad()
	})
}

func buildGitDiffPlaceholderBody(bk gitDiffBodyKey, pal ui.Reader[theme.Palette]) {
	ui.Box().Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(func() string {
			if bk.kind == 1 {
				return bk.errTxt
			}
			if bk.kind == 4 && bk.size > 0 {
				return locales.GitDiffBinarySized(kit.FormatByteSize(bk.size))
			}
			return [...]string{locales.GitDiffLoading(), "", locales.GitDiffUntrackedDir(), "", locales.GitDiffBinary(), locales.GitDiffNoLineDiff()}[bk.kind]
		}).Style(s.FontSize(12.5), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
			if bk.kind == 1 {
				return cur.Danger
			}
			return cur.InkFaint
		})))
	})
}

func (a *view) readGitDiffSyncKey(st *TabState, diffKey, path string, canSplitFn func() bool, commentable bool) gitDiffSyncKey {
	cur := theme.Reader().Get()
	key := gitDiffSyncKey{
		darkMix:    theme.QuantizedDarkMix(cur.DarkMix),
		animating:  cur.Animating,
		canSplit:   canSplitFn(),
		split:      a.app.Prefs.DiffSplit(),
		wrap:       a.app.Prefs.DiffWrapEnabled(),
		indicators: a.app.Prefs.DiffIndicators(),
		codeFont:   editor.Font{Family: a.app.ResolvedCodeFont(), Size: a.app.Prefs.CodeFontSizeValue()},
		lineHeight: a.app.Prefs.CodeLineHeightValue(),
		codeLight:  a.app.Prefs.CodeLightThemeID(),
		codeDark:   a.app.Prefs.CodeDarkThemeID(),
	}
	// 主题过渡动画期间仅按量化 DarkMix 步进同步，避免每帧对全部展开的 DiffView 触发 Relayout。
	if !cur.Animating {
		key.pal = cur
	}
	if !commentable {
		return key
	}
	root := filepath.Clean(strings.TrimSpace(st.Status.Root))
	if root == "" || root == "." {
		return key
	}
	scoped := scopedDiffCommentPath(diffKey, path)
	comments := a.diffComments()
	key.commentRev = comments.FileRev(root, scoped)
	if strings.HasPrefix(diffKey, "u:") && scoped != filepath.ToSlash(strings.TrimSpace(path)) {
		key.rawComRev = comments.FileRev(root, path)
	}
	if draft := a.diffDraftFor(root); draft != nil && draft.itemKey == diffKey && draft.repoRoot == root {
		key.activeDraft = draft
	}
	return key
}

func (a *view) mountGitDiffEditor(
	tabID int,
	st *TabState,
	rowKey, diffKey, path string,
	itemMemo *ui.Memo[gitutil.DiffItem],
	canSplitFn func() bool,
	commentable bool,
	entry *DiffEntry,
) {
	pal := theme.Reader()
	panelRev := a.app.PanelSignals().GitRev
	ds := &editor.DiffState{
		Old:          entry.DiffDoc.Old,
		New:          entry.DiffDoc.New,
		Inline:       editor.DiffInlineWordAlt,
		Indicators:   editor.DiffBars,
		ContextLines: 3,
		FitContent:   entry.Fit,
	}
	entry.attachDiff(ds)
	ui.OnCleanup(func() { entry.detachDiff(ds) })
	applyDS := func(curP theme.Palette, canSplit bool) {
		mode := editor.DiffUnified
		if canSplit && a.app.Prefs.DiffSplit() && !entry.OldEmpty && !entry.NewEmpty {
			mode = editor.DiffSplit
		}
		var th *editor.Theme
		if a.host.PlumeEditorTheme != nil {
			th = a.host.PlumeEditorTheme(curP, curP.CodeBg)
		}
		ds.Layout = mode
		ds.Wrap = a.app.Prefs.DiffWrapEnabled()
		ds.Indicators = a.app.Prefs.DiffIndicators()
		ds.Theme = th
		ds.Font = editor.Font{Family: a.app.ResolvedCodeFont(), Size: a.app.Prefs.CodeFontSizeValue()}
		ds.LineHeight = a.app.Prefs.CodeLineHeightValue()
		if commentable {
			a.wireGitDiffComments(tabID, st, gitutil.DiffItem{Key: diffKey, Path: path}, entry, ds)
		} else {
			ds.LineSelection = false
			ds.OnLineSelection = nil
			ds.OnGutterButton = nil
			ds.Annotations = nil
			ds.RenderAnnotation = nil
		}
		a.wireGitDiffHunkActions(tabID, st, diffKey, path, itemMemo.Peek().Status, entry, ds, commentable)
	}
	ui.Untrack(func() struct{} {
		applyDS(pal.Peek(), canSplitFn())
		return struct{}{}
	})
	firstSync := true
	ui.Watch(func() gitDiffSyncKey {
		_ = panelRev.Get()
		return a.readGitDiffSyncKey(st, diffKey, path, canSplitFn, commentable)
	}, func(curKey, prevKey gitDiffSyncKey) {
		if firstSync {
			firstSync = false
			return
		}
		// 仅刚进入动画态且量化 DarkMix 与其他输入均未变化时，跳过多余的首帧 Relayout。
		if curKey.animating && !prevKey.animating && sameGitDiffSyncInputs(curKey, prevKey) {
			return
		}
		applyDS(pal.Peek(), curKey.canSplit)
		kit.RefreshDiffState(ds)
	})
	if commentable {
		firstHunkStatus := true
		ui.Watch(func() bool {
			return itemMemo.Get().Status == 'M'
		}, func(isMod, _ bool) {
			if firstHunkStatus {
				firstHunkStatus = false
				return
			}
			status := byte(0)
			if isMod {
				status = 'M'
			}
			a.wireGitDiffHunkActions(tabID, st, diffKey, path, status, entry, ds, true)
			ds.Refresh()
		})
	}
	dvKey := fmt.Sprintf("git-dv-%d-%s-%d", tabID, rowKey, entry.Gen)
	if entry.Fit {
		kit.DiffView(ds).Key(dvKey).Style(s.Width(s.Fill))
		return
	}
	box := ui.Box().Key(dvKey+"-box").Style(s.Width(s.Fill), s.Height(420), s.Overflow(s.Clip))
	kit.GuardNestedEditorScroll(box, ds.ScrollY)
	box.Children(func() { kit.DiffView(ds).Key(dvKey).Style(s.Width(s.Fill), s.Height(s.Fill)) })
}

func (a *view) buildGitImageDiffBody(tabID int, diffKey string, itemMemo *ui.Memo[gitutil.DiffItem], entry *DiffEntry) {
	entry.mountedViews++
	ui.OnCleanup(func() {
		if entry.mountedViews > 0 {
			entry.mountedViews--
		}
	})
	status := itemMemo.Peek().Status
	mode, sz := diffstream.ImageDiffSideBySide, max(entry.SizeBytes, max(entry.NewSizeBytes, entry.OldSizeBytes))
	if status == 'A' || status == '?' {
		mode = diffstream.ImageDiffAfterOnly
	} else if status == 'D' {
		mode = diffstream.ImageDiffBeforeOnly
	}
	fallback := locales.GitDiffBinary
	if sz > 0 {
		szText := kit.FormatByteSize(sz)
		fallback = func() string { return locales.GitDiffBinarySized(szText) }
	}
	diffstream.ImageDiff(diffstream.ImageDiffSpec{
		Key: fmt.Sprintf("git-img-%d-%s-%d", tabID, diffKey, entry.Gen), Mode: mode,
		OldBmp: entry.OldImage, OldWidth: entry.OldImgW, OldHeight: entry.OldImgH, OldSizeBytes: entry.OldSizeBytes, OldTooLarge: entry.OldImageTooLarge,
		NewBmp: entry.NewImage, NewWidth: entry.NewImgW, NewHeight: entry.NewImgH, NewSizeBytes: entry.NewSizeBytes, NewTooLarge: entry.NewImageTooLarge,
		BeforeLabel: locales.GitP8ImageBefore, AfterLabel: locales.GitP8ImageAfter, EmptyLabel: locales.GitP8ImageEmpty,
		TooLargeLabel: locales.GitP8ImageTooLarge, BinaryFallbackText: fallback,
	})
}

func gitDiffStatRow(added, removed int, alignEnd bool) {
	diffstream.StatRow(added, removed, alignEnd)
}

func buildGitReactiveStatRow(read func() (int, int), alignEnd bool) {
	statMemo := ui.NewMemo(func() [2]int {
		a, r := read()
		return [2]int{a, r}
	})
	ui.Show(func() bool {
		st := statMemo.Get()
		return st[0] > 0 || st[1] > 0
	}, func() {
		attrs := []s.Attr{s.NoShrink(true), s.Align(s.Center), s.Gap(5)}
		if alignEnd {
			attrs = append(attrs, s.MinWidth(44), s.Justify(s.End), s.Gap(6))
		}
		ui.Row().Style(attrs...).Children(func() {
			ui.Show(func() bool { return statMemo.Get()[0] > 0 }, func() {
				ui.Text(func() string {
					return "+" + diffstream.FormatStatCount(statMemo.Get()[0])
				}).Style(
					s.Font("monospace"), s.FontSize(12), s.FontFeatures("tnum"),
					s.TextColor(s.Palette.Success), s.SingleLine(true),
				)
			})
			ui.Show(func() bool { return statMemo.Get()[1] > 0 }, func() {
				ui.Text(func() string {
					return "−" + diffstream.FormatStatCount(statMemo.Get()[1])
				}).Style(
					s.Font("monospace"), s.FontSize(12), s.FontFeatures("tnum"),
					s.TextColor(s.Palette.Danger), s.SingleLine(true),
				)
			})
		})
	}, func() {
		if alignEnd {
			ui.Box().Style(s.MinWidth(44), s.NoShrink(true))
		}
	})
}

func gitStatusBadgeGlyph(code byte) string {
	return cmp.Or(map[byte]string{'A': "A", '?': "U", 'D': "D", 'R': "R", '!': "!"}[code], "M")
}

func gitStatusBadgeColor(code byte, cur theme.Palette) (s.Color, float32) {
	switch code {
	case 'A', '?':
		return cur.Ok, 0.12
	case 'D':
		return cur.Danger, 0.12
	case 'R':
		return cur.Violet, 0.14
	case '!':
		return cur.Warning, 0.16
	default:
		return cur.Accent, 0.12
	}
}

func buildGitStatusBadge(readCode func() byte) {
	pal := theme.Reader()
	codeMemo := ui.NewMemo(readCode)
	ui.Show(func() bool { return codeMemo.Get() != 0 }, func() {
		ui.Box().Style(
			s.Width(18), s.Height(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				fg, alpha := gitStatusBadgeColor(codeMemo.Get(), cur)
				return s.Of(s.Radius(cur.RSM), s.Background(fg.Alpha(alpha)))
			}),
		).Tooltip(func() string {
			switch codeMemo.Get() {
			case 'A':
				return locales.GitDiffStatusAdded()
			case '?':
				return locales.GitDiffStatusUntracked()
			case 'D':
				return locales.GitDiffStatusDeleted()
			case 'R':
				return locales.GitDiffStatusRenamed()
			case '!':
				return locales.GitDiffStatusConflict()
			default:
				return locales.GitDiffStatusModified()
			}
		}).Children(func() {
			ui.Text(func() string { return gitStatusBadgeGlyph(codeMemo.Get()) }).Style(
				s.Font("monospace"), s.FontSize(11.5), s.FontWeight(500),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					fg, _ := gitStatusBadgeColor(codeMemo.Get(), cur)
					return fg
				})),
				s.SingleLine(true),
			)
		})
	})
}

// buildGitSectionBar 渲染通栏分区头（已暂存 / 未暂存），计数胶囊、分区增删统计与右侧动作均响应式更新。
func buildGitSectionBar(key string, label func() string, countFn func() int, statsFn func() (int, int), actions func()) {
	pal := theme.Reader()
	ui.Row().Key(key).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Height(32), s.Padding(0, 10, 0, 12), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Shell.MixOklab(cur.Card, 0.55)), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Text(label).Style(
			s.FontSize(12), s.FontWeight(500),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoShrink(true),
		)
		ui.Box().Style(s.MinWidth(18), s.Height(18), s.Padding(0, 5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RSM), s.Background(cur.Ink.Alpha(0.06))) }),
		).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("%d", countFn()) }).Style(
				s.FontSize(11.5), s.FontFeatures("tnum"),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.SingleLine(true),
			)
		})
		ui.Box().Style(s.Padding(0, 0, 0, 2), s.NoShrink(true)).Children(func() {
			buildGitReactiveStatRow(statsFn, false)
		})
		ui.Spacer().Style(s.MinWidth(4))
		if actions != nil {
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(actions)
		}
	})
}
