// Package meters 渲染顶栏右上角的插件原生环形配额指示器（rail_meter 轻槽位）、溢出聚合与悬停详情浮层。
package meters

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// Host 定义环形配额指示器与悬停浮层所需的最小跨大域回调。
type Host struct {
	WatchModalBackdropOpen func() bool
	// WatchRev 响应式订阅配额环轻槽位与插件目录的修订号（隔离 state 包导入墙）。
	WatchRev func() uint64
	// WatchMeterRev 与 BumpMeterRev 响应式订阅并推进配额环自身浮层显隐修订号（隔离 state 包导入墙）。
	WatchMeterRev      func() uint64
	BumpMeterRev       func()
	IsBlocked          func() bool
	ClosePopovers      func()
	OpenPluginSettings func(pluginID string)
	RailMeters         func() []stateplugins.RailMeterItem
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	meter         *kit.RailMeterPopoverState
	host          *Host
	localMeterRev *ui.Signal[uint64]
	items         func() []stateplugins.RailMeterItem
	watchBlocked  func() bool
	blocked       func() bool
	closePopovers func()
}

func newView(meter *kit.RailMeterPopoverState, host *Host) *view {
	host = host.orEmpty()
	if meter == nil {
		meter = &kit.RailMeterPopoverState{}
	}
	var localRev *ui.Signal[uint64]
	if host.WatchMeterRev == nil {
		localRev = ui.NewSignal[uint64](0)
	}
	watchBlocked := func() bool {
		if host.WatchModalBackdropOpen != nil && host.WatchModalBackdropOpen() {
			return true
		}
		return host.IsBlocked != nil && host.IsBlocked()
	}
	return &view{
		meter:         meter,
		host:          host,
		localMeterRev: localRev,
		closePopovers: func() {
			if host.ClosePopovers != nil {
				host.ClosePopovers()
			}
		},
		items: func() []stateplugins.RailMeterItem {
			if host.RailMeters == nil {
				return nil
			}
			return host.RailMeters()
		},
		watchBlocked: watchBlocked,
		blocked: func() bool {
			return ui.Untrack(watchBlocked)
		},
	}
}

func (a *view) watchMeterRev() uint64 {
	if a.host.WatchMeterRev != nil {
		return a.host.WatchMeterRev()
	}
	if a.localMeterRev != nil {
		return a.localMeterRev.Get()
	}
	return 0
}

func (a *view) bumpMeterRev() {
	if a.host.BumpMeterRev != nil {
		a.host.BumpMeterRev()
		return
	}
	if a.localMeterRev != nil {
		a.localMeterRev.Set(a.localMeterRev.Peek() + 1)
	}
}

func (a *view) openSettings(meterID, pluginID string) {
	a.closePopovers()
	a.meter.ShownID = ""
	a.meter.Suppressed = meterID
	a.bumpMeterRev()
	if a.host.OpenPluginSettings != nil && pluginID != "" {
		a.host.OpenPluginSettings(pluginID)
	}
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

// TopRightReservedWidth 返回顶栏右上角用量环组（含可选分隔线）需要额外预留的横向宽度。
func TopRightReservedWidth(meter *kit.RailMeterPopoverState, h *Host, winW float32, withSeparator bool) float32 {
	return newView(meter, h).topRightMetersReservedWidth(winW, withSeparator)
}

// BuildTopRight 在 macOS 浮动顶栏右上角（右侧面板切换钮左侧）渲染紧凑用量环组与溢出 `···` 按钮。
func BuildTopRight(meter *kit.RailMeterPopoverState, h *Host, topBarH, right, winW float32, withSeparator bool) {
	newView(meter, h).buildTopRightMeters(topBarH, right, winW, withSeparator)
}

// BuildTopRightInline 在 Windows/Linux 顶带右侧内联渲染紧凑用量环组。
func BuildTopRightInline(meter *kit.RailMeterPopoverState, h *Host, winW float32, withSeparator bool) {
	newView(meter, h).buildTopRightMetersInline(winW, withSeparator)
}

func (a *view) resetRailMeterState() {
	rm := a.meter
	rm.HoveredID = ""
	rm.ShownID = ""
	rm.VisibleCount = 0
}

func (a *view) visibleRailMeters() []stateplugins.RailMeterItem {
	items := a.items()
	if len(items) > railMeterMaxVisible {
		return items[:railMeterMaxVisible]
	}
	return items
}

func meterItemsSnapshotSig(items []stateplugins.RailMeterItem, visibleCount int, hasOverflow, withSep bool) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d:%v:%v|", visibleCount, hasOverflow, withSep)
	for _, it := range items {
		fmt.Fprintf(&b, "%s/%s/%s/%v/%s/%s/%s|", it.ID, it.Title, it.IconName, it.Disabled, it.NoticeTone, it.Notice, it.Badge)
		for _, r := range it.Rings {
			fmt.Fprintf(&b, "%.1f,", r.RemainingPercent)
		}
		b.WriteByte(';')
	}
	return b.String()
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
func (a *view) buildTopRightMeters(topBarH, right, winW float32, withSeparator bool) {
	r := theme.Reader()
	snapMemo := ui.NewMemo(func() string {
		if a.host.WatchRev != nil {
			_ = a.host.WatchRev()
		}
		items := a.visibleRailMeters()
		vis, ovf := computeTopRightMeterLayout(len(items), winW)
		return meterItemsSnapshotSig(items, vis, ovf, withSeparator)
	})
	ui.DynamicOn(snapMemo.Get, func(sig string) {
		items := a.visibleRailMeters()
		if sig == "" || len(items) == 0 {
			a.resetRailMeterState()
			return
		}
		ui.Row().Key("top-right-meters-wrap").Style(
			s.Position(s.Absolute), s.Top((topBarH-topMeterSlotSize)/2), s.Right(right),
			s.Height(topMeterSlotSize), s.ZIndex(30), s.Align(s.Center),
		).Children(func() {
			a.buildTopRightMetersContent(r, "top-", items, winW, withSeparator)
		})
	})
}

// buildTopRightMetersInline 在 Windows/Linux 顶带右侧内联渲染紧凑用量环组。
func (a *view) buildTopRightMetersInline(winW float32, withSeparator bool) {
	r := theme.Reader()
	snapMemo := ui.NewMemo(func() string {
		if a.host.WatchRev != nil {
			_ = a.host.WatchRev()
		}
		items := a.visibleRailMeters()
		vis, ovf := computeTopRightMeterLayout(len(items), winW)
		return meterItemsSnapshotSig(items, vis, ovf, withSeparator)
	})
	ui.DynamicOn(snapMemo.Get, func(sig string) {
		items := a.visibleRailMeters()
		if sig == "" || len(items) == 0 {
			a.resetRailMeterState()
			return
		}
		a.buildTopRightMetersContent(r, "hdr-", items, winW, withSeparator)
	})
}

func (a *view) buildTopRightMetersContent(r ui.Reader[theme.Palette], keyPrefix string, items []stateplugins.RailMeterItem, winW float32, withSeparator bool) {
	rm := a.meter
	visibleCount, hasOverflow := computeTopRightMeterLayout(len(items), winW)
	rm.TopRight = true
	rm.VisibleCount = visibleCount
	if rm.ShownID != "" {
		foundShown := hasOverflow && rm.ShownID == OverflowID
		for _, it := range items[:visibleCount] {
			if it.ID == rm.ShownID {
				foundShown = true
				break
			}
		}
		if !foundShown {
			rm.ShownID = ""
		}
	}

	ui.Row().Key(keyPrefix+"top-right-meters").Style(
		s.NoShrink(true), s.Align(s.Center), s.Gap(topMeterSlotGap),
	).Children(func() {
		for _, item := range items[:visibleCount] {
			a.buildRailMeterButton(r, item, true)
		}
		if hasOverflow {
			a.buildTopRightMeterOverflowButton(r, keyPrefix, items[visibleCount:])
		}
		if withSeparator {
			ui.Box().Key(keyPrefix+"top-meters-sep").Style(
				s.Width(1), s.Height(14), s.Margin(0, 4, 0, 6), s.NoShrink(true),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
			)
		}
	})
}

func (a *view) buildRailMeterButton(r ui.Reader[theme.Palette], item stateplugins.RailMeterItem, compact bool) {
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

	// 指标详情浮层锚点禁用按压缩放，避免弹层随按钮回弹偏移。
	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          "rail-meter-" + item.ID,
		Label:        func() string { return item.Title },
		Tone:         primitive.ToneGhost,
		CustomRadius: radius,
		Width:        size,
		Height:       size,
		Justify:      s.Center,
		Align:        s.Center,
		Active: func() bool {
			_ = a.watchMeterRev()
			return a.meter.ShownID == item.ID
		},
		OnHover: func(in bool) {
			a.trackMeterTriggerHover(item.ID, in)
		},
		OnClick: func() {
			a.openSettings(item.ID, item.PluginID)
		},
		Children: func(_ primitive.InteractiveState) {
			svg, mono := resolveRailMeterVisualIcon(item.IconName, item.Icon)
			attrs := []s.Attr{s.Width(iconSize), s.Height(iconSize), s.NoShrink(true)}
			if mono {
				attrs = append(attrs, s.TextColor(s.Palette.Text))
			}
			if item.Disabled {
				attrs = append(attrs, s.Opacity(0.45))
			}
			ui.Image(svg).Fit(ui.Contain).Style(attrs...)
		},
	})
	openSig := a.attachRailMeterPreviewCard(r, btn, item, compact)
	btn.OnPress(func(down bool) {
		if down {
			openSig.Set(false)
		}
	})

	btn.Draw(func(painter *ui.Painter, rect ui.Rect) {
		cur := r.Peek()
		trackCol := cur.Ink.Alpha(theme.Lerp(0.12, 0.16, cur.DarkMix))
		drawMeterRingGlyph(painter, rect, item, trackCol, cur, compact)
	})
	theme.RepaintOn(btn, r)
}

func drawMeterRingGlyph(painter *ui.Painter, r ui.Rect, item stateplugins.RailMeterItem, trackCol s.Color, p theme.Palette, compact bool) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	if compact {
		if item.Disabled || len(item.Rings) == 0 {
			painter.StrokePath(primitive.CirclePathFromTop(cx, cy, 8.6), 1.75, trackCol)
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
		painter.StrokePath(primitive.CirclePathFromTop(cx, cy, 12.875), 2.25, trackCol)
		return
	}
	if len(item.Rings) == 1 {
		drawMeterArc(painter, cx, cy, 12.75, 2.5, trackCol, item.Rings[0].RemainingPercent, p)
		return
	}
	drawMeterArc(painter, cx, cy, 15.875, 2.25, trackCol, item.Rings[0].RemainingPercent, p)
	drawMeterArc(painter, cx, cy, 11.375, 2.25, trackCol, item.Rings[1].RemainingPercent, p)
}
