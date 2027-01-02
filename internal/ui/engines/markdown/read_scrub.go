// read_scrub.go 实现朗读高亮的直接抓拖跳转（Scrub-to-Seek）：
// 在当前高亮句/块上挂载透明精确抓取热区（零干扰普通划词复制），支持跨越长回复分块与同回合多消息拖向任意前后句子或特殊概括块。
package markdown

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	scrubStartThresholdPx = 3.0
	scrubPendingSeekTTL   = 1800 * time.Millisecond
	scrubAutoScrollGap    = 180 * time.Millisecond
	scrubEdgeTopPx        = 92.0
	scrubEdgeBottomPx     = 136.0
)

type scrubCachedAnchor struct {
	anchor     ReadAnchor
	view       *viewState
	blockIdx   int
	isBlock    bool
	localRects []ui.Rect
}

// ReadScrubHub 在单个窗格内跨多个 Markdown 视图/分块协调朗读高亮的直接拖拽跳转预览与提交。
// 仅在 UI 主线程访问：按下时一次性缓存全部锚点屏幕矩形实现 120fps O(1) 吸附，松手后乐观锁定消除回弹闪烁。
type ReadScrubHub struct {
	onSeek func(anchor ReadAnchor)

	views          []*viewState
	rev            *ui.Signal[uint64]
	dragging       bool
	hasMove        bool
	startPt        ui.Point
	baseHL         ReadHighlight
	preview        ReadAnchor
	hasPrev        bool
	cached         []scrubCachedAnchor
	lastAutoScroll time.Time

	pending      bool
	pendingHL    ReadHighlight
	pendingAnc   ReadAnchor
	pendingUntil time.Time
}

// NewReadScrubHub 构造朗读拖拽跳转协调器；onSeek 在用户松手确认跳转到新锚点时于主线程调用。
func NewReadScrubHub(onSeek func(anchor ReadAnchor)) *ReadScrubHub {
	return &ReadScrubHub{
		onSeek: onSeek,
		rev:    ui.NewSignal[uint64](0),
	}
}

// SetOnSeek 动态更新松手跳转回调（供窗格复用同一 Hub 时切换会话）。
func (h *ReadScrubHub) SetOnSeek(fn func(anchor ReadAnchor)) {
	if h == nil {
		return
	}
	h.onSeek = fn
}

func (h *ReadScrubHub) watchRev() uint64 {
	if h == nil || h.rev == nil {
		return 0
	}
	return h.rev.Get()
}

func (h *ReadScrubHub) bump() {
	if h != nil && h.rev != nil {
		h.rev.Set(h.rev.Peek() + 1)
	}
}

func (h *ReadScrubHub) isDragging() bool {
	return h != nil && h.dragging
}

func (h *ReadScrubHub) isHoldingPreview() bool {
	if h == nil {
		return false
	}
	if h.dragging {
		return true
	}
	return h.pending && time.Now().Before(h.pendingUntil)
}

// observeLiveHighlight 在插件推来新一帧实时高亮时核对是否已离开起拖前旧位置或到达目标，命中即无缝交接。
func (h *ReadScrubHub) observeLiveHighlight(live ReadHighlight) {
	if h == nil || !h.pending {
		return
	}
	if !live.Active || time.Now().After(h.pendingUntil) || !highlightMatchesSamePos(live, h.pendingHL) {
		h.pending = false
		h.bump()
	}
}

func (h *ReadScrubHub) registerView(st *viewState) {
	if h == nil || st == nil {
		return
	}
	if !slices.Contains(h.views, st) {
		h.views = append(h.views, st)
	}
}

func (h *ReadScrubHub) unregisterView(st *viewState) {
	if h == nil || st == nil {
		return
	}
	if idx := slices.Index(h.views, st); idx >= 0 {
		h.views = slices.Delete(h.views, idx, idx+1)
	}
}

func (h *ReadScrubHub) previewForView(st *viewState) (ReadHighlight, bool) {
	if h == nil || st == nil {
		return ReadHighlight{}, false
	}
	var (
		base   ReadHighlight
		chosen ReadAnchor
		active bool
	)
	if h.dragging && h.hasPrev {
		base, chosen, active = h.baseHL, h.preview, true
	} else if h.pending && time.Now().Before(h.pendingUntil) {
		base, chosen, active = h.pendingHL, h.pendingAnc, true
	}
	if !active {
		return ReadHighlight{}, false
	}
	// 仅在归属目标消息（或单消息未区分序号）上呈现预览/乐观锁定；其他消息暂隐旧高亮以免出现两个高亮。
	if chosen.MessageSeq > 0 && st.readHL.MessageSeq > 0 && st.readHL.MessageSeq != chosen.MessageSeq {
		return ReadHighlight{Active: false}, true
	}
	if chosen.MessageSeq > 0 && st.readHL.MessageSeq == 0 && base.MessageSeq > 0 && base.MessageSeq != chosen.MessageSeq {
		return ReadHighlight{Active: false}, true
	}
	out := base
	out.Active = true
	out.MessageSeq = chosen.MessageSeq
	out.Sentence = chosen.Sentence
	out.SentenceOccurrence = chosen.Occurrence
	out.Focus = ""
	out.FocusOccurrence = 0
	out.BlockKind = chosen.BlockKind
	out.BlockIndex = chosen.BlockIndex
	out.BlockBadge = chosen.Badge
	out.Summary = chosen.Summary
	out.Energy = 0.78
	out.Dimmed = false
	if st.readHL.Colors.SentenceBg.A > 0 {
		out.Colors = st.readHL.Colors
	}
	return out, true
}

func (h *ReadScrubHub) beginPress(base ReadHighlight, at ui.Point) {
	if h == nil || !base.Active || !base.Seekable || len(base.Anchors) == 0 {
		return
	}
	h.pending = false
	h.dragging = true
	h.hasMove = false
	h.startPt = at
	h.baseHL = base
	h.hasPrev = false
	h.lastAutoScroll = time.Time{}
	h.cached = h.buildAnchorCache(base.Anchors)
}

func (h *ReadScrubHub) updateDrag(at ui.Point) {
	if h == nil || !h.dragging {
		return
	}
	if !h.hasMove {
		dx := at.X - h.startPt.X
		dy := at.Y - h.startPt.Y
		if math.Hypot(float64(dx), float64(dy)) < scrubStartThresholdPx {
			return
		}
		h.hasMove = true
	}
	h.maybeAutoScroll(at)
	if anchor, ok := h.hitAnchorAtWindowPoint(at); ok {
		if !h.hasPrev || h.preview.ID != anchor.ID {
			h.preview = anchor
			h.hasPrev = true
			h.bump()
		}
	}
}

func (h *ReadScrubHub) finishDrag(at ui.Point) {
	if h == nil || !h.dragging {
		return
	}
	if h.hasMove {
		h.updateDrag(at)
	}
	shouldSeek := h.hasMove && h.hasPrev
	chosen := h.preview
	base := h.baseHL
	onSeek := h.onSeek
	h.dragging = false
	h.hasMove = false
	h.hasPrev = false
	h.cached = nil
	if shouldSeek {
		// 乐观锁定目标高亮，避免松手到插件确认回推之间的 100~300ms 出现弹回旧位置闪烁。
		h.pending = true
		h.pendingHL = base
		h.pendingAnc = chosen
		h.pendingUntil = time.Now().Add(scrubPendingSeekTTL)
	}
	h.bump()
	if shouldSeek && onSeek != nil {
		onSeek(chosen)
	}
}

func (h *ReadScrubHub) cancelDrag() {
	if h == nil || !h.dragging {
		return
	}
	h.dragging = false
	h.hasMove = false
	h.hasPrev = false
	h.cached = nil
	h.bump()
}

func (h *ReadScrubHub) buildAnchorCache(anchors []ReadAnchor) []scrubCachedAnchor {
	if len(anchors) == 0 || len(h.views) == 0 {
		return nil
	}
	out := make([]scrubCachedAnchor, 0, len(anchors))
	for _, st := range h.views {
		if st == nil || st.doc == nil || st.doc.Len() == 0 {
			continue
		}
		out = st.appendCachedAnchors(out, anchors)
	}
	return out
}

func (st *viewState) appendCachedAnchors(dst []scrubCachedAnchor, anchors []ReadAnchor) []scrubCachedAnchor {
	searchOpts := st.readSearchOptions()
	for _, a := range anchors {
		if a.MessageSeq > 0 && st.readHL.MessageSeq > 0 && st.readHL.MessageSeq != a.MessageSeq {
			continue
		}
		tgt := st.resolveAnchorTarget(a, searchOpts)
		if !tgt.active {
			continue
		}
		r := st.findBlockRow(tgt.blockIdx)
		if r == nil {
			continue
		}
		if tgt.isBlockOnly {
			if !r.el.Valid() {
				continue
			}
			dst = append(dst, scrubCachedAnchor{
				anchor:   a,
				view:     st,
				blockIdx: tgt.blockIdx,
				isBlock:  true,
			})
			continue
		}
		localRects := st.anchorLocalRects(r, tgt)
		if len(localRects) == 0 {
			continue
		}
		dst = append(dst, scrubCachedAnchor{
			anchor:     a,
			view:       st,
			blockIdx:   tgt.blockIdx,
			localRects: localRects,
		})
	}
	return dst
}

// liveWindowRects 将按下时缓存的文本局部矩形叠加实时容器 Bounds，兼顾 120fps 零重排与滚屏零飘飞。
func (c *scrubCachedAnchor) liveWindowRects(dst []ui.Rect) []ui.Rect {
	if c == nil || c.view == nil {
		return dst[:0]
	}
	r := c.view.findBlockRow(c.blockIdx)
	if r == nil {
		return dst[:0]
	}
	if c.isBlock {
		if !r.el.Valid() {
			return dst[:0]
		}
		b := r.el.Bounds()
		if b.W <= 0 || b.H <= 0 {
			return dst[:0]
		}
		return append(dst[:0], b)
	}
	if !r.textEl.Valid() {
		return dst[:0]
	}
	tb := r.textEl.Bounds()
	if tb.W <= 0 || tb.H <= 0 {
		return dst[:0]
	}
	out := dst[:0]
	for _, lr := range c.localRects {
		out = append(out, ui.Rect{X: tb.X + lr.X, Y: tb.Y + lr.Y, W: lr.W, H: lr.H})
	}
	return out
}

func (h *ReadScrubHub) firstHostView() *viewState {
	for _, v := range h.views {
		if v != nil && v.c != nil {
			return v
		}
	}
	return nil
}

func (h *ReadScrubHub) pickOffscreenAnchor(dir int, winH float32) *scrubCachedAnchor {
	var (
		pick    *scrubCachedAnchor
		bestY   float32
		scratch [8]ui.Rect
	)
	for i := range h.cached {
		c := &h.cached[i]
		rects := c.liveWindowRects(scratch[:0])
		if len(rects) == 0 {
			continue
		}
		minY, maxY := rects[0].Y, rects[0].Y+rects[0].H
		for _, rc := range rects[1:] {
			minY = min(minY, rc.Y)
			maxY = max(maxY, rc.Y+rc.H)
		}
		if dir < 0 && minY < scrubEdgeTopPx-10 && (pick == nil || minY > bestY) {
			pick, bestY = c, minY
		}
		if dir > 0 && maxY > winH-scrubEdgeBottomPx+10 && (pick == nil || maxY < bestY) {
			pick, bestY = c, maxY
		}
	}
	return pick
}

func (h *ReadScrubHub) maybeAutoScroll(pt ui.Point) {
	if len(h.cached) == 0 {
		return
	}
	now := time.Now()
	if !h.lastAutoScroll.IsZero() && now.Sub(h.lastAutoScroll) < scrubAutoScrollGap {
		return
	}
	hostView := h.firstHostView()
	if hostView == nil {
		return
	}
	winH := hostView.c.Size().Peek().Height
	if winH <= scrubEdgeTopPx+scrubEdgeBottomPx+40 {
		return
	}
	dir := 0
	if pt.Y < scrubEdgeTopPx {
		dir = -1
	} else if pt.Y > winH-scrubEdgeBottomPx {
		dir = 1
	}
	if dir == 0 {
		return
	}
	pick := h.pickOffscreenAnchor(dir, winH)
	if pick == nil || pick.view == nil {
		return
	}
	r := pick.view.findBlockRow(pick.blockIdx)
	if r == nil || !r.el.Valid() {
		return
	}
	h.lastAutoScroll = now
	// Align 零值表示最小位移露头，避免 Center 猛跳半屏造成指针下方高亮飞移。
	r.el.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
}

// hitAnchorAtWindowPoint 在 O(N) 局部矩形缓存叠加实时容器位置上高速匹配光标命中的朗读句子或特殊概括块。
func (h *ReadScrubHub) hitAnchorAtWindowPoint(pt ui.Point) (ReadAnchor, bool) {
	if len(h.cached) == 0 && len(h.baseHL.Anchors) > 0 {
		h.cached = h.buildAnchorCache(h.baseHL.Anchors)
	}
	var (
		bestAnchor ReadAnchor
		bestDist   = math.MaxFloat64
		scratch    [8]ui.Rect
	)
	for i := range h.cached {
		item := &h.cached[i]
		for _, wr := range item.liveWindowRects(scratch[:0]) {
			if pt.X >= wr.X-10 && pt.X <= wr.X+wr.W+8 && pt.Y >= wr.Y-4 && pt.Y <= wr.Y+wr.H+4 {
				return item.anchor, true
			}
			if d := rectPointDistance(wr, pt); d < bestDist {
				bestDist = d
				bestAnchor = item.anchor
			}
		}
	}
	if bestDist < math.MaxFloat64 {
		return bestAnchor, true
	}
	return ReadAnchor{}, false
}

type scrubHandleGeom struct {
	show    bool
	x, y    float32
	shiftX  float32
	w, h    float32
	tooltip string
	label   string
}

func (st *viewState) currentRowScrubGeom(r *blockRow) scrubHandleGeom {
	if st.o == nil || st.o.ReadScrub == nil || st.readTick == nil {
		return scrubHandleGeom{}
	}
	_ = st.readTick.Get()
	// 拖拽期全屏只保留起拖节点持有指针捕获，不在新预览目标上挂载第二个热区，防止热区互相抢事件。
	if st.o.ReadScrub.isDragging() {
		return scrubHandleGeom{}
	}
	hl := st.effectiveReadHighlight()
	tgt := st.readTarget
	if !hl.Active || !hl.Seekable || len(hl.Anchors) == 0 || !tgt.active || tgt.blockIdx != r.i {
		return scrubHandleGeom{}
	}
	topPad := r.look.top
	if r.lookSig != nil {
		topPad = r.lookSig.Peek().top
	}
	if tgt.isBlockOnly {
		if !r.el.Valid() {
			return scrubHandleGeom{}
		}
		b := r.el.Bounds()
		if b.W <= 4 || b.H <= 4 {
			return scrubHandleGeom{}
		}
		lbl := hl.DragTip
		if tgt.badge != "" {
			lbl = tgt.badge + " · " + hl.DragTip
		}
		return scrubHandleGeom{
			show:    true,
			x:       0,
			y:       topPad,
			w:       b.W,
			h:       max(float32(16), b.H-topPad),
			tooltip: hl.DragTip,
			label:   lbl,
		}
	}
	if !r.textEl.Valid() || !r.el.Valid() {
		return scrubHandleGeom{}
	}
	tb := r.textEl.Bounds()
	boxB := r.el.Bounds()
	if tb.W <= 4 || tb.H <= 4 {
		return scrubHandleGeom{}
	}
	lay := st.layoutForReadPara(r, nil, tb.W)
	if lay == nil {
		return scrubHandleGeom{}
	}
	rects := lay.Selection(tgt.sentStart, tgt.sentEnd)
	if len(rects) == 0 {
		return scrubHandleGeom{}
	}
	minX, minY := rects[0].X, rects[0].Y
	maxX, maxY := rects[0].X+rects[0].W, rects[0].Y+rects[0].H
	for _, sr := range rects[1:] {
		minX = min(minX, sr.X)
		minY = min(minY, sr.Y)
		maxX = max(maxX, sr.X+sr.W)
		maxY = max(maxY, sr.Y+sr.H)
	}
	// 用 r.textEl 相对 r.el 的真实原点差，确保列表项缩进、引用块与多行段落热区 0 偏移。
	offX := tb.X - boxB.X
	offY := tb.Y - boxB.Y
	wantLeft := offX + minX - 6
	left := max(float32(0), wantLeft)
	shiftX := float32(0)
	if wantLeft < 0 {
		shiftX = wantLeft
	}
	return scrubHandleGeom{
		show:    true,
		x:       left,
		y:       max(float32(0), offY+minY-4),
		shiftX:  shiftX,
		w:       maxX - minX + 12,
		h:       max(float32(18), maxY-minY+8),
		tooltip: hl.DragTip,
		label:   hl.DragTip,
	}
}

// buildBlockScrubOverlay 在当前高亮的段落/特殊块上挂载精确透明抓取热区，
// 仅覆于当前高亮句/块之上（非高亮文字 100% 保持原生划词复制），支持按住拖往任意前后位置并松手跳转。
func (st *viewState) buildBlockScrubOverlay(r *blockRow, box ui.Element) {
	if st.o == nil || st.o.ReadScrub == nil {
		return
	}
	hub := st.o.ReadScrub
	boxSz := box.Size()
	geomMemo := ui.NewMemo(func() scrubHandleGeom {
		g := st.currentRowScrubGeom(r)
		if st.readTarget.active && st.readTarget.blockIdx == r.i {
			// 仅当前唯一高亮块订阅容器尺寸，确保首帧排版就绪或窗口缩放后热区几何自动精准重算，其余块零订阅开销。
			_ = boxSz.Get()
			g = st.currentRowScrubGeom(r)
		}
		return g
	})
	grabbing := ui.NewSignal(false)
	// 因为拖拽吸附预览会实时将高亮移动到其他段落，所以 grabbing 期间必须保持当前捕获指针的 hit 节点存活直至松手或取消。
	ui.Show(func() bool { return grabbing.Get() || geomMemo.Get().show }, func() {
		hit := ui.Box().Key("read-scrub-hit").Style(
			style.Position(style.Absolute),
			style.ZIndex(18),
			style.Dynamic(func() style.Attr {
				g := geomMemo.Get()
				cur := style.CursorGrab
				if grabbing.Get() {
					cur = style.CursorGrabbing
				}
				return style.Of(
					style.Left(g.x),
					style.Top(g.y),
					optAttr(g.shiftX != 0, style.X(g.shiftX)),
					style.Width(max(float32(1), g.w)),
					style.Height(max(float32(1), g.h)),
					style.Cursor(cur),
				)
			}),
		)
		hit.Label(func() string { return geomMemo.Get().label })
		hit.Tooltip(func() string {
			if grabbing.Get() {
				return ""
			}
			return geomMemo.Get().tooltip
		})
		hit.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				grabbing.Set(true)
				hub.beginPress(st.readHL, ev.Window)
			case ui.PointerMove:
				if grabbing.Peek() {
					hub.updateDrag(ev.Window)
				}
			case ui.PointerRelease:
				if grabbing.Peek() {
					grabbing.Set(false)
					hub.finishDrag(ev.Window)
				}
			case ui.PointerCancel:
				if grabbing.Peek() {
					grabbing.Set(false)
					hub.cancelDrag()
				}
			}
		})
	})
}

// buildBlockElement 构造单个 Markdown 块外层容器，并在启用朗读高亮或拖拽跳转时挂载块级标注与抓取层。
func (st *viewState) buildBlockElement(r *blockRow) ui.Element {
	needPos := st.o != nil && st.o.ReadScrub != nil
	var box ui.Element
	if r.lookSig == nil && st.settled() && r.look.top >= 0 && r.look.alpha >= 1 {
		r.fixed = true
		if needPos {
			box = ui.Column().Style(style.Position(style.Relative), style.Padding(r.look.top, 0, 0, 0))
		} else {
			box = ui.Column().Style(style.Padding(r.look.top, 0, 0, 0))
		}
	} else {
		if r.lookSig == nil {
			r.lookSig = ui.NewSignal(r.look)
		}
		box = ui.Column().Style(
			optAttr(needPos, style.Position(style.Relative)),
			style.Dynamic(func() style.Attr {
				l := r.lookSig.Get()
				s := style.Padding(l.top, 0, 0, 0)
				if l.alpha < 1 {
					return style.Of(s, style.Opacity(l.alpha))
				}
				return s
			}),
		)
	}
	st.attachBlockReadHighlight(r, box)
	return box
}

// ensureReadBlocksLayoutCheck 占位保证 parser 块类型引用完整。
var _ = parser.Paragraph
