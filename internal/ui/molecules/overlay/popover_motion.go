// popover_motion.go 提供锚点浮层与下拉菜单的统一纯 GPU 入退场动效配置、受控宿主（PopoverHost）
// 与宽度/关闭策略枚举；配合 Popover 的「透明定位壳 + 内层唯一实体卡片」结构，原生绕开 MyGo leaveLayer 惨白空壳问题。
package overlay

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

// MotionPreset 定义下拉菜单与锚点浮层的标准动效预设档位。
type MotionPreset uint8

const (
	// MotionStandard 标准下拉菜单动效：175ms 轻盈展开 + 110ms 完整内容轻收。
	MotionStandard MotionPreset = iota
	// MotionCrisp 高频补全菜单极速档（如 `/` 命令、`@`/`$` 提及补全）：130ms 入场 + 75ms 退场。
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

// DropdownMotionConfig 描述下拉/浮层可自定义的纯 GPU 平移与淡入淡出动效参数（严禁施加 Scale 防止触发 CPU ClipMask）。
type DropdownMotionConfig struct {
	EnterDuration, EnterAlphaDuration, ExitDuration time.Duration
	EnterOffset, ExitOffset                         float32
	EnterEase, ExitEase                             ui.Easing
	Instant                                         bool
}

// PopoverHostOptions 配置 PopoverHost / PopoverHostKeyed 的默认动效预设与减弱动效覆盖。
type PopoverHostOptions struct {
	MotionPreset MotionPreset
	CustomMotion *DropdownMotionConfig
	NoExit       bool
	Reduced      bool
	ReducedFunc  func() bool // 可选实时减弱动效查询函数（支持热切 ReduceMotion 而不重建根树）
}

const (
	dropdownStandardEnterDur      = 175 * time.Millisecond
	dropdownStandardEnterAlphaDur = 110 * time.Millisecond
	dropdownStandardExitDur       = 110 * time.Millisecond
	dropdownStandardEnterOffset   = float32(6)
	dropdownStandardExitOffset    = float32(4)

	dropdownCrispEnterDur      = 130 * time.Millisecond
	dropdownCrispEnterAlphaDur = 80 * time.Millisecond
	dropdownCrispExitDur       = 75 * time.Millisecond
	dropdownCrispEnterOffset   = float32(4)
	dropdownCrispExitOffset    = float32(3)
)

// EaseDropdownOut 是下拉菜单入场专用快起柔收曲线（cubic-bezier(0.16, 1, 0.3, 1)）。
var EaseDropdownOut = ui.CubicBezier(0.16, 1, 0.3, 1)

// StandardMotionConfig 返回标准下拉菜单的纯 GPU 动效配置（175ms 入场 / 110ms 退场）。
func StandardMotionConfig() DropdownMotionConfig {
	return DropdownMotionConfig{
		EnterDuration: dropdownStandardEnterDur, EnterAlphaDuration: dropdownStandardEnterAlphaDur, ExitDuration: dropdownStandardExitDur,
		EnterOffset: dropdownStandardEnterOffset, ExitOffset: dropdownStandardExitOffset,
		EnterEase: EaseDropdownOut, ExitEase: theme.EasePlumeIn,
	}
}

// CrispMotionConfig 返回高频补全浮层的极速纯 GPU 动效配置（130ms 入场 / 75ms 退场）。
func CrispMotionConfig() DropdownMotionConfig {
	return DropdownMotionConfig{
		EnterDuration: dropdownCrispEnterDur, EnterAlphaDuration: dropdownCrispEnterAlphaDur, ExitDuration: dropdownCrispExitDur,
		EnterOffset: dropdownCrispEnterOffset, ExitOffset: dropdownCrispExitOffset,
		EnterEase: EaseDropdownOut, ExitEase: theme.EasePlumeIn,
	}
}

// InstantMotionConfig 返回零延迟瞬切动效配置。
func InstantMotionConfig() DropdownMotionConfig { return DropdownMotionConfig{Instant: true} }

// ResolveMotionConfig 按预设、场景自定义、NoExit 与 ReduceMotion 归并最终浮层动效参数。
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
		if custom.EnterOffset > 0 {
			cfg.EnterOffset = custom.EnterOffset
		}
		if custom.ExitOffset > 0 {
			cfg.ExitOffset = custom.ExitOffset
		}
		if custom.EnterEase != nil {
			cfg.EnterEase = custom.EnterEase
		}
		if custom.ExitEase != nil {
			cfg.ExitEase = custom.ExitEase
		}
	}
	if cfg.EnterAlphaDuration <= 0 || cfg.EnterAlphaDuration > cfg.EnterDuration {
		cfg.EnterAlphaDuration = cfg.EnterDuration
	}
	if noExit {
		cfg.ExitDuration = 0
	}
	return cfg
}

// PopoverMotion 返回与首选方向匹配且可随 AttachTo 翻边自动镜像的 MyGo 1.0 浮层过渡规格（供兼容引用与配置校验）。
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

func popoverSideOffsetAttr(side ui.Side, dist float32) style.Attr {
	if dist <= 0 {
		return style.Opacity(0)
	}
	switch side {
	case ui.SideTop:
		return style.Of(style.Y(dist), style.Opacity(0))
	case ui.SideRight:
		return style.Of(style.X(-dist), style.Opacity(0))
	case ui.SideLeft:
		return style.Of(style.X(dist), style.Opacity(0))
	default:
		return style.Of(style.Y(-dist), style.Opacity(0))
	}
}

func popoverCardMotionSpec(cfg DropdownMotionConfig, side ui.Side) motion.Spec {
	if cfg.Instant {
		return motion.Spec{}
	}
	sp := motion.Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: cfg.EnterDuration, Ease: cfg.EnterEase},
			ExitDuration: cfg.ExitDuration,
			ExitEase:     cfg.ExitEase,
			Opacity:      true,
			Pose:         true,
		},
	}
	if cfg.EnterDuration > 0 {
		sp.Enter = popoverSideOffsetAttr(side, cfg.EnterOffset)
		sp.HasEnter = true
	} else {
		sp.Transition.Animation.Duration = -1
	}
	if cfg.ExitDuration > 0 {
		sp.Exit = popoverSideOffsetAttr(side, cfg.ExitOffset)
		sp.HasExit = true
	} else {
		sp.Transition.ExitDuration = -1
	}
	return sp
}

type popoverHostCtx struct {
	preset      MotionPreset
	custom      *DropdownMotionConfig
	noExit      bool
	reduced     bool
	reducedFunc func() bool
}

func (h *popoverHostCtx) resolve(p theme.Palette, spec PopoverSpec) DropdownMotionConfig {
	preset := spec.MotionPreset
	custom := spec.CustomMotion
	noExit := spec.NoExit
	reduced := p.Reduced
	if h != nil {
		if preset == MotionStandard && h.preset != MotionStandard {
			preset = h.preset
		}
		if custom == nil {
			custom = h.custom
		}
		noExit = noExit || h.noExit
		reduced = reduced || h.reduced || (h.reducedFunc != nil && h.reducedFunc())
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

// PopoverExiting 报告当前作用域所在的 PopoverHost 是否处于退场态。
// 采用透明外层壳 + 内层实体卡片原生 ghost 退场后，退场期间 reactive 所有权已释放、内容天然冻结，恒返回 false。
func PopoverExiting() bool { return false }

// PopoverHost 托管布尔受控浮层的入退场预设与生命周期。
func PopoverHost(p theme.Palette, open func() bool, opts PopoverHostOptions, build func()) {
	if open == nil || build == nil {
		return
	}
	host := &popoverHostCtx{
		preset:      opts.MotionPreset,
		custom:      opts.CustomMotion,
		noExit:      opts.NoExit,
		reduced:     p.Reduced || opts.Reduced,
		reducedFunc: opts.ReducedFunc,
	}
	ui.Show(open, func() {
		withPopoverHost(host, build)
	})
}

// PopoverHostKeyed 托管按键区分身份的受控浮层生命周期（空串关闭，非空串切换/展开）。
func PopoverHostKeyed(p theme.Palette, keyFn func() string, opts PopoverHostOptions, build func(activeKey string)) {
	if keyFn == nil || build == nil {
		return
	}
	host := &popoverHostCtx{
		preset:      opts.MotionPreset,
		custom:      opts.CustomMotion,
		noExit:      opts.NoExit,
		reduced:     p.Reduced || opts.Reduced,
		reducedFunc: opts.ReducedFunc,
	}
	ui.DynamicOn(keyFn, func(curKey string) {
		if curKey == "" {
			return
		}
		withPopoverHost(host, func() { build(curKey) })
	})
}
