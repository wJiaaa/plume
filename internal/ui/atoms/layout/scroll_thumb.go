// scroll_thumb.go 提供全站独立、视觉与交互完全统一的 macOS 风格 Overlay 滚动条与滚动块组件：
// 支持滚动活跃淡入、静止自动淡出、右缘无拦截唤醒（不可见时零吞点击、零打断内容悬停）、
// 悬停 4px→6px 平滑加宽、跟手拖拽、轨道上下点击翻页及越界橡皮筋弹性缩条。
package layout

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

const (
	overlayBarHoldDuration  = 800 * time.Millisecond
	overlayBarHitWidth      = float32(10)
	overlayBarWakeWidth     = float32(10)
	overlayBarRestWidth     = float32(4)
	overlayBarHoverWidth    = float32(6)
	overlayBarMinThumb      = float32(28)
	overlayBarMinSquish     = float32(18)
	overlayBarPageJumpRatio = float32(0.85)
)

// OverlayScrollbarSpec 描述独立竖向 Overlay 滚动条与滚动块组件的全部外观与联动参数。
type OverlayScrollbarSpec struct {
	Key         string
	State       *ui.ScrollState
	ViewHeight  float32
	Overscroll  float32
	HostHovered bool
	EdgeHovered bool // 指针正停靠在容器最右侧唤醒热区（由宿主零开销 HandleInput 跨线更新）
	Reduced     bool
	TopInset    float32
	BottomInset float32
	RightInset  float32
	AlwaysShow  bool
	ShowOnHover bool
	OnUserDrag  func()
}

type overlayBarState struct {
	lastY       float32
	hasLastY    bool
	activeUntil time.Time
	dragging    bool
	dragMoved   bool
	shown       bool
}

// OverlayScrollbar 在滚动容器外层绘制独立的跨端统一 Overlay 滚动条与滚动块组件。
// 遵循 macOS AppKit NSScrollerStyleOverlay 交互：隐身及非右缘悬停时 100% PassThrough/IgnoreInput，绝不吞右侧按钮点击或打断悬停。
func OverlayScrollbar(c *ui.Context, p theme.Palette, spec OverlayScrollbarSpec) {
	st := spec.State
	if st == nil || spec.ViewHeight <= 1 || st.MaxY <= 1 {
		return
	}
	topInset := max(float32(0), spec.TopInset)
	bottomInset := max(float32(0), spec.BottomInset)
	trackH := spec.ViewHeight - topInset - bottomInset
	if trackH <= overlayBarMinSquish+4 {
		return
	}
	rightInset := spec.RightInset
	if rightInset <= 0 {
		rightInset = 2
	}

	barKey := spec.Key
	if barKey == "" {
		barKey = "plume-overlay-scrollbar"
	}
	reduced := spec.Reduced || p.Reduced

	// 永远先建外层绝对定位容器（不拦截输入）承载持久状态与局部动画槽。
	track := ui.Box(c.Key(barKey + "-track")).Absolute().
		Top(topInset).Right(0).Width(overlayBarHitWidth).Height(trackH).PassThrough().ZIndex(25)
	bs := ui.Local(track, "bar-state", func() overlayBarState { return overlayBarState{} })
	now := c.Now()
	edgeHot := spec.EdgeHovered

	if !bs.hasLastY {
		bs.lastY = st.Y
		bs.hasLastY = true
	} else if abs32(st.Y-bs.lastY) > 0.25 {
		bs.lastY = st.Y
		bs.activeUntil = now.Add(overlayBarHoldDuration)
		c.After(overlayBarHoldDuration)
	}
	if abs32(spec.Overscroll) >= 0.5 {
		bs.activeUntil = now.Add(overlayBarHoldDuration)
		c.After(overlayBarHoldDuration)
	}

	// 计算滑块尺寸与橡皮筋越界弹性压缩（越界从 0.5 DIP 起连续压短，避免边界阶跃跳变）。
	baseThumbH := max(overlayBarMinThumb, trackH*(spec.ViewHeight/(st.MaxY+spec.ViewHeight)))
	if baseThumbH > trackH {
		baseThumbH = trackH
	}
	thumbH := baseThumbH
	overAbs := abs32(spec.Overscroll)
	if overAbs > 0.5 {
		shrink := float32(1) / (1 + (overAbs-0.5)/(max(spec.ViewHeight, 120)*0.45))
		thumbH = max(overlayBarMinSquish, baseThumbH*shrink)
	}
	travel := max(float32(0), trackH-thumbH)
	var thumbTop float32
	switch {
	case spec.Overscroll <= -0.5:
		thumbTop = 0
	case spec.Overscroll >= 0.5:
		thumbTop = travel
	case st.MaxY > 0:
		thumbTop = travel * min(float32(1), max(float32(0), st.Y/st.MaxY))
	}
	thumbTop = float32(math.Round(float64(thumbTop)*2) / 2)
	thumbH = float32(math.Round(float64(thumbH)*2) / 2)

	// 仅在上一帧滚动条已真实可见（opacity > 0.12）或正被拖拽且指针位于右缘时挂载交互热区，隐藏期对下方点击与悬停 100% 透明。
	interactive := bs.dragging || (bs.shown && (edgeHot || spec.AlwaysShow))

	grabTop := max(float32(0), thumbTop-4)
	grabH := min(trackH-grabTop, thumbH+8)
	hasUp := grabTop >= 8
	downTop := grabTop + grabH
	downH := trackH - downTop
	hasDown := downH >= 8

	track.Children(func() {
		var grab, upTrack, downTrack ui.Element
		zoneHovered := false

		if interactive {
			if hasUp {
				upTrack = ui.Box(c.Key(barKey + "-up")).Absolute().
					Top(0).Right(0).Width(overlayBarHitWidth).Height(grabTop).ZIndex(1)
			}
			if hasDown {
				downTrack = ui.Box(c.Key(barKey + "-down")).Absolute().
					Top(downTop).Right(0).Width(overlayBarHitWidth).Height(downH).ZIndex(1)
			}
			grab = ui.Box(c.Key(barKey + "-grab")).Absolute().
				Top(grabTop).Right(0).Width(overlayBarHitWidth).Height(grabH).ZIndex(2)

			// 滑块拖拽：严格遵守 MyGo v0.10.0 契约，以 !held || PressCanceled() 作为必经清态路径。
			_, dragDY, held := grab.Dragged()
			if held {
				if !bs.dragging {
					bs.dragging = true
					bs.dragMoved = false
				}
				if dragDY != 0 && travel > 0 {
					bs.dragMoved = true
					nextY := min(st.MaxY, max(float32(0), st.Y+dragDY*st.MaxY/travel))
					st.Y = nextY
					bs.lastY = nextY
					if spec.OnUserDrag != nil {
						spec.OnUserDrag()
					}
					bs.activeUntil = now.Add(overlayBarHoldDuration)
				}
			}
			if !held || grab.PressCanceled() {
				if bs.dragging {
					bs.dragging = false
					bs.activeUntil = now.Add(overlayBarHoldDuration)
					c.After(overlayBarHoldDuration)
				}
			}

			// 轨道上下空白区点击翻页（拖拽滑块后当帧抑制误点击）。
			if !bs.dragging && !bs.dragMoved {
				pageStep := max(float32(48), spec.ViewHeight*overlayBarPageJumpRatio)
				jumpDir := float32(0)
				if hasUp && upTrack.Clicked() {
					jumpDir = -1
				} else if hasDown && downTrack.Clicked() {
					jumpDir = 1
				}
				if jumpDir != 0 {
					target := min(st.MaxY, max(float32(0), st.Y+jumpDir*pageStep))
					if spec.OnUserDrag != nil {
						spec.OnUserDrag()
					}
					if reduced {
						st.Y = target
					} else {
						st.ScrollTo(st.X, target, ui.Animation{Duration: 220 * time.Millisecond, Ease: easeOut})
					}
					bs.activeUntil = now.Add(overlayBarHoldDuration)
					c.After(overlayBarHoldDuration)
				}
			}
			if !held {
				bs.dragMoved = false
			}
			zoneHovered = grab.Hovered() || (hasUp && upTrack.Hovered()) || (hasDown && downTrack.Hovered())
		} else {
			bs.dragMoved = false
		}

		// 计算可见性、轨道淡底与滑块宽度（滚时淡入、800ms 静止淡出、右缘悬停 4px→6px 平滑加宽）。
		trackHot := bs.dragging || edgeHot || zoneHovered
		recentlyActive := !bs.activeUntil.IsZero() && now.Before(bs.activeUntil)
		if recentlyActive {
			c.After(bs.activeUntil.Sub(now))
		}

		targetOpacity := float32(0)
		targetTrackAlpha := float32(0)
		targetWidth := overlayBarRestWidth
		switch {
		case bs.dragging:
			targetOpacity = theme.Lerp(0.74, 0.82, p.DarkMix)
			targetTrackAlpha = theme.Lerp(0.05, 0.08, p.DarkMix)
			targetWidth = overlayBarHoverWidth
		case trackHot:
			targetOpacity = theme.Lerp(0.60, 0.68, p.DarkMix)
			targetTrackAlpha = theme.Lerp(0.04, 0.06, p.DarkMix)
			targetWidth = overlayBarHoverWidth
		case recentlyActive || spec.AlwaysShow:
			targetOpacity = theme.Lerp(0.36, 0.44, p.DarkMix)
		case spec.ShowOnHover && spec.HostHovered:
			targetOpacity = theme.Lerp(0.28, 0.36, p.DarkMix)
		}

		opDur := 150 * time.Millisecond
		if targetOpacity == 0 {
			opDur = 280 * time.Millisecond
		}
		opacity := theme.AnimateToOrJump(track, "sb-op", targetOpacity, ui.Animation{Duration: opDur, Ease: easeOut}, reduced)
		trackAlpha := theme.AnimateToOrJump(track, "sb-tr", targetTrackAlpha, ui.Animation{Duration: 150 * time.Millisecond, Ease: easeOut}, reduced)
		width := theme.AnimateToOrJump(track, "sb-w", targetWidth, ui.Animation{Duration: motion.DurationInstant, Ease: easeOut}, reduced)

		// 仅当滑块已真正淡入可见（>12%）才标记下一帧可交互，杜绝刚移入首帧 0% 隐身即截胡点击。
		bs.shown = opacity > 0.12

		thumbColor := p.InkMuted
		if bs.dragging {
			thumbColor = p.Ink
		}

		if trackAlpha > 0.002 {
			slotW := overlayBarHoverWidth + 2
			ui.Box(c.Key(barKey + "-slot")).Absolute().
				Top(2).Right(max(float32(0), rightInset-1)).
				Width(slotW).Height(max(float32(0), trackH-4)).
				Radius(slotW / 2).Background(p.Ink.Alpha(trackAlpha)).
				IgnoreInput(true).ZIndex(0)
		}
		if opacity > 0.005 {
			h := min(thumbH, max(float32(0), trackH-thumbTop))
			if h > 1 {
				ui.Box(c.Key(barKey + "-pill")).Absolute().
					Top(thumbTop).Right(rightInset).
					Width(width).Height(h).
					Radius(width / 2).Background(thumbColor.Alpha(opacity)).
					IgnoreInput(true).ZIndex(3)
			}
		}
	})
}

func abs32(v float32) float32 {
	return float32(math.Abs(float64(v)))
}
