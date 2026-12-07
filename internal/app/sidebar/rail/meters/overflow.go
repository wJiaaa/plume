// overflow.go 渲染顶栏省略 `···` 按钮及其悬停/点击展开的「更多状态」聚合浮层卡片。
package meters

import (
	"fmt"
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

func (a *view) buildTopRightMeterOverflowButton(c *ui.Context, p theme.Palette, keyPrefix string, hidden []state.RailMeterItem, handle *ui.Handle) ui.Element {
	rm := &a.SessionList.RailMeter
	active := rm.ShownID == OverflowID
	m := locales.In(c.Locale())
	label := fmt.Sprintf(m.RailMeterMoreStatusCount(), len(hidden))

	btn := ui.ButtonBase(c.Key(keyPrefix+"top-meters-more")).Size(topMeterSlotSize, topMeterSlotSize).
		Radius(p.RBtn).Center().Shrink(0).Cursor(ui.CursorPointer).Label(label).Bind(handle)

	hovered := btn.Hovered()
	pressed := btn.Pressed()
	bg, fg := ui.Transparent, p.Icon
	switch {
	case pressed:
		bg, fg = p.Elevated, p.Ink
	case active || hovered:
		bg, fg = p.CardHover, p.Ink
	}
	p.Hover(btn.Background(bg)).TextColor(fg)
	theme.ApplyPressMotion(btn, pressed, a.ReduceMotion(c))

	alertCol, hasAlert := overflowMeterAlertColor(hidden, p)
	btn.Children(func() {
		ui.Icon(c, icons.MoreHorizontal).Size(14, 14).TextColor(fg)
		if hasAlert {
			kit.StatusDot(c, 5, alertCol, false).Absolute().Right(3).Top(3)
		}
	})
	btn.OnClick(func() {
		if rm.ShownID == OverflowID {
			rm.ShownID = ""
			rm.Suppressed = OverflowID
			rm.HoverSince = time.Time{}
			rm.LeaveSince = time.Time{}
			return
		}
		a.CloseTransientPopovers()
		rm.Suppressed = ""
		rm.ShownID = OverflowID
		rm.HoverSince = time.Time{}
		rm.LeaveSince = time.Time{}
	})
	return btn
}

// overflowMeterAlertColor 检查被折叠的用量环是否存在低余量预警（<=25%）或降级告警，用于 `···` 右上角微状态点提示。
func overflowMeterAlertColor(items []state.RailMeterItem, p theme.Palette) (ui.Color, bool) {
	lowest := 101.0
	hasWarningNotice := false
	for _, it := range items {
		if it.NoticeTone == "danger" {
			return p.Danger, true
		}
		if it.NoticeTone == "warning" {
			hasWarningNotice = true
		}
		for _, r := range it.Rings {
			if r.RemainingPercent < lowest {
				lowest = r.RemainingPercent
			}
		}
	}
	if lowest <= 25 {
		return railMeterColor(lowest, p), true
	}
	if hasWarningNotice {
		return p.Warning, true
	}
	return ui.Transparent, false
}

func (a *view) buildRailMeterOverflowPopover(
	c *ui.Context,
	p theme.Palette,
	items []state.RailMeterItem,
	now time.Time,
	placement kit.PopoverPlacement,
	align kit.PopoverAlign,
) {
	rm := &a.SessionList.RailMeter
	start := rm.VisibleCount
	if start < 0 || start >= len(items) {
		rm.ShownID = ""
		return
	}
	hidden := items[start:]
	handle := rm.Handles[OverflowID]
	if !c.Resolve(handle).Valid() {
		rm.ShownID = ""
		return
	}

	dismiss := func() {
		if rm.HoveredID == OverflowID {
			rm.Suppressed = OverflowID
		}
		rm.ShownID = ""
		rm.HoverSince = time.Time{}
		rm.LeaveSince = time.Time{}
		c.Invalidate()
	}

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "rail-meter-popover-overflow",
		AnchorHandle: handle,
		Placement:    placement,
		Align:        align,
		Width:        288,
		MaxHeight:    420,
		Surface:      kit.PopoverSurfacePanel,
		NoScroll:     true,
		Role:         ui.RoleDialog,
		Label:        locales.In(c.Locale()).RailMeterMoreStatus(),
		OnClose:      dismiss,
		OnCard: func(card ui.Element) {
			a.trackRailMeterCardLeave(c, rm, card, now)
		},
		Header: func() {
			a.buildOverflowMeterHeader(c, p, hidden)
		},
		Body: func(_ ui.Element) {
			a.buildOverflowMeterBody(c, p, hidden)
		},
	})
}

func (a *view) buildOverflowMeterHeader(c *ui.Context, p theme.Palette, hidden []state.RailMeterItem) {
	m := locales.In(c.Locale())
	hasAnyRefresh := false
	for _, it := range hidden {
		if it.OnRefresh != nil {
			hasAnyRefresh = true
			break
		}
	}
	ui.Row(c.Key("rail-meter-ovf-hdr")).FillWidth().Padding(10, 10, 8, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, m.RailMeterMoreStatus()).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine()
		ui.Box(c).Padding(1, 6).Radius(p.RSM).Background(p.Sidebar).Border(1, p.LineSoft).Shrink(0).Children(func() {
			ui.Text(c, fmt.Sprintf("%d", len(hidden))).FontSize(theme.FontMicro).TextColor(p.InkMuted).FontFeatures("tnum").SingleLine()
		})
		ui.Spacer(c)
		if hasAnyRefresh {
			a.buildRailMeterHeaderIconBtn(c, p, "rail-meter-ovf-refresh-all", m.RailMeterRefreshAll(), icons.RefreshCw, func() {
				for _, it := range hidden {
					if it.OnRefresh != nil {
						it.OnRefresh()
					}
				}
			})
		}
	})
}

func (a *view) buildOverflowMeterBody(c *ui.Context, p theme.Palette, hidden []state.RailMeterItem) {
	rowRadius := kit.PopoverRowRadius(p)
	ui.Column(c.Key("rail-meter-ovf-body")).FillWidth().Padding(6, 6, 8, 6).Gap(4).Children(func() {
		for _, item := range hidden {
			a.buildOverflowMeterRow(c, p, item, rowRadius)
		}
	})
}

func (a *view) buildOverflowMeterRow(c *ui.Context, p theme.Palette, item state.RailMeterItem, rowRadius float32) {
	key := "rail-meter-ovf-row-" + item.ID
	row := ui.Row(c.Key(key)).FillWidth().Padding(6, 6, 6, 8).Radius(rowRadius).AlignItems(ui.Center).Gap(8).
		Cursor(ui.CursorPointer).Label(item.Title)

	hovered := row.Hovered()
	pressed := row.Pressed()
	bg := ui.Transparent
	if pressed {
		bg = p.Elevated
	} else if hovered {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg))

	trackCol := p.Ink.Alpha(theme.Lerp(0.12, 0.16, p.DarkMix))
	refreshClicked := false
	row.Children(func() {
		// 左侧迷你 24×24 同心环 + 品牌图标。
		glyph := ui.Box(c.Key(key+"-glyph")).Size(24, 24).Center().Shrink(0)
		glyph.Draw(func(painter *ui.Painter, r ui.Rect) {
			drawMeterRingGlyph(painter, r, item, trackCol, p, true)
		})
		glyph.Children(func() {
			svg, mono := resolveRailMeterVisualIcon(item.IconName, item.Icon)
			iconSz := float32(9.5)
			if !item.Disabled && len(item.Rings) >= 2 {
				iconSz = 8
			}
			img := ui.Image(c, svg).Size(iconSz, iconSz).Shrink(0)
			if mono {
				img.TextColor(p.Ink)
			}
			if item.Disabled {
				img.Opacity(0.45)
			}
		})

		// 中间：标题 + 套餐胶囊 + 剩余百分比明细行。
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Text(c, item.Title).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
					TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
				if plan := strings.TrimSpace(item.Subtitle); plan != "" {
					ui.Box(c).Padding(1, 5).Radius(p.RSM).Background(p.Sidebar).Border(1, p.LineSoft).Shrink(0).Children(func() {
						ui.Text(c, plan).FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine()
					})
				}
			})
			buildOverflowMeterSummaryLine(c, p, item)
		})

		// 右侧：独立刷新小图标按钮（不冒泡触发整行打开设置）。
		if item.OnRefresh != nil {
			m := locales.In(c.Locale())
			btn := ui.ButtonBase(c.Key(key+"-refresh")).Size(24, 24).Radius(p.RSM).Center().Shrink(0).
				Cursor(ui.CursorPointer).Label(fmt.Sprintf(m.RailMeterRefreshItem(), item.Title))
			rBg, rFg := ui.Transparent, p.InkMuted
			if btn.Pressed() {
				rBg, rFg = p.Elevated, p.Ink
			} else if btn.Hovered() {
				rBg, rFg = p.Ink.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix)), p.Ink
			}
			p.Hover(btn.Background(rBg))
			btn.Children(func() {
				ui.Icon(c, icons.RefreshCw).Size(11.5, 11.5).TextColor(rFg)
			})
			if btn.Clicked() {
				refreshClicked = true
				item.OnRefresh()
			}
		}
	})

	if row.Clicked() && !refreshClicked {
		a.CloseTransientPopovers()
		a.SessionList.RailMeter.Suppressed = OverflowID
		a.Overlays.CmdKOpen = false
		a.SkinStudio.DialogOpen = false
		if a.host.OpenPluginSettings != nil && item.PluginID != "" {
			a.host.OpenPluginSettings(item.PluginID)
		}
	}
}

func buildOverflowMeterSummaryLine(c *ui.Context, p theme.Palette, item state.RailMeterItem) {
	if len(item.Rings) > 0 {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			for i, r := range item.Rings {
				if i >= 2 {
					break
				}
				pct := int(math.Round(math.Min(100, math.Max(0, r.RemainingPercent))))
				col := railMeterColor(r.RemainingPercent, p)
				lbl := compactMeterRingLabel(r.Label, i)
				ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(1).MinWidth(0).Children(func() {
					ui.Box(c).Size(5, 5).Radius(2.5).Background(col).Shrink(0)
					ui.Text(c, fmt.Sprintf("%s %d%%", lbl, pct)).FontSize(theme.FontMicro).
						TextColor(p.InkMuted).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
				})
			}
		})
		return
	}
	msg := strings.TrimSpace(item.Notice)
	if msg == "" {
		msg = strings.TrimSpace(item.Badge)
	}
	if msg == "" {
		msg = locales.In(c.Locale()).RailMeterClickOpenSettings()
	}
	ui.Text(c, msg).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine()
}

func compactMeterRingLabel(raw string, idx int) string {
	if s := strings.TrimSpace(raw); s != "" {
		return s
	}
	return fmt.Sprintf("#%d", idx+1)
}
