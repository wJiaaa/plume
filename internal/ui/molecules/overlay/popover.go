// popover.go 提供全应用共用的锚点浮层容器（零 *app 耦合，支持自动翻边、列边界约束、滚动渐隐边与 Esc/外侧关闭）。
package overlay

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// 浮层布局与标准宽度四档（对齐 Satin Popover 规范）。
const (
	PopoverGap        float32 = 8   // 弹层与锚点控件之间的呼吸缝
	PopoverEdgeMargin float32 = 12  // 弹层与窗口四边的最小留白
	PopoverMenuInset  float32 = 4   // 菜单正文四边内衬
	PopoverMenuRowH   float32 = 28  // 标准菜单行高
	PopoverMaxHeight  float32 = 340 // 普通列表菜单默认上限

	PopoverWidthCompact float32 = 190 // 纯动作菜单（会话菜单、项目菜单）
	PopoverWidthDefault float32 = 224 // 普通下拉/单选菜单（思考档位）
	PopoverWidthWide    float32 = 272 // 带搜索框、两行说明或滚动列表
	PopoverWidthPanel   float32 = 300 // 读数与详情面板（通知、上下文用量）
)

// PopoverPlacement 定义浮层相对锚点的首选展开方向。
type PopoverPlacement uint8

const (
	PlacementTop PopoverPlacement = iota
	PlacementBottom
	PlacementRight
)

// PopoverAlign 定义浮层沿对齐轴的对齐方式。
type PopoverAlign uint8

const (
	AlignStart PopoverAlign = iota
	AlignCenter
	AlignEnd
)

// PopoverSurface 定义浮层正文的内衬与滚动渐隐样式。
type PopoverSurface uint8

const (
	SurfaceMenu  PopoverSurface = iota // 四边 4px 内衬 + 细滚动条 + 上下渐隐边
	SurfacePanel                       // 整块交给内容，不加外圈内衬与渐隐
)

// PopoverSpec 描述锚点浮层的定位、尺寸、槽位与关闭行为。
type PopoverSpec struct {
	Key             string
	AnchorHandle    ui.Handle
	AnchorRect      ui.Rect
	FromPoint       bool
	Point           ui.Point
	Placement       PopoverPlacement
	Align           PopoverAlign
	NoGap           bool
	Width           float32
	Height          float32
	MaxHeight       float32
	ColumnHandle    ui.Handle
	Surface         PopoverSurface
	NoScroll        bool
	Role            ui.Role
	Label           string
	ScrollState     *ui.ScrollState
	Header          func()
	NoHeaderDivider bool // 为 true 时隐藏 Header 下方 1px 分隔线，用于清爽轻量菜单标题
	ScrollEdgeFade  bool // 为 true 时即便带有 Header/Footer 仍在滚动溢出边绘制柔和渐隐，防止文字被边线硬切
	Aside           func()
	Body            func(card ui.Element)
	Footer          func()
	NoExit          bool // 为 true 时关闭立即卸载，避免选择项后浮层半透明滞留造成拖影
	HandleEscape    bool
	OnClose         func()
	OnCard          func(card ui.Element)
}

// PopoverRowRadius 返回与浮层卡片同心的行圆角（卡片圆角减去 4px 内衬）。
func PopoverRowRadius(p theme.Palette) float32 {
	return max(float32(0), p.RCard-PopoverMenuInset)
}

func popoverAnchors(placement PopoverPlacement, align PopoverAlign) (at, self ui.Anchor) {
	switch placement {
	case PlacementBottom:
		switch align {
		case AlignCenter:
			return ui.AnchorBottom, ui.AnchorTop
		case AlignEnd:
			return ui.AnchorBottomEnd, ui.AnchorTopEnd
		default:
			return ui.AnchorBottomStart, ui.AnchorTopStart
		}
	case PlacementRight:
		switch align {
		case AlignCenter:
			return ui.AnchorEnd, ui.AnchorStart
		case AlignEnd:
			return ui.AnchorBottomEnd, ui.AnchorBottomStart
		default:
			return ui.AnchorTopEnd, ui.AnchorTopStart
		}
	default: // PlacementTop
		switch align {
		case AlignCenter:
			return ui.AnchorTop, ui.AnchorBottom
		case AlignEnd:
			return ui.AnchorTopEnd, ui.AnchorBottomEnd
		default:
			return ui.AnchorTopStart, ui.AnchorBottomStart
		}
	}
}

// PopoverMotion 返回与首选方向匹配且可随 AttachTo 翻边自动镜像的浮层过渡参数。
// 显式关闭 Scale（保留位移与淡入淡出），避免宽屏大坐标下与 Opacity 离屏组叠加触发 CPU ClipMask 与 Metal 纹理堆积。
func PopoverMotion(placement PopoverPlacement) ui.ElementTransition {
	pop := motion.Popover()
	enter, exit := *pop.Enter, *pop.Exit
	enter.Flip, exit.Flip = true, true
	enter.Scale, exit.Scale = 0, 0
	switch placement {
	case PlacementTop:
		enter.X, exit.X = 0, 0
		enter.Y, exit.Y = 6, 6
	case PlacementRight:
		enter.X, exit.X = -6, -6
		enter.Y, exit.Y = 0, 0
	default: // PlacementBottom
		enter.X, exit.X = 0, 0
		enter.Y, exit.Y = -6, -6
	}
	pop.Enter, pop.Exit = &enter, &exit
	return pop
}

func predictAttachAlongAxis(t0, tsize, at, self, size, limit, edge float32) float32 {
	pos := func(a, s float32) float32 { return t0 + a*tsize - s*size }
	over := func(v float32) float32 {
		return max(float32(0), edge-v) + max(float32(0), v+size-(limit-edge))
	}
	p := pos(at, self)
	if over(p) > 0 {
		if q := pos(1-at, 1-self); over(q) < over(p) {
			p = q
		}
	}
	if over(p) > 0 {
		p = max(edge, min(p, limit-edge-size))
	}
	return p
}

func alignFraction(align PopoverAlign) float32 {
	switch align {
	case AlignCenter:
		return 0.5
	case AlignEnd:
		return 1
	default:
		return 0
	}
}

// Popover 在顶层 Overlay 中渲染并精确定位一个锚点浮层。
func Popover(c *ui.Context, p theme.Palette, spec PopoverSpec) {
	hasRectAnchor := !spec.FromPoint && spec.AnchorRect.W > 0 && spec.AnchorRect.H > 0
	var anchorEl ui.Element
	if !spec.FromPoint && !hasRectAnchor {
		anchorEl = c.Resolve(spec.AnchorHandle)
		if !anchorEl.Valid() {
			if spec.OnClose != nil {
				spec.OnClose()
			}
			return
		}
	}

	winW, winH := c.Size()
	availW := max(float32(160), winW-PopoverEdgeMargin*2)
	availH := max(float32(120), winH-PopoverEdgeMargin*2)
	cardW := spec.Width
	if cardW <= 0 && (spec.Role == 0 || spec.Role == ui.RoleMenu || spec.Role == ui.RoleList) {
		cardW = PopoverWidthCompact
	}
	if cardW > 0 {
		cardW = min(cardW, availW)
	}

	gap := PopoverGap
	if spec.FromPoint || spec.NoGap {
		gap = 0
	}

	role := spec.Role
	if role == 0 {
		role = ui.RoleMenu
	}

	at, self := popoverAnchors(spec.Placement, spec.Align)
	popTrans := PopoverMotion(spec.Placement)
	if spec.NoExit {
		popTrans.Exit = nil
		popTrans.ExitDuration = -1
	}

	ui.Overlay(c, func() {
		target := anchorEl
		if spec.FromPoint {
			px := min(max(float32(0), spec.Point.X), max(float32(0), winW))
			py := min(max(float32(0), spec.Point.Y), max(float32(0), winH))
			target = ui.Box(c.Key(spec.Key+"-pt")).Absolute().Left(px).Top(py).Size(0, 0).IgnoreInput(true)
		} else if hasRectAnchor {
			rx := min(max(float32(0), spec.AnchorRect.X), max(float32(0), winW))
			ry := min(max(float32(0), spec.AnchorRect.Y), max(float32(0), winH))
			target = ui.Box(c.Key(spec.Key+"-rect")).Absolute().Left(rx).Top(ry).Size(spec.AnchorRect.W, spec.AnchorRect.H).IgnoreInput(true)
		}

		card := p.Motion(ui.Column(c.Key(spec.Key)).
			AlignItems(ui.Stretch).
			AttachTo(target, at, self).
			AttachEdgeMargin(PopoverEdgeMargin).
			AttachedOrigin().
			Radius(p.RCard).
			Background(p.Float).
			Border(1, p.LineFloat).
			Clip().
			Role(role).
			Label(spec.Label), popTrans)
		p.ApplyPopoverShadow(card)

		if cardW > 0 {
			card.Width(cardW)
		} else {
			card.MaxWidth(availW)
		}
		if spec.Height > 0 {
			card.Height(min(spec.Height, availH))
		} else if spec.MaxHeight > 0 {
			card.MaxHeight(min(spec.MaxHeight, availH))
		}

		if gap > 0 {
			switch spec.Placement {
			case PlacementTop:
				card.Margin(0, 0, gap, 0)
			case PlacementBottom:
				card.Margin(gap, 0, 0, 0)
			case PlacementRight:
				bottomMargin := float32(0)
				if spec.Align == AlignStart && spec.Surface == SurfaceMenu && spec.Header == nil {
					bottomMargin = PopoverMenuInset + 1
				}
				card.Margin(0, 0, bottomMargin, gap)
			}
		}

		if !spec.FromPoint && spec.Placement != PlacementRight && cardW > 0 {
			col := spec.ColumnHandle.Bounds(c)
			t := target.Bounds()
			if hasRectAnchor {
				t = spec.AnchorRect
			}
			if col.W > 0 && t.W > 0 && col.W-8 >= cardW {
				colLeft := max(PopoverEdgeMargin, col.X+4)
				colRight := min(winW-PopoverEdgeMargin, col.X+col.W-4)
				if colRight-colLeft >= cardW {
					f := alignFraction(spec.Align)
					predicted := predictAttachAlongAxis(t.X, t.W, f, f, cardW, winW, PopoverEdgeMargin)
					want := min(max(colLeft, predicted), colRight-cardW)
					if dx := want - predicted; math.Abs(float64(dx)) > 0.5 {
						card.Left(dx)
					}
				}
			}
		}

		if spec.OnClose != nil {
			if card.PressedOutside() || (!spec.HandleEscape && card.OverlayShortcut(0, ui.KeyEscape)) {
				spec.OnClose()
			}
		}
		if spec.OnCard != nil {
			spec.OnCard(card)
		}

		scrollState := spec.ScrollState
		if scrollState == nil {
			scrollState = ui.Local(card, "popover-scroll", func() ui.ScrollState { return ui.ScrollState{} })
		}

		buildScrollBody := func() {
			if spec.NoScroll {
				ui.Column(c.Key(spec.Key + "-body")).FillWidth().Grow(1).Shrink(1).MinWidth(0).MinHeight(0).Children(func() {
					if spec.Body != nil {
						spec.Body(card)
					}
				})
				return
			}
			scrollWrap := ui.Column(c.Key(spec.Key + "-scroll-wrap")).Grow(1).Shrink(1).MinWidth(0).MinHeight(0)
			if spec.Surface == SurfaceMenu {
				scrollWrap.Margin(PopoverMenuInset)
			}
			overflowing := scrollState.MaxY > 0.5
			var topFadeH, bottomFadeH float32
			if spec.Surface == SurfaceMenu {
				topFade := (spec.Header == nil || spec.ScrollEdgeFade) && scrollState.Y > 1
				bottomFade := overflowing && (spec.Footer == nil || spec.ScrollEdgeFade) && (scrollState.MaxY-scrollState.Y) > 1
				if wrapH := scrollWrap.Bounds().H; wrapH > 20 && (topFade || bottomFade) {
					maxTop, maxBot := float32(36), float32(48)
					if spec.ScrollEdgeFade && (spec.Header != nil || spec.Footer != nil) {
						maxTop, maxBot = 24, 28
					}
					if topFade {
						topFadeH = min(min(maxTop, wrapH/5), scrollState.Y)
					}
					if bottomFade {
						bottomFadeH = min(min(maxBot, wrapH/5), scrollState.MaxY-scrollState.Y)
					}
				}
			}

			scrollWrap.Children(func() {
				layout.NativeScroll(c, p, spec.Key+"-scroll", scrollState, layout.NativeScrollOptions{
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					content := ui.Column(c.Key(spec.Key + "-body")).FillWidth()
					if spec.Surface == SurfaceMenu && overflowing {
						content.Padding(0, 12, 0, 0)
					}
					content.Children(func() {
						if spec.Body != nil {
							spec.Body(card)
						}
					})
				})
				// 浮层底色 p.Float 恒为不透明，用纯 GPU 渐变叠加条替代 MaskLinearGradient，避免每帧触发 CPU ClipMask。
				if topFadeH > 0.5 {
					ui.Box(c.Key(spec.Key + "-fade-top")).Absolute().Top(0).Left(0).Right(0).Height(topFadeH).
						IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
						painter.FillGradient(r, layout.EdgeFadeGradient(p.Float, 180), 0)
					})
				}
				if bottomFadeH > 0.5 {
					ui.Box(c.Key(spec.Key + "-fade-bottom")).Absolute().Bottom(0).Left(0).Right(0).Height(bottomFadeH).
						IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
						painter.FillGradient(r, layout.EdgeFadeGradient(p.Float, 0), 0)
					})
				}
			})
		}

		card.Children(func() {
			if spec.Header != nil {
				hdr := ui.Column(c.Key(spec.Key + "-header")).FillWidth().Shrink(0)
				if !spec.NoHeaderDivider {
					hdr.BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat)
				}
				hdr.Children(spec.Header)
			}
			if spec.Aside != nil {
				ui.Row(c.Key(spec.Key + "-middle")).FillWidth().Grow(1).Shrink(1).MinHeight(0).
					AlignItems(ui.Stretch).Children(func() {
					spec.Aside()
					buildScrollBody()
				})
			} else {
				buildScrollBody()
			}
			if spec.Footer != nil {
				ui.Column(c.Key(spec.Key+"-footer")).FillWidth().Shrink(0).
					BorderWidth(1, 0, 0, 0).BorderColor(p.LineFloat).Children(spec.Footer)
			}
		})
	})
}
