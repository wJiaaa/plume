// rail_meters_popover.go 渲染左侧活动栏环形配额指示器的右侧悬停详情浮层（120ms 移入延迟、200ms 跨隙保活与手动刷新动作）。
package rail

import (
	"fmt"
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

func (a *view) buildRailMeters(p theme.Palette) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainPlugins)
		rm := &a.SessionList.RailMeter
		items := a.visibleRailMeters()
		if len(items) == 0 {
			rm.HoveredID, rm.ShownID, rm.HoverSince, rm.LeaveSince = "", "", time.Time{}, time.Time{}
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

func (a *view) hasRailMeterPopoverBlocker() bool {
	if a.host != nil && a.host.HasModalBackdropOpen != nil && a.host.HasModalBackdropOpen() {
		return true
	}
	if a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused() {
		return true
	}
	return a.Settings.SettingsOpen || a.SkinStudio.DialogOpen || a.Overlays.CmdKOpen ||
		a.Overlays.Lightbox != nil || a.Overlays.NotifyMenuOpen || a.SessionList.Menu != nil ||
		a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen ||
		a.Overlays.PermMenuOpen || a.Overlays.ModelMenuOpen ||
		a.Overlays.ThinkingMenuOpen || a.Overlays.ContextMenuOpen || a.Panels.PanelAddMenuOpen
}

func (a *view) enterRailMeterHover(id string) {
	rm := &a.SessionList.RailMeter
	rm.HoveredID = id
	if rm.Suppressed != "" && rm.Suppressed != id {
		rm.Suppressed = ""
	}
	if a.hasRailMeterPopoverBlocker() || id == rm.Suppressed {
		rm.HoverSince = time.Time{}
		return
	}
	if rm.ShownID != "" {
		rm.LeaveSince = time.Time{}
		if rm.ShownID != id {
			rm.ShownID = id
			a.Signals.Notify(kit.DomainOverlays)
		}
		return
	}
	c := ui.Current()
	now := c.Now()
	rm.HoverSince = now
	expectedID, expectedSince := id, now
	c.After(railMeterPopoverOpenDelay, func() {
		cur := &a.SessionList.RailMeter
		if cur.HoveredID != expectedID || !cur.HoverSince.Equal(expectedSince) || cur.Suppressed == expectedID {
			return
		}
		if a.hasRailMeterPopoverBlocker() {
			cur.HoverSince = time.Time{}
			return
		}
		a.CloseTransientPopovers()
		cur.ShownID = expectedID
		cur.LeaveSince = time.Time{}
		a.Signals.Notify(kit.DomainOverlays)
	})
}

func (a *view) leaveRailMeterHover(id string) {
	rm := &a.SessionList.RailMeter
	if rm.HoveredID == id {
		rm.HoveredID = ""
		rm.HoverSince = time.Time{}
	}
	if rm.Suppressed == id {
		rm.Suppressed = ""
	}
	if rm.ShownID != "" {
		a.scheduleRailMeterClose()
	}
}

func (a *view) scheduleRailMeterClose() {
	rm := &a.SessionList.RailMeter
	if rm.ShownID == "" || rm.HoveredID != "" {
		return
	}
	c := ui.Current()
	now := c.Now()
	rm.LeaveSince = now
	expectedSince := now
	c.After(railMeterPopoverCloseDelay, func() {
		cur := &a.SessionList.RailMeter
		if cur.HoveredID != "" || cur.LeaveSince.IsZero() || !cur.LeaveSince.Equal(expectedSince) {
			return
		}
		cur.ShownID = ""
		cur.LeaveSince = time.Time{}
		a.Signals.Notify(kit.DomainOverlays)
	})
}

func (a *view) buildRailMeterPopover(p theme.Palette) {
	type meterPopKey struct {
		shownID string
		ver     uint64
	}
	keyMemo := ui.NewMemo(func() meterPopKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		ver := a.Signals.Watch(kit.DomainPlugins)
		rm := &a.SessionList.RailMeter
		if a.hasRailMeterPopoverBlocker() || rm.ShownID == "" {
			return meterPopKey{}
		}
		return meterPopKey{shownID: rm.ShownID, ver: ver}
	})
	ui.DynamicOn(keyMemo.Get, func(k meterPopKey) {
		if k.shownID == "" {
			return
		}
		rm := &a.SessionList.RailMeter
		var active state.RailMeterItem
		found := false
		for _, it := range a.visibleRailMeters() {
			if it.ID == k.shownID {
				active, found = it, true
				break
			}
		}
		if !found {
			return
		}
		handle := rm.Handles[active.ID]
		if !handle.Valid() {
			return
		}
		dismiss := func() {
			if rm.HoveredID == active.ID {
				rm.Suppressed = active.ID
			}
			rm.ShownID = ""
			rm.HoverSince, rm.LeaveSince = time.Time{}, time.Time{}
			a.Signals.Notify(kit.DomainOverlays)
		}

		kit.Popover(p, kit.PopoverSpec{
			Key:       "rail-meter-popover-" + active.ID,
			Anchor:    handle,
			Placement: kit.PopoverRight,
			Align:     kit.PopoverAlignEnd,
			Width:     272,
			MaxHeight: 420,
			Surface:   kit.PopoverSurfacePanel,
			NoScroll:  true,
			Role:      ui.RoleDialog,
			Label:     active.Title,
			OnClose:   dismiss,
			OnCard: func(card ui.Element) {
				card.OnHover(func(in bool) {
					if in {
						rm.LeaveSince = time.Time{}
						return
					}
					a.scheduleRailMeterClose()
				})
			},
			Header: func() { buildRailMeterPopoverHeader(p, active) },
			Body:   func(_ ui.Element) { buildRailMeterPopoverBody(p, active) },
		})
	})
}

func buildRailMeterPopoverHeader(p theme.Palette, item state.RailMeterItem) {
	ui.Row().Key("rail-meter-pop-hdr").Style(
		s.Width(s.Fill), s.Padding(10, 10, 8, 12), s.Align(s.Center), s.Gap(6),
	).Children(func() {
		svg, mono := resolveRailMeterVisualIcon(item.IconName, item.Icon)
		if svg != nil {
			attrs := []s.Attr{s.Width(14), s.Height(14), s.NoShrink(true)}
			if mono {
				attrs = append(attrs, s.TextColor(p.Ink))
			}
			ui.Image(svg).Fit(ui.Contain).Style(attrs...)
		}
		ui.Text(item.Title).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
			s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
		if plan := strings.TrimSpace(item.Subtitle); plan != "" {
			ui.Box().Style(
				s.Padding(2, 6), s.Radius(p.RSM), s.Background(p.Sidebar),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.NoShrink(true),
			).Children(func() {
				ui.Text(plan).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkMuted), s.SingleLine(true))
			})
		}
		ui.Spacer()
		if item.OnRefresh != nil {
			btn := ui.ButtonBase().Key("rail-meter-refresh-"+item.ID).Style(
				s.Width(24), s.Height(24), s.Radius(p.RSM), s.Justify(s.Center), s.Align(s.Center),
				s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.TextColor(p.InkMuted),
				s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
				s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
				theme.HoverAttr(p.Animating),
			).Label("刷新配额")
			btn.Children(func() {
				ui.Icon(icons.RefreshCw).Style(s.Width(12), s.Height(12))
			})
			btn.OnClick(item.OnRefresh)
		}
	})
}

func buildRailMeterPopoverBody(p theme.Palette, item state.RailMeterItem) {
	ui.Column().Key("rail-meter-pop-body").Style(
		s.Width(s.Fill), s.Padding(8, 12, 10, 12), s.Gap(10),
	).Children(func() {
		if len(item.Rings) == 2 {
			buildRailMeterLegend(p, item.Rings)
		}
		for i, ring := range item.Rings {
			buildRailMeterRingRow(p, fmt.Sprintf("%s-%d", item.ID, i), ring)
		}
		if item.Notice != "" {
			buildRailMeterNotice(p, item.Notice, item.NoticeTone)
		}
		if len(item.Details) > 0 {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				for _, kv := range item.Details {
					buildRailMeterKVRow(p, kv)
				}
			})
		}
		ui.Text("点击左侧图标打开插件设置").Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint))
	})
}

func buildRailMeterLegend(p theme.Palette, rings []state.RailMeterRing) {
	labels := [2]string{"外环", "内环"}
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		for i := 0; i < 2; i++ {
			col := railMeterColor(rings[i].RemainingPercent, p)
			text := labels[i]
			if lbl := strings.TrimSpace(rings[i].Label); lbl != "" {
				text = labels[i] + " · " + lbl
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(col), s.NoShrink(true))
				ui.Text(text).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkMuted), s.SingleLine(true))
			})
		}
	})
}

func buildRailMeterRingRow(p theme.Palette, key string, ring state.RailMeterRing) {
	pct := int(math.Round(math.Min(100, math.Max(0, ring.RemainingPercent))))
	col := railMeterColor(ring.RemainingPercent, p)
	trackCol := p.Ink.Alpha(theme.Lerp(0.10, 0.15, p.DarkMix))
	ratio := float32(math.Min(1, math.Max(0, ring.RemainingPercent/100)))

	ui.Column().Key("rail-meter-ring-"+key).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			lbl := strings.TrimSpace(ring.Label)
			if lbl == "" {
				lbl = "配额"
			}
			ui.Text(lbl).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
				s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Text(fmt.Sprintf("剩余 %d%%", pct)).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
				s.TextColor(col), s.SingleLine(true), s.NoShrink(true),
			)
		})
		ui.Box().Key("rail-meter-bar-"+key).Style(
			s.Width(s.Fill), s.Height(5), s.Radius(2.5), s.Background(trackCol), s.Overflow(s.Clip),
		).Draw(func(painter *ui.Painter, r ui.Rect) {
			if ratio <= 0 || r.W <= 0 {
				return
			}
			fillW := max(float32(3), r.W*ratio)
			painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: min(r.W, fillW), H: r.H}, col, 2.5)
		})
		if reset := strings.TrimSpace(ring.ResetText); reset != "" {
			ui.Text(reset).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkMuted), s.SingleLine(true))
		}
	})
}

func buildRailMeterNotice(p theme.Palette, text, tone string) {
	accent := p.InkMuted
	switch tone {
	case "danger":
		accent = p.Danger
	case "warning":
		accent = p.Warning
	case "info":
		accent = p.Accent
	case "success":
		accent = p.Ok
	}
	ui.Box().Style(
		s.Width(s.Fill), s.Padding(6, 8), s.Radius(p.RSM),
		s.Background(accent.Alpha(0.12)), s.BorderWidth(1), s.BorderColor(accent.Alpha(0.32)),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(theme.FontMicro), s.TextColor(p.Ink))
	})
}

func buildRailMeterKVRow(p theme.Palette, kv state.RailMeterKV) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
		if kv.Key != "" {
			ui.Text(kv.Key).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
			ui.Spacer()
		}
		ui.Text(kv.Value).Style(s.FontSize(theme.FontMicro), s.TextColor(p.Ink), s.SingleLine(true))
	})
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
