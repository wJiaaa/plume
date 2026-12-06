// view.go 提供富文本对话输入框组件入口 View、主题工厂 ComposerTheme 与键盘/高度/链接装配。
// 本文件仅依赖 mygo/ui、mygo/ui/richtext 与 theme.Palette，零业务层耦合。
package richinput

import (
	"strings"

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

// Options 配置富文本输入框的视觉参数、高度约束、词元高亮与键盘事件回调。
type Options struct {
	Key               string
	Label             string
	Placeholder       string
	FontSize          float32
	LineHeight        float32
	CodeFont          string
	CodeFontSize      float32
	MinLines          int
	MaxLines          int
	MaxHeight         float32
	PadTop            float32
	PadRight          float32
	PadBottom         float32
	PadLeft           float32
	AutoFocus         bool
	Handle            *ui.Handle
	TokenMatcher      TokenMatcher
	TokensVersion     int
	Chips             []InlineChip
	ChipsVersion      int
	OnChipClick       func(id string, rect ui.Rect)
	OnChipContextMenu func(id string, m *ui.Menu)
	OnKey             func(key ui.Key, mods ui.Modifiers) bool
	OnPasteImage      func() bool
	OnSubmit          func(later bool)
	Menu              func(m *ui.Menu)
	GhostSuggestion   string
	GhostHint         string
	OnAcceptGhost     func(suggestion string)
}

type pointerModState struct {
	down      ui.Modifiers
	up        ui.Modifiers
	composing bool
}

// ComposerTheme 根据全站语义色板与字号生成与旧版 composer.css 对齐的 richtext.Theme。
// 明暗代码块底色通过连续 p.DarkMix + theme.Lerp 插值，严禁布尔硬切。
func ComposerTheme(p theme.Palette, fontSize float32, codeFont string, codeFontSize float32) *richtext.Theme {
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	if codeFont == "" {
		codeFont = "monospace"
	}
	codeSize := float32(0.90)
	if codeFontSize > 0 {
		codeSize = codeFontSize / fontSize
	}
	h1 := richtext.HeadingStyle{
		Size:       (fontSize + 4) / fontSize,
		Weight:     600,
		Color:      p.Ink,
		Top:        0.06,
		Bottom:     0.04,
		LineHeight: 1.3,
	}
	h2 := richtext.HeadingStyle{
		Size:       (fontSize + 2) / fontSize,
		Weight:     600,
		Color:      p.Ink,
		Top:        0.06,
		Bottom:     0.04,
		LineHeight: 1.3,
	}
	h3 := richtext.HeadingStyle{
		Size:       1.0,
		Weight:     600,
		Color:      p.Ink,
		Top:        0.04,
		Bottom:     0.03,
		LineHeight: 1.3,
	}
	return &richtext.Theme{
		Text:                p.Ink,
		Muted:               p.InkFaint,
		Link:                p.Accent,
		Caret:               p.Ink,
		Selection:           p.Accent.Alpha(0.22),
		CodeFont:            codeFont,
		CodeSize:            codeSize,
		Code:                p.Ink,
		CodeBackground:      p.CardHover,
		CodeBlockBackground: p.Ink.Alpha(theme.Lerp(0.04, 0.05, p.DarkMix)),
		CodeBlockRadius:     0.43,
		CodeBlockPadding:    [2]float32{0.57, 0.28},
		Headings:            [6]richtext.HeadingStyle{h1, h2, h3, h3, h3, h3},
		Indent:              1.3,
		Marker:              p.InkFaint,
		Checkbox:            p.Accent,
		Checkmark:           p.OnAccent,
		QuoteBar:            p.Line,
		QuoteText:           p.InkMuted,
		QuoteBarWidth:       2,
		ParagraphSpacing:    0,
	}
}

// View 渲染自适应高度的富文本对话输入框并返回底层 richtext.EditorBase 元素（供查询 Focused/Changed）。
func View(c *ui.Context, st *State, value *string, p theme.Palette, opts Options) ui.Element {
	if st == nil {
		st = &State{}
	}
	fontSize := opts.FontSize
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	lineHeight := opts.LineHeight
	if lineHeight <= 0 {
		lineHeight = defaultLineHeight
	}
	minLines := opts.MinLines
	if minLines <= 0 {
		minLines = defaultMinLines
	}
	maxLines := opts.MaxLines
	if maxLines <= 0 {
		maxLines = defaultMaxLines
	}
	if maxLines < minLines {
		maxLines = minLines
	}
	lineH := fontSize * lineHeight
	minH := float32(minLines) * lineH
	maxH := float32(maxLines) * lineH
	if opts.MaxHeight > 0 {
		maxH = max(minH, min(maxH, opts.MaxHeight))
	}

	doc := st.EnsureDoc()
	availW := st.lastAvailW
	if wb := st.wrapHandle.Bounds(c); wb.W > 0 {
		availW = max(1, wb.W-opts.PadLeft-opts.PadRight)
	}
	st.rememberChipMetrics(availW, fontSize, lineHeight)
	if !st.initialized {
		st.SyncExternalWithChips(value, opts.Chips, availW, fontSize, lineHeight)
	}
	if len(opts.Chips) > 0 {
		st.SyncChipsInDoc(opts.Chips, false, availW, fontSize, lineHeight, value)
	}

	padX := min(opts.PadLeft, opts.PadRight)
	// MyGo richtext.resolve 将 Padding[1]==0 回退为默认 10px；用精确二进制极小值保留横向 padX（全宽与右滚动条槽），
	// 上下留白交由外层 wrap，使裁剪盒紧贴纯文本视口、滚动时不侵入顶部圆角边框或底部留白。
	const editorMinPadY float32 = 1.0 / 256.0
	useEditorPadX := padX > 0

	h := minH
	if ch, ok := doc.ContentHeight(); ok {
		if useEditorPadX {
			ch -= 2 * editorMinPadY
		}
		h = max(minH, min(ch, maxH))
		st.LastHeight = h
	} else if st.LastHeight >= minH && st.LastHeight <= maxH {
		h = st.LastHeight
	} else {
		st.LastHeight = h
	}
	// 订阅可见段落盒变化，使 richtext 在首帧绘制或内容增高后自动触发重排收敛。
	_ = doc.VisibleParagraphs()

	key := opts.Key
	if key == "" {
		key = "richinput"
	}
	resolvedCodeFont := opts.CodeFont
	if resolvedCodeFont == "" {
		resolvedCodeFont = "monospace"
	}
	svc := c.Services()

	wrap := ui.Box(c.Key(key + "-wrap")).FillWidth().Bind(&st.wrapHandle)
	if useEditorPadX {
		wrap.Padding(opts.PadTop, opts.PadRight-padX, opts.PadBottom, opts.PadLeft-padX)
	} else {
		wrap.Padding(opts.PadTop, opts.PadRight, opts.PadBottom, opts.PadLeft)
	}
	st.renderPalette = p
	st.drawnChips = st.drawnChips[:0]
	if !wrap.Hovered() && st.hoveredChipID != "" {
		st.hoveredChipID = ""
	}
	modState := ui.Local(wrap, "richinput-mods", func() pointerModState { return pointerModState{} })
	wrapBounds := st.wrapHandle.Bounds(c)
	wrap.ObserveInput(func(ev ui.InputEvent) {
		wx, wy := wrapBounds.X+ev.X, wrapBounds.Y+ev.Y
		switch ev.Kind {
		case ui.InputPointerDown:
			modState.down = ev.Mods
			modState.up = ev.Mods
			if ev.Button == 1 {
				if id, _, ok := st.hitChipAtWindowPoint(wx, wy); ok {
					st.contextChipID = id
				} else {
					st.contextChipID = ""
				}
			}
		case ui.InputPointerMove:
			nextHover := ""
			if id, _, ok := st.hitChipAtWindowPoint(wx, wy); ok {
				nextHover = id
			}
			if nextHover != st.hoveredChipID {
				st.hoveredChipID = nextHover
				svc.Invalidate()
			}
		case ui.InputPointerUp:
			modState.up = ev.Mods
		case ui.InputCompose, ui.InputText:
			updateIMEComposingFromEvent(modState, ev, svc)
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

	rtTheme := ComposerTheme(p, fontSize, resolvedCodeFont, opts.CodeFontSize)
	if useEditorPadX {
		rtTheme.Padding = [2]float32{padX, editorMinPadY}
	}

	var ed ui.Element
	var composing bool
	showGhost := canShowGhostSuggestion(doc, value, opts, modState.composing)
	effectivePlaceholder := opts.Placeholder
	if showGhost {
		effectivePlaceholder = ""
	}
	editorOpts := richtext.EditorOptions{
		Label:       opts.Label,
		Placeholder: effectivePlaceholder,
		Font:        ui.Font{Size: fontSize, LineHeight: lineHeight},
		Theme:       rtTheme,
		Menu:        resolvedMenu,
		OnKey: func(k ui.Key, mods ui.Modifiers) bool {
			if opts.OnKey != nil && opts.OnKey(k, mods) {
				return true
			}
			if k == ui.KeyTab && mods == 0 && !composing && !modState.composing && canShowGhostSuggestion(doc, value, opts, false) {
				return acceptGhostSuggestion(st, value, opts, availW, fontSize, lineHeight)
			}
			if (k == ui.KeyC || k == ui.KeyX) && mods == ui.Cmd && handleChipCopyOrCut(doc, svc, k == ui.KeyX) {
				return true
			}
			if k == ui.KeyV && mods == ui.Cmd && opts.OnPasteImage != nil && opts.OnPasteImage() {
				return true
			}
			if k == ui.KeyEnter && (mods == 0 || mods == ui.Cmd) && opts.OnSubmit != nil {
				st.SyncExternalWithChips(value, opts.Chips, availW, fontSize, lineHeight)
				opts.OnSubmit(mods == ui.Cmd)
				return true
			}
			if k == ui.KeyEnter && mods == ui.Shift {
				return handleShiftEnter(doc)
			}
			return false
		},
		OnCommand: func(name string) bool {
			if (name == "copy" || name == "cut") && handleChipCopyOrCut(doc, svc, name == "cut") {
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
			if (modState.down|modState.up)&ui.Cmd == 0 {
				return
			}
			if isAllowedLinkURL(url) {
				svc.OpenURL(url)
			}
		},
		Spans: func(paraIndex int, style richtext.ParagraphStyle, spans []ui.Span) []ui.Span {
			if len(spans) == 0 {
				syncIMEComposingFromEmptyDoc(modState, paraIndex, doc, "", svc)
				return spans
			}
			spans = normalizeChipObjectSpans(spans)
			if style.CodeBlock {
				return spans
			}
			// 删除线正文按旧版 composer.css（.plume-md-del）降为次级墨色，弱化已划掉文字的视觉权重。
			for i := range spans {
				if spans[i].Strikethrough && spans[i].Color.A == 0 {
					spans[i].Color = p.InkMuted
				}
			}
			var sb strings.Builder
			for _, s := range spans {
				sb.WriteString(s.Text)
			}
			text := sb.String()
			syncIMEComposingFromEmptyDoc(modState, paraIndex, doc, text, svc)
			if text == "" {
				return spans
			}
			var tokens []TokenSpan
			if opts.TokenMatcher != nil {
				tokens = append(tokens, opts.TokenMatcher(paraIndex, style, text)...)
			}
			tokens = append(tokens, FindMentionByteRanges(text)...)
			tokens = append(tokens, FindURLByteRanges(text)...)
			tokens = append(tokens, FindMarkdownSyntaxByteRanges(text)...)
			if len(tokens) == 0 {
				return spans
			}
			return ApplyTokenSpans(spans, tokens, resolvedCodeFont, p)
		},
		SpansVersion: opts.TokensVersion ^ (opts.ChipsVersion << 11) ^ (st.chipsLayoutGen << 3),
	}

	focusHandle := opts.Handle
	if focusHandle == nil {
		focusHandle = &st.editorHandle
	}
	wrap.Children(func() {
		// MyGo v0.10.0 的 e.Clip() 仅裁剪子节点而不裁剪 e.Draw(v.paint)，外包紧贴视口的裁剪盒防文本溢出。
		ui.Box(c.Key(key + "-clip")).FillWidth().Clip().Children(func() {
			if useEditorPadX {
				ed = richtext.Editor(c.Key(key), doc, editorOpts).
					Radius(0).Background(ui.Color{}).Border(0, ui.Color{}).MinHeight(0).
					FillWidth().Height(h + 2*editorMinPadY)
			} else {
				ed = richtext.EditorBase(c.Key(key), doc, editorOpts).FocusRing(false).FillWidth().Height(h)
			}
			if opts.AutoFocus {
				ed.AutoFocus()
			}
			ed.Bind(focusHandle)
		})
		if !ed.Focused() && modState.composing {
			modState.composing = false
		}
		composing = ed.Composing() || modState.composing
		if canShowGhostSuggestion(doc, value, opts, composing) {
			buildGhostSuggestionOverlay(c, key, p, opts, fontSize, lineHeight)
		} else if !composing && ed.Focused() {
			if hint := ActiveMarkdownSyntaxHint(doc); hint != "" {
				buildActiveSyntaxBadge(c, key, hint, p, opts.PadRight, opts.PadBottom)
			}
		}
	})
	if wrap.Pressed() && !ed.Focused() {
		focusHandle.Focus(c)
	}

	wasInSync := doc.Version() == st.LastDocVersion
	if ed.Changed() || !wasInSync {
		if TryConvertInlineLink(doc) {
			if wasInSync {
				st.SyncExternal(value)
			}
			c.Invalidate()
		}
	}
	return ed
}
