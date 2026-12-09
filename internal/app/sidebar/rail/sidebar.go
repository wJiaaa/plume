// sidebar.go 负责侧栏顶部「新对话」行、左下角底栏（设置、通知、换肤工坊与更新）与两级透明吸顶槽渲染。
package rail

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// newChatRow 渲染侧栏顶部柔和轻底「新对话」主操作行，对齐极简工作台胶囊按钮风格。
func (a *view) newChatRow() {
	c := ui.Current()
	r := theme.Reader()
	reduced := a.ReduceMotion() || r.Peek().Reduced
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })

	chargeSig := ui.NewSignal[float32](0)
	var row ui.Element
	row = ui.ButtonBase().Key("btn-new-chat").Group().Style(
		s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Cursor(s.CursorPointer),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			baseBg := cur.Ink.Alpha(theme.Lerp(0.045, 0.06, cur.DarkMix))
			hoverBg := cur.Ink.Alpha(theme.Lerp(0.08, 0.11, cur.DarkMix))
			return s.Of(
				s.Radius(cur.RBtn), s.Background(baseBg), s.TextColor(cur.Ink),
				s.Hover(s.Background(hoverBg)), s.Pressed(s.Background(cur.Elevated)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Label(func() string { return locales.In(c.Locale()).MenuNewChat() })
	theme.AttachTooltip(row, func() string { return locales.In(c.Locale()).SidebarNewChatTooltip(kit.ShortcutLabel("N")) }, theme.TooltipBottom)
	theme.ApplyPressMotion(row, reduced)
	row.DrawOver(func(painter *ui.Painter, rect ui.Rect) {
		if prog := chargeSig.Peek(); prog > 0.01 {
			cur := r.Peek()
			drawLongPressRingOverlay(painter, rect, cur.RBtn, prog, cur.Accent)
		}
	})
	theme.RepaintOn(row, r)
	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			kit.AnimatedIconGroup("btn-new-chat-plus", icons.Plus, 15, s.Color{}, reduced)
			ui.Text(func() string { return locales.In(c.Locale()).MenuNewChat() }).
				Style(s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.SingleLine(true))
		})
	})

	consumeGesture := a.bindNavItemGesture(row, navGestureSpec{
		Slot:         state.SidebarNavSlotShortcutList,
		ItemID:       shortcutLongPressNewChat,
		Host:         func() ui.Element { return row },
		Charge:       chargeSig,
		OnRightClick: func(pt ui.Point) { a.openShortcutContextMenuAt(pt, "", "") },
		OnLongPress:  func() { a.openUnifiedNavCustomizer(false) },
	})
	row.OnClick(func() {
		if consumeGesture() {
			return
		}
		a.SessionList.Shortcuts.ExitAllEditModes()
		a.LeavePluginRailPage()
		a.AgentRuntime.LeaveExtensions()
		sidebarext.SyncRailNavState(&a.AgentRuntime.SidebarNav)
		a.openLooseNewChat()
		if winW := c.Size().Peek().Width; winW > 0 && winW < kit.CompactWindowWidth {
			a.SidebarOpen = false
		}
		a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays, kit.DomainLayout)
	})
}

// openLooseNewChat 清空先前选中的项目并打开无项目自由新对话。
func (a *view) openLooseNewChat() {
	if a.Prefs.SelectedProjectID != "" && a.host.Projects != nil {
		projects.SelectWorkspaceProject(a.App, a.host.Projects, "")
		return
	}
	if a.Prefs.SelectedProjectID != "" {
		a.Prefs.SelectedProjectID = ""
		a.SavePreferences()
	}
	if a.host.OpenSession != nil {
		a.host.OpenSession("")
	}
}

// settingsFooterRow 渲染固定置底在侧栏左下角的「设置」主行与右侧轻量工具按钮（更新、换肤工坊悬停快切与通知中心）。
func (a *view) settingsFooterRow(keyPrefix string) {
	c := ui.Current()
	r := theme.Reader()
	reduced := a.ReduceMotion() || r.Peek().Reduced
	ui.Row().Key(keyPrefix+"sidebar-footer-row").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
		isActive := func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainSettings)
			return a.Settings.SettingsOpen
		}
		row := ui.ButtonBase().Key(keyPrefix+"btn-settings").Group().Style(
			s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 10), s.Cursor(s.CursorPointer),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				bg, fg := s.Transparent, cur.InkMuted
				if isActive() {
					bg, fg = cur.CardHover, cur.Ink
				}
				return s.Of(
					s.Radius(cur.RBtn), s.Background(bg), s.TextColor(fg),
					s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
					s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		).Label(func() string { return locales.In(c.Locale()).SettingsTitle() })
		theme.AttachTooltip(row, func() string { return locales.In(c.Locale()).RailSettingsTooltip(kit.ShortcutLabel(",")) }, theme.TooltipRight)
		theme.ApplyPressMotion(row, reduced)
		row.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(
					s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						fg := cur.Icon
						if isActive() {
							fg = cur.Ink
						}
						return s.Of(s.TextColor(fg), s.GroupHover(s.TextColor(cur.Ink)), s.GroupPressed(s.TextColor(cur.Ink)))
					}),
				).Children(func() { kit.AnimatedIconGroup(keyPrefix+"btn-settings-cog", icons.Settings, 15.5, s.Color{}, reduced) })
				ui.Text(func() string { return locales.In(c.Locale()).SettingsTitle() }).Style(s.FontSize(13.5), s.FontWeight(theme.WeightRegular), s.SingleLine(true))
			})
		})
		row.OnClick(func() {
			a.CloseTransientPopovers()
			a.Overlays.CmdKOpen = false
			a.SkinStudio.DialogOpen = false
			a.Settings.SettingsOpen = true
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings, kit.DomainSidebar)
		})

		ui.Show(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainSidebar)
			return a.host.HasUpdateIndicator != nil && a.host.HasUpdateIndicator()
		}, func() { a.buildFooterUpdateButton(r, keyPrefix) })
		a.buildFooterNotifyButton(r, keyPrefix)
		a.buildFooterSkinButton(r, keyPrefix)
	})
}

func (a *view) buildFooterIconButton(r ui.Reader[theme.Palette], key string, label func() string, activeFn func() bool, ref *ui.Element) ui.Element {
	return ui.ButtonBase().Key(key).Group().Style(
		s.Width(30), s.Height(30), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			bg, fg := s.Transparent, cur.Icon
			if activeFn() {
				bg, fg = cur.CardHover, cur.Ink
			}
			return s.Of(
				s.Radius(cur.RBtn), s.Background(bg), s.TextColor(fg),
				s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
				s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Label(label).Ref(ref)
}

func (a *view) buildFooterSkinButton(r ui.Reader[theme.Palette], keyPrefix string) {
	c := ui.Current()
	reduced := a.ReduceMotion() || r.Peek().Reduced
	skinBtn := a.buildFooterIconButton(r, keyPrefix+"footer-skin-studio", func() string { return locales.In(c.Locale()).SkinStudioTitle() }, func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.DialogOpen || a.SkinStudio.QuickPopoverOpen
	}, &a.SkinStudio.RailBtnHandle)
	theme.ApplyPressMotion(skinBtn, reduced)
	skinBtn.Children(func() {
		kit.AnimatedIconGroup(keyPrefix+"footer-skin-studio-anim", icons.Palette, 15.5, s.Color{}, reduced)
	})
	skinBtn.OnHover(func(in bool) {
		a.SkinStudio.RailHovered = in
		a.Signals.Notify(kit.DomainOverlays)
	})
	skinBtn.OnPress(func(down bool) {
		if down {
			a.SkinStudio.RailHovered = false
			a.Signals.Notify(kit.DomainOverlays)
		}
	})
	skinBtn.OnClick(func() {
		if a.host.OpenSkinStudio != nil {
			a.host.OpenSkinStudio()
		}
	})
}

func (a *view) buildFooterNotifyButton(r ui.Reader[theme.Palette], keyPrefix string) {
	c := ui.Current()
	reduced := a.ReduceMotion() || r.Peek().Reduced
	unreadFn := func() int {
		_ = a.Signals.Watch(kit.DomainOverlays)
		if a.host.UnreadNotificationCount != nil {
			return a.host.UnreadNotificationCount()
		}
		return 0
	}
	tipFn := func() string {
		curM := locales.In(c.Locale())
		if n := unreadFn(); n > 0 {
			return curM.RailNotificationsUnread(n)
		}
		return curM.RailNotifications()
	}
	button := a.buildFooterIconButton(r, keyPrefix+"footer-notify", func() string { return locales.In(c.Locale()).RailNotifications() }, func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.NotifyMenuOpen
	}, &a.Overlays.NotifyBtnHandle)
	theme.AttachTooltip(button, tipFn, theme.TooltipTop)
	theme.ApplyPressMotion(button, reduced)
	button.Children(func() {
		kit.AnimatedIconGroup(keyPrefix+"footer-notify-icon", icons.Bell, 15.5, s.Color{}, reduced)
		ui.Show(func() bool { return unreadFn() > 0 }, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Right(4), s.Top(4),
				s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
			)
		})
	})
	button.OnClick(func() {
		a.toggleDebouncedOverlay(&a.Overlays.NotifyMenuOpen, &a.Overlays.NotifyClosedAt, nil)
	})
}

// buildSidebarStickyOverlay 在 ScrollView 硬件 ClipInset 裁剪区之外渲染全透明两级独立吸顶槽。
func (a *view) buildSidebarStickyOverlay(sticky *anim.TwoLevelStickyController, m locales.Messages, keyPrefix string, stickyBg s.Color, vibrantOuter ui.Reader[bool]) {
	c := ui.Current()
	r := theme.Reader()
	isDrawer := keyPrefix == "drawer-"
	liveStickyBg := func() s.Color {
		cur := r.Peek()
		if isDrawer {
			return cur.SidebarSurface
		}
		if stickyBg.IsSet() {
			return cur.WindowBg
		}
		return stickyBg
	}
	opaqueFade := func() bool {
		bg := liveStickyBg()
		return bg.IsSet() && bg.A > 0 && (vibrantOuter == nil || !vibrantOuter.Get())
	}
	paintFade := func(key string, posAttr s.Attr, hSig *ui.Signal[float32], z int, angle float32) {
		ui.Show(func() bool { return opaqueFade() && hSig.Get() > 0.5 }, func() {
			box := ui.Box().Key(key).Style(
				s.Position(s.Absolute), posAttr, s.Left(0), s.Right(0), s.ZIndex(z),
				s.Height(func() s.Length { return s.Px(hSig.Get()) }),
			).IgnoreInput(true)
			box.Draw(func(painter *ui.Painter, rect ui.Rect) {
				painter.FillGradient(rect, anim.PlumeEdgeFadeGradient(liveStickyBg(), angle), 0)
			})
			theme.RepaintOn(box, r)
		})
	}
	paintFade(keyPrefix+"sidebar-scroll-fade-top", s.Top(func() s.Length { return s.Px(float32(math.Ceil(float64(sticky.TopClear.Get())))) }), sticky.TopFade, 20, 180)
	paintFade(keyPrefix+"sidebar-scroll-fade-bot", s.Bottom(0), sticky.BotFade, 20, 0)

	type l2StickyKey struct {
		projID string
		name   string
		count  int
		mark   sidebarsess.GroupActivityMark
		active int
		locale string
	}
	ui.Show(func() bool { return sticky.Pair.Get().L1ID != "" }, func() {
		outerH := func() float32 { pr := sticky.Pair.Get(); return pr.L1H + pr.L2H }
		outer := ui.Box().Key(keyPrefix+"sidebar-sticky-slot").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(10), s.Right(10), s.ZIndex(30), s.Overflow(s.Clip),
			s.Height(func() s.Length { return s.Px(outerH()) }),
		)
		outer.Children(func() {
			ui.Column().Key(keyPrefix+"sidebar-sticky-group").Style(
				s.Width(s.Fill),
				ui.LivePose(func() s.Transform {
					if py := float32(math.Round(float64(sticky.GroupPushY.Get()))); py != 0 {
						return s.Transform{Y: py}
					}
					return s.Transform{}
				}),
			).Children(func() {
				ui.DynamicOn(func() string { return sticky.Pair.Get().L1ID }, func(l1ID string) {
					a.buildStickyL1Header(sticky, l1ID, m, keyPrefix)
				})
				ui.Show(func() bool { return sticky.Pair.Get().L2ID != "" }, func() {
					l2Clip := ui.Box().Key(keyPrefix+"sidebar-sticky-l2-clip").Style(
						s.Width(s.Fill), s.Height(32), s.NoShrink(true), s.Overflow(s.Clip),
					)
					l2Clip.Children(func() {
						ui.Box().Key(keyPrefix+"sidebar-sticky-l2-mover").Style(
							s.Width(s.Fill),
							ui.LivePose(func() s.Transform {
								if py := float32(math.Round(float64(sticky.L2PushY.Get()))); py != 0 {
									return s.Transform{Y: py}
								}
								return s.Transform{}
							}),
						).Children(func() {
							ui.DynamicOn(func() l2StickyKey {
								_ = a.Signals.Watch(kit.DomainSidebar)
								_ = a.Signals.Watch(kit.DomainOverlays)
								pid := sticky.Pair.Get().L2ID
								if pid == "" {
									return l2StickyKey{}
								}
								proj, _ := a.FindProject(pid)
								if proj == nil {
									return l2StickyKey{}
								}
								list := sidebarsess.SidebarGroups(a.App, a.host.Sessions).ByProject[pid]
								mark, active := sidebarsess.GroupActivityOf(a.App, a.host.Sessions, list)
								return l2StickyKey{projID: pid, name: proj.Name, count: len(list), mark: mark, active: active, locale: c.Locale()}
							}, func(k l2StickyKey) {
								if k.projID == "" {
									return
								}
								proj, _ := a.FindProject(k.projID)
								if proj == nil {
									return
								}
								groups := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
								pid := proj.ID
								projects.BuildSidebarProjectStickyHeader(a.App, a.host.Projects, keyPrefix, *proj, groups.ByProject[pid], func() {
									if sidebarsess.IsSectionCollapsed(a.App, state.ProjectKeyPrefix+pid) {
										sticky.RevealCollapsed(true, pid)
									}
								})
							})
						})
						paintFade(keyPrefix+"sidebar-sticky-l2-fade", s.Top(0), sticky.L2TopFade, 2, 180)
					})
				})
			})
			paintFade(keyPrefix+"sidebar-sticky-outer-fade", s.Top(0), sticky.OuterTopFade, 2, 180)
		})
	})
}

func (a *view) buildStickyL1Header(sticky *anim.TwoLevelStickyController, l1ID string, m locales.Messages, keyPrefix string) {
	c := ui.Current()
	openFn := func(secKey string) func() bool {
		return func() bool {
			_ = a.Signals.Watch(kit.DomainSidebar)
			return !sidebarsess.IsSectionCollapsed(a.App, secKey)
		}
	}
	toggleL1 := func(secKey string) func() {
		return func() {
			sidebarsess.ToggleSectionCollapsed(a.App, secKey)
			if sidebarsess.IsSectionCollapsed(a.App, secKey) {
				sticky.RevealCollapsed(false, secKey)
			}
		}
	}
	switch l1ID {
	case state.SectionKeyPinned:
		a.sectionHeader(keyPrefix+"sticky-sec-pinned", func() string { return locales.In(c.Locale()).SidebarSectionPinned() }, true, nil, openFn(state.SectionKeyPinned), func() ([]session.Summary, int) {
			g := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
			return g.Pinned, len(g.Pinned)
		}, toggleL1(state.SectionKeyPinned), "", nil, nil)
	case state.SectionKeyProjects:
		a.sectionHeader(keyPrefix+"sticky-sec-projects", func() string { return locales.In(c.Locale()).SidebarSectionProjects() }, true, nil, openFn(state.SectionKeyProjects), func() ([]session.Summary, int) {
			g := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
			return g.AllProjectSessions, len(a.Projects)
		}, toggleL1(state.SectionKeyProjects), m.SidebarNewProject(), func() { projects.OpenProjectCreateDialog(a.App) }, func() { a.buildProjectSortAction(keyPrefix+"sticky-", m) })
	case state.SectionKeyRecent:
		a.sectionHeader(keyPrefix+"sticky-sec-recent", func() string { return locales.In(c.Locale()).SidebarSectionChats() }, true, nil, openFn(state.SectionKeyRecent), func() ([]session.Summary, int) {
			g := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
			return g.Loose, len(g.Loose)
		}, toggleL1(state.SectionKeyRecent), m.SidebarNewLooseChat(), a.openLooseNewChat, nil)
	}
}
