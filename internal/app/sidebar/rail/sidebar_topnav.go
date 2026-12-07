// sidebar_topnav.go 渲染「新对话」正上方的第一自定义导航入口（独立编辑态、Pill 胶囊微动效、长按自定义、横向拖排与自适应更多图标）。
package rail

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	topNavCapsuleSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.16}, NonMotion: true}
	topNavColorAnim     = ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}
)

type topNavSnap struct {
	visible         []sidebarShortcutItem
	overflow        []sidebarShortcutItem
	visibleIDs      []string
	visibleIdx      map[string]int
	visibleSig      string
	displayActiveID string
	editMode        bool
	canDragAny      bool
}

func (a *view) computeTopNavSnap(m locales.Messages, availW float32) *topNavSnap {
	st := &a.SessionList.Shortcuts
	items, _ := a.resolveDualNavPinned(a.buildShortcutCatalog(m))
	editMode := st.TopNavEditMode || st.TopNavPickerOpen
	displayActiveID := a.activeTopNavID()
	if editMode {
		// 编辑态所有项统一收成等宽图标态，退出编辑态后当前激活项再平滑弹簧展开回 Pill 胶囊。
		displayActiveID = ""
	}
	visible, overflow := partitionTopNavItems(items, displayActiveID, availW, state.SidebarTopNavMaxVisible, editMode)
	visibleIDs := make([]string, 0, len(visible))
	visibleIdx := make(map[string]int, len(visible))
	for i, it := range visible {
		visibleIDs = append(visibleIDs, it.ID)
		visibleIdx[it.ID] = i
	}
	if st.TopNavDrag.Active {
		if _, ok := visibleIdx[st.TopNavDrag.ItemID]; !ok {
			st.TopNavDrag = state.SidebarShortcutDragState{}
		}
	}
	return &topNavSnap{
		visible: visible, overflow: overflow, visibleIDs: visibleIDs, visibleIdx: visibleIdx,
		visibleSig: strings.Join(visibleIDs, "\x00"), displayActiveID: displayActiveID,
		editMode: editMode, canDragAny: len(visible) > 2,
	}
}

// buildSidebarTopNavOnly 在插件自定义接管左侧主侧栏主体区时，仅保留最顶部入口一横向胶囊导航栏，与默认顶栏 0px 对齐。
func (a *view) buildSidebarTopNavOnly(p theme.Palette, keyPrefix string, availW float32) {
	if a.SessionList.Shortcuts.TopNavRects == nil {
		a.SessionList.Shortcuts.TopNavRects = make(map[string]ui.Rect)
	}
	reduced := p.Reduced || a.ReduceMotion()
	ui.Column().Key(keyPrefix+"sidebar-top-zone").Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(4, 10),
	).Children(func() { a.buildSidebarTopNavBar(p, keyPrefix, availW, reduced) })
}

// buildSidebarTopNavBar 渲染侧栏最顶部横向 Pill 胶囊导航栏，完全独立于下方快捷列表的编辑态与浮层交互。
func (a *view) buildSidebarTopNavBar(p theme.Palette, keyPrefix string, availW float32, reduced bool) {
	m := locales.In(ui.Current().Locale())
	st := &a.SessionList.Shortcuts
	if st.TopNavRects == nil {
		st.TopNavRects = make(map[string]ui.Rect)
	}

	snapMemo := ui.NewMemo(func() *topNavSnap {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainPlugins)
		return a.computeTopNavSnap(m, availW)
	})
	editModeFn := func() bool { return snapMemo.Get().editMode }
	topEditP := animateEditProgress(editModeFn, reduced)
	palSig := ui.NewSignal(p)

	bar := ui.Row().Key(keyPrefix+"sidebar-topnav-bar").Style(
		s.Width(s.Fill), s.Height(topNavItemHeight+8), s.NoShrink(true), s.Padding(4, 0), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if editModeFn() {
				return s.Gap(topNavEditGap)
			}
			return s.Gap(topNavItemGap)
		}),
	).Ref(&st.TopNavAnchorHandle)

	bar.Children(func() {
		ui.DynamicOn(func() string { return snapMemo.Get().visibleSig }, func(_ string) {
			for idx, item := range snapMemo.Peek().visible {
				a.buildTopNavCapsuleItem(p, palSig, keyPrefix, idx, item, snapMemo, topEditP, reduced)
			}
		})
		ui.Show(func() bool { return len(snapMemo.Get().overflow) > 0 }, func() {
			a.buildTopNavMoreButton(p, keyPrefix, snapMemo, reduced)
		})
		a.buildTopNavEditControls(p, keyPrefix, editModeFn, topEditP, reduced)
	})
}

func (a *view) buildTopNavCapsuleItem(
	p theme.Palette, palSig *ui.Signal[theme.Palette], keyPrefix string, idx int,
	item sidebarShortcutItem, snapMemo *ui.Memo[*topNavSnap], editP ui.Reader[float32], reduced bool,
) {
	st := &a.SessionList.Shortcuts
	itemKey, radius := keyPrefix+"topnav-"+item.ID, topNavItemHeight/2
	expandedW, labelWrapMaxW := topNavExpandedWidth(item.Title), topNavLabelWrapWidth(item.Title)

	activeFn := func() bool { return snapMemo.Get().displayActiveID == item.ID }
	editModeFn := func() bool { return snapMemo.Get().editMode }
	canDragFn := func() bool { return snapMemo.Get().canDragAny && !item.Locked }
	isDragging := func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return st.TopNavDrag.Started }

	ui.Show(func() bool {
		return canDragFn() && isDragging() && st.TopNavDrag.To == idx && st.TopNavDrag.From > idx
	}, func() { drawTopNavVerticalDropLine(keyPrefix+"tn-drop-before-"+item.ID, p.Accent) })

	expand := anim.AnimateToOrJump(func() float32 {
		if activeFn() {
			return 1
		}
		return 0
	}, topNavCapsuleSpring, func() bool { return reduced })

	hoveredSig, pressedSig, chargeSig := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal[float32](0)
	activeBg := p.Ink.Alpha(theme.Lerp(0.075, 0.12, p.DarkMix))
	activeHoverBg := p.Ink.Alpha(theme.Lerp(0.105, 0.155, p.DarkMix))
	editIdleBg := p.Ink.Alpha(theme.Lerp(0.035, 0.055, p.DarkMix))

	bgAnim := theme.AnimateColorTo(palSig, func() s.Color {
		act, hov, prs, ed := activeFn(), hoveredSig.Get(), pressedSig.Get(), editModeFn()
		switch {
		case prs:
			return p.Elevated
		case act && hov:
			return activeHoverBg
		case act:
			return activeBg
		case hov:
			return p.CardHover
		case ed && !item.Locked:
			return editIdleBg
		default:
			return s.Transparent
		}
	}, topNavColorAnim)
	fgAnim := func(idle s.Color) *ui.AnimatedColor {
		return theme.AnimateColorTo(palSig, func() s.Color {
			if activeFn() || hoveredSig.Get() || pressedSig.Get() {
				return p.Ink
			}
			return idle
		}, topNavColorAnim)
	}
	iconFgAnim, textFgAnim := fgAnim(p.Icon), fgAnim(p.InkMuted)

	var slot ui.Element
	slot = ui.Box().Key(itemKey).Style(
		s.Height(topNavItemHeight), s.Radius(radius), s.NoShrink(true),
		s.Width(func() s.Length { return s.Px(topNavIconWidth + (expandedW-topNavIconWidth)*clamp01(expand.Get())) }),
		s.Background(bgAnim.Get),
		s.Opacity(func() float32 {
			if canDragFn() && isDragging() && st.TopNavDrag.ItemID == item.ID {
				return 0.42
			}
			return 1
		}),
		s.Dynamic(func() s.Attr {
			if editModeFn() && !item.Locked && !activeFn() {
				return s.Of(s.BorderWidth(1), s.BorderColor(p.LineSoft))
			}
			return s.Attr{}
		}),
	)
	slot.OnHover(func(in bool) { hoveredSig.Set(in) })
	slot.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.W > 0 {
			if st.TopNavRects == nil {
				st.TopNavRects = map[string]ui.Rect{}
			}
			st.TopNavRects[item.ID] = r
		}
	})
	slot.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if prog := chargeSig.Peek(); prog > 0.01 {
			drawLongPressChargeOverlay(painter, r, prog, p.Accent)
		}
	})

	slot.Children(func() {
		btn := ui.ButtonBase().Key(itemKey+"-btn").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Radius(radius), s.Cursor(s.CursorPointer),
		).Label(item.Title)
		if !ui.Untrack(activeFn) {
			theme.AttachTooltip(btn, item.Tooltip, theme.TooltipBottom)
		}
		theme.ApplyPressMotion(btn, reduced)

		consumeGesture := a.bindNavItemGesture(btn, navGestureSpec{
			Slot: state.SidebarNavSlotTopBar, ItemID: item.ID, Title: item.Title, Horizontal: true,
			CanDrag: func() bool { return snapMemo.Peek().canDragAny && !item.Locked },
			Index:   func() int { return idx },
			IDs:     func() []string { return snapMemo.Peek().visibleIDs },
			Host:    func() ui.Element { return slot },
			Charge:  chargeSig,
			ClampDropTo: func(ids []string, to int) int {
				if to == 0 && len(ids) > 0 && ids[0] == state.SidebarTopNavHome {
					return 1
				}
				return to
			},
			OnRightClick: func(_ ui.Point) { a.openTopNavContextMenu(slot, item.ID, item.Title) },
			OnLongPress:  func() { a.enterTopNavEditMode(true) },
			OnReorder: func(ids []string, from, to int) {
				if a.Prefs.MoveSidebarTopNav(ids, from, to) {
					a.SavePreferences()
				}
			},
		})
		btn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 {
				pressedSig.Set(true)
			} else if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
				pressedSig.Set(false)
			}
		})

		// 固定 9px 左边距 + 16px 图标：无论激活与否，首图标中心恒与下方列表图标垂直一线对齐，0px 水平抖动。
		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 0, 0, 9), s.Align(s.Center)).Children(func() {
				ui.Box().Key(itemKey+"-ic-box").Style(
					s.Width(16), s.Height(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center),
					s.TextColor(iconFgAnim.Get),
				).Children(func() {
					kit.AnimatedIcon(itemKey+"-ic", item.Icon, 15.5, s.Color{}, func() bool {
						return hoveredSig.Get() && !isDragging()
					}, reduced)
				})
				ui.Show(func() bool { return labelWrapMaxW*clamp01(expand.Get()) > 1 }, func() {
					ui.Row().Key(itemKey+"-label-wrap").Style(
						s.Height(topNavItemHeight), s.Padding(0, 10, 0, 5), s.Align(s.Center), s.Overflow(s.Clip),
						s.Width(func() s.Length { return s.Px(max(float32(0), labelWrapMaxW*clamp01(expand.Get()))) }),
						ui.LiveOpacity(func() float32 { return clamp01((clamp01(expand.Get()) - 0.22) / 0.78) }),
						ui.LivePose(func() s.Transform {
							ev := clamp01(expand.Get())
							if ev >= 0.995 {
								return s.Transform{}
							}
							return s.Transform{X: -4 * (1 - ev)}
						}),
					).Children(func() {
						ui.Text(item.Title).Style(
							s.FontSize(13), s.FontWeight(theme.WeightMedium), s.TextColor(textFgAnim.Get),
							s.SingleLine(true), s.MinWidth(0),
						)
					})
				})
			})
		})
		btn.OnClick(func() {
			if !consumeGesture() {
				a.activateNavItem(item.ID)
			}
		})

		if item.BadgeCount > 0 {
			dotColor := p.Danger
			if !item.BadgeDanger {
				dotColor = p.Accent
			}
			ui.Show(func() bool { return !(editModeFn() && !item.Locked) }, func() {
				ui.Box().Key(itemKey+"-dot").Style(
					s.Position(s.Absolute), s.Right(5), s.Top(4), s.Width(6), s.Height(6), s.Radius(3),
					s.Background(dotColor), s.BorderWidth(1), s.BorderColor(p.WindowBg),
				).IgnoreInput(true)
			})
		}

		// 编辑态非 home 项外角高对比度移除圆钮，同频弹性缩放进退场且外推不擦挡图标本体。
		if !item.Locked {
			ui.Show(func() bool { return editP.Get() > 0.04 && !isDragging() }, func() {
				rmBtn := ui.ButtonBase().Key(itemKey+"-rm").Style(
					s.Position(s.Absolute), s.Right(-4), s.Top(-4), s.Width(14), s.Height(14), s.Radius(7),
					s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer),
					s.Background(p.Ink.Alpha(theme.Lerp(0.76, 0.86, p.DarkMix))), s.TextColor(p.WindowBg),
					s.BorderWidth(1), s.BorderColor(p.WindowBg),
					s.Hover(s.Background(p.Danger), s.TextColor(p.OnAccent)),
					s.Pressed(s.Background(p.Danger), s.TextColor(p.OnAccent)),
					theme.HoverAttr(p.Animating), ui.LiveOpacity(editP.Get),
					ui.LivePose(func() s.Transform {
						ep := editP.Get()
						if ep >= 0.995 {
							return s.Transform{}
						}
						return s.Transform{Scale: 0.55 + 0.45*ep}
					}),
				).Label("从顶部导航移出 " + item.Title).IgnoreInput(func() bool { return !editModeFn() })
				rmBtn.Children(func() { ui.Icon(icons.Close).Style(s.Width(8.5), s.Height(8.5)) })
				rmBtn.OnClick(func() {
					a.Prefs.ToggleSidebarTopNav(item.ID)
					a.SavePreferences()
					a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
				})
			})
		}
	})

	ui.Show(func() bool {
		return canDragFn() && isDragging() && st.TopNavDrag.To == idx && st.TopNavDrag.From < idx
	}, func() { drawTopNavVerticalDropLine(keyPrefix+"tn-drop-after-"+item.ID, p.Accent) })
}

func (a *view) buildTopNavMoreButton(p theme.Palette, keyPrefix string, snapMemo *ui.Memo[*topNavSnap], reduced bool) {
	st := &a.SessionList.Shortcuts
	btnKey, radius := keyPrefix+"topnav-more", topNavItemHeight/2
	activeBg := p.Ink.Alpha(theme.Lerp(0.075, 0.12, p.DarkMix))

	moreState := func() (activeTitle string, badgeSum int, active bool) {
		_ = a.Signals.Watch(kit.DomainOverlays)
		activeTitle, badgeSum = overflowHasActiveAndBadge(snapMemo.Get().overflow, a.isTopNavItemActive)
		return activeTitle, badgeSum, activeTitle != "" || st.TopMoreOpen
	}
	initTitle := ui.Untrack(func() string {
		t, _ := overflowHasActiveAndBadge(snapMemo.Peek().overflow, a.isTopNavItemActive)
		return t
	})
	tip := "更多导航入口"
	if initTitle != "" {
		tip = "更多导航入口 · 当前：" + initTitle
	}

	var shell ui.Element
	shell = ui.Box().Key(btnKey).Style(
		s.Width(topNavIconWidth), s.Height(topNavItemHeight), s.Radius(radius), s.NoShrink(true),
		s.Background(func() s.Color {
			if _, _, act := moreState(); act {
				return activeBg
			}
			return s.Transparent
		}),
		s.Hover(s.Background(p.CardHover)), s.Pressed(s.Background(p.Elevated)),
		theme.HoverAttr(p.Animating),
	).Ref(&st.TopMoreHandle)

	shell.Children(func() {
		btn := ui.ButtonBase().Key(btnKey+"-btn").Group().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Radius(radius), s.Cursor(s.CursorPointer),
			s.Justify(s.Center), s.Align(s.Center),
			s.TextColor(func() s.Color {
				if _, _, act := moreState(); act {
					return p.Ink
				}
				return p.Icon
			}),
			s.Hover(s.TextColor(p.Ink)), s.Pressed(s.TextColor(p.Ink)),
		).Label("更多顶部导航")
		theme.AttachTooltip(btn, tip, theme.TooltipBottom)
		theme.ApplyPressMotion(btn, reduced)
		btn.Children(func() { kit.AnimatedIconGroup(btnKey+"-ic", icons.MoreHorizontal, 15.5, s.Color{}, reduced) })
		btn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 1 {
				a.openTopNavContextMenu(shell, "", "")
			}
		})
		btn.OnClick(a.toggleTopNavMore)

		ui.Show(func() bool {
			activeTitle, badgeSum, _ := moreState()
			return badgeSum > 0 || activeTitle != ""
		}, func() {
			ui.Box().Key(btnKey+"-dot").Style(
				s.Position(s.Absolute), s.Right(5), s.Top(4), s.Width(6), s.Height(6), s.Radius(3),
				s.Background(func() s.Color {
					if _, badgeSum, _ := moreState(); badgeSum > 0 {
						return p.Danger
					}
					return p.Accent
				}),
				s.BorderWidth(1), s.BorderColor(p.WindowBg),
			).IgnoreInput(true)
		})
	})
}
