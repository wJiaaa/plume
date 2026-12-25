// popover_layout.go 提供锚点浮层的定位计算、列边界对齐、宽度模式求值与滚动内容插槽布局。
package overlay

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

func popoverPlacement(placement PopoverPlacement, align PopoverAlign, gap float32) ui.Placement {
	side := ui.SideTop
	switch placement {
	case PlacementBottom:
		side = ui.SideBottom
	case PlacementRight:
		side = ui.SideRight
	}
	al := style.Start
	switch align {
	case AlignCenter:
		al = style.Center
	case AlignEnd:
		al = style.End
	}
	return ui.Placement{Side: side, Align: al, Offset: gap, EdgeMargin: PopoverEdgeMargin}
}

// predictAttachAlongAxis 对齐 MYGO/ui/layer.go:429-450 的真实水平放置算法：
// RTL 下镜像 Start/End 对齐，随后仅按窗口边距钳制到 [edge, limit-edge-size]，不再模拟已过时的横向翻转。
func predictAttachAlongAxis(t0, tsize float32, align PopoverAlign, size, limit, edge float32, rtl bool) float32 {
	if rtl {
		switch align {
		case AlignEnd:
			align = AlignStart
		case AlignStart:
			align = AlignEnd
		}
	}
	var v float32
	switch align {
	case AlignCenter:
		v = t0 + tsize/2 - size/2
	case AlignEnd:
		v = t0 + tsize - size
	default:
		v = t0
	}
	return max(min(v, limit-edge-size), edge)
}

func makePopoverWidthSolver(
	spec PopoverSpec,
	hasRectAnchor bool,
	readAnchorRect func() ui.Rect,
	target ui.Element,
	targetSize ui.Reader[ui.Size],
) (func(availW float32) (float32, bool), bool) {
	useFixed := spec.WidthMode == WidthMatchAnchor ||
		spec.WidthMode == WidthFixed ||
		(spec.WidthMode == WidthAuto && (spec.Width > 0 || spec.Role == 0 || spec.Role == ui.RoleMenu || spec.Role == ui.RoleList))

	solve := func(availW float32) (float32, bool) {
		switch spec.WidthMode {
		case WidthMatchAnchor:
			var w float32
			if hasRectAnchor {
				w = readAnchorRect().W
			} else {
				if targetSize != nil {
					w = targetSize.Get().Width
				}
				if w <= 0 && target.Valid() {
					w = target.Bounds().W
				}
			}
			if w <= 0 {
				w = spec.Width
			}
			if spec.MinWidth > 0 && w < spec.MinWidth {
				w = spec.MinWidth
			}
			if spec.MaxWidth > 0 && w > spec.MaxWidth {
				w = spec.MaxWidth
			}
			if w <= 0 {
				w = PopoverWidthCompact
			}
			return min(w, availW), true
		case WidthFixed:
			w := spec.Width
			if w <= 0 {
				w = PopoverWidthDefault
			}
			return min(w, availW), true
		case WidthClamp:
			return 0, false
		default:
			w := spec.Width
			if w <= 0 && (spec.Role == 0 || spec.Role == ui.RoleMenu || spec.Role == ui.RoleList) {
				w = PopoverWidthCompact
			}
			if w > 0 {
				return min(w, availW), true
			}
			return 0, false
		}
	}
	return solve, useFixed
}

type popoverColumnGeom struct {
	col ui.Rect
	tgt ui.Rect
}

func popoverColumnClampAttr(
	spec PopoverSpec,
	winSize ui.Reader[ui.Size],
	target ui.Element,
	hasRectAnchor bool,
	readAnchorRect func() ui.Rect,
	calcWantWidth func(float32) (float32, bool),
) style.Attr {
	c := ui.Current()
	readGeom := func() popoverColumnGeom {
		var tgt ui.Rect
		if !hasRectAnchor && target.Valid() {
			tgt = target.Bounds()
		}
		return popoverColumnGeom{
			col: spec.Column.Bounds(),
			tgt: tgt,
		}
	}
	// 用 AfterFrame 回读 Column 与锚点的真实窗口矩形，同时覆盖尺寸变化与纯位移变化（如侧栏展开推动列平移）；
	// 几何未变时不写入信号，稳态零额外帧。
	geomSig := ui.NewSignal(readGeom())
	ui.AfterFrame(func() {
		if !spec.Column.Valid() {
			return
		}
		next := readGeom()
		if next != geomSig.Peek() {
			geomSig.Set(next)
		}
	})
	return style.Dynamic(func() style.Attr {
		winW := winSize.Get().Width
		rtl := c.Direction() == ui.RightToLeft
		geom := geomSig.Get()
		availW := max(float32(160), winW-PopoverEdgeMargin*2)
		cardW, hasFixed := calcWantWidth(availW)
		if !hasFixed || cardW <= 0 {
			return style.Attr{}
		}
		col := geom.col
		t := geom.tgt
		if hasRectAnchor {
			t = readAnchorRect()
		}
		if col.W > 0 && t.W > 0 && col.W-8 >= cardW {
			colLeft := max(PopoverEdgeMargin, col.X+4)
			colRight := min(winW-PopoverEdgeMargin, col.X+col.W-4)
			if colRight-colLeft >= cardW {
				predicted := predictAttachAlongAxis(t.X, t.W, spec.Align, cardW, winW, PopoverEdgeMargin, rtl)
				want := min(max(colLeft, predicted), colRight-cardW)
				if dx := want - predicted; math.Abs(float64(dx)) > 0.5 {
					return style.X(dx)
				}
			}
		}
		return style.Attr{}
	})
}

func buildPopoverContent(spec PopoverSpec, card ui.Element) {
	pal := theme.Reader()
	scrollState := spec.ScrollState
	if scrollState == nil {
		scrollState = ui.NewScrollState()
	}
	hasTopChrome := spec.Header != nil || spec.Search != nil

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
			layout.NativeScroll(spec.Key+"-scroll", scrollState, layout.NativeScrollOptions{TopInset: 4, BottomInset: func() float32 { return 4 }}, func() {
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
			// 浮层底色 cur.Float 恒为不透明，用纯 GPU 渐变叠加条替代 MaskLinearGradient，避免每帧触发 CPU ClipMask。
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
			if spec.ScrollEdgeFade && (hasTopChrome || spec.Footer != nil) {
				maxTop, maxBot = 24, 28
			}
			if spec.Surface == SurfaceMenu && (!hasTopChrome || spec.ScrollEdgeFade) {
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

	if spec.Header != nil {
		hdrAttrs := []style.Attr{style.Width(style.Fill), style.NoShrink(true)}
		if !spec.NoHeaderDivider && spec.Search == nil {
			hdrAttrs = append(hdrAttrs, style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.BorderStrong))
		}
		ui.Column().Key(spec.Key + "-header").Style(hdrAttrs...).Children(spec.Header)
	}
	if spec.Search != nil {
		ui.Column().Key(spec.Key+"-search").Style(
			style.Width(style.Fill), style.NoShrink(true),
			style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.BorderStrong),
		).Children(spec.Search)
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
		ftrAttrs := []style.Attr{style.Width(style.Fill), style.NoShrink(true)}
		if !spec.NoFooterDivider {
			ftrAttrs = append(ftrAttrs, style.BorderColor(style.Palette.BorderStrong), style.BorderWidth(1, 0, 0, 0))
		}
		ui.Column().Key(spec.Key + "-footer").Style(ftrAttrs...).Children(spec.Footer)
	}
}
