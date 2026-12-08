// Package meters 渲染顶栏右上角与兼容竖条活动栏的插件原生环形配额指示器（rail_meter 轻槽位）、溢出聚合与悬停详情浮层。
package meters

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Host 定义环形配额指示器与悬停浮层所需的最小跨大域回调。
type Host struct {
	HasModalBackdropOpen func() bool
	OpenPluginSettings   func(pluginID string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

const (
	railMeterMaxVisible        = 4
	railMeterPopoverOpenDelay  = 120 * time.Millisecond
	railMeterPopoverCloseDelay = 200 * time.Millisecond
	// OverflowID 是顶栏省略 `···` 按钮在 RailMeterPopoverState 中的固定标识。
	OverflowID         = "__rail_meter_overflow__"
	topMeterSlotSize   = float32(26)
	topMeterSlotGap    = float32(2)
	topMeterSepReserve = float32(13) // 左侧间距 6 + 1px 淡竖线 + 右侧间距 6
)

// BuildRailMeters 在兼容竖条活动栏底部垂直渲染插件环形配额指示器。
func BuildRailMeters(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildRailMeters(p)
}

// TopRightReservedWidth 返回顶栏右上角用量环组（含可选分隔线）需要额外预留的横向宽度。
func TopRightReservedWidth(a *state.App, winW float32, withSeparator bool) float32 {
	return (&view{App: a}).topRightMetersReservedWidth(winW, withSeparator)
}

// BuildTopRight 在 macOS 浮动顶栏右上角（右侧面板切换钮左侧）渲染紧凑用量环组与溢出 `···` 按钮。
func BuildTopRight(a *state.App, h *Host, p theme.Palette, topBarH, right, winW float32, withSeparator bool) {
	(&view{App: a, host: h.orEmpty()}).buildTopRightMeters(p, topBarH, right, winW, withSeparator)
}

// BuildTopRightInline 在 Windows/Linux 顶带右侧内联渲染紧凑用量环组。
func BuildTopRightInline(a *state.App, h *Host, p theme.Palette, winW float32, withSeparator bool) {
	(&view{App: a, host: h.orEmpty()}).buildTopRightMetersInline(p, winW, withSeparator)
}

// BuildPopover 渲染环形配额指示器的悬停详情浮层（顶栏模式向下右对齐，兼容竖条模式向右弹出）。
func BuildPopover(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildRailMeterPopover(p)
}

func (a *view) resetRailMeterState() {
	rm := &a.SessionList.RailMeter
	rm.HoveredID = ""
	rm.ShownID = ""
	rm.HoverSince = time.Time{}
	rm.LeaveSince = time.Time{}
	rm.VisibleCount = 0
}

func (a *view) visibleRailMeters() []state.RailMeterItem {
	if a.RT == nil || a.RT.Plugins == nil {
		return nil
	}
	items := a.RT.Plugins.RailMeters()
	if len(items) > railMeterMaxVisible {
		return items[:railMeterMaxVisible]
	}
	return items
}

func (a *view) buildRailMeters(p theme.Palette) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainPlugins)
		rm := &a.SessionList.RailMeter
		items := a.visibleRailMeters()
		if len(items) == 0 {
			a.resetRailMeterState()
			return
		}
		rm.TopRight = false
		rm.VisibleCount = len(items)
		if rm.Handles == nil {
			rm.Handles = make(map[string]ui.Element, len(items))
		}
		ui.Column().Key("rail-meters").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			for _, item := range items {
				it := item
				rm.Handles[it.ID] = a.buildRailMeterButton(p, it, false)
			}
			ui.Box().Key("rail-meters-sep").Style(s.Width(22), s.Height(1), s.Margin(2, 0), s.Background(p.LineSoft))
		})
	})
}

// computeTopRightMeterLayout 按会话窗（或顶栏）可用宽度计算直接露出的用量环数量与是否折叠出 `···` 溢出按钮。
func computeTopRightMeterLayout(total int, stageW float32) (visibleCount int, hasOverflow bool) {
	if total <= 0 {
		return 0, false
	}
	maxSlots := 2
	switch {
	case stageW > 0 && stageW < 420:
		maxSlots = 1
	case stageW >= 760:
		maxSlots = 3
	}
	if maxSlots > railMeterMaxVisible {
		maxSlots = railMeterMaxVisible
	}
	if total <= maxSlots {
		return total, false
	}
	if maxSlots == 1 {
		return 0, true
	}
	return maxSlots - 1, true
}

// topRightMetersReservedWidth 返回顶栏右上角用量环组（含右侧分隔线）在主顶栏右侧需额外预留的横向宽度；无可见项时为 0。
func (a *view) topRightMetersReservedWidth(winW float32, withSeparator bool) float32 {
	items := a.visibleRailMeters()
	if len(items) == 0 {
		return 0
	}
	visibleCount, hasOverflow := computeTopRightMeterLayout(len(items), winW)
	slots := visibleCount
	if hasOverflow {
		slots++
	}
	if slots <= 0 {
		return 0
	}
	w := float32(slots)*topMeterSlotSize + float32(slots-1)*topMeterSlotGap
	if withSeparator {
		w += topMeterSepReserve
	} else {
		w += 6
	}
	return w
}

// buildTopRightMeters 在 macOS 浮动顶栏右上角（右侧面板切换钮左侧）绝对定位渲染紧凑用量环组与可选 1px 淡竖分隔线。
func (a *view) buildTopRightMeters(p theme.Palette, topBarH, right, winW float32, withSeparator bool) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainPlugins)
		items := a.visibleRailMeters()
		if len(items) == 0 {
			a.resetRailMeterState()
			return
		}
		ui.Row().Key("top-right-meters-wrap").Style(
			s.Position(s.Absolute), s.Top((topBarH-topMeterSlotSize)/2), s.Right(right),
			s.Height(topMeterSlotSize), s.ZIndex(30), s.Align(s.Center),
		).Children(func() {
			a.buildTopRightMetersContent(p, "top-", items, winW, withSeparator)
		})
	})
}

// buildTopRightMetersInline 在 Windows/Linux 顶带右侧内联渲染紧凑用量环组。
func (a *view) buildTopRightMetersInline(p theme.Palette, winW float32, withSeparator bool) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainPlugins)
		items := a.visibleRailMeters()
		if len(items) == 0 {
			a.resetRailMeterState()
			return
		}
		a.buildTopRightMetersContent(p, "hdr-", items, winW, withSeparator)
	})
}

func (a *view) buildTopRightMetersContent(p theme.Palette, keyPrefix string, items []state.RailMeterItem, winW float32, withSeparator bool) {
	rm := &a.SessionList.RailMeter
	visibleCount, hasOverflow := computeTopRightMeterLayout(len(items), winW)
	rm.TopRight = true
	rm.VisibleCount = visibleCount
	if rm.Handles == nil {
		rm.Handles = make(map[string]ui.Element, len(items)+1)
	}

	ui.Row().Key(keyPrefix+"top-right-meters").Style(
		s.NoShrink(true), s.Align(s.Center), s.Gap(topMeterSlotGap),
	).Children(func() {
		for _, item := range items[:visibleCount] {
			it := item
			rm.Handles[it.ID] = a.buildRailMeterButton(p, it, true)
		}
		if hasOverflow {
			hidden := items[visibleCount:]
			rm.Handles[OverflowID] = a.buildTopRightMeterOverflowButton(p, keyPrefix, hidden)
		}
		if withSeparator {
			ui.Box().Key(keyPrefix+"top-meters-sep").Style(
				s.Width(1), s.Height(14), s.Margin(0, 4, 0, 6), s.NoShrink(true), s.Background(p.LineSoft),
			)
		}
	})
}

func (a *view) buildRailMeterButton(p theme.Palette, item state.RailMeterItem, compact bool) ui.Element {
	dual := !item.Disabled && len(item.Rings) >= 2
	size, radius := float32(36), float32(18)
	iconSize := float32(14)
	if dual {
		iconSize = 12
	}
	if compact {
		size, radius = topMeterSlotSize, topMeterSlotSize/2
		iconSize = 10
		if dual {
			iconSize = 8.5
		}
	}

	btn := ui.ButtonBase().Key("rail-meter-"+item.ID).Style(
		s.Width(size), s.Height(size), s.Radius(radius), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			_ = a.Signals.Watch(kit.DomainOverlays)
			if a.SessionList.RailMeter.ShownID == item.ID {
				return p.CardHover
			}
			return s.Transparent
		}),
		s.Hover(s.Background(p.CardHover)),
		s.Pressed(s.Background(p.Elevated)),
		theme.HoverAttr(p.Animating),
	).Label(item.Title)
	theme.ApplyPressMotion(btn, a.ReduceMotion() || p.Reduced)

	btn.OnHover(func(in bool) {
		if in {
			a.enterRailMeterHover(item.ID)
			return
		}
		a.leaveRailMeterHover(item.ID)
	})
	btn.OnPress(func(down bool) {
		if down {
			a.leaveRailMeterHover(item.ID)
		}
	})

	trackCol := p.Ink.Alpha(theme.Lerp(0.12, 0.16, p.DarkMix))
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		drawMeterRingGlyph(painter, r, item, trackCol, p, compact)
	})

	btn.Children(func() {
		svg, mono := resolveRailMeterVisualIcon(item.IconName, item.Icon)
		attrs := []s.Attr{s.Width(iconSize), s.Height(iconSize), s.NoShrink(true)}
		if mono {
			attrs = append(attrs, s.TextColor(p.Ink))
		}
		if item.Disabled {
			attrs = append(attrs, s.Opacity(0.45))
		}
		ui.Image(svg).Fit(ui.Contain).Style(attrs...)
	})

	btn.OnClick(func() {
		a.CloseTransientPopovers()
		a.SessionList.RailMeter.Suppressed = item.ID
		a.Overlays.CmdKOpen = false
		a.SkinStudio.DialogOpen = false
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
		if a.host.OpenPluginSettings != nil && item.PluginID != "" {
			a.host.OpenPluginSettings(item.PluginID)
		}
	})
	return btn
}

func drawMeterRingGlyph(painter *ui.Painter, r ui.Rect, item state.RailMeterItem, trackCol s.Color, p theme.Palette, compact bool) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	if compact {
		if item.Disabled || len(item.Rings) == 0 {
			painter.StrokePath(meterCircleFromTop(cx, cy, 8.6), 1.75, trackCol)
			return
		}
		if len(item.Rings) == 1 {
			drawMeterArc(painter, cx, cy, 8.8, 1.85, trackCol, item.Rings[0].RemainingPercent, p)
			return
		}
		drawMeterArc(painter, cx, cy, 10.0, 1.75, trackCol, item.Rings[0].RemainingPercent, p)
		drawMeterArc(painter, cx, cy, 7.1, 1.65, trackCol, item.Rings[1].RemainingPercent, p)
		return
	}
	if item.Disabled || len(item.Rings) == 0 {
		painter.StrokePath(meterCircleFromTop(cx, cy, 12.875), 2.25, trackCol)
		return
	}
	if len(item.Rings) == 1 {
		const radius, strokeW float32 = 12.75, 2.5
		drawMeterArc(painter, cx, cy, radius, strokeW, trackCol, item.Rings[0].RemainingPercent, p)
		return
	}
	const outerR, innerR, strokeW float32 = 15.875, 11.375, 2.25
	drawMeterArc(painter, cx, cy, outerR, strokeW, trackCol, item.Rings[0].RemainingPercent, p)
	drawMeterArc(painter, cx, cy, innerR, strokeW, trackCol, item.Rings[1].RemainingPercent, p)
}

func drawMeterArc(painter *ui.Painter, cx, cy, radius, strokeW float32, trackCol s.Color, remaining float64, p theme.Palette) {
	painter.StrokePath(meterCircleFromTop(cx, cy, radius), strokeW, trackCol)
	ratio := float32(math.Min(1, math.Max(0, remaining/100)))
	if ratio <= 0 {
		return
	}
	arcCol := railMeterColor(remaining, p)
	painter.StrokePath(meterCircleFromTop(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), ratio)), strokeW, arcCol)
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

// meterCircleFromTop 构造从 12 点钟方向顺时针起笔的闭合圆路径。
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
