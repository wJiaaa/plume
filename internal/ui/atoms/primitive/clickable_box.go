// Package primitive 提供 Plume L2 原子化组合式 UI 底座：
// ClickableBox（统一交互盒）、Surface（容器表面）、BackdropBlur（背景虚化）、Text（文本与安全扫光）与 FocusRing（键盘聚焦环）。
// 本包仅依赖 tokens/theme 与 tokens/motion，零业务状态依赖，供 atoms/action、atoms/feedback 与全部 molecules 统一组合复用。
// 本文件实现全站可点击交互区的统一五态底座 ClickableBox。
package primitive

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// InteractiveState 透出给 ClickableBox 子内容构建函数，实现图标与文字颜色的零样板自动联动。
type InteractiveState struct {
	Palette   ui.Reader[theme.Palette]
	Fg        func() s.Color
	IconColor func() s.Color
	Hovered   func() bool
	Active    func() bool
	Selected  func() bool
	Disabled  func() bool
}

// ClickableBoxSpec 描述全站统一可点击交互盒的外观、布局、响应式状态与事件回调。
type ClickableBoxSpec struct {
	Key                  string
	Label                func() string // 无障碍名称读取器（nil 视为空串）
	Tooltip              func() string // 可选悬停提示读取器（非 nil 时返回空串抑制显示，绝不误回退 Label）
	TooltipFallbackLabel bool          // 仅当 Tooltip == nil 且此项为 true 时回退 Label 作悬停提示（供纯图标按钮使用）
	TooltipPlacement     theme.TooltipPlacement
	Tone                 BoxTone
	Radius               RadiusToken
	CustomRadius         float32 // >0 时覆盖 Radius 令牌
	Height               float32 // 0 表示自适应
	MinHeight            float32
	Width                float32
	MinWidth             float32
	MaxWidth             float32
	FillWidth            bool
	ShrinkZero           bool
	Padding              s.Attr
	Gap                  float32
	Align                s.Alignment
	Justify              s.Alignment
	PressScale           float32 // >0 时启用受控按压弹性微缩放（受 ReduceMotion 与 motion.Profile.Feedback 约束）；若同时声明 HasExpanded/Expanded 则自动拆分为外层静止锚点壳 + 内层缩放视觉层，保留按压动效且浮层零抖动；0 表示仅颜色过渡
	Role                 ui.AccessRole
	Active               func() bool
	Selected             func() bool
	Disabled             func() bool
	Expanded             func() bool
	HasExpanded          bool
	FocusRing            *FocusRingSpec
	ExtraStyle           []s.Attr // 挂在外层交互/布局壳的附加样式（如 s.Grow/s.AlignSelf/s.Margin/s.Disabled 等）
	SurfaceStyle         []s.Attr // 挂在视觉表面的附加样式（锚点隔离模式下自动落到内层缩放视觉层，普通模式紧随 ExtraStyle 合并）
	Ref                  *ui.Element
	// HostElement 可选外部宿主元素提供器；非 nil 时复用其返回节点代替内部新建 ui.ButtonBase()
	//（如 ui.ToastViewportBase 注入的 ActionButton/CloseButton），若返回无效元素则自动回退内部 ui.ButtonBase()。
	HostElement func() ui.Element
	OnHover     func(in bool)
	OnClick     func()
	Children    func(st InteractiveState)
}

// ClickableBox 渲染统一的可点击交互底座，内置五态色机、零重建主题/语言响应、统一悬停过渡与安全聚焦环。
func ClickableBox(spec ClickableBoxSpec) ui.Element {
	r := theme.Reader()
	mr := motion.Reader()
	hovered := ui.NewSignal(false)
	readActive := func() bool { return spec.Active != nil && spec.Active() }
	readSelected := func() bool { return spec.Selected != nil && spec.Selected() }
	readDisabled := func() bool { return spec.Disabled != nil && spec.Disabled() }
	readReduced := theme.ReducedOf(r)

	controlCursor := theme.ControlCursor()
	cursorAttr := s.Cursor(func() s.CursorShape {
		if readDisabled() {
			return s.CursorDefault
		}
		return controlCursor()
	})
	// 当控件同时启用按压缩放且声明为展开/浮层锚点时，将外层 ButtonBase 保持为静止锚点壳（承接 Ref、命中与焦点），
	// 把圆角底色与按压弹性缩放沉入内层视觉行，既保留原生按压手感又确保外挂 Popover 零抖动。
	isolateAnchor := spec.PressScale > 0 && (spec.HasExpanded || spec.Expanded != nil) && spec.HostElement == nil

	var btn ui.Element
	if spec.HostElement != nil {
		btn = spec.HostElement()
	}
	if !btn.Valid() {
		btn = ui.ButtonBase()
	}
	if spec.Key != "" {
		btn.Key(spec.Key)
	}

	lookAttr := func(useGroup bool) s.Attr {
		return s.Dynamic(func() s.Attr {
			cur := r.Get()
			mp := mr.Get()
			disabled := readDisabled()
			active := readActive()
			selected := readSelected()
			noPressMotion := readReduced() || mp.Reduced || mp.Instant || mp.Feedback.PressScale >= 0.999
			return clickableLookAttr(cur, spec, clickableLookState{
				active:   active,
				selected: selected,
				disabled: disabled,
				reduced:  noPressMotion,
				useGroup: useGroup,
			})
		})
	}

	if isolateAnchor {
		outerAttrs := buildClickableAnchorShellAttrs(spec, r)
		outerAttrs = append(outerAttrs, cursorAttr)
		if len(spec.ExtraStyle) > 0 {
			outerAttrs = append(outerAttrs, spec.ExtraStyle...)
		}
		btn.Style(outerAttrs...)
		bindClickableMeta(btn, spec, hovered, readDisabled)

		surfaceAttrs := buildClickableSurfaceLayoutAttrs(spec)
		surfaceAttrs = append(surfaceAttrs, theme.HoverWithOf(r, motion.InteractivePressSpec()), lookAttr(true))
		if len(spec.SurfaceStyle) > 0 {
			surfaceAttrs = append(surfaceAttrs, spec.SurfaceStyle...)
		}
		st := buildInteractiveState(r, spec, hovered, readActive, readSelected, readDisabled)
		btn.Children(func() {
			surface := ui.Row()
			if spec.Key != "" {
				surface.Key(spec.Key + "-surface")
			}
			surface.Style(surfaceAttrs...)
			if spec.Children != nil {
				surface.Children(func() { spec.Children(st) })
			}
		})
		return btn
	}

	attrs := buildClickableLayoutAttrs(spec)
	attrs = append(attrs, cursorAttr)
	if spec.PressScale > 0 {
		attrs = append(attrs, theme.HoverWithOf(r, motion.InteractivePressSpec()))
	} else if spec.Tone != ToneBare {
		attrs = append(attrs, theme.HoverOf(r))
	}
	attrs = append(attrs, lookAttr(false))
	if len(spec.ExtraStyle) > 0 {
		attrs = append(attrs, spec.ExtraStyle...)
	}
	if len(spec.SurfaceStyle) > 0 {
		attrs = append(attrs, spec.SurfaceStyle...)
	}
	btn.Style(attrs...)
	bindClickableMeta(btn, spec, hovered, readDisabled)
	if spec.Children != nil {
		st := buildInteractiveState(r, spec, hovered, readActive, readSelected, readDisabled)
		btn.Children(func() { spec.Children(st) })
	}
	return btn
}

func bindClickableMeta(btn ui.Element, spec ClickableBoxSpec, hovered *ui.Signal[bool], readDisabled func() bool) {
	if spec.Role != 0 {
		btn.Role(spec.Role)
	}
	if spec.Label != nil {
		btn.Label(spec.Label)
	}
	// 仅在显式提供 Disabled 读取器时接管禁用态，避免覆写 HostElement 宿主按钮的预设禁用状态。
	if spec.Disabled != nil {
		btn.Disabled(spec.Disabled).DimDisabled(false)
	}
	// 统一经 Checked 暴露无障碍选中态；严禁调 MyGo Element.Selected，避免触发其默认 Accent 蓝底覆盖 Plume 五态色板。
	if spec.Selected != nil {
		btn.Checked(spec.Selected)
	}
	if spec.Expanded != nil {
		btn.Expanded(spec.Expanded)
	} else if spec.HasExpanded {
		btn.Expanded(false)
	}
	btn.Group()
	// 严守 Tooltip == nil && !TooltipFallbackLabel 时绝不挂 Tooltip（满足 Toast 等 coreOverlay 内禁 Tooltip 红线）。
	hasTooltip := spec.Tooltip != nil || (spec.TooltipFallbackLabel && spec.Label != nil)
	if hasTooltip || spec.OnHover != nil || spec.Children != nil {
		onHover := func(in bool) {
			hovered.Set(in)
			if spec.OnHover != nil {
				spec.OnHover(in)
			}
		}
		switch {
		case spec.Tooltip != nil:
			theme.AttachTooltipWithHover(btn, spec.Tooltip, spec.TooltipPlacement, onHover)
		case spec.TooltipFallbackLabel && spec.Label != nil:
			theme.AttachTooltipWithHover(btn, spec.Label, spec.TooltipPlacement, onHover)
		default:
			btn.OnHover(onHover)
		}
	}
	if spec.FocusRing != nil {
		ApplyFocusRing(btn, *spec.FocusRing)
	} else {
		ApplyFocusRing(btn, FocusRingSpec{})
	}
	if spec.Ref != nil {
		btn.Ref(spec.Ref)
	}
	// 仅在 spec.OnClick 非 nil 时注册点击回调，避免覆盖 HostElement 宿主按钮的内置点击行为。
	if spec.OnClick != nil {
		btn.OnClick(func() {
			if readDisabled() {
				return
			}
			spec.OnClick()
		})
	}
}

func buildInteractiveState(
	r ui.Reader[theme.Palette],
	spec ClickableBoxSpec,
	hovered *ui.Signal[bool],
	readActive, readSelected, readDisabled func() bool,
) InteractiveState {
	fgFn := func() s.Color {
		cur := r.Get()
		col := ResolveBoxColors(cur, spec.Tone, readActive(), readSelected(), readDisabled())
		if hovered.Get() && !readDisabled() && col.HoverFg.IsSet() {
			return col.HoverFg
		}
		return col.Fg
	}
	iconFn := func() s.Color {
		cur := r.Get()
		if readDisabled() {
			return cur.Icon.Alpha(theme.IconDisabledAlpha)
		}
		switch spec.Tone {
		case TonePrimary, ToneAccent, ToneDanger, ToneDangerGhost, ToneDangerOutline, ToneActiveAccent:
			return fgFn()
		default:
			if hovered.Get() || readActive() || readSelected() {
				return cur.Ink
			}
			return cur.Icon
		}
	}
	return InteractiveState{
		Palette:   r,
		Fg:        fgFn,
		IconColor: iconFn,
		Hovered:   hovered.Get,
		Active:    readActive,
		Selected:  readSelected,
		Disabled:  readDisabled,
	}
}

func buildClickableLayoutAttrs(spec ClickableBoxSpec) []s.Attr {
	attrs := make([]s.Attr, 0, 14)
	align := spec.Align
	if align == 0 {
		align = s.Center
	}
	attrs = append(attrs, s.Align(align))
	if spec.Justify != 0 {
		attrs = append(attrs, s.Justify(spec.Justify))
	}
	if spec.Gap > 0 {
		attrs = append(attrs, s.Gap(spec.Gap))
	}
	if spec.Height > 0 {
		attrs = append(attrs, s.Height(spec.Height))
	}
	if spec.MinHeight > 0 {
		attrs = append(attrs, s.MinHeight(spec.MinHeight))
	}
	if spec.FillWidth {
		attrs = append(attrs, s.Width(s.Fill))
	} else if spec.Width > 0 {
		attrs = append(attrs, s.Width(spec.Width))
	}
	if spec.MinWidth > 0 {
		attrs = append(attrs, s.MinWidth(spec.MinWidth))
	} else if spec.FillWidth || spec.MaxWidth > 0 {
		// 仅弹性撑满或带上限可压缩的按钮设置 MinWidth(0)；显式固定宽（如 28px 图标钮）不得被窄容器压扁。
		attrs = append(attrs, s.MinWidth(0))
	} else if spec.Width > 0 {
		attrs = append(attrs, s.NoShrink(true))
	}
	if spec.MaxWidth > 0 {
		attrs = append(attrs, s.MaxWidth(spec.MaxWidth))
	}
	if spec.ShrinkZero {
		attrs = append(attrs, s.NoShrink(true))
	}
	attrs = append(attrs, spec.Padding)
	return attrs
}

func buildClickableAnchorShellAttrs(spec ClickableBoxSpec, r ui.Reader[theme.Palette]) []s.Attr {
	attrs := make([]s.Attr, 0, 12)
	attrs = append(attrs,
		s.Align(s.Stretch),
		s.Overflow(s.Visible),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Radius(func() float32 {
			if spec.CustomRadius > 0 {
				return spec.CustomRadius
			}
			return ResolveRadius(r.Get(), spec.Radius)
		}),
	)
	if spec.Height > 0 {
		attrs = append(attrs, s.Height(spec.Height))
	}
	if spec.MinHeight > 0 {
		attrs = append(attrs, s.MinHeight(spec.MinHeight))
	}
	if spec.FillWidth {
		attrs = append(attrs, s.Width(s.Fill))
	} else if spec.Width > 0 {
		attrs = append(attrs, s.Width(spec.Width))
	}
	if spec.MinWidth > 0 {
		attrs = append(attrs, s.MinWidth(spec.MinWidth))
	} else if spec.FillWidth || spec.MaxWidth > 0 {
		attrs = append(attrs, s.MinWidth(0))
	} else if spec.Width > 0 {
		attrs = append(attrs, s.NoShrink(true))
	}
	if spec.MaxWidth > 0 {
		attrs = append(attrs, s.MaxWidth(spec.MaxWidth))
	}
	if spec.ShrinkZero {
		attrs = append(attrs, s.NoShrink(true))
	}
	return attrs
}

func buildClickableSurfaceLayoutAttrs(spec ClickableBoxSpec) []s.Attr {
	attrs := make([]s.Attr, 0, 10)
	align := spec.Align
	if align == 0 {
		align = s.Center
	}
	justify := spec.Justify
	if justify == 0 {
		justify = s.Center
	}
	attrs = append(attrs, s.Align(align), s.Justify(justify))
	if spec.Gap > 0 {
		attrs = append(attrs, s.Gap(spec.Gap))
	}
	if spec.FillWidth || spec.Width > 0 {
		attrs = append(attrs, s.Width(s.Fill))
	}
	if spec.Height > 0 {
		attrs = append(attrs, s.Height(s.Fill))
	}
	if spec.MinHeight > 0 {
		attrs = append(attrs, s.MinHeight(spec.MinHeight))
	}
	if spec.FillWidth || spec.MaxWidth > 0 {
		attrs = append(attrs, s.MinWidth(0))
	}
	if spec.MaxWidth > 0 && !spec.FillWidth && spec.Width <= 0 {
		attrs = append(attrs, s.MaxWidth(spec.MaxWidth))
	}
	attrs = append(attrs, spec.Padding)
	return attrs
}

type clickableLookState struct {
	active   bool
	selected bool
	disabled bool
	reduced  bool
	useGroup bool
}

func clickableLookAttr(cur theme.Palette, spec ClickableBoxSpec, st clickableLookState) s.Attr {
	rad := spec.CustomRadius
	if rad <= 0 {
		rad = ResolveRadius(cur, spec.Radius)
	}
	col := ResolveBoxColors(cur, spec.Tone, st.active, st.selected, st.disabled)
	parts := make([]s.Attr, 0, 8)
	parts = append(parts, s.Radius(rad), s.Background(col.Bg), s.TextColor(col.Fg))
	if col.HasBorder {
		parts = append(parts, s.BorderWidth(1), s.BorderColor(col.Border))
	} else {
		parts = append(parts, s.BorderWidth(0))
	}
	if st.disabled {
		parts = append(parts, s.Cursor(s.CursorDefault))
		return s.Of(parts...)
	}
	hoverParts := make([]s.Attr, 0, 3)
	if col.HoverBg.IsSet() {
		hoverParts = append(hoverParts, s.Background(col.HoverBg))
	}
	if col.HoverFg.IsSet() {
		hoverParts = append(hoverParts, s.TextColor(col.HoverFg))
	}
	if col.HasBorder && col.HoverBorder.IsSet() {
		hoverParts = append(hoverParts, s.BorderColor(col.HoverBorder))
	}
	if len(hoverParts) > 0 {
		if st.useGroup {
			parts = append(parts, s.GroupHover(hoverParts...))
		} else {
			parts = append(parts, s.Hover(hoverParts...))
		}
	}

	pressParts := make([]s.Attr, 0, 4)
	if col.PressBg.IsSet() {
		pressParts = append(pressParts, s.Background(col.PressBg))
	}
	if col.PressFg.IsSet() {
		pressParts = append(pressParts, s.TextColor(col.PressFg))
	}
	if col.HasBorder && col.PressBorder.IsSet() {
		pressParts = append(pressParts, s.BorderColor(col.PressBorder))
	}
	if spec.PressScale > 0 && !st.reduced {
		pressParts = append(pressParts, s.Scale(spec.PressScale))
	}
	if len(pressParts) > 0 {
		if st.useGroup {
			parts = append(parts, s.GroupPressed(pressParts...))
		} else {
			parts = append(parts, s.Pressed(pressParts...))
		}
	}
	return s.Of(parts...)
}
