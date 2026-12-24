// panel_header_tabs.go 实现右侧面板顶栏标签条的横向滚轮物理映射、GPU 边缘渐隐遮罩与单个可关闭标签芯片。
package frame

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type panelHeaderSlotKey struct {
	id       int
	kind     string
	inlineID string
}

type panelHeaderSlot struct {
	key panelHeaderSlotKey
	ref statewf.PanelTabRef
}

const (
	panelTabFadeWidth       float32 = 26
	panelTabLabelMaxWidth   float32 = 144
	panelTabNativeWheelSpan         = 250 * time.Millisecond
)

// handlePanelTabScrollInput 对齐旧版 Sideways(plainWheel: true)：
// 普通鼠标垂直滚轮直接横滚标签条，忽略 Ctrl+滚轮（缩放），触摸板原生横划 250ms 内防抖不叠加垂直量，Shift+滚轮留给 MyGo 原生横滚。
func (c *Controller) handlePanelTabScrollInput(ev ui.ScrollEvent, reduced bool) bool {
	if ev.Mods&ui.Ctrl != 0 {
		return false
	}
	now := time.Now()
	if uiCtx := currentUIContext(); uiCtx != nil {
		now = uiCtx.Now()
	}
	if !c.header.LastWheelAt.IsZero() && now.Sub(c.header.LastWheelAt) > panelTabNativeWheelSpan {
		c.header.NativeSideways = false
	}
	c.header.LastWheelAt = now
	if ev.DX != 0 {
		c.header.NativeSideways = true
		c.header.WheelActive = false
		return false
	}
	scrollSt := kit.EnsureScroll(&c.tabScroll)
	curX := ui.Untrack(scrollSt.X)
	maxX := ui.Untrack(scrollSt.MaxX)
	scrolling := ui.Untrack(scrollSt.Scrolling)
	if c.header.NativeSideways || ev.DY == 0 || maxX <= 0.5 {
		return false
	}
	if ev.Mods&ui.Shift != 0 {
		c.header.WheelActive = false
		return false
	}
	if ev.Precise || reduced {
		c.header.WheelActive = false
		scrollSt.ScrollTo(min(maxX, max(0, curX+ev.DY)), 0)
		return true
	}
	base := curX
	if c.header.WheelActive && scrolling {
		curDir := c.header.WheelTargetX - curX
		if (ev.DY > 0 && curDir >= 0) || (ev.DY < 0 && curDir <= 0) {
			base = c.header.WheelTargetX
		}
	}
	targetX := min(maxX, max(0, base+ev.DY))
	c.header.WheelTargetX = targetX
	c.header.WheelActive = true
	scrollSt.ScrollTo(targetX, 0, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
	return true
}

// attachPanelTabEdgeFades 为右侧面板顶栏横向滚动标签条挂载纯 GPU 真 Alpha 左右边缘渐隐（ColorEffect），
// 羽化宽度受当前标签两侧余量 room 限制，标签占满可视区时自动收零避免图标或文字开头被羽化压灰。
func (c *Controller) attachPanelTabEdgeFades(
	scroll ui.Element,
	scrollSt *ui.ScrollState,
	wrapSize ui.Reader[ui.Size],
	tabViewW func() float32,
	activeTabW func() float32,
) {
	edgefade.Attach(scroll, func() edgefade.Spec {
		viewW := wrapSize.Get().Width
		if tabViewW != nil {
			viewW = tabViewW()
		}
		maxX := scrollSt.MaxX()
		curX := scrollSt.X()
		if viewW <= 1 || maxX <= 1 {
			return edgefade.Spec{}
		}
		var chipW float32
		if activeTabW != nil {
			chipW = activeTabW()
		}
		fadeW := min(panelTabFadeWidth, panelTabRoom(viewW, chipW))
		if fadeW <= 0.5 {
			return edgefade.Spec{}
		}
		var leftPx, rightPx float32
		if curX > 0.5 {
			leftPx = min(fadeW, min(viewW/2, curX))
		}
		if rem := maxX - curX; maxX > 2 && rem > 2 {
			rightPx = min(fadeW, min(viewW/2, rem))
		}
		return edgefade.Spec{LeftFade: leftPx, RightFade: rightPx}
	})
}

// panelTabRoom 返回当前标签与可视区两侧的对等余量（限制在 0..30），供羽化宽、动画居中留白与点击最小滚动共用。
func panelTabRoom(viewW, chipW float32) float32 {
	return min(panelTabFadeWidth+4, max(float32(0), (viewW-chipW)/2))
}

// panelTabLabelLimit 按标签区同帧可用宽扣减标签固定占位，返回自适应文字上限（限制在 0..144）。
func panelTabLabelLimit(tabsAvailW, chromeW float32) float32 {
	return min(panelTabLabelMaxWidth, max(float32(0), tabsAvailW-chromeW))
}

// panelTabRevealTargetX 计算动画期间将激活标签滚入可视区的目标偏移：
// 首标签滚回 0；放得下的末标签滚至 math.MaxFloat32 交由框架按当帧 maxX 钳制；
// 中间标签及比标签区更宽的标签按左缘减两侧余量 room（后者为 0，即左缘贴齐）并交给框架钳制。
// 点击切换和动画停后由 revealPanelTabInScroll 执行最小滚动。
func panelTabRevealTargetX(contentLeft, chipW, viewW float32, isFirst, isLast bool) float32 {
	if isFirst {
		return 0
	}
	if isLast && chipW <= viewW {
		return math.MaxFloat32
	}
	return max(float32(0), contentLeft-panelTabRoom(viewW, chipW))
}

// revealPanelTabInScroll 确保激活标签页在横向滚动容器内完整可见，并按两侧余量 room 避开边缘羽化区。
// 标签比标签区更宽时以左缘贴齐为准，优先露出左侧图标与名称开头，避免右滚把图标挤出视野。
// 中间标签采用最小滚动，避免点击时标签被甩到最左端，也与动画末帧位置无缝衔接。
// 返回 false 表示当前尚未完成有效布局测量，调用方可回落到原生 ScrollIntoView。
func revealPanelTabInScroll(chip, inner, scroll ui.Element, scrollSt *ui.ScrollState, isFirst, isLast bool) bool {
	if !chip.Valid() || !scroll.Valid() || scrollSt == nil {
		return false
	}
	sr := scroll.Bounds()
	cr := chip.Bounds()
	if sr.W <= 1 || cr.W <= 1 {
		return false
	}
	curX := ui.Untrack(scrollSt.X)
	maxX := ui.Untrack(scrollSt.MaxX)
	if maxX <= 1 {
		return true
	}
	if isFirst {
		if curX > 0.5 {
			scrollSt.ScrollTo(0, 0)
		}
		return true
	}
	if isLast && cr.W <= sr.W {
		// 面板停稳或标签刚拓宽当帧 scrollSt.MaxX 仍停留在上一帧旧值，不能凭 maxX-curX<=0.5 跳过，
		// 直接交由框架在当帧布局后按最新 maxX 钳制贴右，杜绝停稳帧左空 2px 与关闭按钮反转。
		scrollSt.ScrollTo(math.MaxFloat32, 0)
		return true
	}
	if cr.W > sr.W {
		delta := cr.X - sr.X
		if math.Abs(float64(delta)) > 0.5 {
			scrollSt.ScrollTo(max(float32(0), curX+delta), 0)
		}
		return true
	}
	room := panelTabRoom(sr.W, cr.W)
	if cr.X+cr.W > sr.X+sr.W-room {
		delta := min((cr.X+cr.W)-(sr.X+sr.W-room), cr.X-sr.X)
		scrollSt.ScrollTo(min(maxX, curX+delta), 0)
		return true
	}
	if curX > 0.5 && cr.X < sr.X+room {
		delta := (sr.X + room) - cr.X
		scrollSt.ScrollTo(max(float32(0), curX-delta), 0)
	}
	return true
}

// attachTabRevealEffect 在激活标签挂载、切换、面板动画或顶栏缩宽时自动将其滚入可视区，避开边缘渐隐区。
// 动画期间不依赖滞后一帧的 wrapSize/MaxX/chip.Bounds，改由面板动画进度与同帧标签几何驱动并在布局前直接调用 ScrollTo，
// 交由框架当帧 layout 之后、绘制之前按最新 maxX 钳制生效，杜绝动画途中标签消失、左缘反转与停下后跳变。
func attachTabRevealEffect(
	uiCtx *ui.Context,
	chip ui.Element,
	isCurrent func() bool,
	animating func() bool,
	animProgress func() float32,
	animTabViewW func() float32,
	activeTabMetrics func() (contentLeft, chipW float32),
	initNeedReveal bool,
	revealSeq ui.Reader[uint64],
	edgePos func() (isFirst, isLast bool),
	inner ui.Element,
	scroll ui.Element,
	scrollSt *ui.ScrollState,
	wrapSize ui.Reader[ui.Size],
) {
	chipSize := chip.Size()
	var lastWrapW, lastMaxX float32
	lastRevealSeq := revealSeq.Peek()
	didReveal := !initNeedReveal
	ui.Effect(func() {
		active := isCurrent()
		anim := animating != nil && animating()
		var animTick float32
		if anim && animProgress != nil {
			animTick = animProgress()
		}
		_ = animTick
		seq := revealSeq.Get()
		cw := chipSize.Get().Width
		if !active {
			lastRevealSeq = seq
			return
		}
		if anim {
			lastRevealSeq = seq
			if scrollSt == nil || !chip.Valid() || !scroll.Valid() {
				return
			}
			isFirst, isLast := edgePos()
			if isFirst {
				scrollSt.ScrollTo(0, 0)
				return
			}
			var contentLeft, chipW float32
			if activeTabMetrics != nil {
				contentLeft, chipW = activeTabMetrics()
			} else {
				cr := chip.Bounds()
				if cr.W <= 1 || !inner.Valid() {
					return
				}
				contentLeft = max(float32(0), cr.X-inner.Bounds().X)
				chipW = cr.W
			}
			if chipW <= 1 {
				return
			}
			viewW := scroll.Bounds().W
			if animTabViewW != nil {
				viewW = animTabViewW()
			}
			scrollSt.ScrollTo(panelTabRevealTargetX(contentLeft, chipW, viewW, false, isLast), 0)
			return
		}
		var ww, maxX float32
		if wrapSize != nil {
			ww = wrapSize.Get().Width
		}
		if scrollSt != nil {
			maxX = scrollSt.MaxX()
		}
		if cw <= 0 {
			return
		}
		seqBumped := seq != lastRevealSeq
		lastRevealSeq = seq
		resized := ww > 0 && lastWrapW > 0 && (ww < lastWrapW-1 || ww > lastWrapW+1)
		isFirst, isLast := edgePos()
		maxXGrew := maxX > 1 && (lastMaxX <= 1 || (isLast && maxX > lastMaxX+0.5))
		if ww > 0 {
			lastWrapW = ww
		}
		if maxX > 0 {
			lastMaxX = maxX
		}
		if didReveal && !seqBumped && !resized && !maxXGrew {
			return
		}
		if maxX > 1 {
			didReveal = true
		}
		if chip.Valid() && !revealPanelTabInScroll(chip, inner, scroll, scrollSt, isFirst, isLast) {
			if uiCtx != nil {
				uiCtx.Post(func() {
					if chip.Valid() {
						chip.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			} else {
				chip.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		}
	})
}

// buildTabCloseButton 渲染面板标签与内联子标签共用的圆形关闭按钮（激活半显、悬停高亮、Lucide 分段动效）。
func buildTabCloseButton(
	pal ui.Reader[theme.Palette],
	controlCursor func() s.CursorShape,
	btnKey, icoKey string,
	labelFn func() string,
	isCurrent func() bool,
	chipHoverSig *ui.Signal[bool],
	onClick func(),
	attachMiddle func(ui.Element),
) {
	closeLabelFn := func() string { return locales.PanelCloseTabLabel(labelFn()) }
	closeHoverSig := ui.NewSignal(false)
	closeBtn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: btnKey, Label: closeLabelFn, Tooltip: closeLabelFn,
		TooltipPlacement: theme.TooltipBottom, Tone: primitive.ToneBare,
		OnHover: closeHoverSig.Set, OnClick: onClick,
		ExtraStyle: []s.Attr{
			s.Width(16), s.Height(16), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(controlCursor),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				ch := closeHoverSig.Get()
				bgCol := s.Transparent
				if ch {
					bgCol = cur.Elevated
				}
				fg := cur.Icon
				if isCurrent() {
					fg = cur.Ink
				}
				opacity := float32(0)
				switch {
				case ch:
					opacity = 1
				case isCurrent() || chipHoverSig.Get():
					opacity = 0.60
				}
				return s.Of(s.Radius(cur.RSM), s.Background(bgCol), s.TextColor(fg), s.Opacity(opacity), theme.HoverAttr(cur.Animating))
			}),
		},
	})
	closeBtn.Children(func() {
		kit.AnimatedIcon(icoKey, icons.Close, 11, s.Color{}, closeHoverSig)
	})
	if attachMiddle != nil {
		attachMiddle(closeBtn)
	}
}

// buildPanelTabChip 对齐旧版 ClosableTab：图标 + 单行固定上限截断名称 + 关闭按钮 + 中键关闭。
func (c *Controller) buildPanelTabChip(
	ref statewf.PanelTabRef,
	isCurrent func() bool,
	animating func() bool,
	animProgress func() float32,
	animTabViewW func() float32,
	activeTabMetrics func() (contentLeft, chipW float32),
	tabsAvailW func() float32,
	initNeedReveal bool,
	revealSeq ui.Reader[uint64],
	edgePos func() (isFirst, isLast bool),
	inner ui.Element,
	scroll ui.Element,
	scrollSt *ui.ScrollState,
	wrapSize ui.Reader[ui.Size],
	tabCtxMenu *overlay.PointMenuController[int],
) {
	controlCursor := theme.ControlCursor()
	uiCtx := currentUIContext()
	pal := theme.Reader()
	msgsFn := func() locales.Messages {
		if uiCtx != nil {
			return locales.In(uiCtx.Locale())
		}
		return locales.In("")
	}
	labelFn := func() string {
		_ = c.app.Signals.Watch(kit.DomainPanel)
		_ = c.app.Signals.Watch(kit.DomainPlugins)
		return c.TabLabelFor(ref, msgsFn())
	}
	tooltipFn := func() string {
		_ = c.app.Signals.Watch(kit.DomainPanel)
		_ = c.app.Signals.Watch(kit.DomainPlugins)
		return c.TabTooltipFor(ref, msgsFn())
	}
	unreadFn := func() bool {
		_ = c.app.Signals.Watch(kit.DomainPanel)
		_ = c.app.Signals.Watch(kit.DomainPlugins)
		return c.panelTabUnread(ref, msgsFn())
	}
	tabID := ref.ID
	chipHoverSig := ui.NewSignal(false)

	chip := ui.Row().Key(fmt.Sprintf("panel-tab-%d", tabID)).Group().Style(
		s.Height(26), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 2, 0, 0),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg, hoverBg := s.Transparent, cur.CardHover.Alpha(0.6)
			if isCurrent() {
				bg, hoverBg = cur.CardHover, cur.CardHover
			}
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.Hover(s.Background(hoverBg)), theme.HoverAttr(cur.Animating))
		}),
	)
	chip.OnHover(func(in bool) { chipHoverSig.Set(in) })
	attachTabRevealEffect(
		uiCtx, chip, isCurrent, animating, animProgress, animTabViewW, activeTabMetrics,
		initNeedReveal, revealSeq, edgePos, inner, scroll, scrollSt, wrapSize,
	)

	attachMiddleClose := func(el ui.Element) {
		el.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 2 {
					c.header.MiddleDownTabID = tabID
				}
			case ui.PointerCancel:
				if c.header.MiddleDownTabID == tabID {
					c.header.MiddleDownTabID = 0
				}
			case ui.PointerRelease:
				if ev.Button != 2 {
					return
				}
				matched := c.header.MiddleDownTabID == tabID
				c.header.MiddleDownTabID = 0
				r := chip.Bounds()
				if matched && r.W > 0 && r.H > 0 &&
					ev.Window.X >= r.X && ev.Window.Y >= r.Y &&
					ev.Window.X <= r.X+r.W && ev.Window.Y <= r.Y+r.H {
					c.Close(tabID, false)
				}
			}
		})
	}
	attachMiddleClose(chip)

	chip.Children(func() {
		sel := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              fmt.Sprintf("panel-tab-sel-%d", tabID),
			Role:             ui.RoleTab,
			Label:            labelFn,
			Tooltip:          tooltipFn,
			TooltipPlacement: theme.TooltipBottom,
			Tone:             primitive.ToneBare,
			OnClick:          func() { c.Select(tabID) },
			ExtraStyle: []s.Attr{
				s.Height(s.Fill), s.Padding(0, 4, 0, 8), s.Align(s.Center), s.Cursor(controlCursor),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					fg := cur.Icon
					if isCurrent() {
						fg = cur.Ink
					}
					return s.Of(s.TextColor(fg), s.GroupHover(s.TextColor(cur.Ink)), theme.HoverAttr(cur.Animating))
				}),
			},
		}).AccessSelected(isCurrent)
		sel.Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				c.buildPanelTabIconWithBadge(ref, s.Color{}, unreadFn, chipHoverSig)
				ui.Text(labelFn).Style(
					s.FontSize(13),
					s.MaxWidth(func() s.Length { return s.Px(panelTabLabelLimit(tabsAvailW(), panelTabBaseChromeW)) }),
					s.SingleLine(true), s.Ellipsis("…"),
				)
			})
		})
		attachMiddleClose(sel)
		if ref.Kind == string(state.PanelTerminal) && tabCtxMenu != nil {
			overlay.BindRightClick(sel, func(pt ui.Point) {
				tabCtxMenu.Open(pt, ui.Untrack(labelFn), tabID)
			})
		}
		buildTabCloseButton(
			pal, controlCursor,
			fmt.Sprintf("panel-tab-close-%d", tabID), fmt.Sprintf("panel-tab-close-ico-%d", tabID),
			labelFn, isCurrent, chipHoverSig, func() { c.Close(tabID, false) }, attachMiddleClose,
		)
	})
}

const (
	panelTabBaseChromeW       float32 = 49
	panelTabInlineBaseChromeW float32 = 34
	panelTabFullWidthLimit            = panelTabBaseChromeW + panelTabLabelMaxWidth
)

func (c *Controller) panelTabChromeAndLabel(ent panelHeaderSlot, m locales.Messages, includeAudio bool) (chromeW float32, label string) {
	// 普通标签固定占位：左内边距 8 + 图标 13 + 图文间距 6 + 右内边距 4 + 关闭 16 + 外右内边距 2 = 49。
	chromeW = panelTabBaseChromeW
	if ent.key.inlineID != "" {
		if it, ok := c.lookupInlinePanelTab(ent.ref, ent.key.inlineID, m); ok {
			label = it.Title
			// 内联标签固定占位：左内边距 8 + 前导图标/Favicon 14 + 图文间距 6 + 右内边距 4 + 外右内边距 2 = 34。
			chromeW = panelTabInlineBaseChromeW
			if it.Closable {
				chromeW += 16
			}
			if includeAudio && (it.Audible || it.AudioMuted) {
				chromeW += 16
			}
		}
	}
	if label == "" {
		label = c.TabLabelFor(ent.ref, m)
	}
	return chromeW, label
}

func panelTabTextWidth(label string, uiCtx *ui.Context) float32 {
	var fam, lang string
	if uiCtx != nil {
		fam = uiCtx.Theme().Font
		lang = uiCtx.Locale()
	}
	var rawW float32
	for _, glyph := range ui.Shape(label, ui.Font{Family: fam, Size: 13, Lang: lang}) {
		rawW = max(rawW, glyph.X+glyph.Advance)
	}
	return float32(math.Ceil(float64(rawW)))
}

// activePanelTabMetrics 按同帧可用宽算出当前标签在内容里的左缘与自身渲染宽度，供羽化与动画居中复用。
func (c *Controller) activePanelTabMetrics(
	slots []panelHeaderSlot,
	ak panelHeaderSlotKey,
	tabsAvailW float32,
	m locales.Messages,
	uiCtx *ui.Context,
) (contentLeft, chipW float32) {
	var left float32
	for i, ent := range slots {
		if i > 0 {
			left += 2
		}
		chromeW, label := c.panelTabChromeAndLabel(ent, m, true)
		w := chromeW + min(panelTabLabelLimit(tabsAvailW, chromeW), panelTabTextWidth(label, uiCtx))
		if ent.key == ak {
			return left, w
		}
		left += w
	}
	return 0, 0
}

// panelTabsReservedWidth 按所有标签完整宽之和累加，封顶单个最宽标签宽度（文字上限 144 + 固定占位 49 = 193），
// 不依赖当前选中标签，也不计入内联标签声音图标显隐，确保切换标签或声音图标出现时项目切换器宽度不变。
func (c *Controller) panelTabsReservedWidth(slots []panelHeaderSlot, m locales.Messages, uiCtx *ui.Context) float32 {
	if len(slots) == 0 {
		return 0
	}
	var total float32
	for i, ent := range slots {
		if i > 0 {
			total += 2
		}
		chromeW, label := c.panelTabChromeAndLabel(ent, m, false)
		total += chromeW + min(panelTabLabelMaxWidth, panelTabTextWidth(label, uiCtx))
		if total >= panelTabFullWidthLimit {
			return panelTabFullWidthLimit
		}
	}
	return total
}
