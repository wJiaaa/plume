// popover.go 提供全应用共用的锚点浮层容器（零 *app 耦合，支持自动翻边、列边界约束、滚动渐隐边与 Esc/外侧关闭）。
package overlay

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

	PopoverWidthCompact float32 = 190
	PopoverWidthDefault float32 = 224
	PopoverWidthWide    float32 = 272
	PopoverWidthPanel   float32 = 300
)

// PopoverPlacement、PopoverAlign、PopoverSurface 分别定义浮层展开方向、对齐方式与正文内衬样式。
type (
	PopoverPlacement uint8
	PopoverAlign     uint8
	PopoverSurface   uint8
)

const (
	PlacementTop PopoverPlacement = iota
	PlacementBottom
	PlacementRight
)
const (
	AlignStart PopoverAlign = iota
	AlignCenter
	AlignEnd
)
const (
	SurfaceMenu  PopoverSurface = iota // 四边 4px 内衬 + 细滚动条 + 上下渐隐边
	SurfacePanel                       // 整块交给内容，不加外圈内衬与渐隐
)

// PopoverSpec 描述锚点浮层的定位、尺寸、槽位与关闭行为。
type PopoverSpec struct {
	Key              string
	Anchor           ui.Element // 锚点元素（替代 0.x 的 ui.Handle，直接传持久 Element 或 .Ref 捕获值）
	AnchorRect       ui.Rect
	AnchorRectFn     func() ui.Rect // 可选响应式矩形锚点（供外层常驻浮层跟踪随主题重挂载的内层按钮坐标）
	FromPoint        bool
	Point            ui.Point
	Placement        PopoverPlacement
	Align            PopoverAlign
	NoGap            bool
	Width            float32
	MinWidth         float32 // MatchAnchorWidth 启用时的最小宽度下限
	MatchAnchorWidth bool    // 为 true 时响应式跟随 Anchor.Size().Width，零值阶段回退 Width
	Height           float32
	MaxHeight        float32
	Column           ui.Element // 可选水平列边界约束容器（替代 0.x 的 ColumnHandle）
	Surface          PopoverSurface
	NoScroll         bool
	Role             ui.AccessRole
	Label            string
	ScrollState      *ui.ScrollState
	Header           func()
	NoHeaderDivider  bool // 为 true 时隐藏 Header 下方 1px 分隔线，用于清爽轻量菜单标题
	ScrollEdgeFade   bool // 为 true 时即便带有 Header/Footer 仍在滚动溢出边绘制柔和渐隐，防止文字被边线硬切
	Aside            func()
	Body             func(card ui.Element)
	Footer           func()
	NoExit           bool // 为 true 时关闭立即卸载，避免选择项后浮层半透明滞留造成拖影
	HandleEscape     bool
	OnClose          func()
	OnCard           func(card ui.Element)
}

// PopoverRowRadius 返回与浮层卡片同心的行圆角（卡片圆角减去 4px 内衬）。
func PopoverRowRadius(p theme.Palette) float32 {
	return max(float32(0), p.RCard-PopoverMenuInset)
}

// Popover 在顶层 Overlay 中渲染并精确定位一个锚点浮层。
func Popover(spec PopoverSpec) {
	c := ui.Current()
	pal := theme.Reader()
	readReduced := func() bool { return pal.Get().Reduced }
	hasRectAnchor := !spec.FromPoint && (spec.AnchorRectFn != nil || (spec.AnchorRect.W > 0 && spec.AnchorRect.H > 0))
	anchorEl := spec.Anchor
	if !spec.FromPoint && !hasRectAnchor && !anchorEl.Valid() {
		if spec.OnClose != nil {
			onClose := spec.OnClose
			c.Post(onClose)
		}
		return
	}

	winSize := c.Size()
	gap := PopoverGap
	if spec.FromPoint || spec.NoGap {
		gap = 0
	}

	role := spec.Role
	if role == 0 {
		role = ui.RoleMenu
	}

	place := popoverPlacement(spec.Placement, spec.Align, gap)
	enterSpec, exitSpec := splitPopoverMotion(PopoverMotion(spec.Placement), spec.NoExit)
	readAnchorRect := func() ui.Rect {
		if spec.FromPoint {
			return ui.Rect{X: spec.Point.X, Y: spec.Point.Y}
		}
		if spec.AnchorRectFn != nil {
			return spec.AnchorRectFn()
		}
		return spec.AnchorRect
	}

	// 坐标点或显式矩形锚点：先在独立 Overlay 放置不可交互锚盒，供紧随其后的 ui.AttachTo 统一自动翻边与贴边。
	target := anchorEl
	if spec.FromPoint || hasRectAnchor {
		anchorKey := spec.Key + "-rect"
		if spec.FromPoint {
			anchorKey = spec.Key + "-pt"
		}
		ui.Overlay(func() {
			target = ui.Box().Key(anchorKey).Style(
				style.Position(style.Absolute),
				style.Left(func() style.Length {
					r := readAnchorRect()
					return style.Px(min(max(float32(0), r.X), max(float32(0), winSize.Get().Width)))
				}),
				style.Top(func() style.Length {
					r := readAnchorRect()
					return style.Px(min(max(float32(0), r.Y), max(float32(0), winSize.Get().Height)))
				}),
				style.Width(func() style.Length { return style.Px(max(float32(0), readAnchorRect().W)) }),
				style.Height(func() style.Length { return style.Px(max(float32(0), readAnchorRect().H)) }),
			).IgnoreInput(true)
		})
	}

	buildPanel := func(panel ui.Element) {
		panelAttrs := []style.Attr{
			style.Direction(style.Vertical),
			style.Align(style.Stretch),
		}
		if !ui.Untrack(readReduced) {
			panelAttrs = append(panelAttrs, theme.MotionAttr(enterSpec))
		}

		var anchorSz ui.Reader[ui.Size]
		if spec.MatchAnchorWidth && target.Valid() {
			anchorSz = target.Size()
		}
		hasFixedW := spec.MatchAnchorWidth || spec.Width > 0 || spec.Role == 0 || spec.Role == ui.RoleMenu || spec.Role == ui.RoleList
		readWantW := func() float32 {
			w := spec.Width
			if anchorSz != nil {
				if aw := anchorSz.Get().Width; aw > 0 {
					w = aw
				}
			}
			if spec.MinWidth > 0 && w < spec.MinWidth {
				w = spec.MinWidth
			}
			if w <= 0 && (spec.Role == 0 || spec.Role == ui.RoleMenu || spec.Role == ui.RoleList) {
				w = PopoverWidthCompact
			}
			return w
		}
		if hasFixedW {
			panelAttrs = append(panelAttrs, style.Width(func() style.Length {
				availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
				return style.Px(min(readWantW(), availW))
			}))
		} else {
			panelAttrs = append(panelAttrs, style.MaxWidth(func() style.Length {
				return style.Px(max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2))
			}))
		}
		var maxHAttr style.Attr
		if spec.Height > 0 {
			panelAttrs = append(panelAttrs, style.Height(func() style.Length {
				availH := max(float32(120), winSize.Get().Height-PopoverEdgeMargin*2)
				return style.Px(min(spec.Height, availH))
			}))
		} else if spec.MaxHeight > 0 {
			maxHAttr = style.MaxHeight(func() style.Length {
				availH := max(float32(120), winSize.Get().Height-PopoverEdgeMargin*2)
				return style.Px(min(spec.MaxHeight, availH))
			})
			panelAttrs = append(panelAttrs, maxHAttr)
		}
		if gap > 0 && spec.Placement == PlacementRight && spec.Align == AlignStart && spec.Surface == SurfaceMenu && spec.Header == nil {
			panelAttrs = append(panelAttrs, style.Y(-(PopoverMenuInset + 1)))
		}
		if !spec.FromPoint && spec.Placement != PlacementRight && hasFixedW && spec.Column.Valid() {
			colSize := spec.Column.Size()
			var targetSize ui.Reader[ui.Size]
			if target.Valid() {
				targetSize = target.Size()
			}
			panelAttrs = append(panelAttrs, style.Dynamic(func() style.Attr {
				winW := winSize.Get().Width
				_ = colSize.Get()
				if targetSize != nil {
					_ = targetSize.Get()
				}
				availW := max(float32(160), winW-PopoverEdgeMargin*2)
				cardW := min(readWantW(), availW)
				col := spec.Column.Bounds()
				t := target.Bounds()
				if hasRectAnchor {
					t = readAnchorRect()
				}
				if col.W > 0 && t.W > 0 && col.W-8 >= cardW {
					colLeft := max(PopoverEdgeMargin, col.X+4)
					colRight := min(winW-PopoverEdgeMargin, col.X+col.W-4)
					if colRight-colLeft >= cardW {
						f := alignFraction(spec.Align)
						predicted := predictAttachAlongAxis(t.X, t.W, f, f, cardW, winW, PopoverEdgeMargin)
						want := min(max(colLeft, predicted), colRight-cardW)
						if dx := want - predicted; math.Abs(float64(dx)) > 0.5 {
							return style.X(dx)
						}
					}
				}
				return style.Attr{}
			}))
		}
		panel.Key(spec.Key + "-layer").Style(panelAttrs...)

		cardAttrs := []style.Attr{
			style.Align(style.Stretch),
			style.Grow(1), style.Shrink(1), style.MinHeight(0),
			style.Radius(func() float32 { return pal.Get().RCard }),
			style.Background(func() style.Color { return pal.Get().Float }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return pal.Get().LineFloat }),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr { return theme.PopoverShadowAttr(pal.Get().DarkMix) }),
		}
		if spec.Height <= 0 && spec.MaxHeight > 0 {
			cardAttrs = append(cardAttrs, maxHAttr)
		}
		card := ui.Column().Key(spec.Key).Style(cardAttrs...).Role(role).Label(spec.Label)
		if exitSpec.HasExit {
			card.Style(style.Dynamic(func() style.Attr {
				if readReduced() {
					return style.Attr{}
				}
				return theme.MotionAttr(exitSpec)
			}))
		}

		if spec.OnClose != nil {
			closed := false
			closeOnce := func() {
				if !closed {
					closed = true
					spec.OnClose()
				}
			}
			card.OnPressOutside(closeOnce)
			if !spec.HandleEscape {
				card.OverlayShortcut(0, ui.KeyEscape, closeOnce)
			}
		}
		if spec.OnCard != nil {
			spec.OnCard(card)
		}

		scrollState := spec.ScrollState
		if scrollState == nil {
			scrollState = ui.NewScrollState()
		}

		buildScrollBody := func() {
			if spec.NoScroll {
				ui.Column().Key(spec.Key+"-body").Style(style.Width(style.Fill), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
					if spec.Body != nil {
						spec.Body(card)
					}
				})
				return
			}
			wrapAttrs := []style.Attr{style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(0)}
			if spec.Surface == SurfaceMenu {
				wrapAttrs = append(wrapAttrs, style.Margin(PopoverMenuInset))
			}
			scrollWrap := ui.Column().Key(spec.Key + "-scroll-wrap").Style(wrapAttrs...)
			wrapSize := scrollWrap.Size()
			overflowing := ui.NewMemo(func() bool { return scrollState.MaxY() > 0.5 })

			scrollWrap.Children(func() {
				layout.NativeScroll(spec.Key+"-scroll", scrollState, layout.NativeScrollOptions{TopInset: 4, BottomInset: 4}, func() {
					bodyAttrs := []style.Attr{style.Width(style.Fill)}
					if spec.Surface == SurfaceMenu {
						bodyAttrs = append(bodyAttrs, style.When(overflowing, style.Padding(0, 12, 0, 0)))
					}
					ui.Column().Key(spec.Key + "-body").Style(bodyAttrs...).Children(func() {
						if spec.Body != nil {
							spec.Body(card)
						}
					})
				})
				// 浮层底色 p.Float 恒为不透明，用纯 GPU 渐变叠加条替代 MaskLinearGradient，避免每帧触发 CPU ClipMask。
				renderEdgeFade := func(fadeKey string, atTop bool, angle float32, heightMemo *ui.Memo[float32]) {
					edgeAttr := style.Bottom(0)
					if atTop {
						edgeAttr = style.Top(0)
					}
					ui.Show(func() bool { return heightMemo.Get() > 0.5 }, func() {
						fadeBox := ui.Box().Key(fadeKey).Style(
							style.Position(style.Absolute), edgeAttr, style.Left(0), style.Right(0),
							style.Height(func() style.Length { return style.Px(heightMemo.Get()) }),
							style.ZIndex(10),
						).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
							painter.FillGradient(r, layout.EdgeFadeGradient(pal.Peek().Float, angle), 0)
						})
						theme.RepaintOn(fadeBox, pal)
					})
				}
				maxTop, maxBot := float32(36), float32(48)
				if spec.ScrollEdgeFade && (spec.Header != nil || spec.Footer != nil) {
					maxTop, maxBot = 24, 28
				}
				if spec.Surface == SurfaceMenu && (spec.Header == nil || spec.ScrollEdgeFade) {
					renderEdgeFade(spec.Key+"-fade-top", true, 180, ui.NewMemo(func() float32 {
						sy, wrapH := scrollState.Y(), wrapSize.Get().Height
						if sy <= 1 || wrapH <= 20 {
							return 0
						}
						return min(min(maxTop, wrapH/5), sy)
					}))
				}
				if spec.Surface == SurfaceMenu && (spec.Footer == nil || spec.ScrollEdgeFade) {
					renderEdgeFade(spec.Key+"-fade-bottom", false, 0, ui.NewMemo(func() float32 {
						maxY, wrapH := scrollState.MaxY(), wrapSize.Get().Height
						rem := maxY - scrollState.Y()
						if maxY <= 0.5 || rem <= 1 || wrapH <= 20 {
							return 0
						}
						return min(min(maxBot, wrapH/5), rem)
					}))
				}
			})
		}

		card.Children(func() {
			if spec.Header != nil {
				hdrAttrs := []style.Attr{style.Width(style.Fill), style.NoShrink(true)}
				if !spec.NoHeaderDivider {
					hdrAttrs = append(hdrAttrs, style.BorderWidth(0, 0, 1, 0), style.BorderColor(func() style.Color { return pal.Get().LineFloat }))
				}
				ui.Column().Key(spec.Key + "-header").Style(hdrAttrs...).Children(spec.Header)
			}
			if spec.Aside != nil {
				ui.Row().Key(spec.Key+"-middle").Style(style.Width(style.Fill), style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
					spec.Aside()
					buildScrollBody()
				})
			} else {
				buildScrollBody()
			}
			if spec.Footer != nil {
				ui.Column().Key(spec.Key+"-footer").Style(
					style.Width(style.Fill), style.NoShrink(true),
					style.BorderColor(func() style.Color { return pal.Get().LineFloat }), style.BorderWidth(1, 0, 0, 0),
				).Children(spec.Footer)
			}
		})
	}
	ui.AttachTo(target, place, buildPanel)
}
