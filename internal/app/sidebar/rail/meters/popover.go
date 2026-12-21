// popover.go 通过 MyGo 原生 ui.PreviewCardBase 托管插件状态槽位（rail_meter）的悬停延时（120ms）、跨隙保活（200ms）与安全桥接浮层外壳；
// 浮层主体优先交由插件声明式渲染器（RenderPopover）绘制，无自定义渲染器时回退到中性指标摘要。
package meters

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type meterPreviewCardSpec struct {
	id       string
	key      string
	trigger  ui.Element
	topRight bool
	width    float32
	label    func() string
	openSig  *ui.Signal[bool]
	header   func()
	body     func()
}

func (a *view) trackMeterTriggerHover(id string, in bool) {
	rm := a.meter
	if in {
		rm.HoveredID = id
		if rm.Suppressed != "" && rm.Suppressed != id {
			rm.Suppressed = ""
		}
		return
	}
	if rm.HoveredID == id {
		rm.HoveredID = ""
	}
	if rm.Suppressed == id {
		rm.Suppressed = ""
	}
}

func (a *view) attachRailMeterPreviewCard(
	r ui.Reader[theme.Palette],
	trigger ui.Element,
	item stateplugins.RailMeterItem,
	topRight bool,
) *ui.Signal[bool] {
	return a.attachMeterPreviewCard(r, meterPreviewCardSpec{
		id:       item.ID,
		key:      "rail-meter-popover-" + item.ID,
		trigger:  trigger,
		topRight: topRight,
		width:    280,
		label:    func() string { return item.Title },
		header:   func() { a.buildRailMeterPopoverHeader(r, item) },
		body:     func() { buildRailMeterPopoverBody(r, item) },
	})
}

func (a *view) attachMeterPreviewCard(r ui.Reader[theme.Palette], spec meterPreviewCardSpec) *ui.Signal[bool] {
	rm := a.meter
	openSig := spec.openSig
	if openSig == nil {
		openSig = ui.NewSignal(rm.ShownID == spec.id && !a.blocked())
	}

	// opening 守卫防止本浮层调用 a.closePopovers() 清空 ShownID 时触发下方 DomainOverlays 监听把自身误关。
	opening := false
	// 因为 ui.Watch 挂载期会同步触发首帧，所以用 firstOpen 跳过以免初始化阶段重复写状态或关闭其它弹层。
	firstOpen := true
	ui.Watch(openSig.Get, func(on, _ bool) {
		if firstOpen {
			firstOpen = false
			return
		}
		if on {
			if a.blocked() || rm.Suppressed == spec.id {
				openSig.Set(false)
				return
			}
			opening = true
			a.closePopovers()
			rm.ShownID = spec.id
			a.signals.Notify(kit.DomainOverlays)
			opening = false
			return
		}
		if rm.ShownID == spec.id {
			rm.ShownID = ""
			a.signals.Notify(kit.DomainOverlays)
		}
	})

	// 响应外部关闭互斥弹层（如打开 CmdK/设置/切换到其它配额环或点击卡片内设置按钮）同步收起本浮层。
	firstOverlay := true
	ui.Watch(func() uint64 {
		return a.signals.Watch(kit.DomainOverlays)
	}, func(_, _ uint64) {
		if firstOverlay {
			firstOverlay = false
			return
		}
		if opening || !openSig.Peek() {
			return
		}
		if a.blocked() || rm.ShownID != spec.id {
			openSig.Set(false)
		}
	})

	side, anchor := ui.SideRight, motion.AnchorRight
	if spec.topRight {
		side, anchor = ui.SideBottom, motion.AnchorBottom
	}
	place := ui.Placement{
		Side:       side,
		Align:      s.End,
		Offset:     overlay.PopoverGap,
		EdgeMargin: overlay.PopoverEdgeMargin,
	}

	ui.PreviewCardBase(spec.trigger, func(panel ui.Element) {
		if a.blocked() || rm.Suppressed == spec.id {
			return
		}
		a.renderMeterPreviewCardPanel(r, panel, spec, anchor)
	}, ui.PreviewCardOptions{
		Placement:  place,
		Delay:      railMeterPopoverOpenDelay,
		CloseDelay: railMeterPopoverCloseDelay,
		Open:       openSig,
	})
	return openSig
}

func (a *view) renderMeterPreviewCardPanel(
	r ui.Reader[theme.Palette],
	panel ui.Element,
	spec meterPreviewCardSpec,
	anchor motion.OverlayAnchor,
) {
	c := ui.Current()
	winSize := c.Size()
	reducedFn := theme.ReducedOf(r)

	// PreviewCardBase 默认对面板标记 AccessHidden(true)；配额卡包含可点击的刷新/设置/插件按钮，须恢复无障碍树可见。
	panel.AccessHidden(false)

	enterSpec := motion.OverlayMenu(anchor)
	enterSpec.HasBase = false
	enterSpec.HasExit = false
	enterSpec.Exit = s.Attr{}
	enterSpec.Transition.ExitDuration = -1

	ox, oy := motion.AnchorOriginAligned(anchor, 1)
	exitSpec := motion.OverlayMenu(anchor)
	exitSpec.Base = s.Origin(ox, oy)
	exitSpec.HasBase = true
	exitSpec.HasEnter = false
	exitSpec.Enter = s.Attr{}
	exitSpec.Transition.Animation = ui.Animation{
		Duration: exitSpec.Transition.ExitDuration,
		Ease:     exitSpec.Transition.ExitEase,
	}
	exitSpec.Exit = s.Of(s.Origin(ox, oy), s.Scale(motion.OverlayMenuScaleOut), s.Opacity(0))

	widthFn := func() s.Length {
		availW := max(float32(160), winSize.Get().Width-overlay.PopoverEdgeMargin*2)
		return s.Px(min(spec.width, availW))
	}
	maxHFn := func() s.Length {
		availH := max(float32(120), winSize.Get().Height-overlay.PopoverEdgeMargin*2)
		return s.Px(min(float32(420), availH))
	}

	// 三层零 ClipMask 结构：panel 承接入场，motionWrap 承接退场（保留完整卡片零空壳），card 承载圆角描边阴影与内容。
	panelAttrs := []s.Attr{s.Direction(s.Vertical), s.Align(s.Stretch), s.Overflow(s.Visible)}
	wrapAttrs := []s.Attr{
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Shrink(1), s.MinHeight(0),
		s.Overflow(s.Visible), s.Width(widthFn), s.MaxHeight(maxHFn),
	}
	_, isStaticScope := theme.Scoped()
	if !isStaticScope && theme.IsBound() {
		panelAttrs = append(panelAttrs, s.Dynamic(func() s.Attr {
			if reducedFn() {
				return ui.Animate(nil)
			}
			return theme.MotionAttr(enterSpec)
		}))
		wrapAttrs = append(wrapAttrs, s.Dynamic(func() s.Attr {
			if reducedFn() {
				return ui.Animate(nil)
			}
			return theme.MotionAttr(exitSpec)
		}))
	} else if !ui.Untrack(reducedFn) {
		panelAttrs = append(panelAttrs, theme.MotionAttr(enterSpec))
		wrapAttrs = append(wrapAttrs, theme.MotionAttr(exitSpec))
	}

	panel.Key(spec.key + "-layer").Style(panelAttrs...)
	lineFloat := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineFloat })
	motionWrap := ui.Column().Key(spec.key + "-motion").Style(wrapAttrs...)
	motionWrap.Children(func() {
		card := ui.Box().Key(spec.key).Role(ui.RoleDialog).Style(
			s.Direction(s.Vertical), s.Align(s.Stretch), s.Width(s.Fill),
			s.Shrink(1), s.MinHeight(0), s.MaxHeight(maxHFn),
			s.Overflow(s.Clip), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RCard),
					s.Background(cur.Float),
					s.BorderColor(cur.LineFloat),
					theme.PopoverShadowAttr(cur.DarkMix),
				)
			}),
		)
		if spec.label != nil {
			card.Label(spec.label)
		} else {
			card.Label("")
		}
		card.Children(func() {
			if spec.header != nil {
				ui.Column().Key(spec.key+"-header").Style(
					s.Width(s.Fill), s.NoShrink(true),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineFloat),
				).Children(spec.header)
			}
			ui.Column().Key(spec.key+"-body").Style(
				s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.MinHeight(0),
			).Children(func() {
				if spec.body != nil {
					spec.body()
				}
			})
		})
	})
}

func (a *view) buildRailMeterPopoverHeader(r ui.Reader[theme.Palette], item stateplugins.RailMeterItem) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Row().Key("rail-meter-pop-hdr").Style(
		s.Width(s.Fill), s.Padding(10, 10, 8, 12), s.Align(s.Center), s.Gap(6),
	).Children(func() {
		svg, mono := resolveRailMeterVisualIcon(item.IconName, item.Icon)
		if svg != nil {
			attrs := []s.Attr{s.Width(14), s.Height(14), s.NoShrink(true)}
			if mono {
				attrs = append(attrs, s.TextColor(ink))
			}
			ui.Image(svg).Fit(ui.Contain).Style(attrs...)
		}
		ui.Text(item.Title).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
			s.TextColor(ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
		if sub := strings.TrimSpace(item.Subtitle); sub != "" {
			ui.Box().Style(
				s.Padding(2, 6), s.BorderWidth(1), s.NoShrink(true),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RSM), s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				ui.Text(sub).Style(s.FontSize(theme.FontMicro), s.TextColor(inkMuted), s.SingleLine(true))
			})
		}
		ui.Spacer()
		if item.RenderPopover == nil && item.OnRefresh != nil {
			a.buildRailMeterHeaderIconBtn(r, "rail-meter-refresh-"+item.ID, locales.RailMeterRefresh, icons.RefreshCw, item.OnRefresh)
		}
		if a.host.OpenPluginSettings != nil && item.PluginID != "" {
			a.buildRailMeterHeaderIconBtn(r, "rail-meter-settings-"+item.ID, locales.RailMeterOpenSettings, icons.Settings, func() {
				a.openSettings(item.ID, item.PluginID)
			})
		}
	})
}

func (a *view) buildRailMeterHeaderIconBtn(_ ui.Reader[theme.Palette], key string, label func() string, icon *ui.SVG, onClick func()) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      label,
		Tone:       primitive.ToneSubtle,
		Radius:     primitive.RadiusSM,
		Width:      24,
		Height:     24,
		Justify:    s.Center,
		Align:      s.Center,
		PressScale: theme.PressScaleDown,
		OnClick:    onClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(12), s.Height(12))
		},
	})
}

func buildRailMeterPopoverBody(r ui.Reader[theme.Palette], item stateplugins.RailMeterItem) {
	if item.RenderPopover != nil {
		item.RenderPopover()
		return
	}
	ui.Column().Key("rail-meter-pop-body").Style(
		s.Width(s.Fill), s.Padding(8, 12, 10, 12), s.Gap(10),
	).Children(func() {
		for i, ring := range item.Rings {
			buildRailMeterRingRow(r, fmt.Sprintf("%s-%d", item.ID, i), ring)
		}
		if item.Notice != "" {
			buildRailMeterNotice(r, item.Notice, item.NoticeTone)
		}
		if len(item.Details) > 0 {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })))
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				for _, kv := range item.Details {
					buildRailMeterKVRow(r, kv)
				}
			})
		}
	})
}

func buildRailMeterRingRow(r ui.Reader[theme.Palette], key string, ring stateplugins.RailMeterRing) {
	pct := int(math.Round(math.Min(100, math.Max(0, ring.RemainingPercent))))
	ratio := math.Min(1, math.Max(0, ring.RemainingPercent/100))
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	colFn := theme.ColorOf(r, func(cur theme.Palette) s.Color { return railMeterColor(ring.RemainingPercent, cur) })
	trackFn := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(theme.Lerp(0.10, 0.15, cur.DarkMix)) })

	ui.Column().Key("rail-meter-ring-"+key).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			rawLbl := strings.TrimSpace(ring.Label)
			ui.Text(func() string {
				if rawLbl != "" {
					return rawLbl
				}
				return locales.RailMeterMetricFallback()
			}).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
				s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Text(fmt.Sprintf("%d%%", pct)).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
				s.FontFeatures("tnum"), s.TextColor(colFn), s.SingleLine(true), s.NoShrink(true),
			)
		})
		ui.ProgressBar(ratio).Key("rail-meter-bar-"+key).Style(
			s.Width(s.Fill), s.MinWidth(0), s.Height(5), s.Radius(2.5),
			s.Background(trackFn), s.TextColor(colFn),
		)
		if reset := strings.TrimSpace(ring.ResetText); reset != "" {
			ui.Text(reset).Style(s.FontSize(theme.FontMicro), s.TextColor(inkMuted), s.SingleLine(true))
		}
	})
}

func buildRailMeterNotice(r ui.Reader[theme.Palette], text, tone string) {
	ui.Box().Style(
		s.Width(s.Fill), s.Padding(6, 8), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			accent := cur.InkMuted
			switch tone {
			case "danger":
				accent = cur.Danger
			case "warning":
				accent = cur.Warning
			case "info":
				accent = cur.Accent
			case "success":
				accent = cur.Ok
			}
			return s.Of(s.Radius(cur.RSM), s.Background(accent.Alpha(0.12)), s.BorderColor(accent.Alpha(0.32)))
		}),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(theme.FontMicro), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })))
	})
}

func buildRailMeterKVRow(r ui.Reader[theme.Palette], kv stateplugins.RailMeterKV) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
		if kv.Key != "" {
			ui.Text(kv.Key).Style(s.FontSize(theme.FontMicro), s.TextColor(inkMuted), s.SingleLine(true), s.NoShrink(true))
			ui.Spacer()
		}
		ui.Text(kv.Value).Style(s.FontSize(theme.FontMicro), s.TextColor(ink), s.SingleLine(true))
	})
}

func drawMeterArc(painter *ui.Painter, cx, cy, radius, strokeW float32, trackCol s.Color, remaining float64, p theme.Palette) {
	painter.StrokePath(meterCircleFromTop(cx, cy, radius), strokeW, trackCol)
	if ratio := float32(math.Min(1, math.Max(0, remaining/100))); ratio > 0 {
		painter.StrokePath(meterCircleFromTop(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), ratio)), strokeW, railMeterColor(remaining, p))
	}
}

func railMeterColor(remaining float64, p theme.Palette) s.Color {
	switch {
	case remaining > 50:
		return p.Ok
	case remaining > 25:
		return p.Warning
	case remaining > 10:
		return p.Warning.MixOklab(p.Danger, 0.5)
	default:
		return p.Danger
	}
}

func meterCircleFromTop(cx, cy, r float32) *ui.Path {
	const k = 0.5522847498
	p := &ui.Path{}
	p.MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
	return p.Close()
}

func resolveRailMeterVisualIcon(iconName string, fallback *ui.SVG) (*ui.SVG, bool) {
	if key := strings.ToLower(strings.TrimSpace(iconName)); key != "" {
		if spec, ok := kit.BrandMarks[kit.ModelBrand(key)]; ok && spec.SVG != nil {
			return spec.SVG, spec.Mono
		}
	}
	if fallback != nil {
		return fallback, true
	}
	return icons.Puzzle, true
}
