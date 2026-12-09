// overlays_context_popover.go 渲染上下文窗口用量弹层：含压缩次数徽章、带悬停联动高亮的多色胶囊分段条、双列对齐图例与底部独立焦点缓存复用统计。
package overlays

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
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

type ctxPopoverView struct {
	p               theme.Palette
	m               locales.Messages
	info            state.ContextUsageInfo
	reduced         bool
	onOpenFile      func(path, title string)
	mainSegs        []display.BarSegment
	cacheReused     int
	newInput        int
	stepTotal       int
	cacheSegs       []display.BarSegment
	activeMain      *ui.Signal[string]
	activeCache     *ui.Signal[string]
	memoryFilesOpen *ui.Signal[bool]
}

func (a *view) buildContextPopover(p theme.Palette) {
	if !a.Overlays.ContextMenuOpen {
		return
	}
	resolveUsage := func() (state.ContextUsageInfo, bool) {
		sid := state.AnchorSessionID(a.App)
		if sid != "" && a.host.ContextUsageForSession != nil {
			return a.host.ContextUsageForSession(sid)
		}
		if a.host.CurrentContextUsage != nil {
			return a.host.CurrentContextUsage()
		}
		return state.ContextUsageInfo{}, false
	}
	if _, ok := resolveUsage(); !ok {
		a.Overlays.ContextMenuOpen = false
		a.ClearAnchorPane()
		return
	}
	m := locales.In(ui.Current().Locale())
	reduced := a.ReduceMotion() || p.Reduced
	activeMain := ui.NewSignal("")
	activeCache := ui.NewSignal("")
	memoryFilesOpen := ui.NewSignal(false)

	kit.Popover(p, kit.PopoverSpec{
		Key:       "context-popover",
		Anchor:    state.AnchorButtonHandle(a.App, func(pane *state.ChatPane) ui.Element { return pane.ContextBtnHandle }, a.Overlays.ContextBtnHandle),
		Column:    state.AnchorPaneHandle(a.App),
		Placement: kit.PopoverTop,
		Align:     kit.PopoverAlignCenter,
		Width:     kit.PopoverWidthPanel,
		MaxHeight: 520,
		Surface:   kit.PopoverSurfacePanel,
		Role:      ui.RoleDialog,
		Label:     m.ContextMenuLabel(),
		OnClose: func() {
			a.Overlays.ContextMenuOpen = false
			a.ClearAnchorPane()
			a.Signals.Notify(kit.DomainOverlays)
		},
		Body: func(_ ui.Element) {
			var lastInfo state.ContextUsageInfo
			hasLast := false
			ui.Dynamic(func() {
				_, _, _, _ = a.Signals.Watch(kit.DomainChat), a.Signals.Watch(kit.DomainComposer), a.Signals.Watch(kit.DomainSettings), a.Signals.Watch(kit.DomainOverlays)
				info, ok := resolveUsage()
				if !ok {
					if !hasLast || !kit.PopoverExiting() {
						return
					}
					info = lastInfo
				} else {
					lastInfo, hasLast = info, true
				}
				v := &ctxPopoverView{
					p: p, m: locales.In(ui.Current().Locale()), info: info, reduced: reduced,
					activeMain:      activeMain,
					activeCache:     activeCache,
					memoryFilesOpen: memoryFilesOpen,
					onOpenFile: func(path, title string) {
						if a.host.OpenMemoryFilePreview != nil {
							a.Overlays.ContextMenuOpen = false
							a.ClearAnchorPane()
							a.Signals.Notify(kit.DomainOverlays)
							a.host.OpenMemoryFilePreview(path, title)
						}
					},
				}
				v.prepareSegments()
				v.render()
			})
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

func (v *ctxPopoverView) render() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(16, 8, 14, 8), s.Gap(theme.Space12)).Children(func() {
		v.renderSummaryHeader()
		v.renderLegendList()
		if v.info.Measured && v.stepTotal > 0 {
			v.renderCacheSection()
		}
		if v.info.Ratio >= 0.80 {
			ui.Box().Key("ctx-near-limit").Style(
				s.Width(s.Fill), s.Padding(theme.Space6, 8, 0, 8),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(v.p.LineSoft),
			).Children(func() {
				ui.Text(v.m.ContextNearLimit()).Style(s.FontSize(theme.FontCaption), s.TextColor(v.p.Warning))
			})
		}
	})
}

func (v *ctxPopoverView) renderSummaryHeader() {
	pctText := fmt.Sprintf("%.1f", min(max(v.info.Ratio, 0), 1)*100)
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 8), s.Gap(theme.Space6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Text(v.m.ContextWindowTitle()).Style(s.FontSize(theme.FontCaption), s.TextColor(v.p.InkMuted), s.SingleLine(true))
			ui.Spacer()
			if v.info.CompactionCount > 0 {
				ui.Box().Key("ctx-compact-badge").Style(
					s.Height(20), s.Padding(0, 8), s.Radius(10),
					s.Background(v.p.Ink.Alpha(theme.Lerp(0.06, 0.08, v.p.DarkMix))),
					s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.Text(v.m.ContextCompactedCount(v.info.CompactionCount)).Style(
						s.FontSize(theme.FontMicro), s.TextColor(v.p.InkMuted),
						s.FontFeatures("tnum"), s.SingleLine(true),
					)
				})
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(theme.Space8)).Children(func() {
			ui.Text(v.m.ContextUsedPercentDecimal(pctText)).Style(
				s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
				s.TextColor(v.p.Ink), s.FontFeatures("tnum"), s.SingleLine(true),
			)
			ui.Spacer()
			ui.Text(fmt.Sprintf("%s / %s", kit.FormatTokens(v.info.UsedTokens), kit.FormatTokens(v.info.WindowTotal))).Style(
				s.FontSize(theme.FontCaption), s.TextColor(v.p.InkMuted),
				s.FontFeatures("tnum"), s.SingleLine(true),
			)
		})
		barWrap := ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space4, 0, 0, 0))
		barWrap.OnPointerMove(func(x, _ float32) {
			w := barWrap.Bounds().W
			if key, hit := display.HitTestSegmentedBar(w, ctxMainBarGap, float32(max(1, v.info.WindowTotal)), v.mainSegs, x); hit {
				v.activeMain.Set(key)
			} else {
				v.activeMain.Set("free")
			}
		})
		barWrap.OnHover(func(in bool) {
			if !in {
				v.activeMain.Set("")
			}
		})
		barWrap.Children(func() {
			ui.Dynamic(func() {
				active := v.activeMain.Get()
				trackAlpha := theme.Lerp(0.09, 0.11, v.p.DarkMix)
				if active == "free" {
					trackAlpha = theme.Lerp(0.18, 0.22, v.p.DarkMix)
				}
				display.SegmentedBar(v.p, display.SegmentedBarSpec{
					Key:        "ctx-pop-segbar",
					Height:     ctxMainBarHeight,
					Gap:        ctxMainBarGap,
					TrackColor: v.p.Ink.Alpha(trackAlpha),
					Total:      float32(max(1, v.info.WindowTotal)),
					Segments:   dimBarSegments(v.mainSegs, active),
				})
			})
		})
	})
}

func (v *ctxPopoverView) renderLegendList() {
	remaining := max(0, v.info.WindowTotal-v.info.UsedTokens)
	ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
		if len(v.info.Segments) > 0 {
			for _, seg := range v.info.Segments {
				if seg.Key == "memoryFiles" && len(v.info.MemoryFiles) > 0 {
					v.renderMemoryFilesSegment(seg.Tokens)
					continue
				}
				v.renderMetricRow("ctx-seg-"+seg.Key,
					ctxSwatchSquare, kit.ContextSegmentColor(seg.Key, v.p),
					popoverSegmentLabel(v.m, seg.Key), seg.Tokens, v.info.WindowTotal, v.activeMain, seg.Key)
			}
		} else {
			v.renderMetricRow("ctx-seg-used",
				ctxSwatchSquare, kit.ContextSegmentColor("messages", v.p),
				v.m.ContextUsedLabel(), v.info.UsedTokens, v.info.WindowTotal, v.activeMain, "used")
		}
		v.renderMetricRow("ctx-seg-free",
			ctxSwatchFreeSquare, s.Color{},
			v.m.ContextSegFree(), remaining, v.info.WindowTotal, v.activeMain, "free")
	})
}

func (v *ctxPopoverView) renderCacheSection() {
	reuseCol := kit.ContextSegmentColor("cacheReuse", v.p)
	newCol := kit.ContextSegmentColor("newInput", v.p)
	ui.Column().Key("ctx-cache-section").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Padding(0, 8)).Children(func() {
			barWrap := ui.Box().Style(
				s.Width(s.Fill), s.Padding(theme.Space10, 0, 0, 0),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(v.p.LineSoft),
			)
			barWrap.OnPointerMove(func(x, _ float32) {
				w := barWrap.Bounds().W
				if key, hit := display.HitTestSegmentedBar(w, ctxCacheBarGap, float32(v.stepTotal), v.cacheSegs, x); hit {
					v.activeCache.Set(key)
				} else {
					v.activeCache.Set("")
				}
			})
			barWrap.OnHover(func(in bool) {
				if !in {
					v.activeCache.Set("")
				}
			})
			barWrap.Children(func() {
				ui.Dynamic(func() {
					active := v.activeCache.Get()
					display.SegmentedBar(v.p, display.SegmentedBarSpec{
						Key:      "ctx-pop-cachebar",
						Height:   ctxMainBarHeight,
						Gap:      ctxCacheBarGap,
						Total:    float32(v.stepTotal),
						Segments: dimBarSegments(v.cacheSegs, active),
					})
				})
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
			v.renderMetricRow("ctx-cache-reuse",
				ctxSwatchCircle, reuseCol, v.m.ContextCacheReuse(), v.cacheReused, v.stepTotal, v.activeCache, "cacheReuse")
			v.renderMetricRow("ctx-cache-new",
				ctxSwatchCircle, newCol, v.m.ContextNewInput(), v.newInput, v.stepTotal, v.activeCache, "newInput")
		})
	})
}

func dimBarSegments(segs []display.BarSegment, activeKey string) []display.BarSegment {
	if len(segs) == 0 {
		return nil
	}
	out := make([]display.BarSegment, len(segs))
	for i, seg := range segs {
		seg.Opacity = 1
		if activeKey != "" && activeKey != seg.Key {
			seg.Opacity = ctxDimBarOpacity
		}
		out[i] = seg
	}
	return out
}

func (v *ctxPopoverView) renderMetricRow(key string, kind ctxSwatchKind, col s.Color, label string, tokens, total int, activeSig *ui.Signal[string], selfKey string) {
	v.renderMetricRowEl(key, kind, col, label, tokens, total, activeSig, selfKey, false)
}

func (v *ctxPopoverView) renderMetricRowEl(key string, kind ctxSwatchKind, col s.Color, label string, tokens, total int, activeSig *ui.Signal[string], selfKey string, expandable bool) ui.Element {
	reducedFn := func() bool { return v.reduced }
	opAnim := anim.AnimateToOrJump(func() float32 {
		act := activeSig.Get()
		if act != "" && act != selfKey {
			return ctxDimRowOpacity
		}
		return 1
	}, anim.HoverFadeAnimation(), reducedFn)

	attrs := []s.Attr{
		s.Width(s.Fill), s.Padding(5, 8), s.Radius(v.p.RBtn),
		s.Align(s.Center), s.Gap(theme.Space8),
		ui.LiveOpacity(opAnim),
		s.Background(func() s.Color {
			if activeSig.Get() == selfKey {
				return v.p.Ink.Alpha(theme.Lerp(0.06, 0.085, v.p.DarkMix))
			}
			return s.Transparent
		}),
	}
	if expandable {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
	}
	row := ui.Row().Key(key).Style(attrs...)
	v.p.Hover(row)
	row.OnHover(func(in bool) {
		if in {
			activeSig.Set(selfKey)
		} else if activeSig.Peek() == selfKey {
			activeSig.Set("")
		}
	})

	row.Children(func() {
		buildContextSwatch(v.p, kind, col)
		ui.Text(label).Style(s.FontSize(theme.FontControl), s.TextColor(v.p.Ink), s.SingleLine(true))
		if expandable {
			ui.Dynamic(func() {
				ic := icons.Chevron
				if v.memoryFilesOpen.Get() {
					ic = icons.ChevronDown
				}
				ui.Icon(ic).Style(s.Width(12), s.Height(12), s.TextColor(v.p.InkFaint), s.NoShrink(true))
			})
		}
		ui.Spacer()
		ui.Row().Style(s.Width(ctxTokenColWidth), s.Justify(s.End), s.NoShrink(true)).Children(func() {
			ui.Text(kit.FormatTokens(tokens)).Style(
				s.FontSize(theme.FontSmall), s.TextColor(v.p.InkMuted),
				s.FontFeatures("tnum"), s.SingleLine(true),
			)
		})
		ui.Row().Style(s.Width(ctxPctColWidth), s.Justify(s.End), s.NoShrink(true)).Children(func() {
			ui.Text(formatContextPercent(tokens, total)).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
				s.TextColor(v.p.Ink), s.FontFeatures("tnum"), s.SingleLine(true),
			)
		})
	})
	return row
}
