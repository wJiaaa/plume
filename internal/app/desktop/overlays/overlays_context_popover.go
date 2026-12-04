// overlays_context_popover.go 渲染上下文用量 7 色分段弹层、图例与可展开只读预览的记忆/项目指令文件清单。
package overlays

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildContextPopover(c *ui.Context, p theme.Palette) {
	if !a.ContextMenuOpen {
		return
	}
	info, ok := a.Bus.CurrentContextUsage()
	if !ok {
		a.ContextMenuOpen = false
		return
	}
	m := locales.In(c.Locale())

	pct := int(math.Round(min(max(info.Ratio, 0), 1) * 100))
	barCol := p.Accent
	if info.Ratio >= 0.80 {
		barCol = p.Danger
	}
	remaining := max(0, info.WindowTotal-info.UsedTokens)
	ratioPct := float32(min(max(info.Ratio, 0), 1) * 100)
	curView := a.CurrentView()

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "context-popover",
		AnchorHandle: a.ContextBtnHandle,
		ColumnHandle: a.ChatPaneHandle,
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignCenter,
		Width:        kit.PopoverWidthPanel,
		Surface:      kit.PopoverSurfacePanel,
		Role:         ui.RoleDialog,
		Label:        m.ContextMenuLabel(),
		OnClose:      func() { a.ContextMenuOpen = false },
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(14).Gap(10).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.ContextWindowTitle()).FontSize(13).FontWeight(500).TextColor(p.Ink)
					ui.Spacer(c)
					ui.Text(c, m.ContextUsedPercent(pct)).FontSize(12.5).FontWeight(500).TextColor(barCol).FontFeatures("tnum")
				})
				if len(info.Segments) > 0 {
					barSegs := make([]display.BarSegment, 0, len(info.Segments))
					for _, seg := range info.Segments {
						barSegs = append(barSegs, display.BarSegment{
							Key:   seg.Key,
							Value: float32(seg.Tokens),
							Color: popoverSegmentColor(seg.Key, p),
						})
					}
					display.SegmentedBar(c, p, display.SegmentedBarSpec{
						Key:      "ctx-pop-segbar",
						Height:   6,
						Total:    float32(max(1, info.WindowTotal)),
						Segments: barSegs,
					})
				} else {
					ui.Box(c).FillWidth().Height(6).Radius(3).Background(p.Ink.Alpha(0.10)).Clip().Children(func() {
						ui.Box(c).WidthPercent(ratioPct).Height(6).Radius(3).Background(barCol)
					})
				}
				ui.Text(c, fmt.Sprintf("%s / %s tokens", kit.FormatTokens(info.UsedTokens), kit.FormatTokens(info.WindowTotal))).
					FontSize(12).TextColor(p.InkMuted).FontFeatures("tnum")

				if len(info.Segments) > 0 {
					ui.Column(c).FillWidth().Gap(4).Padding(6, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
						for _, seg := range info.Segments {
							s := seg
							col := popoverSegmentColor(s.Key, p)
							label := popoverSegmentLabel(m, s.Key)
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Box(c).Size(7, 7).Radius(3.5).Background(col).Shrink(0)
								ui.Text(c, label).FontSize(12).TextColor(p.InkFaint)
								ui.Spacer(c)
								ui.Text(c, kit.FormatTokens(s.Tokens)).FontSize(12).TextColor(p.InkMuted).FontFeatures("tnum")
							})
							if s.Key == "memoryFiles" && len(info.MemoryFiles) > 0 && curView != nil {
								countLabel := m.ContextMemoryFileCount(len(info.MemoryFiles))
								toggle := ui.ButtonBase(c.Key("ctx-mem-toggle")).Padding(2, 0, 2, 13).Cursor(ui.CursorPointer).
									Label(m.ContextSegMemoryFiles() + " " + countLabel)
								toggle.Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
										ic := icons.Chevron
										if curView.ContextMemExpanded {
											ic = icons.ChevronDown
										}
										ui.Icon(c, ic).Size(11, 11).TextColor(p.InkFaint)
										ui.Text(c, countLabel).FontSize(11).TextColor(p.InkFaint)
									})
								})
								toggle.OnClick(func() { curView.ContextMemExpanded = !curView.ContextMemExpanded })
								if curView.ContextMemExpanded {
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
											ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
												ui.Text(c, shortPath).Font("monospace").FontSize(11).TextColor(p.InkMuted).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
												ui.Text(c, kit.FormatTokens(file.Tokens)).FontSize(11).TextColor(p.InkFaint).FontFeatures("tnum").Shrink(0)
											})
										})
										btn.OnClick(func() {
											a.ContextMenuOpen = false
											a.Bus.OpenFilePreview(c, file.Path)
										})
									}
								}
							}
						}
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Box(c).Size(7, 7).Radius(3.5).Background(p.Ink.Alpha(0.12)).Shrink(0)
							ui.Text(c, m.ContextSegFree()).FontSize(12).TextColor(p.InkFaint)
							ui.Spacer(c)
							ui.Text(c, kit.FormatTokens(remaining)).FontSize(12).TextColor(p.InkMuted).FontFeatures("tnum")
						})
					})
				} else {
					ui.Column(c).FillWidth().Gap(4).Padding(4, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
						ctxRow := func(k, v string) {
							ui.Row(c).FillWidth().Children(func() {
								ui.Text(c, k).FontSize(12).TextColor(p.InkFaint)
								ui.Spacer(c)
								ui.Text(c, v).FontSize(12).TextColor(p.InkMuted).FontFeatures("tnum")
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
				if info.Ratio >= 0.80 {
					ui.Text(c, m.ContextNearLimit()).FontSize(11.5).TextColor(p.Danger)
				}
			})
		},
	})
}

func popoverSegmentColor(key string, p theme.Palette) ui.Color {
	switch key {
	case "systemPrompt":
		return p.Accent
	case "memoryFiles":
		return p.Violet
	case "tools":
		return p.Chart2
	case "mcpTools":
		return p.Chart5
	case "skills":
		return p.Chart3
	case "messages":
		return p.InkMuted
	default:
		return p.Line
	}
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
