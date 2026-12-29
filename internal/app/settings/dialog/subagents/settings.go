// settings.go 渲染原生子智能体设置页主视图 BuildPage：作用域切换、搜索过滤、
// 分组角色列表及行内 kit/modelpicker 模型与思考强度选择、启停开关与复制/恢复/删除操作。
package subagents

import (
	"cmp"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type bodyVisibility struct {
	err         string
	notice      string
	loading     bool
	emptySearch bool
	showInst    bool
	showBts     bool
}

// BuildPage 渲染原生子智能体角色设置页（须在 UI 主线程调用，零 RPC、零 pkg/pluginapi）。
func BuildPage(owner *State, host Host) {
	c := ui.Current()
	r := theme.Reader()
	st := newSettingsViewState(owner, host, c)
	if owner != nil {
		owner.active = st
	}
	if host.Shown != nil {
		first := true
		ui.Watch(host.Shown, func(cur, prev bool) {
			if first {
				first = false
				return
			}
			if prev && !cur {
				st.closeTransientOverlays()
			} else if !prev && cur {
				st.syncCatalog()
				st.fetchRoles(false)
			}
		})
	}
	ui.OnCleanup(st.cleanup)

	if c != nil {
		c.Post(func() {
			if st.alive {
				st.fetchRoles(true)
			}
		})
	}

	snapMemo := ui.NewMemoFunc(func() listSnap {
		_ = st.revSig.Get()
		return st.computeListSnap(st.querySig.Get())
	}, func(_, _ listSnap) bool { return false })

	installedNames := ui.NewMemoFunc(func() []string { return roleNames(snapMemo.Get().installed) }, slices.Equal)
	builtinNames := ui.NewMemoFunc(func() []string { return roleNames(snapMemo.Get().builtins) }, slices.Equal)
	visMemo := ui.NewMemo(func() bodyVisibility {
		sn := snapMemo.Get()
		return bodyVisibility{
			err: sn.errText, notice: sn.notice,
			loading:     sn.loading && len(sn.roles) == 0,
			emptySearch: sn.emptySearch, showInst: sn.showInst, showBts: sn.showBts,
		}
	})

	ui.Column().Key("subagents-settings").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		st.buildToolbar(r, snapMemo)

		ui.DynamicOn(func() string { return visMemo.Get().err }, func(errTxt string) {
			if errTxt == "" {
				return
			}
			feedback.Banner(feedback.BannerSpec{
				Key: "subagents-settings-error", Tone: feedback.BannerDanger, Icon: icons.TriangleAlert,
				Title: func() string { return errTxt },
				Actions: func() {
					action.Button(action.ButtonSpec{
						Key: "subagents-settings-retry", Label: locales.CommonRetry,
						Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() {
							st.errText = ""
							st.bumpData()
							st.fetchRoles(true)
						},
					})
				},
			})
		})

		ui.Show(func() bool { return visMemo.Get().notice != "" }, func() {
			ui.Text(func() string { return visMemo.Get().notice }).Style(
				s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted),
			)
		})

		ui.Show(func() bool { return visMemo.Get().loading }, func() {
			sectionCard(r, "subagents-loading", theme.Space24, theme.Space16, theme.Space8, func() {
				ui.Box().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.SubagentsSettingsLoading).Style(s.FontSize(theme.FontSmall), s.TextColor(palFaint(r)))
				})
			})
		})

		ui.Show(func() bool { return !visMemo.Get().loading && visMemo.Get().emptySearch }, func() {
			sectionCard(r, "subagents-empty-search", theme.Space24, theme.Space16, theme.Space8, func() {
				ui.Box().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.SubagentsSettingsEmpty).Style(s.FontSize(theme.FontSmall), s.TextColor(palFaint(r)))
				})
			})
		})

		ui.Show(func() bool { return !visMemo.Get().loading && visMemo.Get().showInst }, func() {
			st.buildGroup(r, snapMemo, installedNames, "installed", locales.SubagentsSettingsGroupInstalled, true)
		})

		ui.Show(func() bool { return !visMemo.Get().loading && visMemo.Get().showBts }, func() {
			st.buildGroup(r, snapMemo, builtinNames, "builtin", locales.SubagentsSettingsGroupBuiltin, false)
		})
	})

	st.buildOverlays(r)
}

func (st *settingsViewState) buildToolbar(r ui.Reader[theme.Palette], snapMemo *ui.Memo[listSnap]) {
	scopeOpenSig := ui.NewSignal(false)
	scopeOpen := scopeOpenSig.Get
	scopeIconKind := ui.NewMemo(func() subagent.RoleSource { return snapMemo.Get().scopeMode })
	scopeTitleFn := func() string {
		sn := snapMemo.Get()
		switch sn.scopeMode {
		case subagent.RoleBuiltin:
			return locales.SubagentsSettingsScopeBuiltin()
		case subagent.RoleWorkspace:
			if sn.activeProj != nil && sn.activeProj.Name != "" {
				return sn.activeProj.Name
			}
			return locales.SubagentsSettingsScopeCurrentWS()
		default:
			return locales.SubagentsSettingsScopeUser()
		}
	}

	ui.Row().Key("subagents-toolbar").Style(
		s.Width(s.Fill), s.Wrap(true), s.Justify(s.SpaceBetween), s.Align(s.Center),
		s.GapX(theme.Space10), s.GapY(theme.Space8),
	).Children(func() {
		scopeBtn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: "subagents-scope-btn", Label: locales.SubagentsSettingsScopeLabel,
			Tone: primitive.ToneOutline, Radius: primitive.RadiusBtn,
			Height: theme.HeightDefault, MaxWidth: 220, Padding: s.Padding(0, theme.Space10),
			Align: s.Center, Active: scopeOpen, Expanded: scopeOpen,
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.DynamicOn(scopeIconKind.Get, func(mode subagent.RoleSource) {
							ic := icons.Monitor
							switch mode {
							case subagent.RoleWorkspace:
								ic = icons.Folder
							case subagent.RoleBuiltin:
								ic = icons.Bot
							}
							ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Text), s.NoShrink(true))
						})
						ui.Text(scopeTitleFn).Style(
							s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text),
							s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						)
					})
					rot := theme.AnimateToOrJump(func() float32 {
						if scopeOpen() {
							return 180
						}
						return 0
					}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, theme.ReducedOf(r))
					ui.Icon(icons.ChevronDown).Style(
						s.Width(13), s.Height(13), s.TextColor(palFaint(r)), s.NoShrink(true),
						ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }),
					)
				})
			},
		})
		st.bindScopeMenu(scopeBtn, scopeOpenSig)

		ui.Box().Style(s.Grow(1), s.Basis(180), s.MinWidth(120), s.MaxWidth(220)).Children(func() {
			form.SearchBox(form.SearchBoxSpec{
				BoxKey: "subagents-search-box", InputKey: "subagents-search-in", ClearKey: "subagents-search-clear",
				Query: st.querySig, Label: locales.SubagentsSettingsSearchPH, Placeholder: locales.SubagentsSettingsSearchPH,
				Height: theme.HeightDefault, Ref: &st.searchHandle,
				OnChange: func(v string) { st.query = v },
			})
		})
	})
}

func (st *settingsViewState) buildGroup(
	r ui.Reader[theme.Palette],
	snapMemo *ui.Memo[listSnap],
	namesMemo *ui.Memo[[]string],
	groupKey string,
	titleFn func() string,
	showActions bool,
) {
	openCreate := func() {
		st.openEditor(nil, false, snapMemo.Peek().avatars)
	}

	ui.Column().Key("subagents-group-"+groupKey).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Key("subagents-group-head-"+groupKey).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6)).Children(func() {
				ui.Text(titleFn).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
				ui.Text(func() string { return strconv.Itoa(len(namesMemo.Get())) }).Style(
					s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontCaption), s.TextColor(palFaint(r)),
				)
			})
			ui.Spacer()
			if showActions {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
					buildRowIconAction("subagents-refresh", icons.RefreshCw, locales.SettingsStorageRefresh, action.IconToneMuted, func() {
						st.errText = ""
						st.notice = ""
						st.bumpData()
						st.fetchRoles(false)
					})
					action.Button(action.ButtonSpec{
						Key: "subagents-new", Label: locales.CommonCreate, Icon: icons.Plus, IconSize: 13,
						Tone: action.ToneOutline, Size: action.SizeMD, OnClick: openCreate,
					})
				})
			}
		})

		ui.Show(func() bool { return len(namesMemo.Get()) == 0 }, func() {
			sectionCard(r, "subagents-empty-"+groupKey, 32, theme.Space24, theme.Space8, func() {
				feedback.EmptyState(feedback.EmptySpec{
					Key: "subagents-empty-state-" + groupKey, Title: locales.SubagentsSettingsEmpty,
					Subtitle: locales.SubagentsSettingsEmptyDetail, SubSize: theme.FontCaption, Gap: theme.Space8,
					Actions: func() {
						action.Button(action.ButtonSpec{
							Key: "subagents-empty-new", Label: locales.CommonCreate, Icon: icons.Plus, IconSize: 13,
							Tone: action.TonePrimary, Size: action.SizeMD, OnClick: openCreate,
						})
					},
				})
			})
		})

		ui.Show(func() bool { return len(namesMemo.Get()) > 0 }, func() {
			ui.Column().Key("subagents-list-"+groupKey).Style(
				s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip), sectionCardAttr(r),
			).Children(func() {
				ui.For(namesMemo, func(name string) string { return name }, func(name string) {
					st.buildAgentRow(r, snapMemo, name)
				})
			})
		})
	})
}

func (st *settingsViewState) buildAgentRow(r ui.Reader[theme.Palette], snapMemo *ui.Memo[listSnap], name string) {
	openRole := func(copyMode bool) {
		sn := snapMemo.Peek()
		rec, ok := sn.byName[name]
		if !ok {
			return
		}
		st.errText = ""
		cp := rec.Clone()
		st.openEditor(&cp, copyMode, sn.avatars)
	}

	avatarMemo := ui.NewMemo(func() display.Avatar { return avatarFor(snapMemo.Get().avatars, name) })
	editHovered := ui.NewSignal(false)
	hoverMood := func() display.AvatarMood { return hoverMascotMood(name, editHovered.Get()) }
	metaAttr := []s.Attr{s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true), s.NoShrink(true)}

	ui.Row().Key("subagents-row-"+name).Style(
		s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), theme.HoverOf(r),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			rowBg := s.Transparent
			if snapMemo.Get().highlight == name {
				rowBg = cur.Accent.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix))
			}
			return s.Of(s.Background(rowBg), s.When(editHovered, s.Background(cur.CardHover)))
		}),
	).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: "subagents-edit-" + name, Label: func() string { return locales.SubagentsSettingsEditNamed(name) },
			Tone: primitive.ToneBare, Padding: s.Padding(theme.Space12, theme.Space10, theme.Space12, theme.Space16),
			ExtraStyle: []s.Attr{s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Overflow(s.Clip)},
			OnHover:    editHovered.Set, OnClick: func() { openRole(false) },
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12), s.MinWidth(0)).Children(func() {
					ui.DynamicOn(avatarMemo.Get, func(av display.Avatar) {
						display.AgentMascotStatic("subagents-row-av-"+name, av, 34, hoverMood, editHovered, name)
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
							ui.Text(name).Style(
								s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
								s.TextColor(s.Palette.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
							)
							ui.Show(func() bool { return snapMemo.Get().byName[name].Source == subagent.RoleWorkspace }, func() {
								ui.Text(func() string {
									if snapMemo.Get().activeProj != nil {
										return locales.SubagentsSettingsProjectTag()
									}
									return locales.SubagentsSettingsWorkspaceTag()
								}).Style(metaAttr...)
							})
							ui.Show(func() bool { return snapMemo.Get().byName[name].Customized }, func() {
								ui.Text(locales.SubagentsSettingsBuiltinCustomized).Style(metaAttr...)
							})
							ui.Text(func() string { return toolCountLabel(snapMemo.Get().byName[name]) }).Style(metaAttr...)
						})
						ui.Text(func() string {
							rec := snapMemo.Get().byName[name]
							return cmp.Or(rec.LocalizedDescription(), locales.SubagentsSettingsNoDesc())
						}).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					})
				})
			},
		})
		st.buildAgentRowControls(r, snapMemo, name, openRole)
	})
}

func (st *settingsViewState) buildAgentRowControls(
	r ui.Reader[theme.Palette], snapMemo *ui.Memo[listSnap], name string, openRole func(bool),
) {
	ctrlMemo := ui.NewMemoFunc(func() rowCtrlSnap {
		sn := snapMemo.Get()
		return st.computeRowCtrlSnap(sn.byName[name])
	}, func(_, _ rowCtrlSnap) bool { return false })

	enabledSig := ui.NewSignal(!ctrlMemo.Peek().disabled)
	firstSync := true
	ui.Watch(func() bool { return !ctrlMemo.Get().disabled }, func(on, _ bool) {
		if firstSync {
			firstSync = false
			return
		}
		if enabledSig.Peek() != on {
			enabledSig.Set(on)
		}
	})

	ui.Row().Key("subagents-ctrls-"+name).Style(
		s.NoShrink(true), s.Wrap(true), s.MaxWidth(s.Percent(100)),
		s.Align(s.Center), s.Gap(theme.Space6), s.Padding(theme.Space6, theme.Space12, theme.Space6, theme.Space16),
	).Children(func() {
		ui.Box().Key("subagents-model-host-"+name).Style(s.MaxWidth(240), s.NoShrink(true)).Children(func() {
			modelpicker.BuildPicker(modelpicker.Options{
				Key:      "subagents-model-" + name,
				Scope:    st.pickerScope,
				Selected: func() string { return ctrlMemo.Get().selectedModel },
				Models: func() []kit.ModelPickerOption {
					_ = st.revSig.Get()
					return st.models
				},
				Compact:            true,
				Width:              240,
				FollowDefault:      true,
				FollowDefaultLabel: func() string { return ctrlMemo.Get().followDefLabel },
				FollowDefaultHint:  func() string { return ctrlMemo.Get().followDefHint },
				ThinkingOptions:    func() []modelpicker.ThinkingOption { return ctrlMemo.Get().thinkOpts },
				SelectedThinking:   func() string { return ctrlMemo.Get().thinkID },
				OnSelectThinking: func(effortID string) {
					st.setChoice(name, ctrlMemo.Peek().selectedModel, effortID)
				},
				OnBeforeOpen: func() {
					if st.openMenuSig != nil && st.openMenuSig.Peek() {
						st.openMenuSig.Set(false)
					}
				},
				OnOpenChange: func(open bool) {
					st.modelPickerOpen = open
					st.syncChildOverlay()
				},
				OnSelect: func(modelID string) {
					st.setChoice(name, modelID, "")
				},
			})
		})

		ui.Show(func() bool { return ctrlMemo.Get().invalid }, func() {
			ui.Box().Key("subagents-alert-"+name).Style(
				s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Tooltip(locales.SubagentsSettingsConfigInvalidTip).Children(func() {
				ui.Icon(icons.TriangleAlert).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Danger))
			})
		})

		form.Switch(
			"subagents-sw-"+name,
			func() string { return locales.SubagentsSettingsEnableNamed(name) },
			enabledSig,
			func(on bool) { st.setDisabled(name, !on) },
		)

		buildRowIconAction("subagents-copy-"+name, icons.Copy, func() string { return locales.SubagentsSettingsDuplicateFor(name) }, action.IconToneMuted, func() {
			openRole(true)
		})
		st.buildRowRemoveButton(snapMemo, ctrlMemo, name)
	})
}

func roleNames(list []subagent.RoleSpec) []string {
	out := make([]string, len(list))
	for i, r := range list {
		out[i] = r.Name
	}
	return out
}

func toolCountLabel(def subagent.RoleSpec) string {
	if def.AllTools && !subagent.IsReadOnlyRole(def) {
		return locales.SubagentsSettingsAllTools()
	}
	return locales.SubagentsSettingsToolCount(len(def.Tools))
}

func sectionCardAttr(r ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(
			s.Radius(cur.RCard), s.Background(cur.SettingsCard),
			s.BorderColor(cur.SettingsCardBorder), theme.CardShadowAttr(cur.DarkMix),
		)
	})
}

func sectionCard(r ui.Reader[theme.Palette], key string, padY, padX, gap float32, body func()) {
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(padY, padX), s.Gap(gap), s.BorderWidth(1), sectionCardAttr(r),
	).Children(body)
}

func palFaint(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
}

func palLineSoft(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
}
