// sidebar_groups_ui.go 渲染侧栏纯逻辑分组块、分组头拖拽排序、跨区拖拽落点高亮、吸顶头与 5 条分页翻页行。
package sessions

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const sidebarGroupSessionPage = 5

// GroupStickyHooks 衔接侧栏两级透明吸顶槽：列表流内登记与注销分组头、容器及动态展开/后续兄弟状态，被二级吸顶槽接管时隐藏原位。
type GroupStickyHooks struct {
	Register   func(groupID string, headEl, wrapEl ui.Element, height float32, isOpen, hasNext func() bool)
	Unregister func(groupID string, wrapEl ui.Element)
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
	a.app.SidebarSignals().BumpGroups()
}

func (a *view) collapseGroupSessions(groupID string) {
	if a.app.SessionList.ShownByProject == nil {
		return
	}
	a.app.SessionList.ShownByProject[state.GroupKeyPrefix+groupID] = sidebarGroupSessionPage
	a.app.SidebarSignals().BumpGroups()
}

func (a *view) bindGroupRowDrag(
	btn ui.Element,
	groupID string,
	draggable bool,
	onRightClick func(ui.Point),
) (consumeSuppressed func() bool) {
	return BindVerticalRowDrag(a.app, btn, VerticalRowDragSpec{
		ItemID: groupID,
		Title: func() string {
			if grp, _ := a.app.FindGroup(groupID); grp != nil {
				return grp.Name
			}
			return ""
		},
		CanDrag: func() bool {
			return draggable && len(a.app.SessionList.Groups.Items) > 1
		},
		Index: func() int {
			_, idx := a.app.FindGroup(groupID)
			return idx
		},
		IDs: func() []string {
			ids := make([]string, len(a.app.SessionList.Groups.Items))
			for i, g := range a.app.SessionList.Groups.Items {
				ids[i] = g.ID
			}
			return ids
		},
		Els: func() map[string]ui.Element {
			return a.app.SessionList.Groups.Els
		},
		Read: func() VerticalDragSnapshot {
			gd := a.app.SessionList.Groups.Drag
			return VerticalDragSnapshot{
				Active:   gd.Active,
				Started:  gd.Started,
				ItemID:   gd.GroupID,
				Title:    gd.Title,
				From:     gd.From,
				To:       gd.To,
				StartX:   gd.StartX,
				StartY:   gd.StartY,
				DeltaX:   gd.DeltaX,
				DeltaY:   gd.DeltaY,
				PointerX: gd.PointerX,
				PointerY: gd.PointerY,
				DragY:    gd.DragY,
			}
		},
		Write: func(sn VerticalDragSnapshot) {
			a.app.SessionList.Groups.Drag = state.SidebarGroupDragState{
				Active:   sn.Active,
				Started:  sn.Started,
				GroupID:  sn.ItemID,
				Title:    sn.Title,
				From:     sn.From,
				To:       sn.To,
				StartX:   sn.StartX,
				StartY:   sn.StartY,
				DeltaX:   sn.DeltaX,
				DeltaY:   sn.DeltaY,
				PointerX: sn.PointerX,
				PointerY: sn.PointerY,
				DragY:    sn.DragY,
			}
		},
		OnRightClick: onRightClick,
		OnMove:       a.moveGroup,
	})
}

func (a *view) buildSidebarGroupBlock(
	keyPrefix, groupID string,
	sticky GroupStickyHooks,
	renderTree func(keyPrefix string, limit func() int),
) {
	r := theme.Reader()
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	reducedFn := func() bool { return a.app.ReduceMotion() || r.Get().Reduced }
	secKey := state.GroupKeyPrefix + groupID
	open := func() bool {
		_ = a.app.SidebarSignals().WatchGroups()
		return !a.isSectionCollapsed(secKey)
	}
	rowKey := keyPrefix + "grp-" + groupID
	dropAt := func(before bool) func() bool {
		return func() bool {
			_ = a.app.SidebarSignals().WatchDrag()
			d := a.app.SessionList.Groups.Drag
			if !d.Started {
				return false
			}
			_, idx := a.app.FindGroup(groupID)
			if idx < 0 || d.To != idx {
				return false
			}
			if before {
				return d.From > idx
			}
			return d.From < idx
		}
	}

	ui.Show(dropAt(true), func() {
		ui.Box().Key(rowKey+"-drop-before").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent))
	})

	wrap := ui.Column().Key(rowKey+"-wrap").Style(
		s.Width(s.Fill),
		s.Margin(0, 0, 6, 0),
		s.Opacity(func() float32 {
			_ = a.app.SidebarSignals().WatchDrag()
			d := a.app.SessionList.Groups.Drag
			if d.Started && d.GroupID == groupID {
				return 0.4
			}
			return 1
		}),
	)
	// 无论分组数量多少，挂载期始终登记活体容器句柄，供跨区拖拽会话入组与重排做实时 Bounds 命中判定。
	if a.app.SessionList.Groups.Els == nil {
		a.app.SessionList.Groups.Els = map[string]ui.Element{}
	}
	a.app.SessionList.Groups.Els[groupID] = wrap
	ui.OnCleanup(func() {
		if a.app.SessionList.Groups.Els != nil && a.app.SessionList.Groups.Els[groupID] == wrap {
			delete(a.app.SessionList.Groups.Els, groupID)
		}
		if sticky.Unregister != nil {
			sticky.Unregister(groupID, wrap)
		}
	})

	hasSessions := ui.NewMemo(func() bool {
		sb := a.app.SidebarSignals()
		_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
		_ = a.app.WatchStageNav()
		return len(a.sidebarGroups().GroupTrees[groupID]) > 0
	})

	wrap.Children(func() {
		headWrap := ui.Box().Key(rowKey+"-head").Style(
			s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		)
		if sticky.Register != nil {
			sticky.Register(
				groupID,
				headWrap,
				wrap,
				32,
				func() bool {
					return !ui.Untrack(func() bool { return a.isSectionCollapsed(secKey) })
				},
				func() bool {
					_, idx := a.app.FindGroup(groupID)
					return idx >= 0 && idx < len(a.app.SessionList.Groups.Items)-1
				},
			)
		}
		showInline := func() bool {
			return sticky.IsCaptured == nil || !sticky.IsCaptured(groupID)
		}
		headWrap.Children(func() {
			ui.Show(showInline, func() {
				a.buildGroupHeaderShell(rowKey, secKey, groupID, open, true, nil)
			})
		})

		ui.Show(hasSessions, func() {
			anim.PlumeCollapseDynamic(rowKey+"-children", open, reducedFn, func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(2)).Children(func() {
					if renderTree != nil {
						renderTree(keyPrefix+"gsess-", func() int { return a.groupShownCount(groupID) })
					}
					type groupShowMoreKey struct {
						hidden      int
						canCollapse bool
					}
					ui.DynamicOn(func() groupShowMoreKey {
						sb := a.app.SidebarSignals()
						_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
						_ = a.app.WatchStageNav()
						total := len(a.sidebarGroups().GroupTrees[groupID])
						visible := min(total, a.groupShownCount(groupID))
						return groupShowMoreKey{
							hidden:      total - visible,
							canCollapse: visible > sidebarGroupSessionPage,
						}
					}, func(sk groupShowMoreKey) {
						a.buildGroupShowMore(
							rowKey+"-showmore", sk.hidden, sk.canCollapse, a.app.ReduceMotion() || r.Peek().Reduced,
							func() { a.expandGroupSessions(groupID) },
							func() { a.collapseGroupSessions(groupID) },
						)
					})
				})
			})
		})
	})

	ui.Show(dropAt(false), func() {
		ui.Box().Key(rowKey+"-drop-after").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent))
	})
}

func (a *view) buildGroupHeaderShell(
	rowKey, secKey, gid string,
	open func() bool,
	draggable bool,
	onAfterToggle func(),
) {
	c := ui.Current()
	r := theme.Reader()
	hoveredSig, kbModeSig := ui.NewSignal(false), ui.NewSignal(false)
	groupName := func() string {
		_ = a.app.SidebarSignals().WatchGroups()
		if grp, _ := a.app.FindGroup(gid); grp != nil {
			return grp.Name
		}
		return ""
	}
	menuOpenRaw := func() bool {
		return a.app.SessionList.Groups.Menu != nil && a.app.SessionList.Groups.Menu.GroupID == gid
	}
	menuOpen := func() bool {
		_ = a.app.SidebarSignals().WatchMenus()
		return menuOpenRaw()
	}
	dropTarget := func() bool {
		_ = a.app.SidebarSignals().WatchDrag()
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
			Label:      func() string { return locales.SidebarGroupLabel(groupName()) },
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
						rowKey+"-name", groupName, 14, theme.WeightRegular, iconAndTextCol,
						func() bool { return hoveredSig.Get() && !menuOpen() && !dropTarget() },
						revealMemo, controlsReserve-8, false,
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
						type groupSummaryKey struct {
							mark          GroupActivityMark
							active, count int
						}
						ui.DynamicOn(func() groupSummaryKey {
							sb := a.app.SidebarSignals()
							_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
							list := a.sidebarGroups().ByGroup[gid]
							mark, active := a.groupActivityOf(list)
							return groupSummaryKey{mark: mark, active: active, count: len(list)}
						}, func(sk groupSummaryKey) {
							a.buildGroupActivityResolved(sk.mark, sk.active, sk.count, s.Color{})
						})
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
		consumeDrag = a.bindGroupRowDrag(btn, gid, draggable, openMenuAtPoint)

		ui.Show(revealMemo, func() {
			theme.ApplyMotion(
				ui.Row().Key(rowKey+"-actions").Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(4), s.Gap(2), s.Align(s.Center),
				),
				anim.HoverRevealTransition(),
			).Children(func() {
				var moreBtn ui.Element
				moreBtn = kit.SidebarSmallMenuButton(
					rowKey+"-more",
					func() string { return locales.SidebarGroupActionsLabel(groupName()) },
					locales.SidebarGroupActions,
					icons.MoreHorizontal,
					menuOpenRaw,
					func() {
						if a.app.SessionList.Groups.Menu != nil && a.app.SessionList.Groups.Menu.GroupID == gid && !a.app.SessionList.Groups.Menu.FromPoint {
							a.app.SessionList.Groups.Menu = nil
							a.app.SidebarSignals().BumpMenus()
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
				ui.Effect(func() {
					if menuOpen() && a.app.SessionList.Groups.Menu != nil && !a.app.SessionList.Groups.Menu.FromPoint && a.app.SessionList.Groups.MenuAnchor != moreBtn {
						a.app.SessionList.Groups.MenuAnchor = moreBtn
						c.Post(a.app.SidebarSignals().BumpMenus)
					}
				})
				ui.OnCleanup(func() {
					if a.app.SessionList.Groups.MenuAnchor == moreBtn {
						a.app.SessionList.Groups.MenuAnchor = ui.Element{}
					}
				})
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
