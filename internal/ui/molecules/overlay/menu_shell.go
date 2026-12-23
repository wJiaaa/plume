// menu_shell.go 提供可供业务自由定制内部排布的统一菜单行壳层（MenuItemShell）与 MyGo MenuBase 弹层壳层（RenderMenuPopup），
// 统一封装同心圆角、五态反馈、透明选中底、三层零 ClipMask 菜单动效、PointerHoverGate 防抢焦与固定右勾占位槽。
package overlay

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// MenuCheckSlotWidth 是菜单右侧勾选图标的固定占位槽宽，防止勾选态导致右侧元数据锯齿错位。
const MenuCheckSlotWidth float32 = 16

// MenuItemShellSpec 描述自定义菜单行壳层的交互态、间距、防抢焦与右勾槽配置。
type MenuItemShellSpec struct {
	Key                   string
	Label                 func() string // 可选无障碍标签读取器（nil 视为空串）
	Tooltip               string
	Selected              func() bool // 可选选中态读取器（nil 表示未选中）
	Active                func() bool // 可选键盘激活态读取器（nil 表示未激活）
	DisableHoverHighlight bool
	Danger                bool
	Disabled              bool
	Height                float32   // >0 时固定行高，否则按 Padding 与内容自适应
	Padding               []float32 // 为空时默认 (6, 8)
	Gap                   float32   // 正文与右勾槽间距，<=0 时默认 theme.Space8
	Align                 s.Alignment
	ReserveCheckSlot      bool    // 为 true 时右侧恒定预留 16px 蓝勾槽位，避免选中行挤压元数据
	CheckSize             float32 // <=0 时默认 13.5
	CheckColor            s.Color // 零值时默认 cur.Accent
	NoHoverTransition     bool    // 键盘高频切项时可关闭背景色滞后
	Ref                   *ui.Element
	PointerGate           *PointerHoverGate
	OnHover               func()
	OnClick               func()
}

func resolveMenuShellColors(cur theme.Palette, spec MenuItemShellSpec) (activeBg, hoverBg, pressBg s.Color) {
	tone := primitive.ToneGhost
	if spec.Danger {
		tone = primitive.ToneDangerGhost
	}
	col := primitive.ResolveBoxColors(cur, tone, true, false, spec.Disabled)
	if spec.Disabled {
		return s.Transparent, s.Color{}, s.Color{}
	}
	if spec.DisableHoverHighlight {
		return col.Bg, s.Color{}, col.PressBg
	}
	return col.Bg, col.HoverBg, col.PressBg
}

func menuItemHoverHandler(disabled bool, gate *PointerHoverGate, onHover func()) func(bool) {
	if disabled || onHover == nil {
		return nil
	}
	if gate != nil {
		return func(in bool) {
			if in && gate.CanHoverSelect() {
				onHover()
			}
		}
	}
	return func(in bool) {
		if in {
			onHover()
		}
	}
}

func bindMenuItemPointerMove(btn ui.Element, disabled bool, gate *PointerHoverGate, onHover func()) {
	if disabled || gate == nil {
		return
	}
	btn.OnPointerMove(func(lx, ly float32) {
		if gate.OnPointerMove(btn, lx, ly) && onHover != nil {
			onHover()
		}
	})
}

func menuShellPadding(spec MenuItemShellSpec) s.Attr {
	if len(spec.Padding) > 0 {
		return s.Padding(spec.Padding[0], spec.Padding[1:]...)
	}
	if spec.Height > 0 {
		return s.Padding(0, theme.Space8)
	}
	return s.Padding(theme.Space6, theme.Space8)
}

func menuShellLook(r ui.Reader[theme.Palette], spec MenuItemShellSpec) (primitive.BoxTone, []s.Attr) {
	extra := []s.Attr{s.Radius(PopoverRowRadius())}
	if spec.Disabled {
		extra = append(extra, s.Opacity(0.45))
	}
	if !spec.DisableHoverHighlight && !spec.NoHoverTransition {
		tone := primitive.ToneGhost
		if spec.Danger {
			tone = primitive.ToneDangerGhost
		}
		return tone, extra
	}

	extra = append(extra, theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		_, hoverBg, pressBg := resolveMenuShellColors(cur, spec)
		parts := make([]s.Attr, 0, 3)
		if !spec.NoHoverTransition {
			parts = append(parts, theme.HoverAttr(cur.Animating))
		}
		if !spec.Disabled {
			if hoverBg.IsSet() {
				parts = append(parts, s.Hover(s.Background(hoverBg)))
			}
			if pressBg.IsSet() {
				parts = append(parts, s.Pressed(s.Background(pressBg)))
			}
		}
		return s.Of(parts...)
	}))
	if spec.Active != nil {
		readActive := spec.Active
		extra = append(extra, s.Background(func() s.Color {
			if readActive() {
				activeBg, _, _ := resolveMenuShellColors(r.Get(), spec)
				return activeBg
			}
			return s.Transparent
		}))
	}
	return primitive.ToneBare, extra
}

// MenuItemShell 渲染带统一交互底板与可选固定右勾占位槽的自定义菜单行。
// 选中行保持透明底（不与悬停态灰底粘连），悬停/键盘激活走 CardHover，按下走 Elevated。
func MenuItemShell(spec MenuItemShellSpec, body func()) ui.Element {
	r := theme.Reader()
	tone, extra := menuShellLook(r, spec)

	labelFn := spec.Label
	if labelFn == nil {
		labelFn = func() string { return "" }
	}
	var tooltipFn func() string
	if !spec.Disabled && spec.Tooltip != "" {
		tip := spec.Tooltip
		tooltipFn = func() string { return tip }
	}
	var disFn func() bool
	if spec.Disabled {
		disFn = func() bool { return true }
	}
	var activeFn func() bool
	if tone != primitive.ToneBare {
		activeFn = spec.Active
	}
	var onClick func()
	if !spec.Disabled {
		onClick = spec.OnClick
	}

	gap := spec.Gap
	if gap <= 0 {
		gap = theme.Space8
	}
	align := spec.Align
	if align == 0 {
		align = s.Center
	}
	checkSize := spec.CheckSize
	if checkSize <= 0 {
		checkSize = 13.5
	}
	checkColFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
		if spec.CheckColor.IsSet() && spec.CheckColor.A > 0 {
			return spec.CheckColor
		}
		return cur.Accent
	})
	showCheckSlot := spec.ReserveCheckSlot || spec.Selected != nil

	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        spec.Key,
		Label:      labelFn,
		Tooltip:    tooltipFn,
		Tone:       tone,
		Radius:     primitive.RadiusMenuItem,
		Height:     spec.Height,
		FillWidth:  true,
		Padding:    menuShellPadding(spec),
		Align:      s.Center,
		Role:       ui.RoleMenuItem,
		Active:     activeFn,
		Disabled:   disFn,
		ExtraStyle: extra,
		Ref:        spec.Ref,
		OnHover:    menuItemHoverHandler(spec.Disabled, spec.PointerGate, spec.OnHover),
		OnClick:    onClick,
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Align(align), s.Gap(gap)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					if body != nil {
						body()
					}
				})
				if showCheckSlot {
					renderMenuCheckSlot(spec.ReserveCheckSlot, spec.Selected, checkSize, checkColFn)
				}
			})
		},
	})
	bindMenuItemPointerMove(btn, spec.Disabled, spec.PointerGate, spec.OnHover)
	return btn
}

func renderMenuCheckSlot(reserve bool, selectedFn func() bool, size float32, col func() s.Color) {
	if selectedFn != nil {
		if reserve {
			ui.Box().Style(s.Width(MenuCheckSlotWidth), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Show(selectedFn, func() {
					ui.Icon(icons.Check).Style(s.Width(size), s.Height(size), s.TextColor(col), s.NoShrink(true))
				})
			})
			return
		}
		ui.Show(selectedFn, func() {
			ui.Icon(icons.Check).Style(s.Width(size), s.Height(size), s.TextColor(col), s.NoShrink(true))
		})
		return
	}
	if reserve {
		ui.Box().Style(s.Width(MenuCheckSlotWidth), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	}
}

// MenuPopupSpec 描述挂载在 MyGo MenuBase 弹层面板上的 Plume 统一菜单外观与尺寸配置。
type MenuPopupSpec struct {
	Key             string
	Anchor          ui.Element
	AnchorSize      ui.Reader[ui.Size] // 可选构建期绑定的锚点尺寸读取器，用于 MatchAnchor + MinWidth 模式
	Align           PopoverAlign
	Width           float32 // >0 固定宽；<=0 对齐锚点宽度（受 MinWidth 约束）
	MinWidth        float32
	MaxHeight       float32 // <=0 默认 PopoverMaxHeight
	MatchWidth      bool    // true 时由 Placement.MatchWidth 精确对齐锚点宽度
	NoFooterDivider bool    // true 时省略 Footer 顶部的默认 1px 分隔线
	Footer          func()  // 可选：固定在滚动列表底部的非滚动区
}

// MenuPopupPlacement 返回与 Plume 浮层呼吸缝、边距和对齐策略一致的 MyGo MenuBase 弹层定位配置。
func MenuPopupPlacement(align PopoverAlign, matchWidth bool) ui.Placement {
	place := popoverPlacement(PlacementBottom, align, PopoverGap)
	place.MatchWidth = matchWidth
	return place
}

// RenderMenuPopup 将 MyGo MenuBase 的弹层根 panel 装配为 Plume 标准 SurfaceMenu 三层零 ClipMask 卡片，
// 复用统一入退场动效、零重建明暗色板、NativeScroll 与上下纯 GPU 渐隐边。
func RenderMenuPopup(panel ui.Element, spec MenuPopupSpec, body func()) {
	c := ui.Current()
	pal := theme.Reader()
	winSize := c.Size()
	reducedFn := theme.ReducedOf(pal)
	initCfg := ResolveMotionConfigWithProfile(MotionStandard, nil, false, ui.Untrack(reducedFn), motion.Peek())

	maxH := spec.MaxHeight
	if maxH <= 0 {
		maxH = PopoverMaxHeight
	}

	_, isStaticScope := theme.Scoped()
	type menuMotionSnap struct {
		reduced bool
		prof    motion.Profile
	}
	mr := motion.Reader()
	var motionMemo *ui.Memo[menuMotionSnap]
	if !isStaticScope && theme.IsBound() {
		motionMemo = ui.NewMemo(func() menuMotionSnap {
			return menuMotionSnap{
				reduced: reducedFn(),
				prof:    mr.Get(),
			}
		})
	}

	panelAttrs := []s.Attr{
		s.Direction(s.Vertical),
		s.Align(s.Stretch),
		s.Overflow(s.Visible),
	}
	if motionMemo != nil {
		panelAttrs = append(panelAttrs, s.Dynamic(func() s.Attr {
			snap := motionMemo.Get()
			cfg := ResolveMotionConfigWithProfile(MotionStandard, nil, false, snap.reduced, snap.prof)
			if cfg.Instant || cfg.EnterDuration <= 0 {
				return ui.Animate(nil)
			}
			return theme.MotionAttr(popoverPanelEnterSpec(cfg))
		}))
	} else if !initCfg.Instant && initCfg.EnterDuration > 0 {
		panelAttrs = append(panelAttrs, theme.MotionAttr(popoverPanelEnterSpec(initCfg)))
	}
	panel.Key(spec.Key + "-layer").FocusRing(false).Style(panelAttrs...)

	maxHFn := func() s.Length {
		availH := max(float32(120), winSize.Get().Height-PopoverEdgeMargin*2)
		return s.Px(min(maxH, availH))
	}
	wrapAttrs := []s.Attr{
		s.Direction(s.Vertical),
		s.Align(s.Stretch),
		s.Shrink(1),
		s.MinHeight(0),
		s.Overflow(s.Visible),
		s.MaxHeight(maxHFn),
	}
	switch {
	case spec.Width > 0:
		wrapAttrs = append(wrapAttrs, s.Width(func() s.Length {
			availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
			return s.Px(min(spec.Width, availW))
		}))
	case spec.MatchWidth:
		wrapAttrs = append(wrapAttrs, s.Width(s.Fill))
	default:
		wrapAttrs = append(wrapAttrs, s.Width(func() s.Length {
			availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
			var w float32
			if spec.AnchorSize != nil {
				w = spec.AnchorSize.Get().Width
			}
			if w <= 0 && spec.Anchor.Valid() {
				w = spec.Anchor.Bounds().W
			}
			if w < spec.MinWidth {
				w = spec.MinWidth
			}
			if w <= 0 {
				w = PopoverWidthCompact
			}
			return s.Px(min(w, availW))
		}))
	}

	motionWrap := ui.Column().Key(spec.Key + "-motion").Style(wrapAttrs...)
	if motionMemo != nil {
		motionWrap.Style(s.Dynamic(func() s.Attr {
			snap := motionMemo.Get()
			cfg := ResolveMotionConfigWithProfile(MotionStandard, nil, false, snap.reduced, snap.prof)
			if cfg.Instant || cfg.ExitDuration <= 0 {
				return ui.Animate(nil)
			}
			return theme.MotionAttr(popoverWrapExitSpec(cfg, ui.SideBottom, spec.Align))
		}))
	} else if !initCfg.Instant && initCfg.ExitDuration > 0 {
		motionWrap.Style(theme.MotionAttr(popoverWrapExitSpec(initCfg, ui.SideBottom, spec.Align)))
	}

	cardAttrs := []s.Attr{
		s.Direction(s.Vertical),
		s.Align(s.Stretch),
		s.Shrink(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.MaxHeight(maxHFn),
		s.Radius(func() float32 { return pal.Get().RCard }),
		s.Background(func() s.Color { return pal.Get().Float }),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color { return pal.Get().LineFloat }),
		s.Dynamic(func() s.Attr { return theme.PopoverShadowAttr(pal.Get().DarkMix) }),
	}

	motionWrap.Children(func() {
		card := ui.Box().Key(spec.Key).Style(cardAttrs...)
		card.Children(func() {
			buildPopoverContent(PopoverSpec{
				Key:             spec.Key,
				Surface:         SurfaceMenu,
				NoFooterDivider: spec.NoFooterDivider,
				Footer:          spec.Footer,
				Body: func(ui.Element) {
					if body != nil {
						body()
					}
				},
			}, card)
		})
	})
}
