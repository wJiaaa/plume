// view_link_tip.go 负责 Markdown 链接悬停提示的底部默认定位、跨行行带对齐、文件签出口条避让与链接解析器响应。
package markdown

import (
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type linkTipAnchor struct {
	wrapped   bool
	rowTop    float32
	rowBottom float32
	anchorX   float32
}

type linkTipPointer struct {
	ok   bool
	x, y float32
}

// LinkRowBounds 根据链接联合外接框、单行行高与局部纵坐标，返回当前命中的单行纵向区间
// [rowTop, rowBottom) 以及该链接是否跨行折断。
func LinkRowBounds(bounds ui.Rect, lineH, localY float32) (rowTop, rowBottom float32, wrapped bool) {
	if bounds.H <= 0 || lineH <= 0 || bounds.H <= lineH*1.45 {
		return 0, bounds.H, false
	}
	lines := max(2, int(math.Round(float64(bounds.H/lineH))))
	rowH := bounds.H / float32(lines)
	row := int(localY / rowH)
	if row < 0 {
		row = 0
	} else if row >= lines {
		row = lines - 1
	}
	return float32(row) * rowH, float32(row+1) * rowH, true
}

func (st *viewState) linkLineHeight(list []ui.Span) float32 {
	size := st.th.FontSize
	for i := range list {
		if list[i].ObjectWidth == 0 {
			if fs := style.Resolve(list[i].Style).FontSize(); fs > 0 {
				size = fs
				break
			}
		}
	}
	if size <= 0 {
		size = ui.Untrack(st.c.Theme).FontSize
	}
	lh := st.th.LineHeight
	if lh <= 0 {
		lh = 1.5
	}
	return size * lh
}

// bindLinkTooltip 为链接挂载悬停提示或自定义 Preview；默认使用 Plume 底部气泡并在跨行或存在文件签出口条时精确对齐避让。
func (st *viewState) bindLinkTooltip(el ui.Element, r *blockRow, row *pieceRow) {
	isObject := row.kind&pieceObject != 0
	if isObject {
		// 因为独立对象节点（行内图标/内联图片，link < 0）在 TooltipBase 回调内嵌套锚定同节点的 ui.AttachTo
		// 会经 pushLayer -> tips.layerOpened 同步销毁外层 Owner 导致孤儿图层永久滞留，所以改用原生 TooltipPlacement。
		gap := ui.Untrack(st.c.Theme).Space(1.5)
		el.TooltipPlacement(ui.Placement{Side: ui.SideBottom, Align: style.Center, Offset: gap, EdgeMargin: 4})
	}
	fill := func(tip ui.Element) {
		if row.link.file == nil && st.o.Preview != nil && row.link.live {
			if custom := st.o.Preview(row.link.dest); custom != nil {
				custom(tip)
				return
			}
		}
		text := row.link.tip
		if row.tip != nil {
			text = row.tip.Peek()
		}
		if text == "" {
			return
		}
		bar := row.bar
		if bar.Resolve != nil {
			bar = bar.Resolve()
		}
		t := ui.Untrack(st.c.Theme)
		gap := t.Space(1.5)
		padY := t.Space(1.25)
		padX := t.Space(2)
		maxW := t.Space(80)
		fontSize := t.FontSize - 1
		bounds := el.Bounds()
		anchor := resolveLinkTipAnchor(bounds, row.link.lineH, bar, linkTipPointer{})
		tipStyle := style.Of(
			style.MaxWidth(maxW), style.Padding(padY, padX), style.Radius(t.Space(1.25)),
			style.Background(func() style.Color {
				fill, _ := tooltipInverseColors(st.c.Theme())
				return fill
			}),
			style.TextColor(func() style.Color {
				_, fg := tooltipInverseColors(st.c.Theme())
				return fg
			}),
			style.FontSize(fontSize),
			style.Shadow(style.BoxShadow{Y: 2, Blur: 8, Color: style.RGBA(0, 0, 0, 0.2)}),
		)
		if isObject && bar.Clearance <= 0 {
			// 独立对象节点无出口条避让时直接渲染于原生 tip 图层本体，零额外浮层。
			tip.Style(tipStyle).Children(func() { ui.Text(text) })
			return
		}
		// RichText 行内 run（MyGo TooltipPlacement 仅在 link < 0 生效）或存在文件签出口条避让时，
		// 将默认 tip 置零占位并在无 anchor 的独立 Overlay 内精确定位，全程零 ui.AttachTo 嵌套与 OnPointerMove 绑定。
		tip.Style(style.Width(0), style.Height(0)).AccessHidden(true)
		ui.Box()
		// 行内链接的键盘焦点归 RichText，此时按首行定位，忽略窗口内残留的指针。
		focusVisible := r != nil && r.textEl.Valid() && ui.Untrack(r.textEl.FocusVisible)
		probePointer := anchor.wrapped && bar.Clearance <= 0 && !focusVisible
		st.mountPositionedLinkTooltip(el, row, text, tipStyle, bounds, gap, fontSize, maxW, padX, padY, probePointer)
	}
	if row.fixed {
		ui.TooltipBase(el, row.link.tip, fill)
		return
	}
	ui.TooltipBase(el, row.tip, fill)
}

func (st *viewState) mountPositionedLinkTooltip(
	el ui.Element,
	row *pieceRow,
	text string,
	tipStyle style.Attr,
	bounds ui.Rect,
	gap, fontSize, maxW, padX, padY float32,
	probePointer bool,
) {
	winSize, elSize := st.c.Size(), el.Size()
	lay := st.c.ShapeText(text, style.FontSize(fontSize), maxW-2*padX)
	tipW, tipH := min(maxW, lay.Width+2*padX+1), lay.Height+2*padY
	var ptrSig *ui.Signal[linkTipPointer]
	if probePointer {
		ptrSig = ui.NewSignal(linkTipPointer{})
	}
	ui.Overlay(func() {
		if probePointer && bounds.W > 0 && bounds.H > 0 {
			// 因为 MyGo beta.17 的 TooltipAtPointer 仅在 link < 0（非 RichText 行内 run）生效，
			// 所以跨行无出口条链接在提示开启瞬间用穿透 HitTest 探针一次性捕获指针点，
			// 既精准落位到悬停折行片段，又彻底杜绝 OnPointerMove 阻断外层 NativeScroll 右缘唤醒。
			var hit linkTipPointer
			ui.Box().Style(
				style.Position(style.Absolute),
				style.Left(bounds.X),
				style.Top(bounds.Y),
				style.Width(bounds.W),
				style.Height(bounds.H),
			).AccessHidden(true).HitTest(func(x, y float32, rect ui.Rect) bool {
				if !hit.ok {
					hit = linkTipPointer{ok: true, x: x - rect.X, y: y - rect.Y}
				}
				return false
			})
			// 命中测试只记录局部几何，等布局结束再一次性发布，避免输入分发期间写信号。
			ui.AfterFrame(func() {
				if hit.ok && !ptrSig.Peek().ok {
					ptrSig.Set(hit)
				}
			})
		}
		ui.Box().Style(
			style.Position(style.Absolute),
			style.Dynamic(func() style.Attr {
				win := winSize.Get()
				_ = elSize.Get()
				var ptr linkTipPointer
				if ptrSig != nil {
					ptr = ptrSig.Get()
				}
				curBounds, curBar := el.Bounds(), row.bar
				if curBar.Resolve != nil {
					curBar = curBar.Resolve()
				}
				anchor := resolveLinkTipAnchor(curBounds, row.link.lineH, curBar, ptr)
				left, top := computeLinkTipPos(curBounds, win, tipW, tipH, gap, curBar, anchor)
				return style.Of(style.Left(left), style.Top(top))
			}),
			tipStyle,
		).PassThrough(true).Role(ui.RoleTooltip).Children(func() { ui.Text(text) })
	})
}

func resolveLinkTipAnchor(bounds ui.Rect, lineH float32, bar FileActionPlacement, ptr linkTipPointer) linkTipAnchor {
	if bar.Clearance > 0 {
		rowTop, rowBottom := bar.RowTop, bar.RowBottom
		if !bar.Wrapped {
			rowTop, rowBottom = 0, bounds.H
		}
		return linkTipAnchor{wrapped: bar.Wrapped, rowTop: rowTop, rowBottom: rowBottom, anchorX: bar.AnchorX}
	}
	if bounds.H <= 0 || lineH <= 0 || bounds.H <= lineH*1.45 {
		return linkTipAnchor{rowBottom: bounds.H}
	}
	var localX, localY float32
	if ptr.ok {
		localX, localY = ptr.x, ptr.y
	}
	rt, rb, wrapped := LinkRowBounds(bounds, lineH, localY)
	return linkTipAnchor{wrapped: wrapped, rowTop: rt, rowBottom: rb, anchorX: localX}
}

func computeLinkTipPos(bounds ui.Rect, win ui.Size, tipW, tipH, gap float32, bar FileActionPlacement, anchor linkTipAnchor) (left, top float32) {
	const margin float32 = 4
	minRoom := tipH + gap
	rowTop, rowBottom := float32(0), bounds.H
	if anchor.wrapped {
		rowTop, rowBottom = anchor.rowTop, anchor.rowBottom
	}
	spaceAbove := bounds.Y + rowTop
	spaceBelow := win.Height - (bounds.Y + rowBottom)
	placeAbove := false
	dist := gap
	if bar.Clearance > 0 {
		if bar.Below {
			if spaceAbove >= minRoom {
				placeAbove = true
			} else {
				dist = bar.Clearance + gap
			}
		} else if spaceBelow < minRoom && spaceBelow < spaceAbove-bar.Clearance {
			placeAbove = true
			dist = bar.Clearance + gap
		}
	} else if spaceBelow < minRoom && spaceAbove > spaceBelow {
		placeAbove = true
	}
	if placeAbove {
		top = bounds.Y + rowTop - dist - tipH
	} else {
		top = bounds.Y + rowBottom + dist
	}
	if win.Height > 0 {
		top = max(margin, min(top, win.Height-tipH-margin))
	}
	if anchor.wrapped {
		if anchor.anchorX > bounds.W/2 {
			left = bounds.X + anchor.anchorX + 60 - tipW
		} else {
			left = bounds.X + max(float32(0), anchor.anchorX-60)
		}
	} else {
		left = bounds.X + (bounds.W-tipW)/2
	}
	if win.Width > 0 {
		left = max(margin, min(left, win.Width-tipW-margin))
	}
	return left, top
}

func tooltipInverseColors(t *ui.Theme) (fill, text style.Color) {
	fill, text = t.Inverse, t.InverseText
	if !fill.IsSet() || fill == style.Transparent {
		fill = t.Text
	}
	if !text.IsSet() || text == style.Transparent {
		text = t.Background
	}
	return fill, text
}

func (o *Options) resolvers() uint8 {
	var r uint8
	if o.Resolve != nil {
		r |= 1
	}
	if o.CodeLink != nil {
		r |= 2
	}
	return r
}

func (o *Options) resolveInline(in parser.Inline) (string, bool) {
	switch in.Kind {
	case parser.Mention, parser.Reference:
		if o.Resolve != nil {
			return o.Resolve(in)
		}
	case parser.Code:
		if o.CodeLink != nil {
			return o.CodeLink(in.Text)
		}
	}
	return "", false
}

func (o *Options) linkColor(dest string) Color {
	if o.LinkColor == nil || dest == "" {
		return Color{}
	}
	if c, ok := o.LinkColor(dest); ok && c.IsSet() && c.A > 0 {
		return c
	}
	return Color{}
}

func (o *Options) readResolveMeta() (uint64, string, bool) {
	var rev uint64
	var scope string
	tracked := false
	if o.ResolveRevision != nil {
		rev = o.ResolveRevision()
		tracked = true
	}
	if o.ResolveScope != nil {
		scope = o.ResolveScope()
		tracked = true
	}
	return rev, scope, tracked
}

func (o *Options) readLinkIconRev() uint64 {
	if o.LinkIconRevision != nil {
		return o.LinkIconRevision()
	}
	return 0
}

func (st *viewState) refreshResolverSnapshot() {
	ui.Untrack(func() struct{} {
		rev, scope, tracked := st.o.readResolveMeta()
		st.curResolveRev = rev
		st.curResolveScope = scope
		st.curResolveTracked = tracked
		st.curResolvers = st.o.resolvers()
		st.curLinkIconRev = st.o.readLinkIconRev()
		st.curImageRev = st.o.ImageRevision()
		return struct{}{}
	})
}

func (st *viewState) snapshotResolvers() {
	st.lastResolveRev, st.lastResolveScope, st.lastResolvers = st.curResolveRev, st.curResolveScope, st.curResolvers
	st.lastLinkIconRev, st.lastImageRev = st.curLinkIconRev, st.curImageRev
}

// needTextResolverWatch 报告是否需要按段落追踪解析结果（无修订号门控或启用了动态 LinkColor 时为真）。
func (st *viewState) needTextResolverWatch() bool {
	return st.synced != nil && (!st.curResolveTracked || st.o.LinkColor != nil)
}

// followResolvers 订阅 Resolve/CodeLink/LinkColor/LinkIconRevision 读取到的信号，变更时仅唤醒本视图增量重算。
func (st *viewState) followResolvers() {
	o := st.o
	if o.LinkColor == nil && o.resolvers() == 0 && o.ResolveRevision == nil && o.ResolveScope == nil && o.LinkIconRevision == nil {
		return
	}
	st.synced = ui.NewSignal(st.pass)
	ui.Effect(func() {
		// 始终订阅 st.synced 保证存在有效信号依赖（避免静态 Resolver 回调触发 StaticEffects）；
		// 在有修订号门控且无 LinkColor 时 st.update 不写 st.synced，流式期间本 Effect 保持零唤醒。
		st.synced.Get()
		changed := o.LinkIconRevision != nil && o.LinkIconRevision() != st.lastLinkIconRev
		rev, scope, tracked := o.readResolveMeta()
		if tracked && (rev != st.lastResolveRev || scope != st.lastResolveScope || o.resolvers() != st.lastResolvers) {
			changed = true
		}
		if !changed && (!tracked || o.LinkColor != nil) {
			for _, t := range st.texts {
				if t.r.built && !st.sameResolved(t.j, t.r) {
					changed = true
					break
				}
			}
		}
		if changed {
			ui.Untrack(func() struct{} {
				st.tick.Update(func(n int) int { return n + 1 })
				return struct{}{}
			})
		}
	})
}

func (st *viewState) sameResolved(i int, r *blockRow) bool {
	if st.o.LinkColor != nil && r.pieces != nil {
		for _, pc := range r.pieces.Peek() {
			if pc.kind&pieceLink != 0 && pc.link.live && pc.link.note == "" && st.o.linkColor(pc.link.dest) != pc.link.color {
				return false
			}
		}
	}
	p := &r.para
	if len(p.Refs) == 0 {
		return true
	}
	if st.o.resolvers() != p.Resolvers {
		return false
	}
	if p.Resolvers == 0 {
		return true
	}
	in := st.doc.Inlines(i)
	for k, x := range p.Refs {
		dest, ok := st.o.resolveInline(in[x])
		if !ok {
			dest = ""
		}
		if dest != p.Resolved[k] {
			return false
		}
	}
	return true
}

func sameSpan(a, b ui.Span) bool {
	return a.Text == b.Text && a.Style == b.Style && a.Box == b.Box &&
		a.ObjectWidth == b.ObjectWidth && a.ObjectHeight == b.ObjectHeight && a.ObjectDescent == b.ObjectDescent
}

// fileLinkBoxID 为单条文件链接生成与行内代码自增序列不冲突的非零 Span.Box 编号。
func fileLinkBoxID(linkIndex int) uint32 {
	const fileLinkBoxBit uint32 = 1 << 31
	return fileLinkBoxBit | uint32(max(linkIndex, 0))
}

func inlineContainsImage(inlines []parser.Inline, start, end int) bool {
	for at := start; at < end && at < len(inlines); at = inlines[at].Next {
		if inlines[at].Kind == parser.Image {
			return true
		}
	}
	return false
}

func (st *viewState) formatFileLinkSpans(list []ui.Span, label, line string, boxID uint32) []ui.Span {
	if label == "" {
		return list
	}
	th := &st.th
	shownLabel := label
	if th.FileLinkMaxWidth > 0 && st.c != nil {
		spanStyle := style.Of(optAttr(th.Font != "", style.Font(th.Font)), style.FontSize(th.FontSize))
		maxW := th.Em(th.FileLinkMaxWidth)
		lineW := float32(0)
		if line != "" {
			lineW = st.c.ShapeText(line, style.Of(spanStyle, style.FontFeatures("tnum")), 0).Width
		}
		availW := max(th.Em(4), maxW-lineW)
		if st.c.ShapeText(shownLabel, spanStyle, 0).Width > availW {
			runes := []rune(shownLabel)
			lo, hi := 1, len(runes)
			for lo < hi {
				mid := (lo + hi + 1) / 2
				cand := string(runes[:mid]) + "…"
				if st.c.ShapeText(cand, spanStyle, 0).Width <= availW {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			shownLabel = string(runes[:lo]) + "…"
		}
	}
	out := make([]ui.Span, 0, len(list)+1)
	replaced := false
	for _, sp := range list {
		if sp.ObjectWidth > 0 || strings.Trim(sp.Text, string(linkIconJoiner)) == "" {
			out = append(out, sp)
			continue
		}
		if replaced {
			continue
		}
		replaced = true
		labelSp := sp
		labelSp.Text = shownLabel
		if line != "" {
			// 因为文件名与行号属于同一个视觉标签，必须共享同一非零 Box，
			// 让 MyGo 在两者之间消掉内边距、圆角与外边距缝隙。
			sharedBox := sp.Box
			if sharedBox == 0 {
				sharedBox = boxID
			}
			labelSp.Box = sharedBox
			out = append(out, labelSp)
			lineSp := sp
			lineSp.Text = line
			lineSp.Box = sharedBox
			lineSp.Style = st.sb.InternFileLineStyle(sp.Style, th.Link.Alpha(0.7))
			out = append(out, lineSp)
		} else {
			out = append(out, labelSp)
		}
	}
	if !replaced {
		return list
	}
	return out
}

func paraPlainText(p *para) string {
	n := 0
	for i := range p.Pieces {
		for _, sp := range p.Pieces[i].Spans {
			n += len(sp.Text)
		}
	}
	b := make([]byte, 0, n)
	for i := range p.Pieces {
		for _, sp := range p.Pieces[i].Spans {
			b = append(b, sp.Text...)
		}
	}
	return string(b)
}
