// overlays_context_popover.go 渲染上下文窗口用量弹层：含压缩次数徽章、带悬停联动高亮的多色胶囊分段条、双列对齐图例与底部独立焦点缓存复用统计。
package overlays

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

const (
	ctxSwatchSlotSize float32 = 10
	ctxTokenColWidth  float32 = 56
	ctxPctColWidth    float32 = 58
	ctxMainBarHeight  float32 = 6
	ctxMainBarGap     float32 = 2
	ctxCacheBarGap    float32 = 2
	ctxDimRowOpacity  float32 = 0.36
	ctxDimBarOpacity  float32 = 0.25
)

type ctxSwatchKind uint8

const (
	ctxSwatchSquare ctxSwatchKind = iota
	ctxSwatchFreeSquare
	ctxSwatchCircle
)

type ctxPopoverHoverState struct {
	mainRowHandles  map[string]*ui.Handle
	cacheRowHandles map[string]*ui.Handle
	mainBarHandle   ui.Handle
	cacheBarHandle  ui.Handle
}

func (s *ctxPopoverHoverState) handleFor(cache bool, key string) *ui.Handle {
	m := &s.mainRowHandles
	if cache {
		m = &s.cacheRowHandles
	}
	if *m == nil {
		*m = map[string]*ui.Handle{}
	}
	h, ok := (*m)[key]
	if !ok {
		h = &ui.Handle{}
		(*m)[key] = h
	}
	return h
}

type ctxPopoverView struct {
	p           theme.Palette
	m           locales.Messages
	st          *ctxPopoverHoverState
	info        state.ContextUsageInfo
	reduced     bool
	mainSegs    []display.BarSegment
	cacheReused int
	newInput    int
	stepTotal   int
	cacheSegs   []display.BarSegment
	activeMain  string
	activeCache string
}

func (a *view) buildContextPopover(c *ui.Context, p theme.Palette) {
	if !a.Overlays.ContextMenuOpen {
		return
	}
	sid := state.AnchorSessionID(a.App)
	var info state.ContextUsageInfo
	var ok bool
	if sid != "" && a.host.ContextUsageForSession != nil {
		info, ok = a.host.ContextUsageForSession(sid)
	} else if a.host.CurrentContextUsage != nil {
		info, ok = a.host.CurrentContextUsage()
	}
	if !ok {
		a.Overlays.ContextMenuOpen = false
		a.ClearAnchorPane()
		return
	}
	m := locales.In(c.Locale())
	reduced := a.ReduceMotion(c)

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "context-popover",
		AnchorHandle: state.AnchorButtonHandle(a.App, func(p *state.ChatPane) ui.Handle { return p.ContextBtnHandle }, a.Overlays.ContextBtnHandle),
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignCenter,
		Width:        kit.PopoverWidthPanel,
		MaxHeight:    520,
		Surface:      kit.PopoverSurfacePanel,
		Role:         ui.RoleDialog,
		Label:        m.ContextMenuLabel(),
		OnClose: func() {
			a.Overlays.ContextMenuOpen = false
			a.ClearAnchorPane()
		},
		Body: func(card ui.Element) {
			st := ui.Local(card, "ctx-popover-hover", func() ctxPopoverHoverState { return ctxPopoverHoverState{} })
			v := &ctxPopoverView{p: p, m: m, st: st, info: info, reduced: reduced}
			v.prepareSegments()
			v.resolveHoverTargets(c, card)
			v.render(c, card)
		},
	})
}

func (v *ctxPopoverView) prepareSegments() {
	if len(v.info.Segments) > 0 {
		v.mainSegs = make([]display.BarSegment, 0, len(v.info.Segments))
		for _, seg := range v.info.Segments {
			v.mainSegs = append(v.mainSegs, display.BarSegment{
				Key:   seg.Key,
				Value: float32(seg.Tokens),
				Color: kit.ContextSegmentColor(seg.Key, v.p),
			})
		}
	} else if v.info.UsedTokens > 0 {
		v.mainSegs = []display.BarSegment{{
			Key:   "used",
			Value: float32(v.info.UsedTokens),
			Color: kit.ContextSegmentColor("messages", v.p),
		}}
	}
	if !v.info.Measured {
		return
	}
	v.cacheReused = max(0, v.info.CacheRead)
	v.newInput = max(0, v.info.Input+v.info.CacheWrite)
	v.stepTotal = v.cacheReused + v.newInput
	if v.stepTotal <= 0 {
		return
	}
	if v.cacheReused > 0 {
		v.cacheSegs = append(v.cacheSegs, display.BarSegment{
			Key: "cacheReuse", Value: float32(v.cacheReused), Color: kit.ContextSegmentColor("cacheReuse", v.p),
		})
	}
	if v.newInput > 0 {
		v.cacheSegs = append(v.cacheSegs, display.BarSegment{
			Key: "newInput", Value: float32(v.newInput), Color: kit.ContextSegmentColor("newInput", v.p),
		})
	}
}

// resolveHoverTargets 在本帧构建前用指针坐标命中上一帧提交的几何边界，
// 使上方分段条与图例行、下方缓存条与图例行在同一帧零延迟联动高亮，且上下两区焦点相互独立。
func (v *ctxPopoverView) resolveHoverTargets(c *ui.Context, card ui.Element) {
	px, py, over := card.PointerPosition()
	if !over {
		return
	}
	cr := card.Bounds()
	wx, wy := cr.X+px, cr.Y+py

	mainKeys := make([]string, 0, len(v.info.Segments)+2)
	if len(v.info.Segments) > 0 {
		for _, seg := range v.info.Segments {
			mainKeys = append(mainKeys, seg.Key)
		}
	} else {
		mainKeys = append(mainKeys, "used")
	}
	mainKeys = append(mainKeys, "free")
	for _, k := range mainKeys {
		if h, ok := v.st.mainRowHandles[k]; ok && pointInRect(wx, wy, h.Bounds(c)) {
			v.activeMain = k
			break
		}
	}
	if v.activeMain == "" {
		if br := v.st.mainBarHandle.Bounds(c); pointInRect(wx, wy, br) {
			if key, hit := display.HitTestSegmentedBar(br.W, ctxMainBarGap, float32(max(1, v.info.WindowTotal)), v.mainSegs, wx-br.X); hit {
				v.activeMain = key
			} else {
				v.activeMain = "free"
			}
		}
	}

	if v.info.Measured && v.stepTotal > 0 {
		for _, k := range []string{"cacheReuse", "newInput"} {
			if h, ok := v.st.cacheRowHandles[k]; ok && pointInRect(wx, wy, h.Bounds(c)) {
				v.activeCache = k
				break
			}
		}
		if v.activeCache == "" {
			if br := v.st.cacheBarHandle.Bounds(c); pointInRect(wx, wy, br) {
				if key, hit := display.HitTestSegmentedBar(br.W, ctxCacheBarGap, float32(v.stepTotal), v.cacheSegs, wx-br.X); hit {
					v.activeCache = key
				}
			}
		}
	}
}

func (v *ctxPopoverView) render(c *ui.Context, card ui.Element) {
	ui.Column(c).FillWidth().Padding(16, 8, 14, 8).Gap(theme.Space12).Children(func() {
		v.renderSummaryHeader(c, card)
		v.renderLegendList(c)
		if v.info.Measured && v.stepTotal > 0 {
			v.renderCacheSection(c, card)
		}
	})
}

func (v *ctxPopoverView) renderSummaryHeader(c *ui.Context, card ui.Element) {
	pctText := fmt.Sprintf("%.1f", min(max(v.info.Ratio, 0), 1)*100)
	ui.Column(c).FillWidth().Padding(0, 8).Gap(theme.Space6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, v.m.ContextWindowTitle()).FontSize(theme.FontCaption).TextColor(v.p.InkMuted).SingleLine()
			ui.Spacer(c)
			if v.info.CompactionCount > 0 {
				ui.Box(c.Key("ctx-compact-badge")).Height(20).Padding(0, 8).Radius(10).
					Background(v.p.Ink.Alpha(theme.Lerp(0.06, 0.08, v.p.DarkMix))).Center().Children(func() {
					ui.Text(c, v.m.ContextCompactedCount(v.info.CompactionCount)).
						FontSize(theme.FontMicro).TextColor(v.p.InkMuted).FontFeatures("tnum").SingleLine()
				})
			}
		})
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(theme.Space8).Children(func() {
			ui.Text(c, v.m.ContextUsedPercentDecimal(pctText)).
				FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(v.p.Ink).FontFeatures("tnum").SingleLine()
			ui.Spacer(c)
			ui.Text(c, fmt.Sprintf("%s / %s", kit.FormatTokens(v.info.UsedTokens), kit.FormatTokens(v.info.WindowTotal))).
				FontSize(theme.FontCaption).TextColor(v.p.InkMuted).FontFeatures("tnum").SingleLine()
		})
		ui.Box(c).FillWidth().Padding(theme.Space4, 0, 0, 0).Children(func() {
			trackTarget := theme.Lerp(0.09, 0.11, v.p.DarkMix)
			if v.activeMain == "free" {
				trackTarget = theme.Lerp(0.18, 0.22, v.p.DarkMix)
			}
			trackAlpha := anim.AnimateToOrJump(card, "ctx-main-bar-track", trackTarget, anim.HoverFadeAnimation(), v.reduced)
			display.SegmentedBar(c, v.p, display.SegmentedBarSpec{
				Key:        "ctx-pop-segbar",
				Height:     ctxMainBarHeight,
				Gap:        ctxMainBarGap,
				TrackColor: v.p.Ink.Alpha(trackAlpha),
				Total:      float32(max(1, v.info.WindowTotal)),
				Segments:   v.animateBarOpacities(card, "ctx-main-bar-", v.mainSegs, v.activeMain),
			}).Bind(&v.st.mainBarHandle)
		})
	})
}

func (v *ctxPopoverView) renderLegendList(c *ui.Context) {
	remaining := max(0, v.info.WindowTotal-v.info.UsedTokens)
	ui.Column(c).FillWidth().Gap(1).Children(func() {
		if len(v.info.Segments) > 0 {
			for _, seg := range v.info.Segments {
				v.renderMetricRow(c, "ctx-seg-"+seg.Key, v.st.handleFor(false, seg.Key),
					ctxSwatchSquare, kit.ContextSegmentColor(seg.Key, v.p),
					popoverSegmentLabel(v.m, seg.Key), seg.Tokens, v.info.WindowTotal, v.activeMain, seg.Key)
			}
		} else {
			v.renderMetricRow(c, "ctx-seg-used", v.st.handleFor(false, "used"),
				ctxSwatchSquare, kit.ContextSegmentColor("messages", v.p),
				v.m.ContextUsedLabel(), v.info.UsedTokens, v.info.WindowTotal, v.activeMain, "used")
		}
		v.renderMetricRow(c, "ctx-seg-free", v.st.handleFor(false, "free"),
			ctxSwatchFreeSquare, ui.Color{},
			v.m.ContextSegFree(), remaining, v.info.WindowTotal, v.activeMain, "free")
	})
}

func (v *ctxPopoverView) renderCacheSection(c *ui.Context, card ui.Element) {
	reuseCol := kit.ContextSegmentColor("cacheReuse", v.p)
	newCol := kit.ContextSegmentColor("newInput", v.p)
	ui.Column(c.Key("ctx-cache-section")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Box(c).FillWidth().Padding(0, 8).Children(func() {
			ui.Box(c).FillWidth().Padding(theme.Space10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(v.p.LineSoft).Children(func() {
				display.SegmentedBar(c, v.p, display.SegmentedBarSpec{
					Key:      "ctx-pop-cachebar",
					Height:   ctxMainBarHeight,
					Gap:      ctxCacheBarGap,
					Total:    float32(v.stepTotal),
					Segments: v.animateBarOpacities(card, "ctx-cache-bar-", v.cacheSegs, v.activeCache),
				}).Bind(&v.st.cacheBarHandle)
			})
		})
		ui.Column(c).FillWidth().Gap(1).Children(func() {
			v.renderMetricRow(c, "ctx-cache-reuse", v.st.handleFor(true, "cacheReuse"),
				ctxSwatchCircle, reuseCol, v.m.ContextCacheReuse(), v.cacheReused, v.stepTotal, v.activeCache, "cacheReuse")
			v.renderMetricRow(c, "ctx-cache-new", v.st.handleFor(true, "newInput"),
				ctxSwatchCircle, newCol, v.m.ContextNewInput(), v.newInput, v.stepTotal, v.activeCache, "newInput")
		})
	})
}

func (v *ctxPopoverView) animateBarOpacities(card ui.Element, prefix string, segs []display.BarSegment, activeKey string) []display.BarSegment {
	if len(segs) == 0 {
		return nil
	}
	out := make([]display.BarSegment, len(segs))
	for i, seg := range segs {
		target := float32(1)
		if activeKey != "" && activeKey != seg.Key {
			target = ctxDimBarOpacity
		}
		seg.Opacity = anim.AnimateToOrJump(card, prefix+seg.Key, target, anim.HoverFadeAnimation(), v.reduced)
		out[i] = seg
	}
	return out
}

func (v *ctxPopoverView) renderMetricRow(c *ui.Context, key string, handle *ui.Handle, kind ctxSwatchKind, col ui.Color, label string, tokens, total int, activeKey, selfKey string) {
	row := ui.Row(c.Key(key)).FillWidth().Padding(5, 8).Radius(v.p.RBtn).AlignItems(ui.Center).Gap(theme.Space8).Bind(handle)

	opTarget := float32(1)
	if activeKey != "" && activeKey != selfKey {
		opTarget = ctxDimRowOpacity
	}
	row.Opacity(anim.AnimateToOrJump(row, "op", opTarget, anim.HoverFadeAnimation(), v.reduced))

	bgTarget := float32(0)
	if activeKey == selfKey {
		bgTarget = theme.Lerp(0.06, 0.085, v.p.DarkMix)
	}
	if bgAlpha := anim.AnimateToOrJump(row, "bg", bgTarget, anim.HoverFadeAnimation(), v.reduced); bgAlpha > 0.002 {
		row.Background(v.p.Ink.Alpha(bgAlpha))
	}

	row.Children(func() {
		buildContextSwatch(c, v.p, kind, col)
		ui.Text(c, label).FontSize(theme.FontControl).TextColor(v.p.Ink).SingleLine()
		ui.Spacer(c)
		ui.Row(c).Width(ctxTokenColWidth).Justify(ui.End).Shrink(0).Children(func() {
			ui.Text(c, kit.FormatTokens(tokens)).FontSize(theme.FontSmall).TextColor(v.p.InkMuted).FontFeatures("tnum").SingleLine()
		})
		ui.Row(c).Width(ctxPctColWidth).Justify(ui.End).Shrink(0).Children(func() {
			ui.Text(c, formatContextPercent(tokens, total)).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(v.p.Ink).FontFeatures("tnum").SingleLine()
		})
	})
}

func buildContextSwatch(c *ui.Context, p theme.Palette, kind ctxSwatchKind, col ui.Color) {
	switch kind {
	case ctxSwatchFreeSquare:
		ui.Box(c).Size(ctxSwatchSlotSize, ctxSwatchSlotSize).Radius(3).
			Background(p.Ink.Alpha(0.10)).Border(1, p.Ink.Alpha(0.24)).Shrink(0)
	case ctxSwatchCircle:
		ui.Box(c).Size(ctxSwatchSlotSize, ctxSwatchSlotSize).Center().Shrink(0).Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Background(col)
		})
	default:
		ui.Box(c).Size(ctxSwatchSlotSize, ctxSwatchSlotSize).Radius(3).Background(col).Shrink(0)
	}
}

func pointInRect(x, y float32, r ui.Rect) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

func formatContextPercent(part, total int) string {
	if total <= 0 || part <= 0 {
		return "0.0%"
	}
	pct := min(100.0, (float64(part)/float64(total))*100)
	if pct < 0.05 {
		return "<0.1%"
	}
	return fmt.Sprintf("%.1f%%", pct)
}

func popoverSegmentLabel(m locales.Messages, key string) string {
	switch key {
	case "systemPrompt":
		return m.ContextSegSystem()
	case "memoryFiles":
		return m.ContextSegMemoryFiles()
	case "tools":
		return m.ContextSegTools()
	case "subagents":
		return m.ContextSegSubagents()
	case "plugins":
		return m.ContextSegPlugins()
	case "mcpTools":
		return m.ContextSegMCPTools()
	case "skills":
		return m.ContextSegSkills()
	case "messages":
		return m.ContextSegMessages()
	default:
		return m.ContextSegFree()
	}
}
