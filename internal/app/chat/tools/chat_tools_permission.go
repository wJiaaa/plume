// chat_tools_permission.go 渲染单对话权限切换胶囊、极简三档下拉菜单与按作用域隔离的完全访问确认回调。
package tools

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PermissionMenuWidth 定义权限模式弹出菜单的标准宽度，使中文三档说明在常规窗宽下单行完整呈现，窄窗下仍可自动折行不截断。
const PermissionMenuWidth float32 = 360

// PermissionModeLabelFor 返回指定权限档位在当前语言下的展示名称（ask / auto / bypass）。
func PermissionModeLabelFor(m locales.Messages, mode agent.PermissionMode) string {
	switch approval.NormalizeMode(mode) {
	case agent.PermissionAsk:
		return m.SettingsPermissionAsk()
	case agent.PermissionBypass:
		return m.SettingsPermissionFull()
	}
	return m.SettingsPermissionAuto()
}

func permissionModeDescFor(m locales.Messages, mode agent.PermissionMode) string {
	switch approval.NormalizeMode(mode) {
	case agent.PermissionAsk:
		return m.PermAskDetail()
	case agent.PermissionBypass:
		return m.PermFullDetail()
	}
	return m.PermAutoDetail()
}

func permissionMenuIcon(mode agent.PermissionMode) *ui.SVG {
	switch approval.NormalizeMode(mode) {
	case agent.PermissionAsk:
		return icons.Hand
	case agent.PermissionBypass:
		return icons.CircleAlert
	}
	return icons.SquareTerminal
}

// buildPermissionTriggerFor 为指定 ChatPane 渲染按会话生效的权限切换触发器；
// 保持透明无边框极简外观，仅在完全访问态下将图标与文字切换为 Danger 警示色。
func (a *view) buildPermissionTriggerFor(iconOnly bool, cp *state.ChatPane) {
	c, pal, hoveredSig := ui.Current(), theme.Reader(), ui.NewSignal(false)
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	type permSnap struct {
		eff                         agent.PermissionMode
		tightened, menuOpen, saving bool
	}
	win := a.app.WindowForPane(cp)
	ps := win.EnsurePane(cp)
	paneSig := ps.PaneSignals()
	snapMemo := ui.NewMemo(func() permSnap {
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		_, _ = a.app.Signals.Watch(kit.DomainChat), a.app.Signals.Watch(kit.DomainComposer)
		sid := a.paneSessionID(cp)
		eff, tightened, _ := a.effectivePermissionForSession(sid)
		menuOpen := paneSig != nil && paneSig.PermOpen.Get()
		return permSnap{eff: eff, tightened: tightened, menuOpen: menuOpen, saving: a.sessionPermEntry(sid).Saving}
	})
	activeHover := ui.NewMemo(func() bool { return snapMemo.Get().menuOpen || hoveredSig.Get() })
	iconKindMemo := ui.NewMemo(func() *ui.SVG {
		if sn := snapMemo.Get(); sn.tightened {
			return icons.FolderLock
		} else if sn.eff == agent.PermissionBypass {
			return icons.ShieldAlert
		}
		return icons.Shield
	})
	permFg := func(useHover bool, normal func(theme.Palette) s.Color) func() s.Color {
		return func() s.Color {
			cur := pal.Get()
			if snapMemo.Get().eff == agent.PermissionBypass {
				return cur.Danger
			}
			if useHover && activeHover.Get() {
				return cur.Ink
			}
			return normal(cur)
		}
	}
	spec := primitive.ClickableBoxSpec{
		Key:    paneScopedKey(cp, "composer-perm-btn"),
		Tone:   primitive.ToneBare,
		Radius: primitive.RadiusBtn,
		Height: 28,
		Label: func() string {
			m := readMsgs()
			return m.PermTriggerLabel(PermissionModeLabelFor(m, snapMemo.Get().eff))
		},
		Tooltip: func() string {
			m, sn := readMsgs(), snapMemo.Get()
			if lbl := PermissionModeLabelFor(m, sn.eff); sn.tightened {
				return m.PermRestrictedTooltip(lbl)
			} else {
				return lbl
			}
		},
		OnHover: hoveredSig.Set,
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				cur, sn, bg := pal.Get(), snapMemo.Get(), s.Transparent
				if sn.menuOpen || hoveredSig.Get() {
					if bg = cur.CardHover; sn.eff == agent.PermissionBypass {
						bg = cur.Danger.Alpha(0.10)
					}
				}
				return s.Of(s.Background(bg), theme.HoverAttr(cur.Animating))
			}),
		},
		OnClick: func() {
			if ps == nil {
				return
			}
			open := !snapMemo.Peek().menuOpen
			// 因为左右分屏与独立副窗权限菜单按窗格隔离，所以仅关闭本窗格旧弹层，绝不误关兄弟窗格或他窗。
			ps.CloseTransientPopovers()
			ps.PermOpen = open
			if open {
				win.SetAnchorPane(cp)
			} else if win != nil && win.AnchorPaneID == ps.PaneID {
				win.ClearAnchorPane()
			}
			ps.SyncPermSignals()
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Box().Style(s.TextColor(permFg(true, func(cur theme.Palette) s.Color { return cur.Icon })), s.NoShrink(true)).Children(func() {
				ui.DynamicOn(iconKindMemo.Get, func(icon *ui.SVG) {
					kit.AnimatedIcon(paneScopedKey(cp, "composer-perm-ico"), icon, 14, s.Color{}, activeHover)
				})
			})
			if !iconOnly {
				ui.Text(func() string {
					m, sn := readMsgs(), snapMemo.Get()
					if sn.saving {
						return m.PermSavingBadge()
					}
					return PermissionModeLabelFor(m, sn.eff)
				}).Style(
					s.FontSize(theme.FontControl),
					s.TextColor(permFg(true, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					s.SingleLine(true),
				)
				kit.DropdownChevron(
					paneScopedKey(cp, "composer-perm-chev"),
					func() bool { return snapMemo.Get().menuOpen },
					12,
					permFg(false, func(cur theme.Palette) s.Color { return cur.IconMuted }),
				)
			}
		},
	}
	if iconOnly {
		spec.Width, spec.Justify = 28, s.Center
	} else {
		spec.Padding, spec.Gap = s.Padding(0, 7), 4
	}
	btn := primitive.ClickableBox(spec)
	if cp != nil {
		cp.PermBtnHandle = btn
	}
}

// buildPermissionMenuFor 为指定窗口与持久窗格作用域渲染单区三档权限弹出菜单：
// 视觉保持极简三档清单，底层切换仅写入当前会话权限（绝不改写全局默认）。
func (a *view) buildPermissionMenuFor(win *state.WindowScope, ps *state.PaneScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if ps == nil && win != nil {
		ps = win.ActivePaneScope()
	}
	if win == nil || ps == nil {
		return
	}
	pal, paneSig := theme.Reader(), ps.PaneSignals()
	win.WatchOverlaysDomainBridge()
	overlay.PopoverHost(paneSig.PermOpen.Get, func() {
		c := ui.Current()
		targetPane := ps.Pane
		if targetPane == nil {
			targetPane = win.AnchorPane()
		}
		sid := a.paneSessionID(targetPane)
		closeMenu := func() {
			ps.PermOpen = false
			if win.AnchorPaneID == ps.PaneID {
				win.ClearAnchorPane()
			}
			ps.SyncPermSignals()
		}
		readPerm := func() (eff, selected agent.PermissionMode, tightened bool, warnings []string) {
			eff, tightened, warnings = a.effectivePermissionForSession(sid)
			selected = a.sessionPermEntry(sid).Choice
			if selected == "" {
				selected = eff
			}
			return eff, selected, tightened, warnings
		}
		type permInitSnap struct {
			tightened bool
			warnings  []string
		}
		initPerm := ui.Untrack(func() permInitSnap {
			_, _, t, w := readPerm()
			return permInitSnap{tightened: t, warnings: w}
		})
		opts := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionBypass}
		anchorBtn := ps.AnchorButtonHandle(func(cp *state.ChatPane) ui.Element { return cp.PermBtnHandle })
		overlay.Popover(overlay.PopoverSpec{
			Key: ps.ScopedOverlayKey("permission-menu"), Anchor: anchorBtn, Column: ps.PaneHandle(),
			Placement: overlay.PlacementTop, Align: overlay.AlignEnd, Width: PermissionMenuWidth,
			Role: ui.RoleMenu, Label: locales.PermMenuLabel, OnClose: closeMenu,
			Body: func(_ ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					overlay.MenuSection("", locales.PermSectionTitle, 4)
					if initPerm.tightened {
						ui.Row().Style(
							s.Width(s.Fill), s.Padding(6, 10), s.Gap(6), s.Align(s.Start),
							s.Radius(overlay.PopoverRowRadius()),
							s.Background(s.Palette.Surface),
						).Children(func() {
							ui.Icon(icons.FolderLock).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
							ui.Text(func() string {
								m := locales.In(c.Locale())
								eff, _, _, _ := readPerm()
								return m.PermProjectConstraintNote(PermissionModeLabelFor(m, eff))
							}).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
						})
					}
					for _, opt := range opts {
						mode := opt
						overlay.MenuItem(overlay.MenuItemSpec{
							Key: "perm-opt-" + string(mode), Icon: permissionMenuIcon(mode), IconSize: 14, IconSlotWidth: -1,
							Title:             func() string { return PermissionModeLabelFor(locales.In(c.Locale()), mode) },
							Subtitle:          func() string { return permissionModeDescFor(locales.In(c.Locale()), mode) },
							MultilineSubtitle: true, TitleSize: 13.5, ReserveCheckSlot: true, Danger: mode == agent.PermissionBypass,
							Selected: func() bool {
								_, sel, _, _ := readPerm()
								return mode == sel
							},
							OnClick: func() {
								closeMenu()
								a.requestSessionPermissionChangeFor(win, ps.PaneID, sid, mode)
							},
						})
					}
					if len(initPerm.warnings) > 0 {
						ui.Column().Style(s.Width(s.Fill), s.Padding(6, 10, 4, 10), s.Gap(2), s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(pal))).Children(func() {
							ui.Text(initPerm.warnings[0]).Style(s.FontSize(11.5), s.TextColor(s.Palette.Warning))
						})
					}
				})
			},
		})
	})
}

func (a *view) requestPermissionModeChange(mode agent.PermissionMode) {
	win := a.app.CurrentWindow()
	paneID := ""
	if cp := win.AnchorPane(); cp != nil {
		paneID = cp.ID
	}
	a.requestSessionPermissionChangeFor(win, paneID, win.AnchorSessionID(), mode)
}

func (a *view) requestSessionPermissionChangeFor(win *state.WindowScope, paneID, sid string, mode agent.PermissionMode) {
	mode = approval.NormalizeMode(mode)
	if sid == "" {
		sid = a.app.ActiveSessionID()
	}
	eff, _, _ := a.effectivePermissionForSession(sid)
	if a.sessionPermEntry(sid).Choice == mode && eff == mode {
		return
	}
	if mode == agent.PermissionBypass && eff != agent.PermissionBypass {
		if win == nil {
			win = a.app.MainWindow()
		}
		win.OpenSessionBypassConfirm(paneID, sid)
		a.app.Signals.Notify(kit.DomainOverlays)
		return
	}
	a.applySessionPermission(sid, mode)
}

func (a *view) confirmEnableBypassFor(win *state.WindowScope, expectedGen uint64) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}
	claimed, ok := win.TakeBypassConfirm(expectedGen)
	if !ok || claimed == nil {
		return
	}
	a.app.Signals.Notify(kit.DomainOverlays)
	if claimed.IsGlobal {
		a.applyDefaultPermission(agent.PermissionBypass)
		a.app.PushToast(ui.Toast{Title: locales.PermBypassGlobalEnabledToast()})
		return
	}
	sid := claimed.TargetSessionID
	if sid == "" {
		sid = a.app.ActiveSessionID()
	}
	a.applySessionPermission(sid, agent.PermissionBypass)
	a.app.PushToast(ui.Toast{Title: locales.PermBypassSessionEnabledToast()})
}

func (a *view) applySessionPermission(sid string, choice agent.PermissionMode) {
	if choice != "" {
		choice = approval.NormalizeMode(choice)
	}
	if a.host.SetSessionPermission != nil {
		a.host.SetSessionPermission(sid, choice)
		return
	}
	// 独立 UI 测试未注入壳层持久化回调时，直接维护主线程投影以保持交互闭环。
	if strings.TrimSpace(sid) == "" {
		a.app.AgentRuntime.Workflow.SetDraftPerm(choice)
	} else {
		a.app.AgentRuntime.Workflow.BeginSessionPermChange(sid, choice, false)
	}
	if cwd := a.app.SessionCWD(sid); cwd != "" && a.host.RefreshProjectConfigFor != nil {
		a.host.RefreshProjectConfigFor(cwd)
	}
	a.app.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
}

func (a *view) applyDefaultPermission(mode agent.PermissionMode) {
	mode = approval.NormalizeMode(mode)
	if a.host.SetDefaultPermission != nil {
		a.host.SetDefaultPermission(mode)
		return
	}
	a.app.Prefs.SetPermissionMode(string(mode))
	a.app.SavePreferences()
	if sid := a.app.ActiveSessionID(); sid != "" {
		if cwd := a.app.SessionCWD(sid); cwd != "" && a.host.RefreshProjectConfigFor != nil {
			a.host.RefreshProjectConfigFor(cwd)
		}
	}
	a.app.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
}

func (a *view) sessionPermEntry(sid string) statewf.SessionPermEntry {
	if strings.TrimSpace(sid) == "" {
		return a.app.AgentRuntime.Workflow.DraftPerm()
	}
	if entry, ok := a.app.AgentRuntime.Workflow.SessionPerm(sid); ok {
		return entry
	}
	return statewf.SessionPermEntry{}
}

func (a *view) effectivePermissionForSession(sid string) (agent.PermissionMode, bool, []string) {
	if a.host.EffectivePermission != nil {
		return a.host.EffectivePermission(sid)
	}
	if entry := a.sessionPermEntry(sid); entry.Choice != "" {
		return approval.NormalizeMode(entry.Choice), false, nil
	}
	return a.app.Prefs.ResolvedPermissionMode(), false, nil
}
