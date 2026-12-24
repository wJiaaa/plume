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
// 零 Element.Mask（杜绝 CPU ClipMask 与 Metal waitLast() 停顿）、不阻断点击/悬停。
func (c *Controller) attachPanelTabEdgeFades(scroll ui.Element, scrollSt *ui.ScrollState, wrapSize ui.Reader[ui.Size]) {
	edgefade.Attach(scroll, func() edgefade.Spec {
		viewW := wrapSize.Get().Width
		maxX := scrollSt.MaxX()
		curX := scrollSt.X()
		if viewW <= 1 || maxX <= 1 {
			return edgefade.Spec{}
		}
		var leftPx, rightPx float32
		if curX > 0.5 {
			leftPx = min(panelTabFadeWidth, min(viewW/2, curX))
		}
		if rem := maxX - curX; maxX > 2 && rem > 2 {
			rightPx = min(panelTabFadeWidth, min(viewW/2, rem))
		}
		return edgefade.Spec{LeftFade: leftPx, RightFade: rightPx}
	})
}

// panelTabRevealTargetX 计算动画期间（及单标签宽于可视区时）将激活标签滚入可视区的目标偏移：
// 首标签滚回 0；末标签滚至 math.MaxFloat32 交由框架按当帧 maxX 钳制；中间标签按可视区余量平滑收放左羽化留白，
// 既避开左羽化区又在紧凑宽度下保住右侧关闭按钮。点击切换和动画停后由 revealPanelTabInScroll 执行最小滚动。
func panelTabRevealTargetX(contentLeft, chipW, viewW float32, isFirst, isLast bool) float32 {
	if isFirst {
		return 0
	}
	if isLast {
		return math.MaxFloat32
	}
	leftPad := panelTabFadeWidth + 4
	pad := min(leftPad, max(float32(0), viewW-chipW-2))
	return max(float32(0), contentLeft-pad)
}

// revealPanelTabInScroll 确保激活标签页在横向滚动容器内完整可见，并避开左右缘渐隐羽化区避免切成半截残影。
// 中间标签采用最小滚动并按可视区余量收窄留白，避免点击时标签被甩到最左端，也与动画末帧位置无缝衔接。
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
	contentLeft := max(float32(0), cr.X-sr.X+curX)
	if inner.Valid() {
		contentLeft = max(float32(0), cr.X-inner.Bounds().X)
	}
	// 单个标签宽于可视区时优先对齐左端，确保露出图标与名称开头，而非仅露关闭按钮。
	if cr.W >= sr.W-2 {
		scrollSt.ScrollTo(panelTabRevealTargetX(contentLeft, cr.W, sr.W, isFirst, isLast), 0)
		return true
	}
	if isFirst {
		if curX > 0.5 {
			scrollSt.ScrollTo(0, 0)
		}
		return true
	}
	if isLast {
		if maxX-curX > 0.5 {
			scrollSt.ScrollTo(math.MaxFloat32, 0)
		}
		return true
	}
	leftPad := min(panelTabFadeWidth+4, max(float32(0), sr.W-cr.W-2))
	rightPad := min(panelTabFadeWidth+4, max(float32(0), sr.W-cr.W-leftPad))
	if cr.X+cr.W > sr.X+sr.W-rightPad {
		delta := (cr.X + cr.W) - (sr.X + sr.W - rightPad)
		scrollSt.ScrollTo(min(maxX, curX+delta), 0)
		return true
	}
	if curX > 0.5 && cr.X < sr.X+leftPad {
		delta := (sr.X + leftPad) - cr.X
		scrollSt.ScrollTo(max(float32(0), curX-delta), 0)
	}
	return true
}

// attachTabRevealEffect 在激活标签挂载、切换、面板动画或顶栏缩宽时自动将其滚入可视区，避开边缘渐隐区。
// 动画期间不依赖滞后一帧的 wrapSize/MaxX 信号，改由面板动画进度与同帧可视宽估算驱动并在布局前直接调用 ScrollTo，
// 交由框架当帧 layout 之后、绘制之前按最新 maxX 钳制生效，杜绝动画途中标签消失、左缘反转与停下后跳变。
func attachTabRevealEffect(
	uiCtx *ui.Context,
	chip ui.Element,
	isCurrent func() bool,
	animating func() bool,
	animProgress func() float32,
	animTabViewW func() float32,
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
			cr := chip.Bounds()
			if cr.W <= 1 {
				return
			}
			isFirst, isLast := edgePos()
			if isFirst {
				scrollSt.ScrollTo(0, 0)
				return
			}
			if isLast {
				scrollSt.ScrollTo(math.MaxFloat32, 0)
				return
			}
			if !inner.Valid() {
				return
			}
			contentLeft := max(float32(0), cr.X-inner.Bounds().X)
			viewW := scroll.Bounds().W
			if animTabViewW != nil {
				viewW = animTabViewW()
			}
			scrollSt.ScrollTo(panelTabRevealTargetX(contentLeft, cr.W, viewW, false, false), 0)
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
		maxXGrew := maxX > 1 && lastMaxX <= 1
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
		isFirst, isLast := edgePos()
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
	attachTabRevealEffect(uiCtx, chip, isCurrent, animating, animProgress, animTabViewW, initNeedReveal, revealSeq, edgePos, inner, scroll, scrollSt, wrapSize)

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
					s.MaxWidth(panelTabLabelMaxWidth),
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

const panelTabFullWidthLimit = float32(49) + panelTabLabelMaxWidth

// panelTabsReservedWidth 按所有标签完整宽之和累加，封顶单个最宽标签宽度（文字上限 144 + 固定占位 49 = 193），
// 不依赖当前选中标签，也不计入内联标签声音图标显隐，确保切换标签或声音图标出现时项目切换器宽度不变。
func (c *Controller) panelTabsReservedWidth(slots []panelHeaderSlot, m locales.Messages, uiCtx *ui.Context) float32 {
	if len(slots) == 0 {
		return 0
	}
	var fam, lang string
	if uiCtx != nil {
		fam = uiCtx.Theme().Font
		lang = uiCtx.Locale()
	}
	font := ui.Font{Family: fam, Size: 13, Lang: lang}
	var total float32
	for i, ent := range slots {
		if i > 0 {
			total += 2
		}
		// 普通标签固定占位：左内边距 8 + 图标 13 + 图文间距 6 + 右内边距 4 + 关闭 16 + 外右内边距 2 = 49。
		var label string
		chromeW := float32(49)
		if ent.key.inlineID != "" {
			if it, ok := c.lookupInlinePanelTab(ent.ref, ent.key.inlineID, m); ok {
				label = it.Title
				// 内联标签固定占位：左内边距 8 + 前导图标/Favicon 14 + 图文间距 6 + 右内边距 4 + 外右内边距 2 = 34。
				// 不计入声音图标宽度，避免音频状态变化牵动项目切换器跳宽。
				chromeW = 34
				if it.Closable {
					chromeW += 16
				}
			}
		}
		if label == "" {
			label = c.TabLabelFor(ent.ref, m)
		}
		var rawW float32
		for _, glyph := range ui.Shape(label, font) {
			rawW = max(rawW, glyph.X+glyph.Advance)
		}
		total += chromeW + min(panelTabLabelMaxWidth, float32(math.Ceil(float64(rawW))))
		if total >= panelTabFullWidthLimit {
			return panelTabFullWidthLimit
		}
	}
	return total
}
