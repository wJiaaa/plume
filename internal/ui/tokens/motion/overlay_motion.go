// overlay_motion.go 提供全站菜单、浮层、弹窗与遮罩的统一零位移原位开合动效预设。
// 所有菜单/弹层入退场严格零 X/Y 位移，仅通过外层非裁切变换框的 Opacity 与锚点极微缩放表达层次，避免 CPU ClipMask。
package motion

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// OverlayAnchor 描述浮层相对触发锚点的展开方向，用于将微缩放基准点钉在贴靠锚点一侧。
type OverlayAnchor uint8

const (
	AnchorCenter OverlayAnchor = iota // 居中弹窗或无方向锚点
	AnchorTop                         // 浮层位于锚点上方（贴靠底边向上微展）
	AnchorBottom                      // 浮层位于锚点下方（贴靠顶边向下微展）
	AnchorLeft                        // 浮层位于锚点左侧（贴靠右边向左微展）
	AnchorRight                       // 浮层位于锚点右侧（贴靠左边向右微展）
)

// 全站浮层原位微缩放常量（严禁叠加像素级 X/Y 偏移）。
const (
	OverlayMenuScaleIn    float32 = 0.97
	OverlayMenuScaleOut   float32 = 0.985
	OverlayDialogScaleIn  float32 = 0.96
	OverlayDialogScaleOut float32 = 0.975
	OverlayDialogInMs             = 220 * time.Millisecond
	OverlayDialogOutMs            = 150 * time.Millisecond
)

// AnchorOrigin 返回浮层朝指定方向展开时的归一化缩放基准点 (ox, oy) ∈ [0, 1]²。
// 例如浮层位于锚点下方（AnchorBottom）时，基准点落于顶边中点 (0.5, 0)，使极微缩紧贴锚点不漂移。
func AnchorOrigin(anchor OverlayAnchor) (ox, oy float32) {
	switch anchor {
	case AnchorTop:
		return 0.5, 1.0
	case AnchorBottom:
		return 0.5, 0.0
	case AnchorLeft:
		return 1.0, 0.5
	case AnchorRight:
		return 0.0, 0.5
	default:
		return 0.5, 0.5
	}
}

// OverlayMenu 返回全站统一的零位移菜单/弹层开合规格：
// 入场 150ms SatinOpen（Opacity 0→1 + Scale 0.97→1.0），退场 110ms EaseIn（Opacity 1→0 + Scale 1.0→0.985）。
// 注意：调用方须将该规格挂在外层非裁切变换框上，内层再承载圆角描边与滚动裁切，确保零 CPU ClipMask。
func OverlayMenu(anchor OverlayAnchor) Spec {
	ox, oy := AnchorOrigin(anchor)
	return Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: DurationOverlayIn, Ease: SatinOpen},
			Opacity:      true,
			Pose:         true,
			ExitDuration: DurationOverlayOut,
			ExitEase:     EaseIn,
		},
		Enter:    s.Of(s.Origin(ox, oy), s.Scale(OverlayMenuScaleIn), s.Opacity(0)),
		Exit:     s.Of(s.Origin(ox, oy), s.Scale(OverlayMenuScaleOut), s.Opacity(0)),
		HasEnter: true,
		HasExit:  true,
	}
}

// OverlayMenuFade 返回纯透明度零位移菜单开合规格（150ms SatinOpen 入 / 110ms EaseIn 出）。
// 用于需要避免嵌套缩放变换或外层已有独立姿态动画的轻量浮层。
func OverlayMenuFade() Spec {
	return Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: DurationOverlayIn, Ease: SatinOpen},
			Opacity:      true,
			ExitDuration: DurationOverlayOut,
			ExitEase:     EaseIn,
		},
		Enter:    s.Opacity(0),
		Exit:     s.Opacity(0),
		HasEnter: true,
		HasExit:  true,
	}
}

// OverlayDialog 返回全站统一的零位移模态对话框开合规格（220ms SatinOpen 入 / 150ms EaseIn 出）。
func OverlayDialog() Spec {
	return Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: OverlayDialogInMs, Ease: SatinOpen},
			Opacity:      true,
			Pose:         true,
			ExitDuration: OverlayDialogOutMs,
			ExitEase:     EaseIn,
		},
		Enter:    s.Of(s.Origin(0.5, 0.5), s.Scale(OverlayDialogScaleIn), s.Opacity(0)),
		Exit:     s.Of(s.Origin(0.5, 0.5), s.Scale(OverlayDialogScaleOut), s.Opacity(0)),
		HasEnter: true,
		HasExit:  true,
	}
}

// OverlayBackdrop 返回全站统一的暗幕遮罩淡入淡出规格（200ms EaseOut 入 / 160ms EaseIn 出）。
func OverlayBackdrop() Spec {
	return Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: 200 * time.Millisecond, Ease: EaseOut},
			Opacity:      true,
			ExitDuration: 160 * time.Millisecond,
			ExitEase:     EaseIn,
		},
		Enter:    s.Opacity(0),
		Exit:     s.Opacity(0),
		HasEnter: true,
		HasExit:  true,
	}
}

// OverlayAnim 返回供状态机或自定义显隐循环驱动的菜单开合 ui.Animation；
// reduced 为真时显式返回 Duration: -1 瞬切，严防零值 ui.Animation{} 退化为 500ms 默认弹簧。
func OverlayAnim(enter, reduced bool) ui.Animation {
	if reduced {
		return ui.Animation{Duration: -1}
	}
	if enter {
		return ui.Animation{Duration: DurationOverlayIn, Ease: SatinOpen}
	}
	return ui.Animation{Duration: DurationOverlayOut, Ease: EaseIn}
}
