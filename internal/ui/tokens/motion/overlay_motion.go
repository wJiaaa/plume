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

// 全站浮层原位微缩放与时长常量（严禁叠加像素级 X/Y 偏移）。
const (
	OverlayMenuScaleIn      float32 = 0.97
	OverlayMenuScaleOut     float32 = 0.985
	OverlayDialogScaleIn    float32 = 0.96
	OverlayDialogScaleOut   float32 = 0.975
	DurationOverlayCrispIn          = 110 * time.Millisecond
	DurationOverlayCrispOut         = 75 * time.Millisecond
	OverlayDialogInMs               = 220 * time.Millisecond
	OverlayDialogOutMs              = 150 * time.Millisecond
)

// AnchorOrigin 返回浮层朝指定方向展开时的归一化缩放基准点 (ox, oy) ∈ [0, 1]²。
// 例如浮层位于锚点下方（AnchorBottom）时，基准点落于顶边中点 (0.5, 0)，使极微缩紧贴锚点不漂移。
func AnchorOrigin(anchor OverlayAnchor) (ox, oy float32) {
	return AnchorOriginAligned(anchor, 0.5)
}

// AnchorOriginAligned 返回同时考虑展开边与交叉轴对齐比例（0=起始、0.5=居中、1=末尾）的缩放基准点。
// 例如向右展开且顶对齐（AnchorRight, 0）返回 (0, 0)，让微缩放从紧贴锚点按钮的左上角生长/收拢。
func AnchorOriginAligned(anchor OverlayAnchor, crossAlign float32) (ox, oy float32) {
	a := min(float32(1), max(float32(0), crossAlign))
	switch anchor {
	case AnchorTop:
		return a, 1.0
	case AnchorBottom:
		return a, 0.0
	case AnchorLeft:
		return 1.0, a
	case AnchorRight:
		return 0.0, a
	default:
		return 0.5, 0.5
	}
}

// OverlayMenu 返回全站统一的零位移菜单/弹层开合规格：
// 入场 150ms SatinOpen（Opacity 0→1 + Scale 0.97→1.0），退场 110ms EaseIn（Opacity 1→0 + Scale 1.0→0.985）。
// 稳态 Base 同步写入 s.Origin(ox, oy)，确保 MyGo propPose 在入场与退场均围绕同一锚点边缩放，不退回中心。
// 注意：调用方须将该规格挂在外层非裁切变换框上，内层再承载圆角描边与滚动裁切，确保零 CPU ClipMask。
func OverlayMenu(anchor OverlayAnchor) Spec {
	ox, oy := AnchorOrigin(anchor)
	return Spec{
		Base: s.Origin(ox, oy),
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: DurationOverlayIn, Ease: SatinOpen},
			Opacity:      true,
			Pose:         true,
			ExitDuration: DurationOverlayOut,
			ExitEase:     EaseIn,
		},
		Enter:    s.Of(s.Origin(ox, oy), s.Scale(OverlayMenuScaleIn), s.Opacity(0)),
		Exit:     s.Of(s.Origin(ox, oy), s.Scale(OverlayMenuScaleOut), s.Opacity(0)),
		HasBase:  true,
		HasEnter: true,
		HasExit:  true,
	}
}

// OverlayMenuCrisp 返回高频补全菜单（如 `/` 命令、`@`/`$` 提及）的极速零位移开合规格（110ms 入 / 75ms 出）。
func OverlayMenuCrisp(anchor OverlayAnchor) Spec {
	sp := OverlayMenu(anchor)
	sp.Transition.Animation = ui.Animation{Duration: DurationOverlayCrispIn, Ease: SatinOpen}
	sp.Transition.ExitDuration = DurationOverlayCrispOut
	sp.Transition.ExitEase = EaseIn
	return sp
}

// OverlayDialog 返回全站统一的零位移模态对话框开合规格（220ms SatinOpen 入 / 150ms EaseIn 出）。
func OverlayDialog() Spec {
	return Spec{
		Base: s.Origin(0.5, 0.5),
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: OverlayDialogInMs, Ease: SatinOpen},
			Opacity:      true,
			Pose:         true,
			ExitDuration: OverlayDialogOutMs,
			ExitEase:     EaseIn,
		},
		Enter:    s.Of(s.Origin(0.5, 0.5), s.Scale(OverlayDialogScaleIn), s.Opacity(0)),
		Exit:     s.Of(s.Origin(0.5, 0.5), s.Scale(OverlayDialogScaleOut), s.Opacity(0)),
		HasBase:  true,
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

// OverlayBackdropExitOnly 返回仅包含退场淡出（160ms EaseIn）的暗幕规格，
// 供同暗房舞台内无缝交接（如看图器灯箱直接切入图片标注）跳过从透明起步的入场淡入，消除双暗幕交替亮闪。
func OverlayBackdropExitOnly() Spec {
	return Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: 200 * time.Millisecond, Ease: EaseOut},
			Opacity:      true,
			ExitDuration: 160 * time.Millisecond,
			ExitEase:     EaseIn,
		},
		Exit:    s.Opacity(0),
		HasExit: true,
	}
}

// LightboxChromeTransition 返回全屏灯箱顶栏、缩放条与翻页控件的 260ms 纯淡入淡出过渡（遵循三态 ReduceMotion）。
// reduced 为 true 时以 ui.Transition 负时长短路关闭过渡并省略出入场样式，避免 MyGo 零时长退化为 500ms 默认弹簧。
func LightboxChromeTransition(reduced bool) Spec {
	if reduced {
		return Spec{
			Transition: ui.Transition{
				Animation:    ui.Animation{Duration: -1},
				Opacity:      true,
				Pose:         true,
				ExitDuration: -1,
			},
		}
	}
	return Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: DurationLightboxBackdrop, Ease: EaseOut},
			Opacity:      true,
			Pose:         true,
			ExitDuration: DurationLightboxBackdrop,
			ExitEase:     SatinBack,
		},
		Enter:    s.Opacity(0),
		Exit:     s.Opacity(0),
		HasEnter: true,
		HasExit:  true,
	}
}

// OverlayAnim 返回供状态机或自定义显隐循环驱动的菜单开合 ui.Animation（始终返回有效正时长）。
// 因为 ui.NewAnimated/Animate 收到负时长会直接 panic，所以减弱动效瞬切须由调用方 Jump 或引擎减动效控制。
func OverlayAnim(enter bool) ui.Animation {
	if enter {
		return ui.Animation{Duration: DurationOverlayIn, Ease: SatinOpen, NonMotion: true}
	}
	return ui.Animation{Duration: DurationOverlayOut, Ease: EaseIn, NonMotion: true}
}
