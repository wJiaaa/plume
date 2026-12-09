// status_morph.go 实现灵动岛原地弹簧变形展开浮层（ui.Overlay）：
// 从文档流胶囊精确 footprint 宽高圆角同步临界阻尼弹簧舒展为 384px+ 详情卡片，
// 空间自适应（底部紧贴输入框向上舒展零遮挡 / 上部向下舒展 Header 零位移），
// 展开延迟淡入列表、关闭快速淡出内容并反向弹回胶囊，支持点击外部与 Esc 键盘关闭。
package status

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func buildMorphingOverlayCard(
	key string,
	pal ui.Reader[theme.Palette],
	anchorEl ui.Element,
	winSize ui.Reader[ui.Size],
	availWMemo *ui.Memo[float32],
	pillWidthAnim, morphAnim *ui.Animated,
	snapMemo *ui.Memo[Snapshot],
	openSig *ui.Signal[bool],
	scrollSt *ui.ScrollState,
	readReduced func() bool,
	paused bool,
	labels Labels,
	cb Callbacks,
	onClose func(),
) {
	// 目标展开宽：默认 ≥384px（384~448px 随主列宽舒展），极窄窗口下安全夹紧至窗口边界内。
	targetCardWMemo := ui.NewMemo(func() float32 {
		ww := max(float32(220), winSize.Get().Width-islandEdgeMargin*2)
		avail := min(availWMemo.Get(), ww)
		if avail >= DefaultExpandedMinWidth {
			return min(DefaultExpandedMaxWidth, avail)
		}
		return max(min(ww, DefaultExpandedMinWidth), avail)
	})

	var innerSize ui.Reader[ui.Size]

	// 展开期下方内容区延迟淡入（morph 0.28→0.92），关闭期先快速淡出（morph 1.0→0.54）。
	bodyOpacity := ui.NewMemo(func() float32 {
		m := morphAnim.Get()
		if openSig.Get() {
			return min(float32(1), max(float32(0), (m-0.28)/0.64))
		}
		return min(float32(1), max(float32(0), (m-0.54)/0.46))
	})
	bodyShiftY := ui.NewMemo(func() float32 {
		return (1 - bodyOpacity.Get()) * 4
	})

	type cardGeom struct {
		left, top, width, height, radius float32
	}
	geomMemo := ui.NewMemo(func() cardGeom {
		ws := winSize.Get()
		winW, winH := max(float32(240), ws.Width), max(float32(180), ws.Height)
		ar := ui.Rect{X: islandEdgeMargin, Y: islandEdgeMargin, W: pillWidthAnim.Get(), H: PillHeight}
		if anchorEl.Valid() {
			if b := anchorEl.Bounds(); b.W > 0 && b.H > 0 {
				ar = b
			}
		}

		pillW := max(float32(100), pillWidthAnim.Get())
		pillH := PillHeight
		cardW := targetCardWMemo.Get()
		maxCardH := max(PillHeight+80, min(float32(430), winH-islandEdgeMargin*2))
		estH := estimateExpandedHeight(snapMemo.Get(), maxCardH)
		cardH := estH
		if innerSize != nil {
			if measured := innerSize.Get().Height; measured > PillHeight {
				cardH = min(maxCardH, measured+2)
			}
		}

		m := min(float32(1), max(float32(0), morphAnim.Get()))
		curW := theme.Lerp(pillW, cardW, m)
		curH := theme.Lerp(pillH, cardH, m)
		curR := theme.Lerp(pillH*0.5, pal.Get().RCard, m)

		// 展开方向自适应：锚点下方空间充裕时原地向下舒展（Header 物理坐标 0px 纹丝不动）；
		// 位于主会话底部紧邻输入框时以胶囊底边为锚向上舒展（绝不遮盖下方输入框）。
		spaceBelow := winH - ar.Y - islandEdgeMargin
		var top float32
		if spaceBelow >= cardH {
			top = ar.Y
		} else {
			top = ar.Y + ar.H - curH
		}
		top = max(islandEdgeMargin, min(top, max(islandEdgeMargin, winH-islandEdgeMargin-curH)))
		left := max(islandEdgeMargin, min(ar.X, max(islandEdgeMargin, winW-islandEdgeMargin-curW)))

		return cardGeom{left: left, top: top, width: curW, height: curH, radius: curR}
	})

	card := ui.Box().Key(key).Role(ui.RoleDialog).Label(labels.HeaderTitle).Style(
		s.Position(s.Absolute),
		s.Left(func() s.Length { return s.Px(geomMemo.Get().left) }),
		s.Top(func() s.Length { return s.Px(geomMemo.Get().top) }),
		s.Width(func() s.Length { return s.Px(geomMemo.Get().width) }),
		s.Height(func() s.Length { return s.Px(geomMemo.Get().height) }),
		s.Radius(func() float32 { return geomMemo.Get().radius }),
		s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Float })),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color { return islandBorderColor(snapMemo.Get().State, true, pal.Get()) }),
		s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return theme.PopoverShadowAttr(cur.DarkMix) }),
	).IgnoreInput(func() bool { return !openSig.Get() })

	closeOnce := func() {
		if openSig.Peek() && onClose != nil {
			onClose()
		}
	}
	card.OnPressOutside(closeOnce)
	card.OverlayShortcut(0, ui.KeyEscape, closeOnce)

	card.Children(func() {
		// 内部按目标展开宽度布局，确保变形中段绝不发生文本折行抖动，且首帧即可测得真实目标高度。
		inner := ui.Column().Key(key+"-inner").Style(
			s.Width(func() s.Length { return s.Px(targetCardWMemo.Get() - 2) }),
			s.NoShrink(true),
		)
		innerSize = inner.Size()
		inner.Children(func() {
			buildExpandedCardBody(
				key, pal, snapMemo, openSig, scrollSt, bodyOpacity, bodyShiftY,
				readReduced, paused, labels, cb, closeOnce,
			)
		})
	})
}
