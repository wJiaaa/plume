// view.go 提供富文本对话输入框组件入口 View 与 MyGo 1.0 Retained 高度/双向同步/链接装配。
// 本文件仅依赖 mygo/ui、mygo/ui/richtext 与 theme.Palette，零业务层耦合。
package richinput

import (
	"cmp"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

const (
	defaultFontSize   float32 = 14
	defaultLineHeight float32 = 20.0 / 14.0
	defaultMinLines           = 2
	defaultMaxLines           = 8
)

// Options 配置富文本输入框的视觉参数、高度约束、响应式词元/芯片/幽灵建议与交互回调。
type Options struct {
	Key               string
	Label             func() string // 可选无障碍标签读取器（nil 视为空串；随语言切换零重建更新）
	Placeholder       func() string // 可选占位文案读取器（nil 视为空串；按列宽与运行态实时切换）
	FontSize          float32
	LineHeight        float32
	CodeFont          string
	CodeFontSize      float32
	MinLines          int
	MaxLines          int
	MaxHeight         func() float32 // 可选最大高度上限读取器（nil 或 <=0 回退 MaxLines 计算值）
	PadTop            float32
	PadRight          float32
	PadBottom         float32
	PadLeft           float32
	AutoFocus         bool
	Ref               *ui.Element // 持有挂载后的底层 richtext 编辑器元素
	TokenMatcher      TokenMatcher
	TokensVersion     func() int          // 可选响应式词元版本号
	Chips             func() []InlineChip // 可选响应式内联芯片清单
	ChipsVersion      func() int          // 可选响应式芯片版本号
	OnChipClick       func(id string, rect ui.Rect)
	OnChipContextMenu func(id string, m *ui.Menu)
	OnKey             func(key ui.Key, mods ui.Modifiers) bool
	OnComposeChange   func(preedit string) // 可选 IME 预编辑文本变更回调（空串表示退出组合态）
	OnPasteImage      func() bool
	OnSubmit          func(later bool)
	Menu              func(m *ui.Menu)
	GhostSuggestion   func() string // 可选响应式幽灵建议文案
	GhostHint         func() string // 可选幽灵提示文案读取器（nil 或空白回退 "Tab"）
	OnAcceptGhost     func(suggestion string)
}

// View 渲染自适应高度的富文本对话输入框并返回底层 richtext 编辑器元素。
func View(st *State, value *ui.Signal[string], pal ui.Reader[theme.Palette], opts Options) ui.Element {
	c := ui.Current()
	if st == nil {
		st = &State{}
	}
	if pal == nil {
		pal = theme.Reader()
	}
	fontSize := opts.FontSize
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	lineHeight := opts.LineHeight
	if lineHeight <= 0 {
		lineHeight = defaultLineHeight
	}
	minLines := max(1, opts.MinLines)
	if opts.MinLines <= 0 {
		minLines = defaultMinLines
	}
	maxLines := opts.MaxLines
	if maxLines <= 0 {
		maxLines = defaultMaxLines
	}
	maxLines = max(maxLines, minLines)
	lineH := fontSize * lineHeight
	minH := float32(minLines) * lineH
	lineMaxH := float32(maxLines) * lineH
	initMaxH := ui.Untrack(func() float32 { return opts.maxHeight(minH, lineMaxH) })

	doc := st.EnsureDoc()
	st.ensureSignals()
	st.viewGen++
	myViewGen := st.viewGen
	st.imeGen++
	if st.Composing() || st.PreeditText() != "" {
		mountGen := st.imeGen
		c.Post(func() {
			if st.viewGen == myViewGen && st.imeGen == mountGen {
				st.setIMEPreedit("")
			}
		})
	}
	initPal := pal.Peek()
	st.renderPalette = initPal

	initAvailW := st.lastAvailW
	st.rememberChipMetrics(initAvailW, fontSize, lineHeight)
	initChips := ui.Untrack(opts.chips)
	var pendingInitSync bool
	ui.Untrack(func() struct{} {
		if !st.initialized {
			var initVal string
			if value != nil {
				initVal = value.Peek()
			}
			st.SyncExternalWithChips(&initVal, initChips, initAvailW, fontSize, lineHeight)
		}
		if len(initChips) > 0 {
			var syncVal string
			if value != nil {
				syncVal = value.Peek()
			}
			if st.SyncChipsInDoc(initChips, false, initAvailW, fontSize, lineHeight, &syncVal) && value != nil && value.Peek() != syncVal {
				pendingInitSync = true
			}
		}
		return struct{}{}
	})
	if pendingInitSync && value != nil {
		c.Post(func() {
			if st.viewGen != myViewGen {
				return
			}
			if value.Peek() != st.LastSyncedMD {
				value.Set(st.LastSyncedMD)
			}
		})
	}

	padX := min(opts.PadLeft, opts.PadRight)
	// MyGo richtext.resolve 将 Padding[1]==0 回退为默认 10px；用精确二进制极小值保留横向 padX（全宽与右滚动条槽），
	// 上下留白交由外层 wrap，使裁剪盒紧贴纯文本视口、滚动时不侵入顶部圆角边框或底部留白。
	const editorMinPadY float32 = 1.0 / 256.0
	useEditorPadX := padX > 0

	initH := minH
	if st.LastHeight >= minH && st.LastHeight <= initMaxH {
		initH = st.LastHeight
	} else {
		st.LastHeight = initH
	}
	heightSig := ui.NewSignal(initH)
	composingSig := st.composingSig
	st.onComposeChange = opts.OnComposeChange
	hoverChipRev := ui.NewSignal(0)
	themeRev := ui.NewSignal(0)

	key := cmp.Or(opts.Key, "richinput")
	resolvedCodeFont := cmp.Or(opts.CodeFont, "monospace")

	var wrap, ed ui.Element
	var modsDown, modsUp ui.Modifiers
	curMaxH := initMaxH
	heightPostPending := false

	currentAvailW := func() float32 {
		if wrap.Valid() {
			if wb := wrap.Bounds(); wb.W > 0 {
				w := max(float32(1), wb.W-opts.PadLeft-opts.PadRight)
				st.rememberChipMetrics(w, fontSize, lineHeight)
				return w
			}
		}
		return st.lastAvailW
	}

	syncDocToValue := func() {
		ver := ui.Untrack(doc.Version)
		if ver == st.LastDocVersion {
			if value != nil && st.initialized && value.Peek() != st.LastSyncedMD {
				value.Set(st.LastSyncedMD)
			}
			return
		}
		st.pruneDrawnChips()
		md := SerializeMarkdown(ui.Untrack(doc.Text))
		st.LastSyncedMD = md
		st.LastDocVersion = ver
		st.initialized = true
		if value != nil && value.Peek() != md {
			value.Set(md)
		}
	}

	syncHeightNow := func() {
		ch, ok := doc.ContentHeight()
		if !ok {
			return
		}
		if useEditorPadX {
			ch -= 2 * editorMinPadY
		}
		next := max(minH, min(ch, curMaxH))
		st.LastHeight = next
		if math.Abs(float64(next-heightSig.Peek())) > 0.5 {
			heightSig.Set(next)
		}
	}

	wrapPad := s.Padding(opts.PadTop, opts.PadRight, opts.PadBottom, opts.PadLeft)
	if useEditorPadX {
		wrapPad = s.Padding(opts.PadTop, opts.PadRight-padX, opts.PadBottom, opts.PadLeft-padX)
	}
	wrap = ui.Box().Key(key+"-wrap").Ref(&wrap).Ref(&st.wrapEl).Style(s.Width(s.Fill), wrapPad)
	wireWrapInteractions(st, wrap, &ed, hoverChipRev, &modsDown, &modsUp)
	wrap.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		ch, ok := doc.ContentHeight()
		if !ok {
			return
		}
		if useEditorPadX {
			ch -= 2 * editorMinPadY
		}
		next := max(minH, min(ch, curMaxH))
		st.LastHeight = next
		if !heightPostPending && math.Abs(float64(next-heightSig.Peek())) > 0.5 {
			heightPostPending = true
			c.Post(func() {
				heightPostPending = false
				if st.viewGen != myViewGen {
					return
				}
				heightSig.Set(next)
			})
		}
	})

	menuFn := opts.Menu
	if menuFn == nil {
		menuFn = func(m *ui.Menu) { m.EditItems() }
	}
	resolvedMenu := func(m *ui.Menu) {
		if st.contextChipID != "" && opts.OnChipContextMenu != nil {
			opts.OnChipContextMenu(st.contextChipID, m)
			return
		}
		menuFn(m)
	}

	var rtTheme *richtext.Theme
	if theme.IsBound() {
		rtTheme = LiveComposerTheme(fontSize, resolvedCodeFont, opts.CodeFontSize)
	} else {
		rtTheme = ComposerTheme(initPal, fontSize, resolvedCodeFont, opts.CodeFontSize)
	}
	if useEditorPadX {
		rtTheme.Padding = [2]float32{padX, editorMinPadY}
	}
	type spansVerKey struct{ tokens, chips, stChips, hover, theme int }
	var lastSpansKey spansVerKey
	spansMonVer := 0

	editorOpts := richtext.EditorOptions{
		FontSize: fontSize, LineHeight: lineHeight,
		Theme: rtTheme, Menu: resolvedMenu,
		OnChange: func() {
			_ = TryConvertInlineLink(doc)
			syncDocToValue()
			syncHeightNow()
		},
		OnKey: func(k ui.Key, mods ui.Modifiers) bool {
			return handleEditorKey(c, st, doc, value, composingSig, opts, currentAvailW, fontSize, lineHeight, syncDocToValue, k, mods)
		},
		OnCommand: func(name string) bool {
			if (name == "copy" || name == "cut") && handleChipCopyOrCut(doc, c, name == "cut") {
				syncDocToValue()
				return true
			}
			return name == "paste" && opts.OnPasteImage != nil && opts.OnPasteImage()
		},
		OnLink: func(url string) {
			if id, ok := strings.CutPrefix(url, chipLinkPrefix); ok {
				if opts.OnChipClick != nil {
					opts.OnChipClick(id, st.chipRectByID(id))
				}
				return
			}
			if (modsDown|modsUp)&ui.Cmd != 0 && isAllowedLinkURL(url) {
				c.OpenURL(url)
			}
		},
		Spans: func(paraIndex int, pStyle richtext.ParagraphStyle, spans []ui.Span) []ui.Span {
			return styleEditorSpans(c, doc, st, initPal, pal.Peek(), resolvedCodeFont, opts.TokenMatcher, paraIndex, pStyle, spans)
		},
		SpansVersion: func() int {
			cur := spansVerKey{opts.tokensVersion(), opts.chipsVersion(), st.chipsVersion(), hoverChipRev.Get(), themeRev.Get()}
			if cur != lastSpansKey {
				lastSpansKey = cur
				spansMonVer++
			}
			return spansMonVer
		},
	}

	wrap.Children(func() {
		ui.Box().Key(key+"-clip").Style(s.Width(s.Fill), s.Overflow(s.Clip)).Children(func() {
			if useEditorPadX {
				ed = richtext.Editor(doc, editorOpts).Key(key).Style(
					s.Radius(0), s.Background(s.Transparent), s.BorderWidth(0), s.MinHeight(0),
					s.Width(s.Fill),
					s.Height(func() s.Length { return s.Px(heightSig.Get() + 2*editorMinPadY) }),
				)
			} else {
				ed = richtext.EditorBase(doc, editorOpts).Key(key).FocusRing(false).Style(
					s.Width(s.Fill),
					s.Height(func() s.Length { return s.Px(heightSig.Get()) }),
				)
			}
			if opts.Label != nil {
				ed.Label(opts.Label)
			}
			if opts.AutoFocus {
				ed.AutoFocus()
			}
			ed.Ref(&st.editorEl)
			if opts.Ref != nil {
				ed.Ref(opts.Ref)
			}
			// 严禁覆写 ed.OnFocus：MyGo 1.0 Element.OnFocus 为单槽覆盖，会冲掉 richtext.Editor 内置的焦点与光标闪烁回调。
			ui.Watch(ed.Focused, func(in, _ bool) {
				if st.viewGen != myViewGen {
					return
				}
				if !in && (composingSig.Peek() || st.PreeditText() != "") {
					st.setIMEPreedit("")
				}
			})
		})

		ui.Show(func() bool {
			return canShowGhostOrPlaceholder(doc, value, opts, composingSig.Get())
		}, func() {
			buildGhostSuggestionOverlay(key, pal, opts, fontSize, lineHeight)
		})

		ui.Show(func() bool {
			return !composingSig.Get() && !canShowGhostSuggestion(doc, value, opts, false) &&
				ed.Focused() && ActiveMarkdownSyntaxHint(doc) != ""
		}, func() {
			buildActiveSyntaxBadge(key, func() string { return ActiveMarkdownSyntaxHint(doc) }, pal, opts.PadRight, opts.PadBottom)
		})
	})

	// 响应式监听主题、外部字符串、文档版本、芯片清单与容器尺寸变化。
	theme.WatchOn(pal, func(next, _ theme.Palette) {
		st.renderPalette = next
		themeRev.Set(themeRev.Peek() + 1)
	})
	if value != nil {
		ui.Watch(value.Get, func(next, _ string) {
			if next != st.LastSyncedMD {
				st.SetMarkdownWithChips(next, nil, ui.Untrack(opts.chips), currentAvailW(), fontSize, lineHeight)
				syncHeightNow()
			}
		})
	}
	type docHeightKey struct {
		ver  uint64
		maxH float32
	}
	ui.Watch(func() docHeightKey {
		return docHeightKey{ver: doc.Version(), maxH: opts.maxHeight(minH, lineMaxH)}
	}, func(next, _ docHeightKey) {
		curMaxH = next.maxH
		syncDocToValue()
		syncHeightNow()
	})
	ui.Watch(st.chipsVersion, func(_, _ int) {
		if value != nil && st.initialized && value.Peek() != st.LastSyncedMD {
			value.Set(st.LastSyncedMD)
		}
	})
	if opts.Chips != nil || opts.ChipsVersion != nil {
		type chipsSyncKey struct {
			ver, count, availW int
		}
		wrapSize := wrap.Size()
		ui.Watch(func() chipsSyncKey {
			w := int(math.Round(float64(wrapSize.Get().Width)))
			chips := opts.chips()
			return chipsSyncKey{ver: opts.chipsVersion(), count: len(chips), availW: w}
		}, func(_, _ chipsSyncKey) {
			chips := ui.Untrack(opts.chips)
			if len(chips) > 0 {
				var out string
				if value != nil {
					out = value.Peek()
				}
				if st.SyncChipsInDoc(chips, false, currentAvailW(), fontSize, lineHeight, &out) && value != nil && value.Peek() != out {
					value.Set(out)
				}
			}
		})
	}
	ui.OnCleanup(func() { st.detachView(c, myViewGen) })
	return ed
}
