// overlays.go 挂载子智能体设置页的作用域切换 MenuBase 菜单、行内恢复/删除按钮、
// 形象选择 MascotPicker 弹层以及删除确认模态框。
package subagents

import (
	"fmt"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var avatarColorLocaleFns = map[display.AvatarColor]func(locales.Messages) string{
	"blue":   locales.Messages.SubagentsColorBlue,
	"green":  locales.Messages.SubagentsColorGreen,
	"pink":   locales.Messages.SubagentsColorPink,
	"teal":   locales.Messages.SubagentsColorTeal,
	"violet": locales.Messages.SubagentsColorViolet,
	"brown":  locales.Messages.SubagentsColorBrown,
	"orange": locales.Messages.SubagentsColorOrange,
	"red":    locales.Messages.SubagentsColorRed,
	"yellow": locales.Messages.SubagentsColorYellow,
	"indigo": locales.Messages.SubagentsColorIndigo,
	"lime":   locales.Messages.SubagentsColorLime,
	"sky":    locales.Messages.SubagentsColorSky,
	"rose":   locales.Messages.SubagentsColorRose,
	"mint":   locales.Messages.SubagentsColorMint,
	"coral":  locales.Messages.SubagentsColorCoral,
	"plum":   locales.Messages.SubagentsColorPlum,
}

func avatarColorDisplayName(col display.AvatarColor, m locales.Messages) string {
	if fn, ok := avatarColorLocaleFns[col]; ok {
		return fn(m)
	}
	return string(col)
}

func buildRowIconAction(key string, icon *ui.SVG, tipFn func() string, tone action.IconTone, onClick func()) {
	action.IconButton(action.IconSpec{
		Key: key, Icon: icon, Label: tipFn, Tooltip: tipFn,
		Size: theme.HeightMD, IconSize: 13.5, Tone: tone, OnClick: onClick,
	})
}

func bindIconMenuItem(m *ui.MenuParts, key string, titleFn func() string, icon *ui.SVG, selected bool, onClick func()) {
	overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
		Key: key, Title: titleFn, Icon: icon, IconSize: 14,
		Selected: func() bool { return selected }, ReserveCheckSlot: true, OnClick: onClick,
	})
}

func (st *settingsViewState) buildRowRemoveButton(
	snapMemo *ui.Memo[listSnap], ctrlMemo *ui.Memo[rowCtrlSnap], name string,
) {
	type rmKey struct {
		source     subagent.RoleSource
		customized bool
	}
	ui.DynamicOn(func() rmKey {
		c := ctrlMemo.Get()
		return rmKey{source: c.source, customized: c.customized}
	}, func(rk rmKey) {
		if rk.source == subagent.RoleBuiltin || rk.source == "" {
			return
		}
		if rk.customized {
			tipFn := func() string {
				if rk.source == subagent.RoleWorkspace {
					return locales.SubagentsSettingsRemoveOverrideFor(name)
				}
				return locales.SubagentsSettingsRestoreFor(name)
			}
			buildRowIconAction("subagents-restore-"+name, icons.RotateCcw, tipFn, action.IconToneMuted, func() {
				delCWD := ""
				if rk.source == subagent.RoleWorkspace {
					delCWD = st.effectiveWorkspaceCWD()
				}
				st.deleteRole(name, rk.source, delCWD, false)
			})
			return
		}
		buildRowIconAction("subagents-del-"+name, icons.Trash2, func() string { return locales.SubagentsSettingsDeleteFor(name) }, action.IconToneDangerHover, func() {
			if rec, ok := snapMemo.Peek().byName[name]; ok {
				cp := rec.Clone()
				st.deleteTarget = &cp
				st.deleteFromEditor = false
				st.closeAllMenus()
				st.bumpOverlay()
			}
		})
	})
}

func (st *settingsViewState) buildOverlays(r ui.Reader[theme.Palette]) {
	editorMemo := ui.NewMemo(func() *editorState {
		_ = st.overlaySig.Get()
		return st.editor
	})
	ui.DynamicOn(editorMemo.Get, func(ed *editorState) {
		if ed == nil {
			return
		}
		st.buildAgentEditorDialog(r, ed)
		ui.Show(ed.avatarPickerOpenSig.Get, func() {
			st.buildAvatarPickerPopover(ed)
		})
	})

	delMemo := ui.NewMemo(func() *subagent.RoleSpec {
		_ = st.overlaySig.Get()
		return st.deleteTarget
	})
	ui.DynamicOn(delMemo.Get, func(target *subagent.RoleSpec) {
		if target != nil {
			st.buildDeleteConfirmDialog(target)
		}
	})
}

func (st *settingsViewState) bindScopeMenu(anchor ui.Element, openSig *ui.Signal[bool]) {
	st.trackMenuOpen(openSig)
	m := anchor.MenuBase(openSig)
	anchor.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	choose := func(mode subagent.RoleSource, nextPath string) {
		st.scopeMode = mode
		st.projectPath = nextPath
		st.errText = ""
		st.notice = ""
		st.bumpData()
		st.fetchRoles(false)
	}

	m.Popup(func(panel ui.Element) {
		panel.Label(locales.SubagentsSettingsScopeLabel)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key: "subagents-scope-popover", Anchor: anchor, Align: overlay.AlignStart,
			Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			ui.DynamicOn(st.revSig.Get, func(_ uint64) {
				activeProj := st.activeProject()
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					bindIconMenuItem(m, "subagents-scope-user", locales.SubagentsSettingsScopeUser, icons.Monitor,
						st.scopeMode == subagent.RoleUser, func() { choose(subagent.RoleUser, "") })
					bindIconMenuItem(m, "subagents-scope-builtin", locales.SubagentsSettingsScopeBuiltin, icons.Bot,
						st.scopeMode == subagent.RoleBuiltin, func() { choose(subagent.RoleBuiltin, "") })
					overlay.StyleMenuSeparator(m.Separator())
					overlay.MenuSection("subagents-scope-ws", locales.SubagentsSettingsScopeWorkspace, theme.Space4)
					if len(st.projects) > 0 {
						for idx, ch := range st.projects {
							p := ch.Path
							name := ch.Name
							selected := st.scopeMode == subagent.RoleWorkspace && activeProj != nil && activeProj.Path == p
							bindIconMenuItem(m, fmt.Sprintf("subagents-scope-proj-%d", idx), func() string { return name }, icons.Folder,
								selected, func() { choose(subagent.RoleWorkspace, p) })
						}
					} else {
						bindIconMenuItem(m, "subagents-scope-ws-current", locales.SubagentsSettingsScopeCurrentWS, icons.Folder,
							st.scopeMode == subagent.RoleWorkspace, func() { choose(subagent.RoleWorkspace, st.activeCWD) })
					}
				})
			})
		})
	}, overlay.MenuPopupPlacement(overlay.AlignStart, false))
}

func (st *settingsViewState) buildAvatarPickerPopover(ed *editorState) {
	overlay.Popover(overlay.PopoverSpec{
		Key: "subagents-avatar-picker", Anchor: ed.avatarBtn,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: 344, Surface: overlay.SurfacePanel, NoScroll: true,
		Role: ui.RoleDialog, Label: locales.SubagentsSettingsPickAvatar,
		OnClose: func() { ed.avatarPickerOpenSig.Set(false) },
		Body: func(_ ui.Element) {
			ui.DynamicOn(ed.avatarSig.Get, func(_ string) {
				m := locales.In(ui.Untrack(i18n.Locale))
				display.MascotPicker(display.MascotPickerSpec{
					Key: "subagents-av", Current: editorFace(ed),
					PreviewSig: ed.previewStateSig, CheckIcon: icons.Check, Owners: ed.owners,
					Labels: display.MascotPickerLabels{
						ShapesTitle:  m.SubagentsSettingsAvatarShapes(),
						ColorsTitle:  m.SubagentsSettingsAvatarColors(),
						PreviewTitle: m.MascotPreviewLabel(),
						TakenFmt:     m.SubagentsSettingsAvatarTaken("%s"),
						FamilyName: func(v mascot.Variant) string {
							switch v {
							case mascot.VariantGhost:
								return m.MascotFamilyGhost()
							case mascot.VariantCube:
								return m.MascotFamilyCube()
							case mascot.VariantPixel:
								return m.MascotFamilyPixel()
							default:
								return m.MascotFamilyPebble()
							}
						},
						ColorName: func(c display.AvatarColor) string {
							return avatarColorDisplayName(c, m)
						},
						StateName: func(ms mascot.State) string {
							switch ms {
							case mascot.StateListening:
								return m.MascotStateListening()
							case mascot.StateThinking:
								return m.MascotStateThinking()
							case mascot.StateWriting:
								return m.MascotStateWriting()
							case mascot.StateDone:
								return m.MascotStateDone()
							case mascot.StateError:
								return m.MascotStateError()
							case mascot.StateStopped:
								return m.MascotStateStopped()
							default:
								return m.MascotStateIdle()
							}
						},
					},
					OnSelect: func(cand display.Avatar) {
						ed.setAvatar(display.FormatAvatar(cand))
						ed.leavingSig.Set(false)
					},
				})
			})
		},
	})
}

func (st *settingsViewState) buildDeleteConfirmDialog(target *subagent.RoleSpec) {
	name := target.Name
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "subagents-del-backdrop",
		DialogKey:    "subagents-del-confirm",
		Title:        func() string { return locales.SubagentsSettingsRemoveConfirm(name) },
		Detail:       locales.SubagentsSettingsRemoveDetail,
		CancelKey:    "subagents-del-cancel",
		CancelLabel:  locales.CommonCancel,
		ConfirmKey:   "subagents-del-ok",
		ConfirmLabel: locales.SubagentsSettingsConfirmDelete,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.deleteTarget = nil
			st.deleteFromEditor = false
			st.bumpOverlay()
		},
		OnConfirm: func() {
			fromEditor := st.deleteFromEditor
			delScope := target.Source
			delCWD := ""
			if delScope == subagent.RoleWorkspace {
				delCWD = st.effectiveWorkspaceCWD()
			}
			st.deleteTarget = nil
			st.deleteFromEditor = false
			st.bumpOverlay()
			st.deleteRole(name, delScope, delCWD, fromEditor)
		},
	})
}
