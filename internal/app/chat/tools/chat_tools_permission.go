// chat_tools_permission.go 渲染工具权限模式切换触发器、下拉菜单与完全访问确认弹窗。
package tools

import (
	"github.com/egoist/mygo/i18n"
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
func (a *view) buildPermissionTriggerFor(c *ui.Context, p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	m := locales.In(c.Locale())
	sid := paneSessionID(a.App, cp)
	eff, tightened, _ := a.effectivePermissionForCWD(a.SessionCWD(sid))
	label := PermissionModeLabelFor(m, eff)
	tip := label
	icon := icons.Shield
	if eff == agent.PermissionFull {
		icon = icons.ShieldAlert
	}
	if tightened {
		icon = icons.FolderLock
		tip = m.PermRestrictedTooltip(label)
	}
	btn := ui.ButtonBase(paneKey(cp, c, "composer-perm-btn")).Radius(p.RBtn).
		Cursor(ui.CursorPointer).
		Label(m.PermTriggerLabel(label)).Tooltip(tip)
	if cp != nil {
		btn.Bind(&cp.PermBtnHandle)
	}
	if cp == nil || a.IsLegacyPrimaryPane(cp) {
		btn.Bind(&a.Overlays.PermBtnHandle)
	}
	if iconOnly {
		btn.Size(28, 28).Center()
	} else {
		btn.Height(28).Padding(0, 7).Gap(4).AlignItems(ui.Center)
	}
	p.Hover(btn)
	menuOpenHere := a.Overlays.PermMenuOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
	iconFg := p.Icon
	fg := p.InkMuted
	if menuOpenHere || btn.Hovered() {
		iconFg, fg = p.Ink, p.Ink
	}
	if eff == agent.PermissionFull {
		iconFg, fg = p.Danger, p.Danger
		if menuOpenHere || btn.Hovered() {
			btn.Background(p.Danger.Alpha(0.10))
		}
	} else if menuOpenHere || btn.Hovered() {
		btn.Background(p.CardHover)
	}
	reduced := a.ReduceMotion(c)
	activeHover := menuOpenHere || btn.Hovered()
	btn.Children(func() {
		kit.AnimatedIcon(c, paneScopedKey(cp, "composer-perm-ico"), icon, 14, iconFg, activeHover, reduced)
		if !iconOnly {
			ui.Text(c, label).FontSize(theme.FontControl).TextColor(fg).SingleLine()
			chevronCol := p.IconMuted
			if eff == agent.PermissionFull {
				chevronCol = p.Danger
			}
			kit.AnimatedIcon(c, paneScopedKey(cp, "composer-perm-chev"), icons.ChevronDown, 12, chevronCol, activeHover, reduced)
		}
	})
	btn.OnClick(func() {
		open := !menuOpenHere
		a.CloseTransientPopovers()
		a.Overlays.PermMenuOpen = open
		if open {
			a.SetAnchorPane(cp)
		} else {
			a.ClearAnchorPane()
		}
	})
}

// buildPermissionMenu 对齐旧 Plume PermissionPicker 弹出菜单，按来源窗格锚定列宽与按钮句柄。
func (a *view) buildPermissionMenu(c *ui.Context, p theme.Palette) {
	if !a.Overlays.PermMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	sid := state.AnchorSessionID(a.App)
	eff, tightened, warnings := a.effectivePermissionForCWD(a.SessionCWD(sid))
	globalMode := a.Prefs.ResolvedPermissionMode()
	opts := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
	rowRadius := kit.PopoverRowRadius(p)
	anchorBtn := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Handle { return cp.PermBtnHandle }, a.Overlays.PermBtnHandle)
	anchorPaneID := a.Overlays.AnchorPaneID

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "permission-menu",
		AnchorHandle: anchorBtn,
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignEnd,
		Width:        kit.PopoverWidthWide,
		Role:         ui.RoleMenu,
		Label:        m.PermMenuLabel(),
		OnClose: func() {
			a.Overlays.PermMenuOpen = false
			a.ClearAnchorPane()
		},
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				kit.PopoverMenuSectionLabel(c, "", m.PermSectionTitle(), 4, p)
				if tightened {
					ui.Row(c).FillWidth().Padding(6, 10).Gap(6).Radius(rowRadius).Background(p.Card).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, icons.FolderLock).Size(13, 13).TextColor(p.InkMuted).Shrink(0)
						ui.Text(c, m.PermProjectConstraintNote(PermissionModeLabelFor(m, eff))).
							FontSize(12).LineHeight(1.4).TextColor(p.InkMuted).Grow(1).MinWidth(0)
					})
				}
				for _, opt := range opts {
					mode := opt
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key:               "perm-opt-" + string(mode),
						Icon:              permissionMenuIcon(mode),
						IconSize:          14,
						IconSlotWidth:     -1,
						Title:             PermissionModeLabelFor(m, mode),
						Subtitle:          permissionModeDescFor(m, mode),
						MultilineSubtitle: true,
						TitleSize:         13.5,
						Selected:          mode == globalMode,
						Danger:            mode == agent.PermissionFull,
						OnClick: func() {
							a.Overlays.PermMenuOpen = false
							a.ClearAnchorPane()
							if mode == agent.PermissionFull {
								a.SetConfirmTarget(anchorPaneID, sid)
							}
							a.requestPermissionModeChange(mode)
						},
					})
				}
				if len(warnings) > 0 {
					ui.Column(c).FillWidth().Padding(6, 10, 4, 10).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
						ui.Text(c, warnings[0]).FontSize(11.5).TextColor(p.Warning)
					})
				}
			})
		},
	})
}

// buildFullAccessConfirmDialog 对齐旧 Plume PermissionPicker.tsx 的「开启完全访问？」确认框（480px、bg-card 三项说明）。
func (a *view) buildFullAccessConfirmDialog(c *ui.Context, p theme.Palette) {
	if !a.Overlays.FullAccessConfirm {
		return
	}
	m := locales.In(c.Locale())
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
		BackdropKey: "fullaccess-backdrop",
		DialogKey:   "fullaccess-dialog",
		Width:       480,
		MinWidth:    320,
		EstHeight:   340,
		Icon:        icons.TriangleAlert,
		IconSize:    17,
		IconColor:   p.Danger,
		Title:       m.PermFullConfirmTitle(),
		TitleSize:   15,
		Detail:      m.PermFullConfirmDetail(),
		DetailSize:  13.5,
		Body: func() {
			scopeRow := func(ic *ui.SVG, icCol ui.Color, title, detail string) {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Padding(1, 0, 0, 0).Shrink(0).Children(func() {
						ui.Icon(c, ic).Size(20, 20).TextColor(icCol)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.Ink)
						ui.Text(c, detail).FontSize(12).LineHeight(1.45).TextColor(p.InkFaint)
					})
				})
			}
			ui.Column(c).FillWidth().Gap(12).Padding(14, 16).Radius(p.RCard).Background(p.Card).Children(func() {
				scopeRow(icons.Folder, p.Accent, m.PermFullScopeFilesTitle(), m.PermFullScopeFilesDetail())
				scopeRow(icons.Terminal, p.InkMuted, m.PermFullScopeTerminalTitle(), m.PermFullScopeTerminalDetail())
				scopeRow(icons.Globe, p.Accent, m.PermFullScopeNetworkTitle(), m.PermFullScopeNetworkDetail())
			})
			ui.Text(c, m.PermFullConfirmWarning()).FontSize(12).LineHeight(1.45).TextColor(p.InkFaint)
		},
		CancelKey:    "fullaccess-cancel",
		ConfirmKey:   "fullaccess-ok",
		ConfirmLabel: m.PermFullConfirmButton(),
		ConfirmTone:  kit.DialogToneDanger,
		OnCancel: func() {
			a.Overlays.FullAccessConfirm = false
			a.ClearConfirmTarget()
		},
		OnConfirm: a.confirmEnableFullAccess,
	})
}

func permissionModeRank(mode agent.PermissionMode) int {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionFull:
		return 2
	case agent.PermissionAuto:
		return 1
	default:
		return 0
	}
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
		return
	}
	a.Prefs.PermissionMode = string(mode)
	a.SavePreferences()
	if cwd := a.CurrentSessionCWD(); cwd != "" && a.host.RefreshProjectConfigFor != nil {
		a.host.RefreshProjectConfigFor(cwd)
	}
}

func (a *view) confirmEnableFullAccess() {
	sid := a.Overlays.TargetSessionID
	if sid == "" {
		sid = a.ActiveSessionID()
	}
	a.Overlays.FullAccessConfirm = false
	a.ClearConfirmTarget()
	if a.IsStewardActiveNow() {
		a.PushToast(ui.Toast{Title: "远程代管期间禁止启用完全访问权限", Type: "warning"})
		return
	}
	a.Prefs.PermissionMode = string(agent.PermissionFull)
	a.SavePreferences()
	if cwd := a.SessionCWD(sid); cwd != "" && a.host.RefreshProjectConfigFor != nil {
		a.host.RefreshProjectConfigFor(cwd)
	}
	a.PushToast(ui.Toast{Title: locales.PermFullEnabledToast()})
}
