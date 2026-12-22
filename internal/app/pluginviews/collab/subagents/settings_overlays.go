// settings_overlays.go 挂载子智能体设置页的 MenuBase 动作菜单（作用域、回退模型、思考档位）及顶层弹窗（编辑器、形象选择器、删除确认框）。
package subagents

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type settingsCompactTriggerSpec struct {
	Key     string
	AriaFn  func() string
	TextFn  func() string
	Lead    func(func() s.Color)
	MutedFn func() bool
	Open    func() bool
	MaxW    float32
}

func settingsBuildCompactTrigger(r ui.Reader[theme.Palette], spec settingsCompactTriggerSpec) ui.Element {
	fgFn := func() s.Color {
		cur := r.Get()
		return settingsChooseColor(spec.MutedFn(), cur.InkMuted, cur.Ink)
	}
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      spec.Key,
		Label:    spec.AriaFn,
		Tone:     primitive.ToneBare,
		Radius:   primitive.RadiusBtn,
		Height:   theme.HeightMD,
		MaxWidth: spec.MaxW,
		Padding:  s.Padding(0, theme.Space8),
		Align:    s.Center,
		Expanded: spec.Open,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.BorderColor(cur.LineSoft),
					s.Hover(s.Background(cur.CardHover)),
					s.When(spec.Open, s.Background(cur.CardHover), s.BorderColor(cur.Accent.Alpha(0.5))),
				)
			}),
			theme.HoverOf(r),
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.MinWidth(0)).Children(func() {
				if spec.Lead != nil {
					spec.Lead(fgFn)
				}
				ui.Text(spec.TextFn).Style(
					s.FontSize(theme.FontCaption),
					s.TextColor(fgFn),
					s.SingleLine(true),
					s.Shrink(1),
					s.MinWidth(0),
				)
				ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(settingsFaint(r)), s.NoShrink(true))
			})
		},
	})
}

func settingsBindIconMenuItem(
	m *ui.MenuParts,
	key, title, subtitle string,
	icon *ui.SVG,
	selected bool,
	onClick func(),
) {
	overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
		Key:              key,
		Title:            title,
		Subtitle:         subtitle,
		Icon:             icon,
		IconSize:         14,
		Selected:         func() bool { return selected },
		ReserveCheckSlot: true,
		OnClick:          onClick,
	})
}

func settingsBuildRowIconAction(
	key string,
	icon *ui.SVG,
	tipFn func() string,
	tone action.IconTone,
	onClick func(),
) {
	action.IconButton(action.IconSpec{
		Key:      key,
		Icon:     icon,
		Label:    tipFn,
		Tooltip:  tipFn,
		Size:     theme.HeightMD,
		IconSize: 13.5,
		Tone:     tone,
		OnClick:  onClick,
	})
}

func (st *settingsState) buildRowRemoveButton(
	readSM func() settingsTextSet,
	snapMemo *ui.Memo[settingsListSnap],
	ctrlMemo *ui.Memo[settingsRowCtrlSnap],
	name string,
) {
	type rmKey struct {
		source     string
		customized bool
	}
	rmKeyFn := func() rmKey {
		c := ctrlMemo.Get()
		return rmKey{source: c.source, customized: c.customized}
	}

	ui.DynamicOn(rmKeyFn, func(rk rmKey) {
		if rk.source == settingsSourceBuiltin || rk.source == "" {
			return
		}
		if rk.customized {
			tipFn := func() string {
				sm := readSM()
				fmtStr := settingsChooseStr(rk.source == settingsSourceWorkspace, sm.removeOverrideFor, sm.restoreFor)
				return fmt.Sprintf(fmtStr, name)
			}
			settingsBuildRowIconAction("subagents-restore-"+name, icons.RotateCcw, tipFn, action.IconToneMuted, func() {
				delCWD := ""
				if rk.source == settingsSourceWorkspace {
					delCWD = st.projectPath
				}
				st.deleteRole(name, rk.source, delCWD, false, readSM())
			})
			return
		}

		delTip := func() string { return fmt.Sprintf(readSM().deleteFor, name) }
		settingsBuildRowIconAction("subagents-del-"+name, icons.Trash2, delTip, action.IconToneDangerHover, func() {
			if rec, ok := snapMemo.Peek().byName[name]; ok {
				cp := rec.clone()
				st.deleteTarget = &cp
				st.deleteFromEditor = false
				st.closeAllMenus()
				st.bumpOverlay()
			}
		})
	})
}

func (st *settingsState) localeTag() string {
	if st.ctx != nil {
		if loc := strings.TrimSpace(st.ctx.Locale()); loc != "" {
			return loc
		}
	}
	return "zh-Hans"
}

func (st *settingsState) buildOverlays(
	r ui.Reader[theme.Palette],
	readM func() locales.Messages,
	readSM func() settingsTextSet,
) {
	editorMemo := ui.NewMemo(func() *settingsEditorState {
		_ = st.overlaySig.Get()
		return st.editor
	})
	ui.DynamicOn(editorMemo.Get, func(ed *settingsEditorState) {
		if ed == nil {
			return
		}
		st.buildAgentEditorDialog(r, readSM, ed)

		ui.Show(ed.avatarPickerOpenSig.Get, func() {
			st.buildAvatarPickerPopover(readM, readSM, ed)
		})
	})

	type delKey struct {
		target *settingsRoleSpec
		loc    string
	}
	delMemo := ui.NewMemo(func() delKey {
		_ = st.overlaySig.Get()
		if st.deleteTarget == nil {
			return delKey{}
		}
		return delKey{target: st.deleteTarget, loc: st.localeTag()}
	})
	ui.DynamicOn(delMemo.Get, func(k delKey) {
		if k.target != nil {
			st.buildDeleteConfirmDialog(settingsTextFor(locales.In(k.loc)), k.target)
		}
	})
}

type settingsMenuPopupKey struct {
	rev uint64
	loc string
}

func (st *settingsState) bindScopeMenu(
	anchor ui.Element,
	openSig *ui.Signal[bool],
	readSM func() settingsTextSet,
) {
	st.trackMenuOpen(openSig)
	scopedPal, hasScoped := theme.Scoped()

	m := anchor.MenuBase(openSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	anchor.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	choose := func(mode, nextPath string) {
		st.scopeMode = mode
		st.projectPath = nextPath
		st.errText = ""
		st.notice = ""
		st.bumpData()
		st.fetchRoles(false)
	}

	renderPopup := func(panel ui.Element) {
		panel.Label(func() string { return readSM().projectScope })
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "subagents-scope-popover",
			Anchor:    anchor,
			Align:     overlay.AlignStart,
			Width:     overlay.PopoverWidthDefault,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			ui.DynamicOn(func() settingsMenuPopupKey {
				return settingsMenuPopupKey{rev: st.revSig.Get(), loc: st.localeTag()}
			}, func(k settingsMenuPopupKey) {
				sm := settingsTextFor(locales.In(k.loc))
				activeProj := st.activeProject()
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					settingsBindIconMenuItem(
						m,
						"subagents-scope-user",
						sm.user,
						"",
						icons.Monitor,
						st.scopeMode == settingsSourceUser,
						func() { choose(settingsSourceUser, "") },
					)
					settingsBindIconMenuItem(
						m,
						"subagents-scope-builtin",
						sm.builtinScope,
						"",
						icons.Bot,
						st.scopeMode == settingsSourceBuiltin,
						func() { choose(settingsSourceBuiltin, "") },
					)
					overlay.StyleMenuSeparator(m.Separator())
					overlay.MenuSection("subagents-scope-ws", sm.workspace, theme.Space4)
					if len(st.projects) > 0 {
						for idx, ch := range st.projects {
							p := ch.Path
							selected := st.scopeMode == settingsSourceWorkspace && activeProj != nil && activeProj.Path == p
							settingsBindIconMenuItem(
								m,
								fmt.Sprintf("subagents-scope-proj-%d", idx),
								ch.Name,
								"",
								icons.Folder,
								selected,
								func() { choose(settingsSourceWorkspace, p) },
							)
						}
					} else {
						settingsBindIconMenuItem(
							m,
							"subagents-scope-ws-current",
							sm.currentWS,
							"",
							icons.Folder,
							st.scopeMode == settingsSourceWorkspace,
							func() { choose(settingsSourceWorkspace, st.activeCWD) },
						)
					}
				})
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, overlay.MenuPopupPlacement(overlay.AlignStart, false))
}

func (st *settingsState) roleByName(name string) settingsRoleSpec {
	for _, r := range st.roles {
		if r.Name == name {
			return r
		}
	}
	return settingsRoleSpec{Name: name}
}

func (st *settingsState) bindFallbackModelMenu(anchor ui.Element, openSig *ui.Signal[bool], name string) {
	st.trackMenuOpen(openSig)
	scopedPal, hasScoped := theme.Scoped()

	m := anchor.MenuBase(openSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	anchor.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	pick := func(modelID string) {
		// 切换模型时清空思考强度覆盖，防止不兼容档位残留。
		st.setChoice(name, strings.TrimSpace(modelID), "")
	}

	renderPopup := func(panel ui.Element) {
		panel.Label(name)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "subagents-model-popover-" + name,
			Anchor:    anchor,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthWide,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			ui.DynamicOn(func() settingsMenuPopupKey {
				return settingsMenuPopupKey{rev: st.revSig.Get(), loc: st.localeTag()}
			}, func(k settingsMenuPopupKey) {
				msgs := locales.In(k.loc)
				sm := settingsTextFor(msgs)
				role := st.roleByName(name)
				ch := st.choices[name]
				mt := settingsResolveModelThinking(st, role, ch, msgs, sm)
				inheritTitle := settingsChooseStr(mt.definedModel != nil || mt.definedModelID != "", sm.followDef, sm.followMain)
				inheritSub := ""
				if mt.inheritedModel != nil {
					inheritSub = mt.inheritedModel.Name
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					settingsBindIconMenuItem(
						m,
						"subagents-model-opt-default",
						inheritTitle,
						inheritSub,
						icons.Sparkles,
						ch.Model == "",
						func() { pick("") },
					)
					if len(st.models) > 0 {
						overlay.StyleMenuSeparator(m.Separator())
						for idx, opt := range st.models {
							mdl := opt
							title := settingsChooseStr(strings.TrimSpace(mdl.Name) != "", mdl.Name, mdl.ID)
							sub := strings.TrimSpace(mdl.Provider)
							ic := icons.Bot
							if prov := settingsProviderOfModel(mdl.ID, &mdl); prov != "" && st.deps.EngineMeta != nil {
								if disp, iconName, ok := st.deps.EngineMeta(prov); ok {
									if disp != "" {
										sub = disp
									}
									ic = settingsEngineIcon(iconName)
								}
							}
							selected := ch.Model == mdl.ID || (mdl.ModelID != "" && ch.Model == mdl.ModelID)
							settingsBindIconMenuItem(
								m,
								fmt.Sprintf("subagents-model-opt-%d", idx),
								title,
								sub,
								ic,
								selected,
								func() { pick(mdl.ID) },
							)
						}
					}
				})
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, overlay.MenuPopupPlacement(overlay.AlignEnd, false))
}

func (st *settingsState) bindThinkingMenu(anchor ui.Element, openSig *ui.Signal[bool], name string) {
	st.trackMenuOpen(openSig)
	scopedPal, hasScoped := theme.Scoped()

	m := anchor.MenuBase(openSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	anchor.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	renderPopup := func(panel ui.Element) {
		panel.Label(name)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "subagents-think-popover-" + name,
			Anchor:    anchor,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthDefault,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			ui.DynamicOn(func() settingsMenuPopupKey {
				return settingsMenuPopupKey{rev: st.revSig.Get(), loc: st.localeTag()}
			}, func(k settingsMenuPopupKey) {
				msgs := locales.In(k.loc)
				sm := settingsTextFor(msgs)
				role := st.roleByName(name)
				ch := st.choices[name]
				mt := settingsResolveModelThinking(st, role, ch, msgs, sm)
				if len(mt.thinkingLevels) == 0 {
					return
				}
				pick := func(thinking string) {
					st.setChoice(name, ch.Model, thinking)
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					defaultTitle := fmt.Sprintf(sm.defaultThinking, mt.fallbackThinkingLabel)
					settingsBindIconMenuItem(
						m,
						"subagents-think-opt-default",
						defaultTitle,
						"",
						icons.Brain,
						ch.Thinking == "",
						func() { pick("") },
					)
					if mt.invalidThinking && ch.Thinking != "" {
						overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
							Key:              "subagents-think-opt-invalid",
							Title:            sm.levelUnavailable,
							Subtitle:         ch.Thinking,
							Selected:         func() bool { return true },
							ReserveCheckSlot: true,
							Disabled:         true,
						})
					}
					overlay.StyleMenuSeparator(m.Separator())
					for idx, lv := range mt.thinkingLevels {
						opt := lv
						id := opt.ID
						settingsBindIconMenuItem(
							m,
							fmt.Sprintf("subagents-think-opt-%d", idx),
							settingsThinkingOptionLabel(opt, msgs, sm),
							opt.Detail,
							icons.Brain,
							ch.Thinking == id,
							func() { pick(id) },
						)
					}
				})
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, overlay.MenuPopupPlacement(overlay.AlignEnd, false))
}

func (st *settingsState) buildAvatarPickerPopover(
	readM func() locales.Messages,
	readSM func() settingsTextSet,
	ed *settingsEditorState,
) {
	overlay.Popover(overlay.PopoverSpec{
		Key:       "subagents-avatar-picker",
		Anchor:    ed.avatarBtn,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     344,
		Surface:   overlay.SurfacePanel,
		NoScroll:  true,
		Role:      ui.RoleDialog,
		Label:     func() string { return readSM().pickAvatar },
		OnClose:   func() { ed.setAvatarPickerOpen(false) },
		Body: func(_ ui.Element) {
			keyFn := func() [2]string {
				return [2]string{ed.avatarSig.Get(), st.localeTag()}
			}
			ui.DynamicOn(keyFn, func(k [2]string) {
				m := locales.In(k[1])
				sm := settingsTextFor(m)
				display.MascotPicker(display.MascotPickerSpec{
					Key:        "subagents-av",
					Current:    settingsEditorFace(ed),
					PreviewSig: ed.previewStateSig,
					CheckIcon:  icons.Check,
					Owners:     ed.owners,
					Labels: display.MascotPickerLabels{
						ShapesTitle:  sm.avatarShapes,
						ColorsTitle:  sm.avatarColors,
						PreviewTitle: m.MascotPreviewLabel(),
						TakenFmt:     sm.avatarTaken,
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
							return settingsColorDisplayName(c, sm.en)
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
						ed.setLeaving(false)
					},
				})
			})
		},
	})
}

func (st *settingsState) buildDeleteConfirmDialog(sm settingsTextSet, target *settingsRoleSpec) {
	name := target.Name
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "subagents-del-backdrop",
		DialogKey:    "subagents-del-confirm",
		Title:        fmt.Sprintf(sm.removeConfirm, name),
		Detail:       sm.removeDetail,
		CancelKey:    "subagents-del-cancel",
		CancelLabel:  func() string { return sm.cancel },
		ConfirmKey:   "subagents-del-ok",
		ConfirmLabel: sm.moveToTrash,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.clearDeleteTarget()
			st.bumpOverlay()
		},
		OnConfirm: func() {
			fromEditor := st.deleteFromEditor
			delScope := target.Source
			delCWD := ""
			if delScope == settingsSourceWorkspace {
				delCWD = st.projectPath
			}
			st.clearDeleteTarget()
			st.bumpOverlay()
			st.deleteRole(name, delScope, delCWD, fromEditor, sm)
		},
	})
}
