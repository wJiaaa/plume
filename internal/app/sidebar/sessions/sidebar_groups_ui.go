// sidebar_groups_ui.go 渲染侧栏纯逻辑分组块、分组头拖拽排序、跨区拖拽落点高亮、吸顶头与 5 条分页翻页行。
package sessions

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const sidebarGroupSessionPage = 5

// GroupStickyHooks 衔接侧栏两级透明吸顶槽：列表流内登记分组头、容器与展开/后续状态，被二级吸顶槽接管时隐藏原位。
type GroupStickyHooks struct {
	Register   func(groupID string, headEl, wrapEl ui.Element, height float32, isOpen func() bool, hasNext bool)
	IsCaptured func(groupID string) bool
}

func (a *view) groupShownCount(groupID string) int {
	if a.app.SessionList.ShownByProject == nil {
		return sidebarGroupSessionPage
	}
	if n := a.app.SessionList.ShownByProject[state.GroupKeyPrefix+groupID]; n > sidebarGroupSessionPage {
		return n
	}
	return sidebarGroupSessionPage
}

func (a *view) expandGroupSessions(groupID string) {
	if a.app.SessionList.ShownByProject == nil {
		a.app.SessionList.ShownByProject = map[string]int{}
	}
	a.app.SessionList.ShownByProject[state.GroupKeyPrefix+groupID] = a.groupShownCount(groupID) + sidebarGroupSessionPage
	a.app.Signals.Notify(kit.DomainSidebar)
}

func (a *view) collapseGroupSessions(groupID string) {
	if a.app.SessionList.ShownByProject == nil {
		return
	}
	a.app.SessionList.ShownByProject[state.GroupKeyPrefix+groupID] = sidebarGroupSessionPage
	a.app.Signals.Notify(kit.DomainSidebar)
}

func (a *view) bindGroupRowDrag(
	btn ui.Element,
	grpIdx int,
	grp session.Group,
	canDrag bool,
	onRightClick func(ui.Point),
) (consumeSuppressed func() bool) {
	suppressClick := false
	clearDrag := func(notify bool) {
		gd := &a.app.SessionList.Groups.Drag
		if gd.Active && gd.GroupID == grp.ID {
			dragY := gd.DragY
			*gd = state.SidebarGroupDragState{DragY: dragY}
			if notify {
				a.app.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			}
		}
	}
	btn.OnPointer(func(ev ui.PointerEvent) {
		gd := &a.app.SessionList.Groups.Drag
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 1 {
				if onRightClick != nil {
					onRightClick(ev.Window)
				}
				return
			}
			if ev.Button != 0 || !canDrag {
				return
			}
			suppressClick = false
			dragY := EnsureDragY(&gd.DragY, ev.Window.Y)
			*gd = state.SidebarGroupDragState{
				Active: true, GroupID: grp.ID, Title: grp.Name, From: grpIdx, To: grpIdx,
				StartX: ev.Window.X, StartY: ev.Window.Y, PointerX: ev.Window.X, PointerY: ev.Window.Y, DragY: dragY,
			}
		case ui.PointerMove:
			if !canDrag || !gd.Active || gd.GroupID != grp.ID {
				return
			}
			gd.DeltaX, gd.DeltaY = ev.Window.X-gd.StartX, ev.Window.Y-gd.StartY
			gd.PointerX, gd.PointerY = ev.Window.X, ev.Window.Y
			dragY := EnsureDragY(&gd.DragY, ev.Window.Y)
			if !gd.Started && float32(math.Abs(float64(gd.DeltaY))) >= state.SidebarDragThreshold {
				gd.Started = true
				dragY.Set(ev.Window.Y)
				a.app.DismissSidebarHoverCard()
				a.app.Signals.Notify(kit.DomainOverlays)
			}
			if gd.Started {
				dragY.Set(ev.Window.Y)
				ids := make([]string, len(a.app.SessionList.Groups.Items))
				for i, g := range a.app.SessionList.Groups.Items {
					ids[i] = g.ID
				}
				if nextTo := ComputeDropTargetFromEls(ids, a.app.SessionList.Groups.Els, nil, "", gd.From, gd.PointerY); nextTo != gd.To {
					gd.To = nextTo
					a.app.Signals.Notify(kit.DomainOverlays)
				}
			}
		case ui.PointerRelease:
			if !canDrag || !gd.Active || gd.GroupID != grp.ID {
				return
			}
			snap, dragY := *gd, gd.DragY
			*gd = state.SidebarGroupDragState{DragY: dragY}
			if snap.Started {
				suppressClick = true
				if snap.From != snap.To {
					a.moveGroup(snap.From, snap.To)
				}
				a.app.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			}
		case ui.PointerCancel:
			suppressClick = false
			clearDrag(gd.Started)
		}
	})
	ui.OnCleanup(func() {
		suppressClick = false
		clearDrag(false)
	})
	return func() bool {
		if !suppressClick {
			return false
		}
		suppressClick = false
		return true
	}
}

func (a *view) buildSidebarGroupBlock(
	keyPrefix string, grpIdx int, grp session.Group, sessions []session.Summary,
	nodes []state.SessionTreeNode, rootIDs []string, now time.Time, sticky GroupStickyHooks,
) {
	r := theme.Reader()
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	secKey := state.GroupKeyPrefix + grp.ID
	open := func() bool {
		_ = a.app.Signals.Watch(kit.DomainSidebar)
		return !a.isSectionCollapsed(secKey)
	}
	rowKey := keyPrefix + "grp-" + grp.ID
	canDragGrp := len(a.app.SessionList.Groups.Items) > 1
	reduced := a.app.ReduceMotion() || r.Peek().Reduced

	if canDragGrp {
		ui.Show(func() bool {
			_ = a.app.Signals.Watch(kit.DomainOverlays)
			d := a.app.SessionList.Groups.Drag
			return d.Started && d.To == grpIdx && d.From > grpIdx
		}, func() {
			ui.Box().Key(rowKey+"-drop-before").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent))
		})
	}

	wrapAttrs := []s.Attr{s.Width(s.Fill), s.Margin(0, 0, 6, 0)}
	if canDragGrp {
		wrapAttrs = append(wrapAttrs, s.Opacity(func() float32 {
			_ = a.app.Signals.Watch(kit.DomainOverlays)
			if a.app.SessionList.Groups.Drag.Started && a.app.SessionList.Groups.Drag.GroupID == grp.ID {
				return 0.4
			}
			return 1
		}))
	}
	wrap := ui.Column().Key(rowKey + "-wrap").Style(wrapAttrs...)
	// 无论分组数量多少，挂载期始终登记活体容器句柄，供跨区拖拽会话入组做实时 Bounds 命中判定。
	if a.app.SessionList.Groups.Els == nil {
		a.app.SessionList.Groups.Els = map[string]ui.Element{}
	}
	a.app.SessionList.Groups.Els[grp.ID] = wrap
	gid := grp.ID
	ui.OnCleanup(func() {
		if a.app.SessionList.Groups.Els != nil && a.app.SessionList.Groups.Els[gid] == wrap {
			delete(a.app.SessionList.Groups.Els, gid)
		}
	})

	wrap.Children(func() {
		headWrap := ui.Box().Key(rowKey+"-head").Style(
			s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		)
		if sticky.Register != nil {
			sticky.Register(grp.ID, headWrap, wrap, 32, func() bool {
				return !ui.Untrack(func() bool { return a.isSectionCollapsed(secKey) })
			}, grpIdx < len(a.app.SessionList.Groups.Items)-1)
		}
		showInline := func() bool {
			return sticky.IsCaptured == nil || !sticky.IsCaptured(grp.ID)
		}
		headWrap.Children(func() {
			ui.Show(showInline, func() {
				a.buildGroupHeaderShell(rowKey, secKey, grpIdx, grp, sessions, open, canDragGrp, nil)
			})
		})

		if len(sessions) > 0 {
			anim.PlumeCollapse(rowKey+"-children", open, reduced, func() {
				shown := a.groupShownCount(grp.ID)
				visibleCount := min(len(nodes), shown)
				visibleNodes := nodes[:visibleCount]
				visibleRootIDs := rootIDs[:min(len(rootIDs), visibleCount)]
				hidden := len(nodes) - visibleCount
				canCollapse := visibleCount > sidebarGroupSessionPage
				ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(2)).Children(func() {
					if a.host.BuildSessionTreeNodes != nil {
						a.host.BuildSessionTreeNodes(keyPrefix+"gsess-", "group", gid, visibleNodes, visibleRootIDs, true, now)
					}
					a.buildGroupShowMore(
						rowKey+"-showmore", hidden, canCollapse, reduced,
						func() { a.expandGroupSessions(gid) },
						func() { a.collapseGroupSessions(gid) },
					)
				})
			})
		}
	})

	if canDragGrp {
		ui.Show(func() bool {
			_ = a.app.Signals.Watch(kit.DomainOverlays)
			d := a.app.SessionList.Groups.Drag
			return d.Started && d.To == grpIdx && d.From < grpIdx
		}, func() {
			ui.Box().Key(rowKey+"-drop-after").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent))
		})
	}
}

func (a *view) buildGroupHeaderShell(
	rowKey, secKey string, grpIdx int, grp session.Group, sessions []session.Summary,
	open func() bool, canDragGrp bool, onAfterToggle func(),
) {
	r := theme.Reader()
	reduced := a.app.ReduceMotion() || r.Peek().Reduced
	hoveredSig, kbModeSig := ui.NewSignal(false), ui.NewSignal(false)
	gid := grp.ID
	menuOpenRaw := func() bool {
		return a.app.SessionList.Groups.Menu != nil && a.app.SessionList.Groups.Menu.GroupID == gid
	}
	menuOpen := func() bool {
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		return menuOpenRaw()
	}
	dropTarget := func() bool {
		_ = a.app.Signals.Watch(kit.DomainSidebar)
		d := a.app.SessionList.SessDrag
		return d.Started && d.HoverGroupID == gid
	}

	const controlsReserve float32 = 22 + 6 + 8

	openMenuAtPoint := func(pt ui.Point) {
		a.app.DismissSidebarHoverCard()
		a.openGroupMenuAtPoint(gid, pt)
	}
	openMenuFromEl := func(src ui.Element) {
		b := src.Bounds()
		openMenuAtPoint(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H})
	}

	var shell ui.Element
	revealMemo := ui.NewMemo(func() bool {
		if dropTarget() {
			return false
		}
		if hoveredSig.Get() || menuOpen() {
			return true
		}
		return kbModeSig.Get() && shell != (ui.Element{}) && shell.FocusWithin()
	})

	iconAndTextCol := func() s.Color {
		cur := r.Get()
		if dropTarget() {
			return cur.Accent
		}
		return cur.InkMuted
	}

	shell = ui.Box().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			if dropTarget() {
				return s.Of(
					s.Radius(cur.RBtn), s.Background(cur.AccentDim),
					s.BorderWidth(1), s.BorderColor(cur.Accent.Alpha(0.55)),
					theme.HoverAttr(cur.Animating),
				)
			}
			bg := s.Transparent
			if revealMemo.Get() {
				bg = cur.CardHover
			}
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderWidth(0), theme.HoverAttr(cur.Animating))
		}),
	)
	shell.OnHover(func(in bool) { hoveredSig.Set(in) })
	shell.OnFocusLeave(func() { kbModeSig.Set(false) })

	shell.Children(func() {
		var consumeDrag func() bool
		btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        rowKey + "-btn",
			Label:      func() string { return locales.SidebarGroupLabel(grp.Name) },
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusBtn,
			FillWidth:  true,
			Align:      s.Center,
			Padding:    s.Padding(0, 8, 0, 10),
			ExtraStyle: []s.Attr{s.Height(s.Fill)},
			OnClick: func() {
				if consumeDrag != nil && consumeDrag() {
					return
				}
				a.toggleSectionCollapsed(secKey)
				if onAfterToggle != nil {
					onAfterToggle()
				}
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.Layers).Style(s.Width(16), s.Height(16), s.TextColor(iconAndTextCol), s.NoShrink(true))
					anim.PlumeScrollTextWithClear(
						rowKey+"-name", grp.Name, 14, theme.WeightRegular, iconAndTextCol,
						func() bool { return hoveredSig.Get() && !menuOpen() && !dropTarget() },
						revealMemo, controlsReserve-8, reduced,
					)
					ui.Show(dropTarget, func() {
						ui.Text(locales.SidebarGroupDropMoveHint).Style(
							s.FontSize(11), s.FontWeight(theme.WeightMedium), s.Padding(1, 6),
							s.SingleLine(true), s.NoShrink(true),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(
									s.TextColor(cur.Accent), s.Radius(cur.RPill),
									s.Background(cur.Shell), s.BorderWidth(1), s.BorderColor(cur.Accent.Alpha(0.45)),
								)
							}),
						)
					})
					ui.Show(func() bool { return !dropTarget() && !open() && !revealMemo.Get() }, func() {
						a.buildGroupActivity(sessions, len(sessions), s.Color{})
					})
				})
			},
		})
		btn.OnPress(func(down bool) {
			if down {
				kbModeSig.Set(false)
			}
		})
		btn.OnFocus(func(focused bool) {
			if focused && btn.FocusVisible() {
				kbModeSig.Set(true)
			}
		})
		consumeDrag = a.bindGroupRowDrag(btn, grpIdx, grp, canDragGrp, openMenuAtPoint)

		ui.Show(revealMemo, func() {
			theme.ApplyMotion(
				ui.Row().Key(rowKey+"-actions").Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(4), s.Gap(2), s.Align(s.Center),
				),
				anim.HoverRevealTransition(),
			).Children(func() {
				grpName := grp.Name
				var moreBtn ui.Element
				moreBtn = kit.SidebarSmallMenuButton(
					rowKey+"-more",
					func() string { return locales.SidebarGroupActionsLabel(grpName) },
					locales.SidebarGroupActions,
					icons.MoreHorizontal,
					menuOpenRaw,
					func() {
						if a.app.SessionList.Groups.Menu != nil && a.app.SessionList.Groups.Menu.GroupID == gid && !a.app.SessionList.Groups.Menu.FromPoint {
							a.app.SessionList.Groups.Menu = nil
							a.app.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
							return
						}
						a.app.SessionList.Groups.MenuAnchor = moreBtn
						a.openGroupMenuAtAnchor(gid)
					},
					openMenuFromEl,
				)
				moreBtn.OnFocus(func(focused bool) {
					if focused && moreBtn.FocusVisible() {
						kbModeSig.Set(true)
					}
				})
				moreBtn.OnPress(func(down bool) {
					if down {
						kbModeSig.Set(false)
					}
				})
				if menuOpenRaw() && !a.app.SessionList.Groups.Menu.FromPoint {
					a.app.SessionList.Groups.MenuAnchor = moreBtn
				}
			})
		})
	})
}

func (a *view) buildGroupShowMore(
	keyPrefix string,
	hidden int,
	canCollapse, reduced bool,
	onShowMore, onCollapse func(),
) {
	if hidden <= 0 && !canCollapse {
		return
	}
	r := theme.Reader()
	moreText := func() string { return locales.ShowMoreExpand(hidden) }
	rollKey := fmt.Sprintf("%d", hidden)
	collapseText := locales.CommonCollapse
	linkStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.TextColor(cur.InkFaint), s.Hover(s.TextColor(cur.InkMuted)), theme.HoverAttr(cur.Animating))
	})
	renderMore := func(hovered func() bool) {
		fg := func() s.Color {
			cur := r.Get()
			if hovered() {
				return cur.InkMuted
			}
			return cur.InkFaint
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12))
			})
			anim.PlumeRollText(keyPrefix+"-more-roll", rollKey, moreText, 13, fg, fg, false, reduced || r.Peek().Reduced)
		})
	}
	if hidden > 0 && !canCollapse {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: keyPrefix + "-more", Label: moreText, Tone: primitive.ToneBare, Radius: primitive.RadiusBtn,
			FillWidth: true, Height: 32, Padding: s.Padding(0, 8, 0, 10),
			ExtraStyle: []s.Attr{linkStyle}, OnClick: onShowMore,
			Children: func(st primitive.InteractiveState) { renderMore(st.Hovered) },
		})
		return
	}
	if hidden <= 0 {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: keyPrefix + "-collapse", Label: collapseText, Tone: primitive.ToneBare, Radius: primitive.RadiusBtn,
			FillWidth: true, Height: 32, Padding: s.Padding(0, 8, 0, 10),
			ExtraStyle: []s.Attr{linkStyle}, OnClick: onCollapse,
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
						ui.Icon(icons.ChevronUp).Style(s.Width(12), s.Height(12))
					})
					ui.Text(collapseText).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			},
		})
		return
	}
	ui.Row().Key(keyPrefix+"-split").Style(s.Width(s.Fill), s.Height(32), s.Gap(4), s.Align(s.Center)).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: keyPrefix + "-split-more", Label: moreText, Tone: primitive.ToneBare, Radius: primitive.RadiusBtn,
			Height: 32, Padding: s.Padding(0, 6, 0, 10),
			ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0), linkStyle}, OnClick: onShowMore,
			Children: func(st primitive.InteractiveState) { renderMore(st.Hovered) },
		})
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: keyPrefix + "-split-collapse", Label: collapseText, Tone: primitive.ToneBare, Radius: primitive.RadiusSM,
			Height: 32, ShrinkZero: true, Padding: s.Padding(0, 6),
			ExtraStyle: []s.Attr{linkStyle}, OnClick: onCollapse,
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Icon(icons.ChevronUp).Style(s.Width(12), s.Height(12))
					ui.Text(collapseText).Style(s.FontSize(13), s.SingleLine(true))
				})
			},
		})
	})
}
