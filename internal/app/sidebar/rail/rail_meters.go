// rail_meters.go 渲染左侧活动栏底部的插件原生环形配额指示器（rail_meter 轻槽位）按钮、同心弧线与四档余量配色。
package rail

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	railMeterMaxVisible        = 4
	railMeterPopoverOpenDelay  = 120 * time.Millisecond
	railMeterPopoverCloseDelay = 200 * time.Millisecond
)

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

func (a *view) buildRailMeters(c *ui.Context, p theme.Palette) {
	rm := &a.SessionList.RailMeter
	items := a.visibleRailMeters()
	if len(items) == 0 {
		rm.HoveredID = ""
		rm.ShownID = ""
		rm.HoverSince = time.Time{}
		rm.LeaveSince = time.Time{}
		return
	}
	if rm.Handles == nil {
		rm.Handles = make(map[string]ui.Handle, len(items))
	}

	hoveredID := ""
	ui.Column(c.Key("rail-meters")).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
		for _, item := range items {
			it := item
			h := rm.Handles[it.ID]
			btn := a.buildRailMeterButton(c, p, it, &h)
			rm.Handles[it.ID] = h
			if btn.Hovered() && !btn.Pressed() {
				hoveredID = it.ID
			}
		}
		ui.Box(c.Key("rail-meters-sep")).Width(22).Height(1).Margin(2, 0, 2, 0).Background(p.LineSoft)
	})
	rm.HoveredID = hoveredID
	if rm.Suppressed != "" && rm.HoveredID != rm.Suppressed {
		rm.Suppressed = ""
	}
}

// buildSidebarMeters 在无活动栏极简侧栏的底栏上方横排渲染活跃插件环形配额指示器（无项时零占用）。
func (a *view) buildSidebarMeters(c *ui.Context, p theme.Palette, keyPrefix string) {
	rm := &a.SessionList.RailMeter
	items := a.visibleRailMeters()
	if len(items) == 0 {
		rm.HoveredID = ""
		rm.ShownID = ""
		rm.HoverSince = time.Time{}
		rm.LeaveSince = time.Time{}
		return
	}
	if rm.Handles == nil {
		rm.Handles = make(map[string]ui.Handle, len(items))
	}
	hoveredID := ""
	ui.Row(c.Key(keyPrefix+"sidebar-meters")).FillWidth().AlignItems(ui.Center).Gap(4).Padding(0, 2, 4, 2).Children(func() {
		for _, item := range items {
			it := item
			h := rm.Handles[it.ID]
			btn := a.buildRailMeterButton(c, p, it, &h)
			rm.Handles[it.ID] = h
			if btn.Hovered() && !btn.Pressed() {
				hoveredID = it.ID
			}
		}
	})
	rm.HoveredID = hoveredID
	if rm.Suppressed != "" && rm.HoveredID != rm.Suppressed {
		rm.Suppressed = ""
	}
}

// buildRail 渲染轻量兼容竖条容器（底部挂接配额环与搜索入口，供独立槽位验证测试使用）。
func (a *view) buildRail(c *ui.Context, p theme.Palette, topSpacerH float32) {
	m := locales.In(c.Locale())
	ui.Column(c.Key("app-rail")).Width(48).FillHeight().Shrink(0).Background(p.WindowBg).Children(func() {
		if topSpacerH > 0 {
			ui.Box(c).Height(topSpacerH).Shrink(0)
		}
		ui.Box(c).Grow(1)
		ui.Column(c.Key("rail-bottom")).Shrink(0).FillWidth().AlignItems(ui.Center).Padding(6, 0, 8, 0).Gap(6).Children(func() {
			a.buildRailMeters(c, p)
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:      "rail-search",
				Icon:     icons.Search,
				Label:    m.RailSearch(),
				Size:     32,
				IconSize: 17,
				Radius:   p.RBtn,
				Tone:     kit.IconToneMuted,
				Active:   a.Overlays.CmdKOpen,
				OnClick: func() {
					if a.host.ToggleCmdK != nil {
						a.host.ToggleCmdK(c)
					}
				},
			})
		})
	})
}

func (a *view) buildRailMeterButton(c *ui.Context, p theme.Palette, item state.RailMeterItem, handle *ui.Handle) ui.Element {
	dual := !item.Disabled && len(item.Rings) >= 2
	iconSize := float32(14)
	if dual {
		iconSize = 12
	}

	btn := ui.ButtonBase(c.Key("rail-meter-"+item.ID)).Size(36, 36).Radius(18).Center().
		Cursor(ui.CursorPointer).Label(item.Title).Bind(handle)

	active := a.SessionList.RailMeter.ShownID == item.ID
	bg := ui.Transparent
	if btn.Pressed() {
		bg = p.Elevated
	} else if active || btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg))

	trackCol := p.Ink.Alpha(theme.Lerp(0.12, 0.16, p.DarkMix))
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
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
	})

	btn.Children(func() {
		svg, mono := resolveRailMeterVisualIcon(item.IconName, item.Icon)
		img := ui.Image(c, svg).Size(iconSize, iconSize).Shrink(0)
		if mono {
			img.TextColor(p.Ink)
		}
		if item.Disabled {
			img.Opacity(0.45)
		}
	})

	btn.OnClick(func() {
		a.CloseTransientPopovers()
		a.SessionList.RailMeter.Suppressed = item.ID
		a.Overlays.CmdKOpen = false
		a.SkinStudio.DialogOpen = false
		if a.host.OpenPluginSettings != nil && item.PluginID != "" {
			a.host.OpenPluginSettings(item.PluginID)
		}
	})
	return btn
}

func drawMeterArc(painter *ui.Painter, cx, cy, radius, strokeW float32, trackCol ui.Color, remaining float64, p theme.Palette) {
	painter.StrokePath(meterCircleFromTop(cx, cy, radius), strokeW, trackCol)
	ratio := float32(math.Min(1, math.Max(0, remaining/100)))
	if ratio <= 0 {
		return
	}
	arcCol := railMeterColor(remaining, p)
	painter.StrokePath(meterCircleFromTop(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), ratio)), strokeW, arcCol)
}

func railMeterColor(remaining float64, p theme.Palette) ui.Color {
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
