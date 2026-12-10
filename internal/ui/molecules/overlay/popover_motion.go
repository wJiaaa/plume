// popover_motion.go 提供锚点浮层与下拉菜单的统一零位移原位开合动效配置、受控宿主（PopoverHost）
// 与宽度/关闭策略枚举；配合 Popover 的「透明定位壳 + 外层非裁切变换框 + 内层圆角裁切卡片」三层解耦结构，
// 既原生绕开 MyGo leaveLayer 惨白空壳问题，又在严禁像素级位移的前提下零 CPU ClipMask 实现丝滑原位微缩。
package overlay

import (
	"time"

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

// ClosePolicy 定义下拉菜单条目被点选后的关闭行为策略。
type ClosePolicy uint8

const (
	CloseOnSelect ClosePolicy = iota // 单选默认：点选后自动关闭
	KeepOpen                         // 多选/滑杆/取色器：点选后保持打开
	OutsideOnly                      // 仅点外或 Escape 关闭
)

// WidthMode 定义浮层卡片的宽度适配策略。
type WidthMode uint8

const (
	WidthAuto        WidthMode = iota // 兼容默认：有 Width 用 Width，否则菜单默认 PopoverWidthCompact
	WidthMatchAnchor                  // 宽度对齐锚点元素（受 MinWidth/MaxWidth 及窗口可用宽约束）
	WidthFixed                        // 强制固定 Width
	WidthClamp                        // 按内容自适应并钳位在 [MinWidth, MaxWidth]
)

// DropdownMotionConfig 描述下拉/浮层可自定义的零位移入退场时长与缓动参数。
// EnterOffset/ExitOffset 为历史保留字段，全站菜单已统一零位移原位缩放（恒按 0 生效）。
type DropdownMotionConfig struct {
	EnterDuration, EnterAlphaDuration, ExitDuration time.Duration
	EnterOffset, ExitOffset                         float32
	EnterEase, ExitEase                             ui.Easing
	Instant                                         bool
}

// PopoverHostOptions 配置 PopoverHost / PopoverHostKeyed 的默认动效预设与退场控制。
type PopoverHostOptions struct {
	MotionPreset MotionPreset
	CustomMotion *DropdownMotionConfig
	NoExit       bool
}

const (
	dropdownStandardEnterDur      = motion.DurationOverlayIn
	dropdownStandardEnterAlphaDur = motion.DurationOverlayIn
	dropdownStandardExitDur       = motion.DurationOverlayOut
	dropdownStandardEnterOffset   = float32(0)
	dropdownStandardExitOffset    = float32(0)

	dropdownCrispEnterDur      = 110 * time.Millisecond
	dropdownCrispEnterAlphaDur = 80 * time.Millisecond
	dropdownCrispExitDur       = 75 * time.Millisecond
	dropdownCrispEnterOffset   = float32(0)
	dropdownCrispExitOffset    = float32(0)
)

// EaseDropdownOut 是下拉菜单入场专用非线性快起柔收曲线（对齐 SatinOpen: cubic-bezier(0.2, 0.9, 0.3, 1)）。
var EaseDropdownOut = motion.SatinOpen

// StandardMotionConfig 返回标准下拉菜单的零位移原位开合配置（150ms 入场 / 110ms 退场）。
func StandardMotionConfig() DropdownMotionConfig {
	return DropdownMotionConfig{
		EnterDuration: dropdownStandardEnterDur, EnterAlphaDuration: dropdownStandardEnterAlphaDur, ExitDuration: dropdownStandardExitDur,
		EnterOffset: dropdownStandardEnterOffset, ExitOffset: dropdownStandardExitOffset,
		EnterEase: EaseDropdownOut, ExitEase: motion.EaseIn,
	}
}

// CrispMotionConfig 返回高频补全浮层的极速零位移开合配置（110ms 入场 / 75ms 退场）。
func CrispMotionConfig() DropdownMotionConfig {
	return DropdownMotionConfig{
		EnterDuration: dropdownCrispEnterDur, EnterAlphaDuration: dropdownCrispEnterAlphaDur, ExitDuration: dropdownCrispExitDur,
		EnterOffset: dropdownCrispEnterOffset, ExitOffset: dropdownCrispExitOffset,
		EnterEase: EaseDropdownOut, ExitEase: motion.EaseIn,
	}
}

// InstantMotionConfig 返回零延迟瞬切动效配置。
func InstantMotionConfig() DropdownMotionConfig { return DropdownMotionConfig{Instant: true} }

// ResolveMotionConfig 按预设、场景自定义、NoExit 与 ReduceMotion 归并最终浮层动效参数（强制零像素位移）。
func ResolveMotionConfig(preset MotionPreset, custom *DropdownMotionConfig, noExit, reduced bool) DropdownMotionConfig {
	if reduced || preset == MotionInstant {
		return InstantMotionConfig()
	}
	cfg := StandardMotionConfig()
	if preset == MotionCrisp {
		cfg = CrispMotionConfig()
	}
	if custom != nil {
		if custom.Instant {
			return InstantMotionConfig()
		}
		applyDuration := func(dst *time.Duration, src time.Duration) {
			if src > 0 {
				*dst = src
			}
		}
		applyDuration(&cfg.EnterDuration, custom.EnterDuration)
		applyDuration(&cfg.EnterAlphaDuration, custom.EnterAlphaDuration)
		applyDuration(&cfg.ExitDuration, custom.ExitDuration)
		if custom.EnterEase != nil {
			cfg.EnterEase = custom.EnterEase
		}
		if custom.ExitEase != nil {
			cfg.ExitEase = custom.ExitEase
		}
	}
	cfg.EnterOffset = 0
	cfg.ExitOffset = 0
	if cfg.EnterAlphaDuration <= 0 || cfg.EnterAlphaDuration > cfg.EnterDuration {
		cfg.EnterAlphaDuration = cfg.EnterDuration
	}
	if noExit {
		cfg.ExitDuration = 0
	}
	return cfg
}

// PopoverMotion 返回与首选方向匹配的零位移锚点微缩浮层过渡规格（供外层非裁切变换框与单测引用）。
func PopoverMotion(placement PopoverPlacement) motion.Spec {
	side := ui.SideTop
	switch placement {
	case PlacementBottom:
		side = ui.SideBottom
	case PlacementRight:
		side = ui.SideRight
	}
	sp := popoverCardMotionSpec(StandardMotionConfig(), side)
	sp.Transition.Flip = true
	return sp
}

func sideToOverlayAnchor(side ui.Side) motion.OverlayAnchor {
	switch side {
	case ui.SideTop:
		return motion.AnchorTop
	case ui.SideBottom:
		return motion.AnchorBottom
	case ui.SideLeft:
		return motion.AnchorLeft
	case ui.SideRight:
		return motion.AnchorRight
	default:
		return motion.AnchorCenter
	}
}

func popoverCardMotionSpec(cfg DropdownMotionConfig, side ui.Side) motion.Spec {
	if cfg.Instant {
		return motion.Spec{}
	}
	sp := motion.OverlayMenu(sideToOverlayAnchor(side))
	sp.Transition.Animation = ui.Animation{Duration: cfg.EnterDuration, Ease: cfg.EnterEase}
	sp.Transition.ExitDuration = cfg.ExitDuration
	sp.Transition.ExitEase = cfg.ExitEase
	if cfg.EnterDuration <= 0 {
		sp.HasEnter = false
		sp.Enter = style.Attr{}
		sp.Transition.Animation.Duration = -1
	}
	if cfg.ExitDuration <= 0 {
		sp.HasExit = false
		sp.Exit = style.Attr{}
		sp.Transition.ExitDuration = -1
	}
	return sp
}

type popoverHostCtx struct {
	preset MotionPreset
	custom *DropdownMotionConfig
	noExit bool
}

func (h *popoverHostCtx) resolve(spec PopoverSpec, reduced bool) DropdownMotionConfig {
	preset := spec.MotionPreset
	custom := spec.CustomMotion
	noExit := spec.NoExit
	if h != nil {
		if preset == MotionStandard && h.preset != MotionStandard {
			preset = h.preset
		}
		if custom == nil {
			custom = h.custom
		}
		noExit = noExit || h.noExit
	}
	return ResolveMotionConfig(preset, custom, noExit, reduced)
}

var activePopoverHost *popoverHostCtx

func currentPopoverHost() *popoverHostCtx { return activePopoverHost }

func withPopoverHost(h *popoverHostCtx, fn func()) {
	prev := activePopoverHost
	activePopoverHost = h
	defer func() { activePopoverHost = prev }()
	fn()
}

// PopoverHost 托管布尔受控浮层的入退场预设与生命周期。
func PopoverHost(open func() bool, opts PopoverHostOptions, build func()) {
	if open == nil || build == nil {
		return
	}
	host := &popoverHostCtx{
		preset: opts.MotionPreset,
		custom: opts.CustomMotion,
		noExit: opts.NoExit,
	}
	scopedPal, hasScoped := theme.Scoped()
	ui.Show(open, func() {
		withPopoverHost(host, func() {
			if hasScoped {
				theme.With(scopedPal, build)
				return
			}
			build()
		})
	})
}

// PopoverHostKeyed 托管按键区分身份的受控浮层生命周期（空串关闭，非空串切换/展开）。
func PopoverHostKeyed(keyFn func() string, opts PopoverHostOptions, build func(activeKey string)) {
	if keyFn == nil || build == nil {
		return
	}
	host := &popoverHostCtx{
		preset: opts.MotionPreset,
		custom: opts.CustomMotion,
		noExit: opts.NoExit,
	}
	scopedPal, hasScoped := theme.Scoped()
	ui.DynamicOn(keyFn, func(curKey string) {
		if curKey == "" {
			return
		}
		withPopoverHost(host, func() {
			if hasScoped {
				theme.With(scopedPal, func() { build(curKey) })
				return
			}
			build(curKey)
		})
	})
}
