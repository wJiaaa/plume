// rail_meters_popover.go 渲染左侧活动栏环形配额指示器的右侧悬停详情浮层（120ms 移入延迟、200ms 跨隙保活与手动刷新动作）。
package rail

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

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

func (a *view) buildRailMeterPopover(c *ui.Context, p theme.Palette) {
	rm := &a.SessionList.RailMeter
	if a.hasRailMeterPopoverBlocker() {
		rm.ShownID = ""
		rm.HoverSince = time.Time{}
		rm.LeaveSince = time.Time{}
		return
	}

	items := a.visibleRailMeters()
	findItem := func(id string) (state.RailMeterItem, bool) {
		for _, it := range items {
			if it.ID == id {
				return it, true
			}
		}
		return state.RailMeterItem{}, false
	}

	now := c.Now()
	if rm.ShownID != "" {
		if rm.HoveredID != "" && rm.HoveredID != rm.Suppressed && rm.HoveredID != rm.ShownID {
			rm.ShownID = rm.HoveredID
			rm.LeaveSince = time.Time{}
		}
		if rm.HoveredID == "" && !rm.LeaveSince.IsZero() && now.Sub(rm.LeaveSince) >= railMeterPopoverCloseDelay {
			rm.ShownID = ""
			rm.LeaveSince = time.Time{}
			return
		}
	} else {
		if rm.HoveredID == "" || rm.HoveredID == rm.Suppressed {
			rm.HoverSince = time.Time{}
			return
		}
		if rm.HoverSince.IsZero() {
			rm.HoverSince = now
			c.After(railMeterPopoverOpenDelay)
			return
		}
		if elapsed := now.Sub(rm.HoverSince); elapsed < railMeterPopoverOpenDelay {
			c.After(railMeterPopoverOpenDelay - elapsed)
			return
		}
		targetID := rm.HoveredID
		a.CloseTransientPopovers()
		rm.ShownID = targetID
		rm.LeaveSince = time.Time{}
	}

	active, ok := findItem(rm.ShownID)
	if !ok {
		rm.ShownID = ""
		return
	}
	handle := rm.Handles[active.ID]
	if !c.Resolve(handle).Valid() {
		rm.ShownID = ""
		return
	}

	dismiss := func() {
		if rm.HoveredID == active.ID {
			rm.Suppressed = active.ID
		}
		rm.ShownID = ""
		rm.HoverSince = time.Time{}
		rm.LeaveSince = time.Time{}
		c.Invalidate()
	}

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "rail-meter-popover-" + active.ID,
		AnchorHandle: handle,
		Placement:    kit.PopoverRight,
		Align:        kit.PopoverAlignEnd,
		Width:        272,
		MaxHeight:    420,
		Surface:      kit.PopoverSurfacePanel,
		NoScroll:     true,
		Role:         ui.RoleDialog,
		Label:        active.Title,
		OnClose:      dismiss,
		OnCard: func(card ui.Element) {
			if rm.HoveredID != "" || card.Hovered() {
				rm.LeaveSince = time.Time{}
				return
			}
			if rm.LeaveSince.IsZero() {
				rm.LeaveSince = now
				c.After(railMeterPopoverCloseDelay)
				return
			}
			if elapsed := now.Sub(rm.LeaveSince); elapsed < railMeterPopoverCloseDelay {
				c.After(railMeterPopoverCloseDelay - elapsed)
			} else {
				rm.ShownID = ""
				rm.LeaveSince = time.Time{}
				c.Invalidate()
			}
		},
		Header: func() {
			buildRailMeterPopoverHeader(c, p, active)
		},
		Body: func(_ ui.Element) {
			buildRailMeterPopoverBody(c, p, active)
		},
	})
}

func buildRailMeterPopoverHeader(c *ui.Context, p theme.Palette, item state.RailMeterItem) {
	ui.Row(c.Key("rail-meter-pop-hdr")).FillWidth().Padding(10, 10, 8, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		svg, mono := resolveRailMeterVisualIcon(item.IconName, item.Icon)
		if svg != nil {
			img := ui.Image(c, svg).Size(14, 14).Shrink(0)
			if mono {
				img.TextColor(p.Ink)
			}
		}
		ui.Text(c, item.Title).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).
			TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
		if plan := strings.TrimSpace(item.Subtitle); plan != "" {
			ui.Box(c).Padding(2, 6).Radius(p.RSM).Background(p.Sidebar).Border(1, p.LineSoft).Shrink(0).Children(func() {
				ui.Text(c, plan).FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine()
			})
		}
		ui.Spacer(c)
		if item.OnRefresh != nil {
			btn := ui.ButtonBase(c.Key("rail-meter-refresh-"+item.ID)).Size(24, 24).Radius(p.RSM).
				Center().Cursor(ui.CursorPointer).Label("刷新配额")
			bg, fg := ui.Transparent, p.InkMuted
			if btn.Pressed() {
				bg, fg = p.Elevated, p.Ink
			} else if btn.Hovered() {
				bg, fg = p.CardHover, p.Ink
			}
			p.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Icon(c, icons.RefreshCw).Size(12, 12).TextColor(fg)
			})
			btn.OnClick(item.OnRefresh)
		}
	})
}

func buildRailMeterPopoverBody(c *ui.Context, p theme.Palette, item state.RailMeterItem) {
	ui.Column(c.Key("rail-meter-pop-body")).FillWidth().Padding(8, 12, 10, 12).Gap(10).Children(func() {
		if len(item.Rings) == 2 {
			buildRailMeterLegend(c, p, item.Rings)
		}
		for i, ring := range item.Rings {
			buildRailMeterRingRow(c, p, fmt.Sprintf("%s-%d", item.ID, i), ring)
		}
		if item.Notice != "" {
			buildRailMeterNotice(c, p, item.Notice, item.NoticeTone)
		}
		if len(item.Details) > 0 {
			ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for _, kv := range item.Details {
					buildRailMeterKVRow(c, p, kv)
				}
			})
		}
		ui.Text(c, "点击左侧图标打开插件设置").FontSize(theme.FontMicro).TextColor(p.InkFaint)
	})
}

func buildRailMeterLegend(c *ui.Context, p theme.Palette, rings []state.RailMeterRing) {
	labels := [2]string{"外环", "内环"}
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		for i := 0; i < 2; i++ {
			col := railMeterColor(rings[i].RemainingPercent, p)
			text := labels[i]
			if lbl := strings.TrimSpace(rings[i].Label); lbl != "" {
				text = labels[i] + " · " + lbl
			}
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(col).Shrink(0)
				ui.Text(c, text).FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine()
			})
		}
	})
}

func buildRailMeterRingRow(c *ui.Context, p theme.Palette, key string, ring state.RailMeterRing) {
	pct := int(math.Round(math.Min(100, math.Max(0, ring.RemainingPercent))))
	col := railMeterColor(ring.RemainingPercent, p)
	trackCol := p.Ink.Alpha(theme.Lerp(0.10, 0.15, p.DarkMix))
	ratio := float32(math.Min(1, math.Max(0, ring.RemainingPercent/100)))

	ui.Column(c.Key("rail-meter-ring-" + key)).FillWidth().Gap(4).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			lbl := strings.TrimSpace(ring.Label)
			if lbl == "" {
				lbl = "配额"
			}
			ui.Text(c, lbl).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
				TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, fmt.Sprintf("剩余 %d%%", pct)).FontSize(theme.FontCaption).
				FontWeight(theme.WeightSemibold).TextColor(col).SingleLine().Shrink(0)
		})
		ui.Box(c.Key("rail-meter-bar-" + key)).FillWidth().Height(5).Radius(2.5).
			Background(trackCol).Clip().Draw(func(painter *ui.Painter, r ui.Rect) {
			if ratio <= 0 || r.W <= 0 {
				return
			}
			fillW := max(float32(3), r.W*ratio)
			painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: min(r.W, fillW), H: r.H}, col, 2.5)
		})
		if reset := strings.TrimSpace(ring.ResetText); reset != "" {
			ui.Text(c, reset).FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine()
		}
	})
}

func buildRailMeterNotice(c *ui.Context, p theme.Palette, text, tone string) {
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
	ui.Box(c).FillWidth().Padding(6, 8).Radius(p.RSM).
		Background(accent.Alpha(0.12)).Border(1, accent.Alpha(0.32)).Children(func() {
		ui.Text(c, text).FontSize(theme.FontMicro).TextColor(p.Ink)
	})
}

func buildRailMeterKVRow(c *ui.Context, p theme.Palette, kv state.RailMeterKV) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		if kv.Key != "" {
			ui.Text(c, kv.Key).FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine().Shrink(0)
			ui.Spacer(c)
		}
		ui.Text(c, kv.Value).FontSize(theme.FontMicro).TextColor(p.Ink).SingleLine()
	})
}
