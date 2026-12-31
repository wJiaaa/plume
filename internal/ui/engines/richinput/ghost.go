// ghost.go 实现输入框空态下的幽灵建议层、占位符兜底、选项访问器以及外层指针/IME/键盘交互分发。
package richinput

import (
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func canShowGhostSuggestion(doc *richtext.Document, value *ui.Signal[string], opts Options, composing bool) bool {
	if composing {
		return false
	}
	if strings.TrimSpace(opts.ghostSuggestion()) == "" {
		return false
	}
	if value != nil && value.Get() != "" {
		return false
	}
	if doc != nil {
		_ = doc.Version()
		return doc.Text().Len() == 0
	}
	return true
}

func (o Options) placeholder() string {
	if o.Placeholder != nil {
		return o.Placeholder()
	}
	return ""
}

func canShowGhostOrPlaceholder(doc *richtext.Document, value *ui.Signal[string], opts Options, composing bool) bool {
	if composing {
		return false
	}
	if value != nil && value.Get() != "" {
		return false
	}
	if doc != nil {
		_ = doc.Version()
		if doc.Text().Len() != 0 {
			return false
		}
	}
	if strings.TrimSpace(opts.ghostSuggestion()) != "" {
		return true
	}
	return strings.TrimSpace(opts.placeholder()) != ""
}

func (o Options) ghostHint() string {
	if o.GhostHint != nil {
		if hint := strings.TrimSpace(o.GhostHint()); hint != "" {
			return hint
		}
	}
	return "Tab"
}

func buildGhostSuggestionOverlay(key string, pal ui.Reader[theme.Palette], opts Options, fontSize, lineHeight float32) {
	c := ui.Current()
	if pal == nil {
		pal = theme.Reader()
	}
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ghostMemo := ui.NewMemo(func() string { return strings.TrimSpace(opts.ghostSuggestion()) })
	hasGhostMemo := ui.NewMemo(func() bool { return ghostMemo.Get() != "" })
	ghostFadeSpec := ui.Animation{Duration: 110 * time.Millisecond, Ease: theme.EasePlumeOut, NonMotion: true}
	ghostAlpha := ui.NewAnimated(float32(1), ghostFadeSpec)
	prevGhost := ui.Untrack(ghostMemo.Get)
	ghostMounted := false
	c.Post(func() { ghostMounted = true })
	ui.Watch(ghostMemo.Get, func(next, _ string) {
		changed := next != prevGhost
		prevGhost = next
		if !changed || next == "" || !ghostMounted {
			return
		}
		if pal.Peek().Reduced {
			ghostAlpha.Jump(1)
			return
		}
		ghostAlpha.Jump(0.15)
		ghostAlpha.Animate(1, ghostFadeSpec)
	})
	row := ui.Row().Key(key+"-ghost").Style(
		s.Position(s.Absolute),
		s.Top(opts.PadTop), s.Left(opts.PadLeft), s.Right(opts.PadRight),
		s.Align(s.Center), s.Gap(theme.Space8),
	).IgnoreInput(true)
	ui.Watch(func() [2]string {
		return [2]string{ghostMemo.Get(), strings.TrimSpace(opts.placeholder())}
	}, func(_, _ [2]string) {
		if row.Valid() {
			row.Repaint()
		}
	})
	row.Children(func() {
		ui.Show(hasGhostMemo.Get, func() {
			ui.Row().Key(key+"-ghost-fade").Style(
				s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space8),
				ui.LiveOpacity(ghostAlpha),
			).Children(func() {
				ui.Text(ghostMemo.Get).Style(
					s.FontSize(fontSize), s.LineHeight(lineHeight),
					s.TextColor(faintCol),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				).Unselectable()
				ui.Box().Style(
					s.Height(18), s.Padding(0, 5), s.BorderWidth(1),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RXS),
							s.BorderColor(cur.LineSoft),
							s.Background(cur.Card.Alpha(theme.Lerp(0.65, 0.55, cur.DarkMix))),
						)
					}),
				).Children(func() {
					ui.Text(opts.ghostHint).Style(
						s.FontSize(theme.FontMicro),
						s.TextColor(faintCol),
						s.SingleLine(true),
					).Unselectable()
				})
			})
		}, func() {
			lineH := fontSize * lineHeight
			attr := s.Of(s.FontSize(fontSize), s.LineHeight(lineHeight), s.SingleLine(true), s.Ellipsis("…"))
			ph := ui.Box().Key(key+"-placeholder").Style(s.Grow(1), s.MinWidth(0), s.Height(lineH), s.Overflow(s.Clip))
			theme.RepaintOn(ph, pal)
			// 占位文案切换（空闲 ↔ 生成态等）复用幽灵建议的淡入节奏：先跳到 0.15 再动画到 1，
			// 避免文案瞬间整行替换的生硬感；NonMotion 淡入在减弱动效下也安全。
			phAlpha := ui.NewAnimated(float32(1), ghostFadeSpec)
			// Draw 内只允许 Peek 读信号（mygo vet 约束），由 Watch 在动画逐帧驱动原位重绘。
			ui.Watch(phAlpha.Get, func(_, _ float32) {
				if ph.Valid() {
					ph.Repaint()
				}
			})
			prevPh := ui.Untrack(func() string { return strings.TrimSpace(opts.placeholder()) })
			phMounted := false
			c.Post(func() { phMounted = true })
			ui.Watch(func() [2]string {
				_ = pal.Get()
				return [2]string{ghostMemo.Get(), strings.TrimSpace(opts.placeholder())}
			}, func(_, nextPair [2]string) {
				if ph.Valid() {
					ph.Repaint()
				}
				if nextPair[1] != prevPh {
					prevPh = nextPair[1]
					if phMounted && nextPair[1] != "" {
						phAlpha.Jump(0.15)
						phAlpha.Animate(1, ghostFadeSpec)
					}
				}
			})
			ph.Draw(func(painter *ui.Painter, r ui.Rect) {
				// 幽灵跟进建议与占位符严格互斥：只要当前存在幽灵建议词立即短路禁绘，杜绝切会话瞬间双层叠字。
				if ghostMemo.Peek() != "" || strings.TrimSpace(ui.Untrack(opts.ghostSuggestion)) != "" {
					return
				}
				text := strings.TrimSpace(ui.Untrack(opts.placeholder))
				if r.W > 0 && text != "" {
					painter.Text(c.ShapeText(text, attr, r.W), r.X, r.Y, pal.Peek().InkFaint.Alpha(phAlpha.Peek()))
				}
			})
		})
	})
}

func acceptGhostSuggestion(st *State, value *ui.Signal[string], opts Options, availW, fontSize, lineHeight float32) bool {
	sug := strings.TrimSpace(opts.ghostSuggestion())
	if sug == "" {
		return false
	}
	if opts.OnAcceptGhost != nil {
		opts.OnAcceptGhost(sug)
		return true
	}
	var out string
	st.ReplaceMarkdownWithChips(sug, &out, opts.chips(), availW, fontSize, lineHeight)
	st.SetCaretEnd()
	if value != nil && value.Peek() != out {
		value.Set(out)
	}
	return true
}

func (s *State) setIMEPreedit(preedit string) {
	if s == nil {
		return
	}
	s.ensureSignals()
	s.imeGen++
	composing := preedit != ""
	changed := false
	if s.preeditSig.Peek() != preedit {
		s.preeditSig.Set(preedit)
		changed = true
	}
	if s.composingSig.Peek() != composing {
		s.composingSig.Set(composing)
		changed = true
	}
	if changed && s.onComposeChange != nil {
		s.onComposeChange(preedit)
	}
}

func (s *State) detachView(c *ui.Context, viewGen uint64) {
	if s == nil || s.viewGen != viewGen {
		return
	}
	s.wrapEl = ui.Element{}
	s.editorEl = ui.Element{}
	s.onComposeChange = nil
	s.imeGen++
	if c != nil && (s.Composing() || s.PreeditText() != "") {
		gen := s.imeGen
		c.Post(func() {
			if s.viewGen == viewGen && s.imeGen == gen {
				s.setIMEPreedit("")
			}
		})
	}
}

func updateIMEComposingFromEvent(st *State, ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputCompose:
		st.setIMEPreedit(ev.Text)
	case ui.InputText:
		if st.Composing() || st.PreeditText() != "" {
			st.setIMEPreedit("")
		}
	}
}

func runeByteOffset(str string, runeIdx int) int {
	if runeIdx <= 0 {
		return 0
	}
	for i := range str {
		if runeIdx == 0 {
			return i
		}
		runeIdx--
	}
	return len(str)
}

type imeCaretCache struct {
	doc       *richtext.Document
	ver       uint64
	anchor    int
	caret     int
	selLo     int
	selHi     int
	ps        int
	pe        int
	caretPara int
}

type imeDocMeta struct {
	ver    uint64
	anchor int
	caret  int
}

type imeDocSnap struct {
	text   richtext.Text
	anchor int
	caret  int
}

// paragraphIndexAt 在零分配前提下定位范围 [ps, pe) 的段落在 t 中的 0-based 序号。
// 首段、末段及末尾空行前一段直接 O(1) 返回；其余段按距文首/文末较近一端推进 ParagraphRange，避免复制前缀文本。
func paragraphIndexAt(t richtext.Text, ps, pe int) int {
	if ps <= 0 {
		return 0
	}
	n := t.Len()
	total := t.ParagraphCount()
	if pe >= n {
		return total - 1
	}
	if pe+1 == n && total >= 2 {
		return total - 2
	}
	if ps < n/2 {
		idx := 0
		for pos := 0; pos < ps; idx++ {
			_, end := t.ParagraphRange(pos)
			pos = end + 1
		}
		return idx
	}
	idx := total - 1
	for pos := n; idx > 0; idx-- {
		start, _ := t.ParagraphRange(pos)
		if start <= ps {
			return idx
		}
		pos = start - 1
	}
	return 0
}

// textEqualsRange 逐 run 对比 t[ps:pe] 与展示文本，常规无 IME 组合态路径零字符串分配。
func textEqualsRange(t richtext.Text, ps, pe int, text string) bool {
	if ps >= pe {
		return text == ""
	}
	off := 0
	for _, run := range t.Runs(ps, pe) {
		end := off + len(run.Text)
		if end > len(text) || text[off:end] != run.Text {
			return false
		}
		off = end
	}
	return off == len(text)
}

func paragraphPlainText(t richtext.Text, ps, pe int) string {
	if ps >= pe {
		return ""
	}
	var sb strings.Builder
	for _, run := range t.Runs(ps, pe) {
		sb.WriteString(run.Text)
	}
	return sb.String()
}

func detectParagraphIMEComposeInCaretPara(t richtext.Text, selLo, selHi, caret, ps, pe int, text string) (preedit string, compStart, compEnd int, inCaretPara bool) {
	if textEqualsRange(t, ps, pe, text) {
		return "", 0, 0, true
	}
	docLine := paragraphPlainText(t, ps, pe)
	// 带选区起拼时，预编辑串会替换段内 [selLo, min(selHi, pe)) 选区，基准行可能比原 docLine 更短。
	baseLine := docLine
	insRune := caret - ps
	if selHi > selLo {
		loOff := runeByteOffset(docLine, selLo-ps)
		hiOff := runeByteOffset(docLine, min(selHi, pe)-ps)
		baseLine = docLine[:loOff] + docLine[hiOff:]
		insRune = selLo - ps
	}
	if len(text) > len(baseLine) {
		ins := runeByteOffset(baseLine, insRune)
		if strings.HasPrefix(text, baseLine[:ins]) && strings.HasSuffix(text, baseLine[ins:]) {
			end := len(text) - (len(baseLine) - ins)
			if end > ins {
				return text[ins:end], ins, end, true
			}
		}
		pLen, sLen := 0, 0
		for pLen < len(baseLine) && pLen < len(text) {
			r1, s1 := utf8.DecodeRuneInString(baseLine[pLen:])
			r2, s2 := utf8.DecodeRuneInString(text[pLen:])
			if r1 != r2 || s1 != s2 {
				break
			}
			pLen += s1
		}
		for sLen < len(baseLine)-pLen && sLen < len(text)-pLen {
			r1, s1 := utf8.DecodeLastRuneInString(baseLine[:len(baseLine)-sLen])
			r2, s2 := utf8.DecodeLastRuneInString(text[:len(text)-sLen])
			if r1 != r2 || s1 != s2 {
				break
			}
			sLen += s1
		}
		if end := len(text) - sLen; end > pLen {
			return text[pLen:end], pLen, end, true
		}
	}
	return "", 0, 0, true
}

// detectParagraphIMECompose 对比光标所在段已上屏文档文本与展示文本，精准识别任意非空文档（含带选区起拼）中的 IME 预编辑区间。
func detectParagraphIMECompose(doc *richtext.Document, paraIndex int, text string) (preedit string, compStart, compEnd int, inCaretPara bool) {
	if doc == nil {
		return "", 0, 0, false
	}
	snap := ui.Untrack(func() imeDocSnap {
		a, c := doc.Selection()
		return imeDocSnap{text: doc.Text(), anchor: a, caret: c}
	})
	t := snap.text
	anchor := max(0, min(snap.anchor, t.Len()))
	caret := max(0, min(snap.caret, t.Len()))
	selLo, selHi := min(anchor, caret), max(anchor, caret)
	ps, pe := t.ParagraphRange(selLo)
	if paraIndex != paragraphIndexAt(t, ps, pe) {
		return "", 0, 0, false
	}
	return detectParagraphIMEComposeInCaretPara(t, selLo, selHi, caret, ps, pe, text)
}

func syncIMEComposingFromParagraph(c *ui.Context, st *State, paraIndex int, doc *richtext.Document, text string) (compStart, compEnd int, hasCompose bool) {
	if st == nil || doc == nil {
		return 0, 0, false
	}
	meta := ui.Untrack(func() imeDocMeta {
		a, car := doc.Selection()
		return imeDocMeta{ver: doc.Version(), anchor: a, caret: car}
	})
	cache := &st.imeCaret
	var t richtext.Text
	hasText := false
	if cache.doc != doc || cache.ver != meta.ver || cache.anchor != meta.anchor || cache.caret != meta.caret {
		t = ui.Untrack(doc.Text)
		hasText = true
		n := t.Len()
		anchor := max(0, min(meta.anchor, n))
		caret := max(0, min(meta.caret, n))
		selLo, selHi := min(anchor, caret), max(anchor, caret)
		ps, pe := t.ParagraphRange(selLo)
		*cache = imeCaretCache{
			doc:       doc,
			ver:       meta.ver,
			anchor:    meta.anchor,
			caret:     meta.caret,
			selLo:     selLo,
			selHi:     selHi,
			ps:        ps,
			pe:        pe,
			caretPara: paragraphIndexAt(t, ps, pe),
		}
	}
	if paraIndex != cache.caretPara {
		return 0, 0, false
	}
	if !hasText {
		t = ui.Untrack(doc.Text)
	}
	preedit, start, end, inCaretPara := detectParagraphIMEComposeInCaretPara(
		t, cache.selLo, cache.selHi, max(0, min(cache.caret, t.Len())), cache.ps, cache.pe, text,
	)
	if !inCaretPara {
		return 0, 0, false
	}
	if c != nil && st.PreeditText() != preedit {
		want, gen := preedit, st.imeGen
		c.Post(func() {
			// 若期间已收到新的同步 InputCompose/InputText 事件，放弃过期的异步回写防止乱序清空组合态。
			if st.imeGen == gen && st.PreeditText() != want {
				st.setIMEPreedit(want)
			}
		})
	}
	return start, end, end > start
}

func (o Options) tokensVersion() int {
	if o.TokensVersion != nil {
		return o.TokensVersion()
	}
	return 0
}

func (o Options) chips() []InlineChip {
	if o.Chips != nil {
		return o.Chips()
	}
	return nil
}

func (o Options) chipsVersion() int {
	if o.ChipsVersion != nil {
		return o.ChipsVersion()
	}
	return 0
}

func (o Options) ghostSuggestion() string {
	if o.GhostSuggestion != nil {
		return o.GhostSuggestion()
	}
	return ""
}

func (o Options) maxHeight(minH, lineMaxH float32) float32 {
	if o.MaxHeight != nil {
		if mh := o.MaxHeight(); mh > 0 {
			return max(minH, min(lineMaxH, mh))
		}
	}
	return lineMaxH
}

func wireWrapInteractions(
	st *State,
	wrap ui.Element,
	ed *ui.Element,
	hoverChipRev *ui.Signal[int],
	modsDown, modsUp *ui.Modifiers,
	onChipRightClick func(id string, pt ui.Point),
) {
	c := ui.Current()
	wrap.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			*modsDown, *modsUp = ev.Mods, ev.Mods
			if ev.Button == 1 || (runtime.GOOS == "darwin" && ev.Button == 0 && ev.Mods == ui.Ctrl) {
				wb := wrap.Bounds()
				if id, _, ok := st.hitChipAtWindowPoint(wb.X+ev.X, wb.Y+ev.Y); ok {
					st.contextChipID = id
					if onChipRightClick != nil {
						pt := ui.Point{X: wb.X + ev.X, Y: wb.Y + ev.Y}
						if c != nil {
							// 因为 ObserveInput 处于本次 InputPointerDown 的早于 press/watchPresses 阶段，
							// 同步挂载 overlay.Popover 会被同一次按下触发的 OnPressOutside 立刻关闭，所以延后投递。
							c.Post(func() {
								if wrap.Valid() {
									onChipRightClick(id, pt)
								}
							})
						} else {
							onChipRightClick(id, pt)
						}
					}
				} else {
					st.contextChipID = ""
				}
			}
		case ui.InputPointerUp:
			*modsUp = ev.Mods
		case ui.InputCompose, ui.InputText:
			updateIMEComposingFromEvent(st, ev)
		}
	})
	wrap.OnPointerMove(func(x, y float32) {
		wb := wrap.Bounds()
		nextHover, nextRect := "", ui.Rect{}
		if id, rect, ok := st.hitChipAtWindowPoint(wb.X+x, wb.Y+y); ok {
			nextHover, nextRect = id, rect
		}
		if nextHover != st.hoveredChipID || !sameChipRect(nextRect, st.hoveredChipRect) {
			st.hoveredChipID = nextHover
			st.hoveredChipRect = nextRect
			hoverChipRev.Set(hoverChipRev.Peek() + 1)
		}
	})
	wrap.OnHover(func(in bool) {
		if !in && (st.hoveredChipID != "" || st.hoveredChipRect.W > 0) {
			st.hoveredChipID = ""
			st.hoveredChipRect = ui.Rect{}
			hoverChipRev.Set(hoverChipRev.Peek() + 1)
		}
	})
	wrap.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ed.Valid() && !ui.Untrack(ed.Focused) {
			ed.Focus()
		}
	})
}

func handleEditorKey(
	c *ui.Context,
	st *State,
	doc *richtext.Document,
	value *ui.Signal[string],
	composingSig *ui.Signal[bool],
	opts Options,
	currentAvailW func() float32,
	fontSize, lineHeight float32,
	syncDocToValue func(),
	k ui.Key,
	mods ui.Modifiers,
) bool {
	// IME 组合输入期间 100% 礼让 Enter/Tab/↑/↓/Esc 给系统输入法：
	// 既绝不触发补全确认/发送回调，也避免落入底层编辑器导致强行换行或焦点切走。
	if composingSig.Peek() {
		switch k {
		case ui.KeyEnter, ui.KeyTab, ui.KeyUp, ui.KeyDown, ui.KeyEscape:
			return true
		}
		return false
	}
	if opts.OnKey != nil && opts.OnKey(k, mods) {
		return true
	}
	// 屏蔽 richtext 默认 Cmd+[/] 段落缩进，同时保留 Tab/Shift+Tab 列表缩进，避免聚焦输入框时误缩进或抢占导航键位。
	if mods == ui.Cmd && (k == ui.KeyBracketLeft || k == ui.KeyBracketRight) {
		return true
	}
	if k == ui.KeyTab && mods == 0 && !composingSig.Peek() &&
		ui.Untrack(func() bool { return canShowGhostSuggestion(doc, value, opts, false) }) {
		return acceptGhostSuggestion(st, value, opts, currentAvailW(), fontSize, lineHeight)
	}
	if (k == ui.KeyC || k == ui.KeyX) && mods == ui.Cmd && handleChipCopyOrCut(doc, c, k == ui.KeyX, opts.BuildChipCopyData) {
		syncDocToValue()
		return true
	}
	if isAlignShortcut(k, mods) {
		return true
	}
	if (k == ui.KeyBackspace || k == ui.KeyDelete) && clearAllSelected(doc) {
		syncDocToValue()
		return true
	}
	if k == ui.KeyV && mods == ui.Cmd && interceptPaste(c, doc, opts.OnPasteImage, syncDocToValue) {
		return true
	}
	if k == ui.KeyEnter && (mods == 0 || mods == ui.Cmd) && opts.OnSubmit != nil {
		syncDocToValue()
		opts.OnSubmit(mods == ui.Cmd)
		return true
	}
	if k == ui.KeyEnter && mods == ui.Shift {
		if handleShiftEnter(doc) {
			syncDocToValue()
			return true
		}
	}
	return false
}
