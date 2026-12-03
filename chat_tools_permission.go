// chat_tools_permission.go 渲染工具权限模式切换触发器、下拉菜单与完全访问确认弹窗。
package main

import (
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/locales"
)

func permissionModeLabel(mode agent.PermissionMode) string {
	return permissionModeLabelFor(locales.In(i18n.Locale()), mode)
}

func permissionModeLabelFor(m locales.Messages, mode agent.PermissionMode) string {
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
		return iconHand
	case agent.PermissionFull:
		return iconCircleAlert
	default:
		return iconSquareTerminal
	}
}

// buildPermissionTrigger 对齐旧 Plume PermissionChip（PermissionPicker.tsx）：
// 14px 字号 + 下拉箭头；项目收紧用 FolderLock，其余用 CircleAlert；完全访问用红色 danger。
// iconOnly 为 true 时（窄栏退让 Level 1+）收起文字与下拉箭头，仅留 28×28 图标与完整悬停提示。
func (a *app) buildPermissionTrigger(c *ui.Context, p palette, iconOnly bool) {
	m := locales.In(c.Locale())
	eff, tightened, _ := a.effectivePermission()
	label := permissionModeLabelFor(m, eff)
	tip := label
	icon := iconCircleAlert
	if tightened {
		icon = iconFolderLock
		tip = m.PermRestrictedTooltip(label)
	}
	btn := ui.ButtonBase(c.Key("composer-perm-btn")).Radius(p.rBtn).
		Cursor(ui.CursorPointer).
		Label(m.PermTriggerLabel(label)).Tooltip(tip).
		Bind(&a.permBtnHandle)
	if iconOnly {
		btn.Size(28, 28).Center()
	} else {
		btn.Height(28).Padding(0, 8).Gap(5).AlignItems(ui.Center)
	}
	p.hover(btn)
	fg := p.inkMuted
	if a.permMenuOpen || btn.Hovered() {
		fg = p.ink
	}
	if eff == agent.PermissionFull {
		fg = p.danger
		if a.permMenuOpen || btn.Hovered() {
			btn.Background(p.danger.Alpha(0.10))
		}
	} else if a.permMenuOpen || btn.Hovered() {
		btn.Background(p.cardHover)
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(fg).Shrink(0)
		if !iconOnly {
			ui.Text(c, label).FontSize(14).TextColor(fg).SingleLine()
			chevronCol := p.inkMuted
			if eff == agent.PermissionFull {
				chevronCol = p.danger
			}
			ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(chevronCol).Shrink(0)
		}
	})
	btn.OnClick(func() {
		open := !a.permMenuOpen
		a.closeTransientPopovers()
		a.permMenuOpen = open
	})
}

// buildPermissionMenu 对齐旧 Plume PermissionPicker 弹出菜单。
func (a *app) buildPermissionMenu(c *ui.Context, p palette) {
	if !a.permMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	eff, tightened, warnings := a.effectivePermission()
	globalMode := a.prefs.permissionMode()
	opts := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
	rowRadius := popoverRowRadius(p)

	a.buildPopover(c, p, popoverSpec{
		key:          "permission-menu",
		anchorHandle: a.permBtnHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		role:         ui.RoleMenu,
		label:        m.PermMenuLabel(),
		onClose:      func() { a.permMenuOpen = false },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				popoverMenuSectionLabel(c, "", m.PermSectionTitle(), 4, p)
				if tightened {
					ui.Row(c).FillWidth().Padding(6, 10).Gap(6).Radius(rowRadius).Background(p.card).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, iconFolderLock).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
						ui.Text(c, m.PermProjectConstraintNote(permissionModeLabelFor(m, eff))).
							FontSize(12).LineHeight(1.4).TextColor(p.inkMuted).Grow(1).MinWidth(0)
					})
				}
				for _, opt := range opts {
					mode := opt
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:               "perm-opt-" + string(mode),
						icon:              permissionMenuIcon(mode),
						iconSize:          14,
						iconSlotWidth:     -1,
						title:             permissionModeLabelFor(m, mode),
						subtitle:          permissionModeDescFor(m, mode),
						multilineSubtitle: true,
						titleSize:         13.5,
						selected:          mode == globalMode,
						danger:            mode == agent.PermissionFull,
						onClick: func() {
							a.permMenuOpen = false
							a.requestPermissionModeChange(mode)
						},
					})
				}
				if len(warnings) > 0 {
					ui.Column(c).FillWidth().Padding(6, 10, 4, 10).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
						ui.Text(c, warnings[0]).FontSize(11.5).TextColor(p.warning)
					})
				}
			})
		},
	})
}

// buildFullAccessConfirmDialog 对齐旧 Plume PermissionPicker.tsx 的「开启完全访问？」确认框（480px、bg-card 三项说明）。
func (a *app) buildFullAccessConfirmDialog(c *ui.Context, p palette) {
	if !a.fullAccessConfirm {
		return
	}
	m := locales.In(c.Locale())
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey: "fullaccess-backdrop",
		dialogKey:   "fullaccess-dialog",
		width:       480,
		minWidth:    320,
		estHeight:   340,
		icon:        iconTriangleAlert,
		iconSize:    17,
		iconColor:   p.danger,
		title:       m.PermFullConfirmTitle(),
		titleSize:   15,
		detail:      m.PermFullConfirmDetail(),
		detailSize:  13.5,
		body: func() {
			scopeRow := func(ic *ui.SVG, icCol ui.Color, title, detail string) {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Padding(1, 0, 0, 0).Shrink(0).Children(func() {
						ui.Icon(c, ic).Size(20, 20).TextColor(icCol)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink)
						ui.Text(c, detail).FontSize(12).LineHeight(1.45).TextColor(p.inkFaint)
					})
				})
			}
			ui.Column(c).FillWidth().Gap(12).Padding(14, 16).Radius(p.rCard).Background(p.card).Children(func() {
				scopeRow(iconFolder, p.accent, m.PermFullScopeFilesTitle(), m.PermFullScopeFilesDetail())
				scopeRow(iconTerminal, p.inkMuted, m.PermFullScopeTerminalTitle(), m.PermFullScopeTerminalDetail())
				scopeRow(iconGlobe, p.accent, m.PermFullScopeNetworkTitle(), m.PermFullScopeNetworkDetail())
			})
			ui.Text(c, m.PermFullConfirmWarning()).FontSize(12).LineHeight(1.45).TextColor(p.inkFaint)
		},
		cancelKey:    "fullaccess-cancel",
		confirmKey:   "fullaccess-ok",
		confirmLabel: m.PermFullConfirmButton(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.fullAccessConfirm = false },
		onConfirm:    a.confirmEnableFullAccess,
	})
}
