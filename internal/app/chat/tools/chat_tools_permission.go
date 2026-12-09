// chat_tools_permission.go 渲染工具权限模式切换触发器、下拉菜单与完全访问确认弹窗。
package tools

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func permissionModeLabel(mode agent.PermissionMode) string {
	return PermissionModeLabelFor(locales.In(i18n.Locale()), mode)
}
func PermissionModeLabelFor(m locales.Messages, mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return m.SettingsPermissionAsk()
	case agent.PermissionFull:
		return m.SettingsPermissionFull()
	default:
		return m.SettingsPermissionAuto()
	}
}
func permissionModeDesc(mode agent.PermissionMode) string {
	return permissionModeDescFor(locales.In(i18n.Locale()), mode)
}
func permissionModeDescFor(m locales.Messages, mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return m.PermAskDetail()
	case agent.PermissionFull:
		return m.PermFullDetail()
	default:
		return m.PermAutoDetail()
	}
}
func permissionMenuIcon(mode agent.PermissionMode) *ui.SVG {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return icons.Hand
	case agent.PermissionFull:
		return icons.CircleAlert
	default:
		return icons.SquareTerminal
	}
}

// buildPermissionTriggerFor 为指定 ChatPane 渲染按会话工作区生效的权限切换触发器（对齐 PermissionChip）。
func (a *view) buildPermissionTriggerFor(p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	m := locales.In(ui.Current().Locale())
	reduced, hoveredSig := a.ReduceMotion() || p.Reduced, ui.NewSignal(false)
	type permSnap struct {
		eff                 agent.PermissionMode
		tightened, menuOpen bool
	}
	snapMemo := ui.NewMemo(func() permSnap {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainChat)
		eff, tightened, _ := a.effectivePermissionForCWD(a.SessionCWD(paneSessionID(a.App, cp)))
		menuOpen := a.Overlays.PermMenuOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
		return permSnap{eff: eff, tightened: tightened, menuOpen: menuOpen}
	})

	attrs := []s.Attr{
		s.Radius(p.RBtn), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating),
		s.Dynamic(func() s.Attr {
			sn := snapMemo.Get()
			if sn.menuOpen || hoveredSig.Get() {
				if sn.eff == agent.PermissionFull {
					return s.Background(p.Danger.Alpha(0.10))
				}
				return s.Background(p.CardHover)
			}
			return s.Background(s.Transparent)
		}),
	}
	if iconOnly {
		attrs = append(attrs, s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center))
	} else {
		attrs = append(attrs, s.Height(28), s.Padding(0, 7), s.Gap(4), s.Align(s.Center))
	}

	btn := ui.ButtonBase().Key(paneScopedKey(cp, "composer-perm-btn")).Style(attrs...).
		Label(func() string { return m.PermTriggerLabel(PermissionModeLabelFor(m, snapMemo.Get().eff)) }).
		Tooltip(func() string {
			sn := snapMemo.Get()
			lbl := PermissionModeLabelFor(m, sn.eff)
			if sn.tightened {
				return m.PermRestrictedTooltip(lbl)
			}
			return lbl
		}).OnHover(hoveredSig.Set)
	if cp != nil {
		cp.PermBtnHandle = btn
	}
	if cp == nil || a.IsLegacyPrimaryPane(cp) {
		a.Overlays.PermBtnHandle = btn
	}

	activeHover := ui.NewMemo(func() bool { return snapMemo.Get().menuOpen || hoveredSig.Get() })
	btn.Children(func() {
		ui.Dynamic(func() {
			sn := snapMemo.Get()
			icon := icons.Shield
			if sn.eff == agent.PermissionFull {
				icon = icons.ShieldAlert
			} else if sn.tightened {
				icon = icons.FolderLock
			}
			iconFg, fg := p.Icon, p.InkMuted
			if activeHover.Get() {
				iconFg, fg = p.Ink, p.Ink
			}
			if sn.eff == agent.PermissionFull {
				iconFg, fg = p.Danger, p.Danger
			}
			kit.AnimatedIcon(paneScopedKey(cp, "composer-perm-ico"), icon, 14, iconFg, activeHover, reduced)
			if !iconOnly {
				ui.Text(PermissionModeLabelFor(m, sn.eff)).Style(s.FontSize(theme.FontControl), s.TextColor(fg), s.SingleLine(true))
			}
		})
		if !iconOnly {
			ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
				if snapMemo.Get().eff == agent.PermissionFull {
					return p.Danger
				}
				return p.IconMuted
			})).Children(func() {
				kit.DropdownChevron(paneScopedKey(cp, "composer-perm-chev"), func() bool { return snapMemo.Get().menuOpen }, 12, s.Color{}, reduced)
			})
		}
	})
	btn.OnClick(func() {
		open := !snapMemo.Peek().menuOpen
		a.CloseTransientPopovers()
		a.Overlays.PermMenuOpen = open
		if open {
			a.SetAnchorPane(cp)
		} else {
			a.ClearAnchorPane()
		}
		a.Signals.Notify(kit.DomainOverlays)
	})
}

// buildPermissionMenu 对齐旧 Plume PermissionPicker 弹出菜单，按来源窗格锚定列宽与按钮句柄。
func (a *view) buildPermissionMenu(p theme.Palette) {
	kit.PopoverHost(p, func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return a.Overlays.PermMenuOpen }, kit.PopoverHostOptions{}, func() {
		m := locales.In(ui.Current().Locale())
		sid := state.AnchorSessionID(a.App)
		eff, tightened, warnings := a.effectivePermissionForCWD(a.SessionCWD(sid))
		globalMode := a.Prefs.ResolvedPermissionMode()
		opts := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
		anchorBtn := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Element { return cp.PermBtnHandle }, a.Overlays.PermBtnHandle)
		anchorPaneID := a.Overlays.AnchorPaneID

		kit.Popover(p, kit.PopoverSpec{
			Key: "permission-menu", Anchor: anchorBtn, Column: state.AnchorPaneHandle(a.App),
			Placement: kit.PopoverTop, Align: kit.PopoverAlignEnd, Width: kit.PopoverWidthWide,
			Role: ui.RoleMenu, Label: m.PermMenuLabel(),
			OnClose: func() {
				a.Overlays.PermMenuOpen = false
				a.ClearAnchorPane()
				a.Signals.Notify(kit.DomainOverlays)
			},
			Body: func(_ ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					kit.PopoverMenuSectionLabel("", m.PermSectionTitle(), 4, p)
					if tightened {
						ui.Row().Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(6), s.Radius(kit.PopoverRowRadius(p)), s.Background(p.Card), s.Align(s.Start)).Children(func() {
							ui.Icon(icons.FolderLock).Style(s.Width(13), s.Height(13), s.TextColor(p.InkMuted), s.NoShrink(true))
							ui.Text(m.PermProjectConstraintNote(PermissionModeLabelFor(m, eff))).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
						})
					}
					for _, opt := range opts {
						mode := opt
						kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
							Key: "perm-opt-" + string(mode), Icon: permissionMenuIcon(mode), IconSize: 14, IconSlotWidth: -1,
							Title: PermissionModeLabelFor(m, mode), Subtitle: permissionModeDescFor(m, mode), MultilineSubtitle: true,
							TitleSize: 13.5, Selected: mode == globalMode, ReserveCheckSlot: true, Danger: mode == agent.PermissionFull,
							OnClick: func() {
								a.Overlays.PermMenuOpen = false
								a.ClearAnchorPane()
								if mode == agent.PermissionFull {
									a.SetConfirmTarget(anchorPaneID, sid)
								}
								a.requestPermissionModeChange(mode)
								a.Signals.Notify(kit.DomainOverlays)
							},
						})
					}
					if len(warnings) > 0 {
						ui.Column().Style(s.Width(s.Fill), s.Padding(6, 10, 4, 10), s.Gap(2), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft)).Children(func() {
							ui.Text(warnings[0]).Style(s.FontSize(11.5), s.TextColor(p.Warning))
						})
					}
				})
			},
		})
	})
}

// buildFullAccessConfirmDialog 对齐旧 Plume PermissionPicker.tsx 的「开启完全访问？」确认框（480px、bg-card 三项说明）。
func (a *view) buildFullAccessConfirmDialog(p theme.Palette) {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.FullAccessConfirm
	}, func() {
		m := locales.In(ui.Current().Locale())
		kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
			BackdropKey: "fullaccess-backdrop", DialogKey: "fullaccess-dialog",
			Width: 480, MinWidth: 320, EstHeight: 340, Icon: icons.TriangleAlert, IconSize: 17, IconColor: p.Danger,
			Title: m.PermFullConfirmTitle(), TitleSize: 15, Detail: m.PermFullConfirmDetail(), DetailSize: 13.5,
			Body: func() {
				scopeRow := func(ic *ui.SVG, icCol s.Color, title, detail string) {
					ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Start)).Children(func() {
						ui.Box().Style(s.Padding(1, 0, 0, 0), s.NoShrink(true)).Children(func() { ui.Icon(ic).Style(s.Width(20), s.Height(20), s.TextColor(icCol)) })
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(500), s.TextColor(p.Ink))
							ui.Text(detail).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.InkFaint))
						})
					})
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.Padding(14, 16), s.Radius(p.RCard), s.Background(p.Card)).Children(func() {
					scopeRow(icons.Folder, p.Accent, m.PermFullScopeFilesTitle(), m.PermFullScopeFilesDetail())
					scopeRow(icons.Terminal, p.InkMuted, m.PermFullScopeTerminalTitle(), m.PermFullScopeTerminalDetail())
					scopeRow(icons.Globe, p.Accent, m.PermFullScopeNetworkTitle(), m.PermFullScopeNetworkDetail())
				})
				ui.Text(m.PermFullConfirmWarning()).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.InkFaint))
			},
			CancelKey: "fullaccess-cancel", ConfirmKey: "fullaccess-ok",
			ConfirmLabel: m.PermFullConfirmButton(), ConfirmTone: kit.DialogToneDanger,
			OnCancel: func() {
				a.Overlays.FullAccessConfirm = false
				a.ClearConfirmTarget()
				a.Signals.Notify(kit.DomainOverlays)
			},
			OnConfirm: a.confirmEnableFullAccess,
		})
	})
}

func permissionModeRank(mode agent.PermissionMode) int {
	if m := agent.NormalizePermissionMode(mode); m == agent.PermissionFull {
		return 2
	} else if m == agent.PermissionAuto {
		return 1
	}
	return 0
}

func (a *view) requestPermissionModeChange(mode agent.PermissionMode) {
	mode = agent.NormalizePermissionMode(mode)
	cur := a.Prefs.ResolvedPermissionMode()
	if mode == cur {
		return
	}
	if a.IsStewardActiveNow() && permissionModeRank(mode) > permissionModeRank(cur) {
		a.PushToast(ui.Toast{Title: "远程代管期间仅允许收紧权限，禁止提升为自动或完全访问", Type: "warning"})
		return
	}
	if mode == agent.PermissionFull {
		a.Overlays.FullAccessConfirm = true
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	a.Prefs.PermissionMode = string(mode)
	a.SavePreferences()
	if cwd := a.CurrentSessionCWD(); cwd != "" && a.host.RefreshProjectConfigFor != nil {
		a.host.RefreshProjectConfigFor(cwd)
	}
	a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
}

func (a *view) confirmEnableFullAccess() {
	sid := a.Overlays.TargetSessionID
	if sid == "" {
		sid = a.ActiveSessionID()
	}
	a.Overlays.FullAccessConfirm = false
	a.ClearConfirmTarget()
	if a.IsStewardActiveNow() {
		a.Signals.Notify(kit.DomainOverlays)
		a.PushToast(ui.Toast{Title: "远程代管期间禁止启用完全访问权限", Type: "warning"})
		return
	}
	a.Prefs.PermissionMode = string(agent.PermissionFull)
	a.SavePreferences()
	if cwd := a.SessionCWD(sid); cwd != "" && a.host.RefreshProjectConfigFor != nil {
		a.host.RefreshProjectConfigFor(cwd)
	}
	a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	a.PushToast(ui.Toast{Title: locales.PermFullEnabledToast()})
}

const (
	maxAskActionURLLen   = 2048
	maxAskActionLabelLen = 80
)

func parseSafeAskActionHost(rawURL string) (string, bool) {
	if rawURL == "" || len(rawURL) > maxAskActionURLLen || !strings.HasPrefix(rawURL, "https://") || !utf8.ValidString(rawURL) {
		return "", false
	}
	for _, r := range rawURL {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", false
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	if port := u.Port(); port != "" && port != "443" {
		return u.Host, true
	}
	return u.Hostname(), true
}

func formatAskActionLabel(raw string) string {
	label := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw))
	if runes := []rune(label); len(runes) > maxAskActionLabelLen {
		label = strings.TrimSpace(string(runes[:maxAskActionLabelLen]))
	}
	if label == "" {
		return "打开链接"
	}
	return label
}

// buildAskActionURLRow 在 ask_user 卡片中渲染受控 https:// 外部链接条（展示可信域名 + 次级打开按钮），非法链接一律不渲染。
func buildAskActionURLRow(cp *state.ChatPane, a *view, pa *state.PendingApproval, p theme.Palette) {
	if pa == nil || pa.AskPayload == nil {
		return
	}
	rawURL := pa.AskPayload.ActionURL
	displayHost, ok := parseSafeAskActionHost(rawURL)
	if !ok {
		return
	}
	reqID, label := pa.Req.ID, formatAskActionLabel(pa.AskPayload.ActionLabel)
	ui.Row().Key(paneScopedKey(cp, "ask-action-row-"+reqID)).Style(
		s.Width(s.Fill), s.Margin(10, 0, 0, 0), s.Padding(8, 12), s.Gap(10),
		s.Radius(p.RBtn), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(icons.Globe).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
			ui.Text(displayHost).Style(s.FontSize(12.5), s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		})
		kit.ActionButton(p, kit.ActionButtonSpec{
			Key: paneScopedKey(cp, "ask-action-btn-"+reqID), Label: label, Tooltip: displayHost,
			Icon: icons.ExternalLink, IconSize: 13, Tone: kit.ActionToneSecondary, Size: kit.ActionSizeMD,
			FontWeight: 500, Disabled: pa.Answering,
			OnClick: func() {
				if a == nil || a.App == nil {
					return
				}
				if a.OpenExternalURL == nil {
					a.PushToast(ui.Toast{Title: "无法打开外部链接", Type: "warning"})
					return
				}
				if err := a.OpenExternalURL(rawURL); err != nil {
					a.PushToast(ui.Toast{Title: "打开外部链接失败：" + err.Error(), Type: "warning"})
				}
			},
		})
	})
}

func (a *view) effectivePermissionForCWD(cwd string) (agent.PermissionMode, bool, []string) {
	if a == nil || a.App == nil {
		return agent.PermissionAuto, false, nil
	}
	if a.host.EffectivePermissionFor != nil {
		return a.host.EffectivePermissionFor(cwd)
	}
	if a.host.EffectivePermission != nil {
		return a.host.EffectivePermission()
	}
	return a.Prefs.ResolvedPermissionMode(), false, nil
}
