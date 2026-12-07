// native_scroll.go 提供带 macOS 原生滚动物理与独立统一 Overlay 滚动块的竖向滚动容器、虚拟列表挂载与内嵌输入保护入口。
package layout

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// NativeScrollOptions 配置原生滚动容器与虚拟列表物理包装的可选参数。
type NativeScrollOptions struct {
	// 尺寸模式（全部为 0 时默认弹性填充 FillWidth + Grow(1) + Shrink(1) + MinHeight(0)）。
	Height     float32 // 固定高度模式（如命令面板列表）
	MaxHeight  float32 // 自适应最大高度模式（内容少时紧凑，超出后滚动；配合 Grow 可弹性填充至 MaxHeight）
	MinHeight  float32 // 最小高度约束（<=0 时按 0 防止 Flex 溢出）
	Grow       bool    // 显式开启 Grow(1)（在 MaxHeight 模式下仍需填满可用空间时使用）
	Shrink     bool    // 在 MaxHeight 模式下开启 Shrink(1) 允许随外层压缩
	FitContent bool    // 紧凑随内容收缩模式（仅 Shrink(1)+MinHeight(0)，不主动 Grow(1)）
	Label      string  // 无障碍标签，透传给内部 ui.Scroll

	// 物理与滚轮策略。
	DisableBounce bool // 禁用越界橡皮筋回弹（常用于内嵌小容器）
	DisableWheel  bool // 禁用自定义鼠标滚轮策略（退回 MyGo 默认滚轮）
	GuardNested   bool // 内嵌防穿透锁：不回弹、自身可滚时认领不让外层抢跑、单次滑到底不穿透外层

	// 独立 Overlay 滚动条样式与内缩。
	HideScrollbar  bool     // 隐藏独立 Overlay 滚动条
	AlwaysShowBar  bool     // 常驻显示滚动条（如长日志）
	ShowBarOnHover bool     // 悬停滚动容器任意区域时以柔和透明度浮现滚动条，提高可滚动可发现性
	TopInset       float32  // 滚动条顶部内缩
	BottomInset    float32  // 滚动条底部内缩
	RightInset     float32  // 滚动条右侧内缩
	Reduced        bool     // 减弱动态效果（自动关闭一切弹性与平滑过渡）
	EdgeFadeColor  ui.Color // 非透明时按实际滚动位置在上下边界绘制纯 GPU 渐隐虚化遮罩
	EdgeFadeHeight float32  // 上下渐隐遮罩高度（<=0 时默认 26）

	// OnScrollElement 可选回调，允许调用方在内部 ui.Scroll 上附加自定义样式或读取几何。
	OnScrollElement func(sc ui.Element)
	// OnScrollEvent 可选只读回调，在每次滚轮输入到达时通知业务层（如取消自动跟随）。
	OnScrollEvent func(ev ui.InputEvent)
	// OnOverflow 可选只读回调，将本帧是否存在竖向溢出（st.MaxY > 1）通知调用方。
	OnOverflow func(overflow bool)
}

func sharedScrollClaim(c *ui.Context) *innerScrollClaim {
	return ui.Local(c.Root(), "plume-native-scroll-claim", func() innerScrollClaim { return innerScrollClaim{} })
}

// ProtectInnerScroll 为嵌在 NativeScroll 或虚拟列表内的原生可滚控件（如 ui.TextAreaBase）声明内层滚动优先权：
// 收到竖向滚动输入时仅盖章认领并返回 false，使外层不在 Pass 1 误劫持橡皮筋，同时由 MyGo Pass 2 先滚内层、到头后平滑冒泡给外层。
func ProtectInnerScroll(c *ui.Context, el ui.Element) {
	claim := sharedScrollClaim(c)
	el.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll && ev.DY != 0 && abs32(ev.DX) <= abs32(ev.DY) {
			claim.mark(ev)
		}
		return false
	})
}

// NativeScroll 构建带 macOS 原生滚动物理（中段直通原生引擎 + 边界橡皮筋回弹）与独立统一 Overlay 滚动条的竖向滚动容器。
// 返回外层裁剪容器 Element，调用方可在其上追加外边距、边框或圆角等装饰。
func NativeScroll(c *ui.Context, p theme.Palette, key string, st *ui.ScrollState, opts NativeScrollOptions, children func()) ui.Element {
	wrap := ui.Column(c.Key(key + "-native-wrap")).FillWidth().Clip()
	applyNativeWrapSizing(wrap, opts)

	if st == nil {
		st = ui.Local(wrap, "native-scroll-state", func() ui.ScrollState { return ui.ScrollState{} })
	}
	ph := ui.Local(wrap, "native-scroll-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
	claim := sharedScrollClaim(c)
	reduced := opts.Reduced || p.Reduced
	effOpts := opts
	effOpts.Reduced = reduced
	if effOpts.GuardNested {
		effOpts.DisableBounce = true
	}
	overY := ph.stepPhysics(c, st, effOpts)

	var sc ui.Element
	wrap.Children(func() {
		sc = ui.Scroll(c.Key(key)).TrackScroll(st).Scrollbars(false)
		applyNativeInnerSizing(sc, opts)
		if opts.Label != "" {
			sc.Label(opts.Label)
		}
		if opts.OnScrollElement != nil {
			opts.OnScrollElement(sc)
		}
		viewW, viewH := sc.Bounds().W, sc.Bounds().H
		if viewW <= 0 || viewH <= 0 {
			wb := wrap.Bounds()
			if viewW <= 0 {
				viewW = wb.W
			}
			if viewH <= 0 {
				viewH = wb.H
			}
		}
		if !wrap.Hovered() {
			ph.edgeHot = false
		}
		sc.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerMove {
				return ph.handleEdgeHover(ev, st, viewW, viewH, effOpts)
			}
			if opts.OnScrollEvent != nil && ev.Kind == ui.InputScroll {
				opts.OnScrollEvent(ev)
			}
			return ph.handleScroll(ev, st, viewH, effOpts, claim)
		})
		sc.Children(func() {
			content := ui.Column(c.Key(key + "-native-body")).FillWidth()
			if overY != 0 {
				content.Translate(0, -overY)
			}
			content.Children(children)
		})
		if opts.OnOverflow != nil {
			opts.OnOverflow(st.MaxY > 1)
		}
		if opts.EdgeFadeColor.A > 0 && st.MaxY > 1 {
			fadeH := opts.EdgeFadeHeight
			if fadeH <= 0 {
				fadeH = 26
			}
			if viewH > 0 && fadeH > viewH*0.36 {
				fadeH = max(float32(10), viewH*0.36)
			}
			VerticalEdgeFade(c, key+"-edge", opts.EdgeFadeColor, fadeH, st.Y > 0.5, st.MaxY-st.Y > 0.5, reduced)
		}
		if !opts.HideScrollbar {
			OverlayScrollbar(c, p, OverlayScrollbarSpec{
				Key:         key + "-sb",
				State:       st,
				ViewHeight:  viewH,
				Overscroll:  overY,
				HostHovered: wrap.Hovered(),
				EdgeHovered: ph.edgeHot && wrap.Hovered(),
				Reduced:     reduced,
				TopInset:    opts.TopInset,
				BottomInset: opts.BottomInset,
				RightInset:  opts.RightInset,
				AlwaysShow:  opts.AlwaysShowBar,
				ShowOnHover: opts.ShowBarOnHover,
				OnUserDrag:  ph.cancelBounce,
			})
		}
	})
	return wrap
}

func applyNativeWrapSizing(wrap ui.Element, opts NativeScrollOptions) {
	switch {
	case opts.Height > 0:
		wrap.Height(opts.Height)
	case opts.MaxHeight > 0:
		wrap.MaxHeight(opts.MaxHeight)
		if opts.MinHeight > 0 {
			wrap.MinHeight(opts.MinHeight)
		} else {
			wrap.MinHeight(0)
		}
		if opts.Grow {
			wrap.Grow(1)
		}
		if opts.Shrink {
			wrap.Shrink(1)
		}
	case opts.FitContent:
		wrap.Shrink(1)
		if opts.MinHeight > 0 {
			wrap.MinHeight(opts.MinHeight)
		} else {
			wrap.MinHeight(0)
		}
	default:
		wrap.Grow(1).Shrink(1)
		if opts.MinHeight > 0 {
			wrap.MinHeight(opts.MinHeight)
		} else {
			wrap.MinHeight(0)
		}
	}
}

func applyNativeInnerSizing(sc ui.Element, opts NativeScrollOptions) {
	if opts.FitContent {
		sc.FillWidth().Shrink(1).MinHeight(0)
		return
	}
	if opts.Height > 0 || opts.MaxHeight == 0 || opts.Grow {
		sc.FillWidth().Grow(1).Shrink(1).MinHeight(0)
		return
	}
	sc.FillWidth().Shrink(1).MaxHeight(opts.MaxHeight)
	if opts.MinHeight > 0 {
		sc.MinHeight(opts.MinHeight)
	} else {
		sc.MinHeight(0)
	}
}

// AttachNativeListPhysics 为虚拟列表（ui.List）无侵入挂载纯 GPU 橡皮筋弹性回弹与独立统一 Overlay 滚动条。
// 物理状态绑定至带独立会话/标签键的 listEl 上杜绝跨会话串状态，常规滚动 100% 走 MyGo 原生 1-pass 通道。
func AttachNativeListPhysics(
	c *ui.Context, p theme.Palette, key string,
	wrap, listEl ui.Element, st *ui.ScrollState, opts NativeScrollOptions,
) float32 {
	if st == nil {
		return 0
	}
	ph := ui.Local(listEl, "native-list-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
	claim := sharedScrollClaim(c)
	reduced := opts.Reduced || p.Reduced
	effOpts := opts
	effOpts.Reduced = reduced
	if effOpts.GuardNested {
		effOpts.DisableBounce = true
	}
	overY := ph.stepPhysics(c, st, effOpts)
	viewW, viewH := listEl.Bounds().W, listEl.Bounds().H
	if viewW <= 0 || viewH <= 0 {
		wb := wrap.Bounds()
		if viewW <= 0 {
			viewW = wb.W
		}
		if viewH <= 0 {
			viewH = wb.H
		}
	}
	if !wrap.Hovered() {
		ph.edgeHot = false
	}
	if overY != 0 {
		listEl.Translate(0, -overY)
	}
	listEl.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerMove {
			return ph.handleEdgeHover(ev, st, viewW, viewH, effOpts)
		}
		if opts.OnScrollEvent != nil && ev.Kind == ui.InputScroll {
			opts.OnScrollEvent(ev)
		}
		return ph.handleScroll(ev, st, viewH, effOpts, claim)
	})
	if !opts.HideScrollbar {
		beforeDragY := st.Y
		OverlayScrollbar(c, p, OverlayScrollbarSpec{
			Key:         key + "-sb",
			State:       st,
			ViewHeight:  viewH,
			Overscroll:  overY,
			HostHovered: wrap.Hovered(),
			EdgeHovered: ph.edgeHot && wrap.Hovered(),
			Reduced:     reduced,
			TopInset:    opts.TopInset,
			BottomInset: opts.BottomInset,
			RightInset:  opts.RightInset,
			AlwaysShow:  opts.AlwaysShowBar,
			OnUserDrag:  ph.cancelBounce,
		})
		if st.Y != beforeDragY {
			listEl.TrackScroll(st)
		}
	}
	return overY
}

func (ph *nativeScrollPhysics) nestedHitBoundary(ev ui.InputEvent, dir int) bool {
	if ph.nestedLockDir != dir {
		ph.resetNested()
		return false
	}
	gap := ev.Time.Sub(ph.nestedLastAt)
	if ev.Momentum {
		if gap < nestedMomentumGap {
			ph.nestedLastAt, ph.nestedWasMomentum = ev.Time, true
			return true
		}
		ph.resetNested()
		return false
	}
	if ph.nestedWasMomentum || gap >= nestedIdleGap {
		ph.resetNested()
		return false
	}
	ph.nestedLastAt, ph.nestedWasMomentum = ev.Time, false
	return true
}

func (ph *nativeScrollPhysics) handleNested(ev ui.InputEvent, st *ui.ScrollState, opts NativeScrollOptions, claim *innerScrollClaim) bool {
	dir := scrollDir(ev.DY)
	effPos := st.Y
	if !ev.Precise && !opts.Reduced && ph.glideDir == dir && ev.Time.Before(ph.glideUntil) {
		if dir > 0 && ph.glideTarget > effPos {
			effPos = ph.glideTarget
		} else if dir < 0 && ph.glideTarget < effPos {
			effPos = ph.glideTarget
		}
	}
	canMove := (dir > 0 && effPos < st.MaxY-0.5) || (dir < 0 && effPos > 0.5)
	if canMove {
		ph.nestedLockDir, ph.nestedLastAt, ph.nestedWasMomentum = dir, ev.Time, ev.Momentum
		if !ev.Precise && !opts.Reduced {
			ph.glideDir = dir
			ph.glideTarget = max(float32(0), min(effPos+ev.DY, st.MaxY))
			ph.glideUntil = ev.Time.Add(nestedWheelGlideWindow)
		} else {
			ph.glideDir = 0
		}
		if claim != nil {
			claim.mark(ev)
		}
		if opts.Reduced && !ev.Precise && !opts.DisableWheel {
			st.Y = max(float32(0), min(st.MaxY, st.Y+ev.DY))
			ph.lastY = st.Y
			return true
		}
		return false
	}
	return ph.nestedHitBoundary(ev, dir)
}

// handleEdgeHover 在既有 HandleInput 上零开销监测右缘 10px 悬停跨线：
// 仅在指针跨入或跨出右缘边线那 1 帧返回 true 唤醒重绘，内容区日常晃动鼠标恒返回 false。
func (ph *nativeScrollPhysics) handleEdgeHover(ev ui.InputEvent, st *ui.ScrollState, viewW, viewH float32, opts NativeScrollOptions) bool {
	if ev.Kind != ui.InputPointerMove || opts.HideScrollbar || st == nil || st.MaxY <= 1 {
		if ph.edgeHot && (st == nil || st.MaxY <= 1) {
			ph.edgeHot = false
		}
		return false
	}
	topInset := max(float32(0), opts.TopInset)
	bottomInset := max(float32(0), opts.BottomInset)
	inEdge := viewW > overlayBarWakeWidth &&
		ev.X >= viewW-overlayBarWakeWidth &&
		ev.Y >= topInset &&
		ev.Y <= viewH-bottomInset
	if inEdge == ph.edgeHot {
		return false
	}
	ph.edgeHot = inEdge
	return true
}
