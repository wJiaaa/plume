// popover_motion.go 提供锚点浮层与下拉菜单的统一零位移原位开合动效预设（PopoverMotionAttr）、
// 宽度适配枚举与受控宿主（PopoverHost / PopoverHostKeyed）。
package overlay

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// MotionPreset 定义下拉菜单与锚点浮层的标准动效预设档位。
type MotionPreset uint8

const (
	// MotionStandard 标准下拉菜单动效：150ms SatinOpen 零位移原位微展 + 110ms EaseIn 完整内容轻收。
	MotionStandard MotionPreset = iota
	// MotionCrisp 高频补全菜单极速档（如 `/` 命令、`@`/`$` 提及补全）：110ms 入场 + 75ms 退场，同样零位移。
	MotionCrisp
	// MotionInstant 无过渡单帧瞬切（与 ReduceMotion 行为一致）。
	MotionInstant
)

// WidthMode 定义浮层卡片的宽度适配策略。
type WidthMode uint8

const (
	WidthAuto        WidthMode = iota // 兼容默认：有 Width 用 Width，否则菜单默认 PopoverWidthCompact
	WidthMatchAnchor                  // 宽度对齐锚点元素（受 MinWidth/MaxWidth 及窗口可用宽约束）
	WidthFixed                        // 强制固定 Width
	WidthClamp                        // 按内容自适应并钳位在 [MinWidth, MaxWidth]
)

// popoverPanelMotionSpec 根据预设、减动效状态与窗口动效档位生成挂在浮层根层 panel 的零位移入退场规格。
// 不硬写 Origin（由 MyGo attachedOrigin 按真实落边与翻边结果对齐锚点），严禁开启 Flip，
// 且无入场但有退场时仅清 Enter 绝不设 Animation.Duration = -1（避免连带禁掉 MyGo startExit）。
func popoverPanelMotionSpec(preset MotionPreset, reduced bool, prof motion.Profile) motion.Spec {
	if reduced || prof.Reduced || prof.Instant || preset == MotionInstant {
		return motion.Spec{}
	}
	enterDur, exitDur := motion.DurationOverlayIn, motion.DurationOverlayOut
	surf := prof.Menu
	if preset == MotionCrisp {
		enterDur, exitDur = motion.DurationOverlayCrispIn, motion.DurationOverlayCrispOut
		surf = prof.Crisp
	}
	if surf.Enter > 0 {
		enterDur = surf.Enter
	}
	if surf.Exit > 0 {
		exitDur = surf.Exit
	}
	if enterDur <= 0 && exitDur <= 0 {
		return motion.Spec{}
	}
	startScale := surf.StartScale
	if startScale <= 0 || startScale > 1 {
		startScale = motion.OverlayMenuScaleIn
	}
	endScale := surf.EndScale
	if endScale <= 0 || endScale > 1 {
		endScale = motion.OverlayMenuScaleOut
	}
	sp := motion.Spec{
		Transition: ui.Transition{
			Opacity: true,
			Pose:    true,
		},
	}
	if enterDur > 0 {
		sp.Transition.Animation = ui.Animation{Duration: enterDur, Ease: motion.SatinOpen}
		sp.Enter = style.Of(style.Scale(startScale), style.Opacity(0))
		sp.HasEnter = true
	} else {
		// 因为 MyGo startExit 在 Animation.Duration < 0 时会短路退场，所以无入场但有退场时必须保持正时长。
		sp.Transition.Animation = ui.Animation{Duration: exitDur, Ease: motion.EaseIn}
	}
	if exitDur > 0 {
		sp.Transition.ExitDuration = exitDur
		sp.Transition.ExitEase = motion.EaseIn
		sp.Exit = style.Of(style.Scale(endScale), style.Opacity(0))
		sp.HasExit = true
	} else {
		sp.Transition.ExitDuration = -1
	}
	return sp
}

// PopoverMotionAttr 返回挂在浮层根层 panel（AttachTo / PopoverBase / MenuBase / PreviewCardBase）的响应式入退场属性。
// panel 无 Radius/Clip，承载零位移 Opacity + 锚点极微缩；内层 card 独立承载圆角、描边、阴影与裁切，构成两层零 ClipMask 底座。
func PopoverMotionAttr(preset MotionPreset) style.Attr {
	if preset == MotionInstant {
		return ui.Animate(nil)
	}
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	_, isStaticScope := theme.Scoped()
	if isStaticScope || !theme.IsBound() {
		sp := popoverPanelMotionSpec(preset, ui.Untrack(reducedFn), motion.Peek())
		if !sp.HasEnter && !sp.HasExit {
			return ui.Animate(nil)
		}
		return theme.MotionAttr(sp)
	}
	type motionSnap struct {
		reduced bool
		prof    motion.Profile
	}
	mr := motion.Reader()
	// 用可比较快照 Memo 隔离主题明暗逐帧插值，仅在 ReduceMotion 或窗口动效规则变更时重算样式。
	memo := ui.NewMemo(func() motionSnap {
		return motionSnap{
			reduced: reducedFn(),
			prof:    mr.Get(),
		}
	})
	return style.Dynamic(func() style.Attr {
		snap := memo.Get()
		sp := popoverPanelMotionSpec(preset, snap.reduced, snap.prof)
		if !sp.HasEnter && !sp.HasExit {
			return ui.Animate(nil)
		}
		return theme.MotionAttr(sp)
	})
}

// PopoverHost 托管布尔受控浮层的挂载与卸载生命周期。
func PopoverHost(open func() bool, build func()) {
	if open == nil || build == nil {
		return
	}
	ui.Show(open, build)
}

// PopoverHostKeyed 托管按键区分身份的受控浮层生命周期（空串关闭，非空串切换/展开）。
func PopoverHostKeyed(keyFn func() string, build func(activeKey string)) {
	if keyFn == nil || build == nil {
		return
	}
	ui.DynamicOn(keyFn, func(curKey string) {
		if curKey == "" {
			return
		}
		build(curKey)
	})
}
