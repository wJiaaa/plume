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

type stickyRegEntry struct {
	id, parentID   string
	headEl, wrapEl ui.Element
	height         float32
	isOpen         func() bool
	hasNext        bool
}

type stickyPairState struct {
	l1ID, l2ID string
	l1H, l2H   float32
}

// sidebarStickyCtrl 管理侧栏「两级透明吸顶槽（大分区 L1 + 项目目录 L2）+ GPU 缓存 Element.Mask 零硬切羽化」：
// 底层 ScrollView 按实时可见吸顶总高挖空并在上下缘柔化，顶层双槽全透明悬浮于毛玻璃之上并在推挤时顶部渐进羽化。
type sidebarStickyCtrl struct {
	scroll                        *ui.ScrollState
	sidebarRev                    func() uint64
	scrollEl                      ui.Element
	scrollSize                    ui.Reader[ui.Size]
	pairSig                       *ui.Signal[stickyPairState]
	groupPushSig, l2PushSig       *ui.Signal[float32]
	outerTopFadeSig, l2TopFadeSig *ui.Signal[float32]
	scrollMaskKey                 anim.StickyMaskKey
	l1Entries, l2Entries          []stickyRegEntry
}

func newSidebarStickyCtrl(scroll *ui.ScrollState, sidebarRev func() uint64) *sidebarStickyCtrl {
	return &sidebarStickyCtrl{
		scroll:          scroll,
		sidebarRev:      sidebarRev,
		pairSig:         ui.NewSignal(stickyPairState{}),
		groupPushSig:    ui.NewSignal[float32](0),
		l2PushSig:       ui.NewSignal[float32](0),
		outerTopFadeSig: ui.NewSignal[float32](0),
		l2TopFadeSig:    ui.NewSignal[float32](0),
	}
}

func (st *sidebarStickyCtrl) attachScroll(sc ui.Element) {
	st.scrollEl = sc
	st.scrollSize = sc.Size()
	st.scrollMaskKey = anim.StickyMaskKey{}
	c := ui.Current()
	ui.Watch(func() [4]float32 {
		sy, maxY, rev := float32(0), float32(0), float32(0)
		if st.scroll != nil {
			sy, maxY = st.scroll.Y(), st.scroll.MaxY()
		}
		if st.sidebarRev != nil {
			rev = float32(st.sidebarRev())
		}
		return [4]float32{sy, maxY, st.scrollSize.Get().Height, rev}
	}, func(_, _ [4]float32) {
		st.sync()
		c.Post(st.sync)
	})
	c.Post(st.sync)
}

func (st *sidebarStickyCtrl) resetEntries() {
	st.l1Entries = st.l1Entries[:0]
	st.l2Entries = st.l2Entries[:0]
}

func (st *sidebarStickyCtrl) registerL1(id string, headEl, wrapEl ui.Element, height float32, isOpen func() bool) {
	st.l1Entries = append(st.l1Entries, stickyRegEntry{id: id, headEl: headEl, wrapEl: wrapEl, height: height, isOpen: isOpen})
}

func (st *sidebarStickyCtrl) registerL2(parentID, id string, headEl, wrapEl ui.Element, height float32, isOpen func() bool, hasNext bool) {
	st.l2Entries = append(st.l2Entries, stickyRegEntry{id: id, parentID: parentID, headEl: headEl, wrapEl: wrapEl, height: height, isOpen: isOpen, hasNext: hasNext})
}

func (st *sidebarStickyCtrl) isL1Captured(id string) bool { return st.pairSig.Get().l1ID == id }
func (st *sidebarStickyCtrl) isL2Captured(id string) bool { return st.pairSig.Get().l2ID == id }

func snapshotStickyBands(entries []stickyRegEntry) []anim.StickyBand {
	out := make([]anim.StickyBand, 0, len(entries))
	for _, e := range entries {
		if !e.headEl.Valid() || !e.wrapEl.Valid() {
			continue
		}
		hr, wr := e.headEl.Bounds(), e.wrapEl.Bounds()
		if hr.H <= 0 || wr.H <= 0 {
			continue
		}
		open := e.isOpen == nil || e.isOpen()
		out = append(out, anim.StickyBand{
			ID: e.id, ParentID: e.parentID, Open: open,
			HeadY: hr.Y, HeadH: hr.H, WrapBottom: wr.Y + wr.H,
			Height: e.height, HasNextL2: e.hasNext,
		})
	}
	return out
}

func (st *sidebarStickyCtrl) sync() {
	if !st.scrollEl.Valid() || st.scroll == nil {
		return
	}
	scb := st.scrollEl.Bounds()
	if scb.H <= 1 {
		return
	}
	sy, maxY := ui.Untrack(st.scroll.Y), ui.Untrack(st.scroll.MaxY)
	lay := anim.ComputeTwoLevelSticky(scb.Y, sy, maxY, snapshotStickyBands(st.l1Entries), snapshotStickyBands(st.l2Entries))

	nextPair := stickyPairState{l1ID: lay.L1ID, l2ID: lay.L2ID, l1H: lay.L1Height, l2H: lay.L2Height}
	if st.pairSig.Peek() != nextPair {
		st.pairSig.Set(nextPair)
	}
	if st.groupPushSig.Peek() != lay.GroupPushY {
		st.groupPushSig.Set(lay.GroupPushY)
	}
	if st.l2PushSig.Peek() != lay.L2PushY {
		st.l2PushSig.Set(lay.L2PushY)
	}
	if st.outerTopFadeSig.Peek() != lay.OuterTopFade {
		st.outerTopFadeSig.Set(lay.OuterTopFade)
	}
	if st.l2TopFadeSig.Peek() != lay.L2TopFade {
		st.l2TopFadeSig.Set(lay.L2TopFade)
	}
	anim.ApplyStickyFadeMask(st.scrollEl, &st.scrollMaskKey, scb.H, lay.TopClear, lay.TopFade, lay.BotFade)
}

// buildSidebarStickyOverlay 在 ScrollView 遮罩层之外渲染全透明两级独立吸顶槽：
// L1（置顶/项目/聊天）居顶，L2（具体展开项目目录）紧贴 L1 下沿；上推退出时各自启用渐进 Alpha 羽化彻底消除硬切边。
func (a *view) buildSidebarStickyOverlay(sticky *sidebarStickyCtrl, p theme.Palette, m locales.Messages, keyPrefix string) {
	ui.Show(func() bool { return sticky.pairSig.Get().l1ID != "" }, func() {
		outerH := func() float32 {
			pr := sticky.pairSig.Get()
			return pr.l1H + pr.l2H
		}
		outer := ui.Box().Key(keyPrefix+"sidebar-sticky-slot").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(10), s.Right(10), s.ZIndex(30), s.Overflow(s.Clip),
			s.Height(func() s.Length { return s.Px(outerH()) }),
		)
		var outerMaskKey anim.StickyMaskKey
		syncOuterMask := func() {
			anim.ApplyStickyFadeMask(outer, &outerMaskKey, ui.Untrack(outerH), 0, sticky.outerTopFadeSig.Peek(), 0)
		}
		syncOuterMask()
		ui.Watch(func() [2]float32 { return [2]float32{outerH(), sticky.outerTopFadeSig.Get()} }, func(_, _ [2]float32) {
			syncOuterMask()
		})
		outer.Children(func() {
			ui.Column().Key(keyPrefix+"sidebar-sticky-group").Style(
				s.Width(s.Fill),
				ui.LivePose(func() s.Transform {
					if py := sticky.groupPushSig.Get(); py != 0 {
						return s.Transform{Y: py}
					}
					return s.Transform{}
				}),
			).Children(func() {
				ui.DynamicOn(func() string { return sticky.pairSig.Get().l1ID }, func(l1ID string) {
					a.buildStickyL1Header(l1ID, p, m, keyPrefix)
				})
				ui.Show(func() bool { return sticky.pairSig.Get().l2ID != "" }, func() {
					l2Clip := ui.Box().Key(keyPrefix+"sidebar-sticky-l2-clip").Style(
						s.Width(s.Fill), s.Height(32), s.NoShrink(true), s.Overflow(s.Clip),
					)
					var l2MaskKey anim.StickyMaskKey
					syncL2Mask := func() {
						anim.ApplyStickyFadeMask(l2Clip, &l2MaskKey, 32, 0, sticky.l2TopFadeSig.Peek(), 0)
					}
					syncL2Mask()
					ui.Watch(sticky.l2TopFadeSig.Get, func(_, _ float32) { syncL2Mask() })
					l2Clip.Children(func() {
						ui.Box().Key(keyPrefix+"sidebar-sticky-l2-mover").Style(
							s.Width(s.Fill),
							ui.LivePose(func() s.Transform {
								if py := sticky.l2PushSig.Get(); py != 0 {
									return s.Transform{Y: py}
								}
								return s.Transform{}
							}),
						).Children(func() {
							ui.DynamicOn(func() string { return sticky.pairSig.Get().l2ID }, func(projID string) {
								groups := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
								for _, proj := range a.Projects {
									if proj.ID == projID {
										projects.BuildSidebarProjectStickyHeader(a.App, a.host.Projects, keyPrefix, proj, groups.ByProject[proj.ID], p)
										return
									}
								}
							})
						})
					})
				})
			})
		})
	})
}

func (a *view) buildStickyL1Header(l1ID string, p theme.Palette, m locales.Messages, keyPrefix string) {
	openFn := func(secKey string) func() bool {
		return func() bool {
			_ = a.Signals.Watch(kit.DomainSidebar)
			return !sidebarsess.IsSectionCollapsed(a.App, secKey)
		}
	}
	groups := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
	switch l1ID {
	case state.SectionKeyPinned:
		a.sectionHeader(keyPrefix+"sticky-sec-pinned", m.SidebarSectionPinned(), true, nil, openFn(state.SectionKeyPinned), groups.Pinned, len(groups.Pinned), p, func() {
			sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyPinned)
		}, "", nil, nil)
	case state.SectionKeyProjects:
		a.sectionHeader(keyPrefix+"sticky-sec-projects", m.SidebarSectionProjects(), true, nil, openFn(state.SectionKeyProjects), groups.AllProjectSessions, len(a.Projects), p, func() {
			sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyProjects)
		}, m.SidebarNewProject(), func() { projects.OpenProjectCreateDialog(a.App) }, func() {
			a.buildProjectSortAction(keyPrefix+"sticky-", m, p)
		})
	case state.SectionKeyRecent:
		a.sectionHeader(keyPrefix+"sticky-sec-recent", m.SidebarSectionChats(), true, nil, openFn(state.SectionKeyRecent), groups.Loose, len(groups.Loose), p, func() {
			sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyRecent)
		}, m.SidebarNewLooseChat(), a.openLooseNewChat, nil)
	}
}
