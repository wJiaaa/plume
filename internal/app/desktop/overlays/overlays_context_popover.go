// overlays_context_popover.go 渲染上下文用量 7 色分段弹层、图例与可展开只读预览的记忆/项目指令文件清单。
package overlays

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildContextPopover(c *ui.Context, p theme.Palette) {
	if !a.ContextMenuOpen {
		return
	}
	cp := state.AnchorPane(a.App)
	sid := state.AnchorSessionID(a.App)
	var info state.ContextUsageInfo
	var ok bool
	if sid != "" && a.Bus.ContextUsageForSession != nil {
		info, ok = a.Bus.ContextUsageForSession(sid)
	} else if a.Bus.CurrentContextUsage != nil {
		info, ok = a.Bus.CurrentContextUsage()
	}
	if !ok {
		a.ContextMenuOpen = false
		a.ClearAnchorPane()
		return
	}
	m := locales.In(c.Locale())
	pct := int(math.Round(min(max(info.Ratio, 0), 1) * 100))
	barCol := p.Accent
	if info.Ratio >= 0.80 {
		barCol = p.Danger
	}
	remaining := max(0, info.WindowTotal-info.UsedTokens)
	curView := a.ViewForPane(cp)

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "context-popover",
		AnchorHandle: state.AnchorButtonHandle(a.App, func(p *state.ChatPane) ui.Handle { return p.ContextBtnHandle }, a.ContextBtnHandle),
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignCenter,
		Width:        kit.PopoverWidthPanel,
		MaxHeight:    420,
		Surface:      kit.PopoverSurfacePanel,
		Role:         ui.RoleDialog,
		Label:        m.ContextMenuLabel(),
		OnClose: func() {
			a.ContextMenuOpen = false
			a.ClearAnchorPane()
		},
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(theme.Space12).Gap(theme.Space10).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.ContextWindowTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					ui.Spacer(c)
					ui.Text(c, m.ContextUsedPercent(pct)).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(barCol).FontFeatures("tnum")
				})
				a.buildContextProgressBar(c, p, info, barCol)
				ui.Text(c, fmt.Sprintf("%s / %s tokens", kit.FormatTokens(info.UsedTokens), kit.FormatTokens(info.WindowTotal))).
					FontSize(theme.FontCaption).TextColor(p.InkMuted).FontFeatures("tnum")
				if len(info.Segments) > 0 {
					a.buildContextSegmentLegend(c, p, m, info, remaining, curView)
				} else {
					a.buildContextFallbackStats(c, p, m, info, remaining)
				}
				if info.Ratio >= 0.80 {
					ui.Text(c, m.ContextNearLimit()).FontSize(theme.FontMicro).TextColor(p.Danger)
				}
			})
		},
	})
}

func (a *view) buildContextProgressBar(c *ui.Context, p theme.Palette, info state.ContextUsageInfo, barCol ui.Color) {
	if len(info.Segments) > 0 {
		barSegs := make([]display.BarSegment, 0, len(info.Segments))
		for _, seg := range info.Segments {
			barSegs = append(barSegs, display.BarSegment{
				Key:   seg.Key,
				Value: float32(seg.Tokens),
				Color: kit.ContextSegmentColor(seg.Key, p),
			})
		}
		display.SegmentedBar(c, p, display.SegmentedBarSpec{
			Key:      "ctx-pop-segbar",
			Height:   6,
			Total:    float32(max(1, info.WindowTotal)),
			Segments: barSegs,
		})
		return
	}
	ratioPct := float32(min(max(info.Ratio, 0), 1) * 100)
	ui.Box(c).FillWidth().Height(6).Radius(3).Background(p.Ink.Alpha(0.10)).Clip().Children(func() {
		ui.Box(c).WidthPercent(ratioPct).Height(6).Radius(3).Background(barCol)
	})
}

func (a *view) buildContextSegmentLegend(c *ui.Context, p theme.Palette, m locales.Messages, info state.ContextUsageInfo, remaining int, curView *state.SessionView) {
	ui.Column(c).FillWidth().Gap(theme.Space4).Padding(theme.Space6, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		for _, seg := range info.Segments {
			s := seg
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Box(c).Size(7, 7).Radius(3.5).Background(kit.ContextSegmentColor(s.Key, p)).Shrink(0)
				ui.Text(c, popoverSegmentLabel(m, s.Key)).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				ui.Spacer(c)
				ui.Text(c, kit.FormatTokens(s.Tokens)).FontSize(theme.FontCaption).TextColor(p.InkMuted).FontFeatures("tnum")
			})
			if s.Key == "memoryFiles" && len(info.MemoryFiles) > 0 && curView != nil {
				a.buildContextMemoryFiles(c, p, m, info, curView)
			}
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Box(c).Size(7, 7).Radius(3.5).Background(p.Ink.Alpha(0.12)).Shrink(0)
			ui.Text(c, m.ContextSegFree()).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			ui.Spacer(c)
			ui.Text(c, kit.FormatTokens(remaining)).FontSize(theme.FontCaption).TextColor(p.InkMuted).FontFeatures("tnum")
		})
	})
}

func (a *view) buildContextMemoryFiles(c *ui.Context, p theme.Palette, m locales.Messages, info state.ContextUsageInfo, curView *state.SessionView) {
	countLabel := m.ContextMemoryFileCount(len(info.MemoryFiles))
	reduced := a.ReduceMotion(c)
	// 用无间距包装列隔离 Collapse 零高占位，避免收起态在外层 Gap(4) 中多出 4px 空缝。
	ui.Column(c.Key("ctx-mem-wrap")).FillWidth().Children(func() {
		toggle := ui.ButtonBase(c.Key("ctx-mem-toggle")).Padding(2, 0, 2, 13).Cursor(ui.CursorPointer).
			Label(m.ContextSegMemoryFiles() + " " + countLabel).Expanded(curView.ContextMemExpanded)
		arrowCol := anim.ChevronHoverColor(p, toggle, "ctx-mem-chev-col", toggle.Hovered(), p.InkFaint, p.InkMuted)
		toggle.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
				anim.RotatingChevron(c, curView.ContextMemExpanded, 11, arrowCol, 0, reduced)
				ui.Text(c, countLabel).FontSize(theme.FontMicro).TextColor(p.InkFaint)
			})
		})
		toggle.OnClick(func() { curView.ContextMemExpanded = !curView.ContextMemExpanded })
		anim.PlumeCollapse(c, "ctx-mem-body", curView.ContextMemExpanded, reduced, func() {
			ui.Column(c).FillWidth().Padding(theme.Space4, 0, 0, 0).Gap(theme.Space4).Children(func() {
				for idx, mf := range info.MemoryFiles {
					file := mf
					shortPath := kit.ShortenHomePath(file.Path)
					btn := ui.ButtonBase(c.Key(fmt.Sprintf("ctx-mem-file-%d", idx))).FillWidth().Padding(2, 4, 2, 18).
						Radius(p.RXS).Cursor(ui.CursorPointer).Label(shortPath).Tooltip(file.Path)
					if btn.Hovered() {
						btn.Background(p.CardHover)
					}
					p.Hover(btn)
					btn.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
							ui.Text(c, shortPath).Font("monospace").FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
							ui.Text(c, kit.FormatTokens(file.Tokens)).FontSize(theme.FontMicro).TextColor(p.InkFaint).FontFeatures("tnum").Shrink(0)
						})
					})
					btn.OnClick(func() {
						a.ContextMenuOpen = false
						if a.Bus.OpenMemoryFilePreview != nil {
							a.Bus.OpenMemoryFilePreview(file.Path, shortPath)
							return
						}
						a.Bus.OpenFilePreview(c, file.Path)
					})
				}
			})
		})
	})
}

func (a *view) buildContextFallbackStats(c *ui.Context, p theme.Palette, m locales.Messages, info state.ContextUsageInfo, remaining int) {
	ui.Column(c).FillWidth().Gap(theme.Space4).Padding(theme.Space4, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ctxRow := func(k, v string) {
			ui.Row(c).FillWidth().Children(func() {
				ui.Text(c, k).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				ui.Spacer(c)
				ui.Text(c, v).FontSize(theme.FontCaption).TextColor(p.InkMuted).FontFeatures("tnum")
			})
		}
		ctxRow(m.ContextInput(), kit.FormatTokens(info.Input))
		ctxRow(m.ContextOutput(), kit.FormatTokens(info.Output))
		if info.CacheRead > 0 || info.CacheWrite > 0 {
			ctxRow(m.ContextCacheReadWrite(), fmt.Sprintf("%s / %s", kit.FormatTokens(info.CacheRead), kit.FormatTokens(info.CacheWrite)))
		}
		ctxRow(m.ContextRemaining(), kit.FormatTokens(remaining))
	})
}

func popoverSegmentLabel(m locales.Messages, key string) string {
	switch key {
	case "systemPrompt":
		return m.ContextSegSystem()
	case "memoryFiles":
		return m.ContextSegMemoryFiles()
	case "tools":
		return m.ContextSegTools()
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
