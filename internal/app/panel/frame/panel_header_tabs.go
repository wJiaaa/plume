// panel_header_tabs.go 实现右侧面板顶栏标签条的横向滚轮物理映射、GPU 边缘渐隐遮罩与单个可关闭标签芯片。
package frame

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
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

type panelTabGeom struct {
	left, w, view float32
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
	geom func() panelTabGeom,
) {
	edgefade.Attach(scroll, func() edgefade.Spec {
		g := geom()
		maxX := scrollSt.MaxX()
		curX := scrollSt.X()
		if g.view <= 1 || maxX <= 1 {
			return edgefade.Spec{}
		}
		fadeW := min(panelTabFadeWidth, panelTabRoom(g.view, g.w))
		if fadeW <= 0.5 {
			return edgefade.Spec{}
		}
		var leftPx, rightPx float32
		if curX > 0.5 {
			leftPx = min(fadeW, min(g.view/2, curX))
		}
		if rem := maxX - curX; maxX > 2 && rem > 2 {
			rightPx = min(fadeW, min(g.view/2, rem))
		}
		return edgefade.Spec{LeftFade: leftPx, RightFade: rightPx}
	})
}

// panelTabRoom 返回当前标签与可视区两侧的对等余量（限制在 0..30），供羽化宽与同帧对齐共用。
func panelTabRoom(viewW, chipW float32) float32 {
	return min(panelTabFadeWidth+4, max(float32(0), (viewW-chipW)/2))
}

// panelTabLabelLimit 按标签区同帧实际可用宽扣减标签固定占位，返回自适应文字上限（限制在 0..144）。
func panelTabLabelLimit(tabLimitW, chromeW float32) float32 {
	return min(panelTabLabelMaxWidth, max(float32(0), tabLimitW-chromeW))
}

// panelTabAlignX 按同帧几何 g 将当前滚动偏移钳制到使激活标签完整可见且避开两侧余量 room 的最小滚动位置；
// 标签比标签区更宽时 room 为 0 且 hi < lo，以左缘贴齐露出图标与名称开头。
func panelTabAlignX(curX float32, g panelTabGeom) float32 {
	room := panelTabRoom(g.view, g.w)
	hi := g.left - room
	lo := g.left + g.w + room - g.view
	return max(0, min(hi, max(lo, curX)))
}

// attachTabRevealEffect 仅依赖与标签宽度同源的同帧几何 geom，在布局前直接调用 ScrollTo 并交由框架按当帧最新 maxX 钳制；
// 静止、慢速拖动分隔条/窗口/侧栏与面板动画共用同一套几何与公式，避免滞后一帧的测量尺寸引发漂移、裁切或回弹。
func attachTabRevealEffect(
	scrollSt *ui.ScrollState,
	isCurrent func() bool,
	animating func() bool,
	geom func() panelTabGeom,
	revealSeq ui.Reader[uint64],
) {
	if scrollSt == nil {
		return
	}
	var last panelTabGeom
	lastSeq := revealSeq.Peek()
	ui.Effect(func() {
		seq, anim := revealSeq.Get(), animating != nil && animating()
		if !isCurrent() {
			last, lastSeq = panelTabGeom{}, seq
			return
		}
		g := geom()
		if g.w <= 0 || g.view <= 1 {
			return
		}
		curX := ui.Untrack(scrollSt.X)
		shown := last.left >= curX-0.5 && last.left+last.w <= curX+last.view+0.5
		skip := !anim && seq == lastSeq && (g == last || (g.view == last.view && !shown))
		last, lastSeq = g, seq
		if skip {
			return
		}
		if anim {
			// 面板动画期间维持左缘减余量的目标偏移，避免牵动既有逐帧对齐行为。
			curX = math.MaxFloat32
		}
		scrollSt.ScrollTo(panelTabAlignX(curX, g), 0)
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
	geom func() panelTabGeom,
	tabLimitW func() float32,
	revealSeq ui.Reader[uint64],
	scrollSt *ui.ScrollState,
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
	attachTabRevealEffect(scrollSt, isCurrent, animating, geom, revealSeq)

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
					s.MaxWidth(func() s.Length { return s.Px(panelTabLabelLimit(tabLimitW(), panelTabBaseChromeW)) }),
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
	panelTabBaseChromeW        float32 = 49
	panelTabInlineFixedChromeW float32 = 20 // 左内边距 8 + 图文间距 6 + 右内边距 4 + 外右内边距 2
	panelTabFullWidthLimit             = panelTabBaseChromeW + panelTabLabelMaxWidth
)

// inlineTabChromeW 按实际渲染的前导标识（Favicon/徽章 14px，常规图标 13px）、声音与关闭按钮（各 16px）算出固定占位。
func inlineTabChromeW(it stateplugins.PanelInlineTab, ok, includeAudio bool) float32 {
	if !ok {
		return panelTabBaseChromeW
	}
	w := panelTabInlineFixedChromeW + 13
	if it.Favicon != nil || it.BadgeText != "" {
		w = panelTabInlineFixedChromeW + 14
	}
	if it.Closable {
		w += 16
	}
	if includeAudio && (it.Audible || it.AudioMuted) {
		w += 16
	}
	return w
}

func (c *Controller) panelTabChromeAndLabel(ent panelHeaderSlot, m locales.Messages, includeAudio bool) (chromeW float32, label string) {
	// 普通标签固定占位：左内边距 8 + 图标 13 + 图文间距 6 + 右内边距 4 + 关闭 16 + 外右内边距 2 = 49。
	chromeW = panelTabBaseChromeW
	if ent.key.inlineID != "" {
		it, ok := c.lookupInlinePanelTab(ent.ref, ent.key.inlineID, m)
		chromeW = inlineTabChromeW(it, ok, includeAudio)
		if ok {
			label = it.Title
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
	return rawW
}

// activePanelTabMetrics 按同帧可用宽算出当前标签在内容里的左缘与自身渲染宽度，供羽化与同帧对齐复用。
func (c *Controller) activePanelTabMetrics(
	slots []panelHeaderSlot,
	ak panelHeaderSlotKey,
	tabLimitW float32,
	m locales.Messages,
	uiCtx *ui.Context,
) (contentLeft, chipW float32) {
	var left float32
	for i, ent := range slots {
		if i > 0 {
			left += 2
		}
		chromeW, label := c.panelTabChromeAndLabel(ent, m, true)
		w := chromeW + min(panelTabLabelLimit(tabLimitW, chromeW), panelTabTextWidth(label, uiCtx))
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
	return float32(math.Ceil(float64(total)))
}
