// rail_meters.go 渲染左侧活动栏底部的插件原生环形配额指示器（rail_meter 轻槽位）按钮、同心弧线与四档余量配色。
package rail

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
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

type stickySlotKind uint8

const (
	stickySlotNone stickySlotKind = iota
	stickySlotProject
	stickySlotRecent
)

type stickySlotState struct {
	kind   stickySlotKind
	projID string
	height float32
}

type stickyEntry struct {
	kind   stickySlotKind
	projID string
	headEl ui.Element
	wrapEl ui.Element
	height float32
}

type scrollFadeMaskKey struct {
	heightQ   int
	topClearQ int
	topFadeQ  int
	hasBot    bool
}

// sidebarStickyCtrl 管理侧栏「层分离透明吸顶槽 + GPU 缓存 Element.Mask 上下边缘真 Alpha 虚化」：
// 底层 ScrollView 用离散稳态单梯度遮罩挖空吸顶区与柔化上下边缘，顶层独立槽位全透明悬浮于毛玻璃之上。
type sidebarStickyCtrl struct {
	scroll     *ui.ScrollState
	scrollEl   ui.Element
	scrollSize ui.Reader[ui.Size]
	activeSig  *ui.Signal[stickySlotState]
	pushYSig   *ui.Signal[float32]
	maskKey    scrollFadeMaskKey
	entries    []stickyEntry
}

func newSidebarStickyCtrl(scroll *ui.ScrollState) *sidebarStickyCtrl {
	return &sidebarStickyCtrl{
		scroll:    scroll,
		activeSig: ui.NewSignal(stickySlotState{}),
		pushYSig:  ui.NewSignal[float32](0),
	}
}

func (st *sidebarStickyCtrl) attachScroll(sc ui.Element) {
	st.scrollEl = sc
	st.scrollSize = sc.Size()
	c := ui.Current()
	ui.Watch(func() [3]float32 {
		sy, maxY := float32(0), float32(0)
		if st.scroll != nil {
			sy, maxY = st.scroll.Y(), st.scroll.MaxY()
		}
		return [3]float32{sy, maxY, st.scrollSize.Get().Height}
	}, func(_, _ [3]float32) {
		st.sync()
		c.Post(st.sync)
	})
	c.Post(st.sync)
}

func (st *sidebarStickyCtrl) resetEntries() { st.entries = st.entries[:0] }

func (st *sidebarStickyCtrl) register(kind stickySlotKind, projID string, headEl, wrapEl ui.Element, height float32) {
	st.entries = append(st.entries, stickyEntry{kind: kind, projID: projID, headEl: headEl, wrapEl: wrapEl, height: height})
}

func (st *sidebarStickyCtrl) isCaptured(kind stickySlotKind, projID string) bool {
	cur := st.activeSig.Get()
	return cur.kind == kind && cur.projID == projID
}

func (st *sidebarStickyCtrl) sync() {
	if !st.scrollEl.Valid() || st.scroll == nil {
		return
	}
	scb := st.scrollEl.Bounds()
	if scb.H <= 1 {
		return
	}
	topY := scb.Y
	sy, maxY := ui.Untrack(st.scroll.Y), ui.Untrack(st.scroll.MaxY)

	var next stickySlotState
	var pushY float32
	if sy > 0.5 {
		for _, e := range st.entries {
			if !e.headEl.Valid() || !e.wrapEl.Valid() {
				continue
			}
			hr, wr := e.headEl.Bounds(), e.wrapEl.Bounds()
			if hr.H <= 0 || wr.H <= 0 {
				continue
			}
			wrapBottom := wr.Y + wr.H
			// 仅当分组展开且标题下方存在实际滚动内容时吸顶；折叠态或空分组随列表自然淡出。
			if wrapBottom-(hr.Y+hr.H) <= 2 {
				continue
			}
			if hr.Y <= topY+0.5 && wrapBottom > topY+0.5 {
				next = stickySlotState{kind: e.kind, projID: e.projID, height: e.height}
				if rem := wrapBottom - (topY + e.height); rem < 0 {
					pushY = rem
				}
			}
		}
	}
	if st.activeSig.Peek() != next {
		st.activeSig.Set(next)
	}
	if st.pushYSig.Peek() != pushY {
		st.pushYSig.Set(pushY)
	}

	var topClear, topFade float32
	switch {
	case next.kind != stickySlotNone:
		// 吸顶区 [0 .. next.height+pushY]（含向上推挤退出末段）全程 100% 挖空防末条会话透字叠印；
		// 稳态吸顶（pushY==0）下 topClear/topFade 恒定（28/32 + 16），滚动期间 100% 命中 GPU ClipMask 缓存。
		visH := max(float32(0), next.height+pushY)
		topClear = float32(int(visH + 0.99))
		if pushY < -0.5 {
			topFade = 8
		} else {
			topFade = 16
		}
	case sy > 0.5:
		topFade = 14
	}
	hasBot := maxY-sy > 0.5
	mk := scrollFadeMaskKey{
		heightQ:   int(scb.H + 0.5),
		topClearQ: int(topClear + 0.5),
		topFadeQ:  int(topFade + 0.5),
		hasBot:    hasBot,
	}
	if mk != st.maskKey {
		st.maskKey = mk
		var botFade float32
		if hasBot {
			botFade = 22
		}
		anim.ApplyVerticalFadeMask(st.scrollEl, scb.H, topClear, topFade, botFade)
	}
}

// buildSidebarStickyOverlay 在 ScrollView 遮罩层之外渲染全透明独立吸顶分组头，
// 零白底色差、随下一分组顶入时由 LivePose 平滑向上推出。
func (a *view) buildSidebarStickyOverlay(sticky *sidebarStickyCtrl, p theme.Palette, m locales.Messages, keyPrefix string) {
	ui.Show(func() bool { return sticky.activeSig.Get().kind != stickySlotNone }, func() {
		ui.Box().Key(keyPrefix+"sidebar-sticky-slot").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(10), s.Right(10), s.ZIndex(30), s.Overflow(s.Clip),
		).Children(func() {
			ui.Box().Key(keyPrefix+"sidebar-sticky-mover").Style(
				s.Width(s.Fill),
				ui.LivePose(func() s.Transform {
					py := sticky.pushYSig.Get()
					if py == 0 {
						return s.Transform{}
					}
					return s.Transform{Y: py}
				}),
			).Children(func() {
				ui.DynamicOn(sticky.activeSig.Get, func(st stickySlotState) {
					switch st.kind {
					case stickySlotRecent:
						open := func() bool {
							_ = a.Signals.Watch(kit.DomainSidebar)
							return !sidebarsess.IsSectionCollapsed(a.App, state.SectionKeyRecent)
						}
						groups := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
						a.sectionHeader(keyPrefix+"sticky-sec-recent", m.SidebarSectionChats(), true, nil, open, groups.Loose, len(groups.Loose), p, func() {
							sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyRecent)
						}, m.SidebarNewLooseChat(), a.openLooseNewChat, nil)
					case stickySlotProject:
						groups := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
						for _, proj := range a.Projects {
							if proj.ID == st.projID {
								projects.BuildSidebarProjectStickyHeader(a.App, a.host.Projects, keyPrefix, proj, groups.ByProject[proj.ID], p)
								return
							}
						}
					}
				})
			})
		})
	})
}
