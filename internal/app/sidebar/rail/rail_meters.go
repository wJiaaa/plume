// rail_meters.go 渲染左侧活动栏底部的插件原生环形配额指示器（rail_meter 轻槽位）按钮、同心弧线与四档余量配色。
package rail

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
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

func (a *view) buildRailMeters(p theme.Palette) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainPlugins)
		rm := &a.SessionList.RailMeter
		items := a.visibleRailMeters()
		if len(items) == 0 {
			rm.HoveredID, rm.ShownID = "", ""
			rm.HoverSince, rm.LeaveSince = time.Time{}, time.Time{}
			return
		}
		if rm.Handles == nil {
			rm.Handles = make(map[string]ui.Element, len(items))
		}
		ui.Column().Key("rail-meters").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			for _, item := range items {
				it := item
				rm.Handles[it.ID] = a.buildRailMeterButton(p, it)
			}
			ui.Box().Key("rail-meters-sep").Style(s.Width(22), s.Height(1), s.Margin(2, 0), s.Background(p.LineSoft))
		})
	})
}

// buildSidebarMeters 在无活动栏极简侧栏的底栏上方横排渲染活跃插件环形配额指示器（无项时零占用）。
func (a *view) buildSidebarMeters(p theme.Palette, keyPrefix string) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainPlugins)
		rm := &a.SessionList.RailMeter
		items := a.visibleRailMeters()
		if len(items) == 0 {
			rm.HoveredID, rm.ShownID = "", ""
			rm.HoverSince, rm.LeaveSince = time.Time{}, time.Time{}
			return
		}
		if rm.Handles == nil {
			rm.Handles = make(map[string]ui.Element, len(items))
		}
		ui.Row().Key(keyPrefix+"sidebar-meters").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Padding(0, 2, 4, 2)).Children(func() {
			for _, item := range items {
				it := item
				rm.Handles[it.ID] = a.buildRailMeterButton(p, it)
			}
		})
	})
}

// buildRail 渲染轻量兼容竖条容器（底部挂接配额环与搜索入口，供独立槽位验证测试使用）。
func (a *view) buildRail(p theme.Palette, topSpacerH float32) {
	m := locales.In(ui.Current().Locale())
	ui.Column().Key("app-rail").Style(
		s.Width(48), s.Height(s.Fill), s.NoShrink(true), s.Background(p.WindowBg),
	).Children(func() {
		if topSpacerH > 0 {
			ui.Box().Style(s.Height(topSpacerH), s.NoShrink(true))
		}
		ui.Box().Style(s.Grow(1))
		ui.Column().Key("rail-bottom").Style(
			s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center), s.Padding(6, 0, 8, 0), s.Gap(6),
		).Children(func() {
			a.buildRailMeters(p)
			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainOverlays)
				kit.IconButton(p, kit.IconButtonSpec{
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
							a.host.ToggleCmdK()
						}
					},
				})
			})
		})
	})
}

func (a *view) buildRailMeterButton(p theme.Palette, item state.RailMeterItem) ui.Element {
	dual := !item.Disabled && len(item.Rings) >= 2
	iconSize := float32(14)
	if dual {
		iconSize = 12
	}

	btn := ui.ButtonBase().Key("rail-meter-"+item.ID).Style(
		s.Width(36), s.Height(36), s.Radius(18), s.Justify(s.Center), s.Align(s.Center),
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

// makeStickyBgApplier 构造侧栏吸顶分组头的背景遮挡绑定器：
// 在未滚动态与毛玻璃外圈零色差；一旦滚动吸顶（含子树重建/窗口缩放后仍处于吸顶位），
// 于首帧布局完成后精确采样真实 Bounds 淡入高不透明磨砂底板，防止下方会话与浅灰选中胶囊穿帮压字。
func makeStickyBgApplier(
	p theme.Palette,
	scroll *ui.ScrollState,
	stickyBg s.Color,
	vibrantOuter ui.Reader[bool],
	scrollTopYSig *ui.Signal[float32],
	scrollElRef *ui.Element,
	reduced bool,
) func(ui.Element) {
	return func(el ui.Element) {
		if vibrantOuter == nil {
			el.Style(s.Background(stickyBg))
			return
		}
		c := ui.Current()
		pinnedSig := ui.NewSignal(false)
		checkPinned := func() {
			if !el.Valid() || !vibrantOuter.Peek() {
				if pinnedSig.Peek() {
					pinnedSig.Set(false)
				}
				return
			}
			topY := scrollTopYSig.Peek()
			if topY <= 0 && scrollElRef != nil && scrollElRef.Valid() {
				topY = scrollElRef.Bounds().Y
			}
			r := el.Bounds()
			want := scroll != nil && ui.Untrack(scroll.Y) > 1 && r.H > 0 && topY > 0 && r.Y <= topY+14
			if pinnedSig.Peek() != want {
				pinnedSig.Set(want)
			}
		}
		c.Post(checkPinned)
		ui.Watch(func() [3]float32 {
			sy, v := float32(0), float32(0)
			if scroll != nil {
				sy = scroll.Y()
			}
			if vibrantOuter.Get() {
				v = 1
			}
			return [3]float32{sy, scrollTopYSig.Get(), v}
		}, func(_, _ [3]float32) {
			checkPinned()
			c.Post(checkPinned)
		})
		alpha := anim.AnimateToOrJump(func() float32 {
			if pinnedSig.Get() {
				return 1
			}
			return 0
		}, anim.HoverFadeAnimation(), func() bool { return reduced })
		el.Style(s.Dynamic(func() s.Attr {
			if !vibrantOuter.Get() {
				return s.Background(stickyBg)
			}
			av := alpha.Get()
			if av <= 0.005 {
				return s.Attr{}
			}
			return s.Of(s.Radius(p.RBtn), s.Background(p.WindowBg.Alpha(theme.Lerp(0.94, 0.96, p.DarkMix)*av)))
		}))
	}
}
