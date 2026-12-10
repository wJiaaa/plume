// settings_overlays.go 实现 SettingsOverlayContributor：添加/编辑代码托管账号模态窗（先验证再保存、PAT 零回显、权限与建令牌链接）与删除确认弹窗。
package pullrequests

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) openAccountEditor(existing *domain.AccountView) {
	ed := &accountEditorState{
		platform: forge.PlatformGitHub,
		baseURL:  forge.MetaFor(forge.PlatformGitHub).DefaultBaseURL,
		enabled:  true,
	}
	if existing != nil {
		ed.isEdit, ed.accountID, ed.platform = true, existing.ID, existing.Platform
		ed.baseURL, ed.label, ed.enabled = existing.BaseURL, existing.Label, existing.Enabled
		// 严禁把明文令牌回显到表单：编辑时 token 输入框始终留空，仅在重填时更新。
		ed.token = ""
	}
	ed.baseURLSig = ui.NewSignal(ed.baseURL)
	ed.tokenSig = ui.NewSignal("")
	ed.labelSig = ui.NewSignal(ed.label)
	ed.platOpenSig = ui.NewSignal(false)
	p.accountEditor = ed
	p.settingsErr = ""
	p.bumpSettings()
}

// HasSettingsOverlay 报告代码托管设置页当前是否展开添加/编辑模态窗或删除确认框。
func (p *Plugin) HasSettingsOverlay() bool {
	return p.accountEditor != nil || p.deleteTarget != nil
}

// ResetSettingsOverlays 在切离代码托管设置页或关闭设置弹窗时清理子浮层与未保存令牌草稿。
func (p *Plugin) ResetSettingsOverlays() {
	if p.accountEditor != nil {
		p.accountEditor.token = ""
		if p.accountEditor.tokenSig != nil && !p.inBuild {
			p.accountEditor.tokenSig.Set("")
		}
	}
	p.accountEditor = nil
	p.deleteTarget = nil
	p.bumpSettings()
}

// BuildSettingsOverlays 渲染代码托管设置页的顶层模态窗与确认弹窗。
func (p *Plugin) BuildSettingsOverlays(_ locales.Messages) {
	p.ensureSignals()
	c, r := ui.Current(), theme.Reader()

	ui.DynamicOn(func() *accountEditorState {
		_ = p.settingsRev.Get()
		return p.accountEditor
	}, func(ed *accountEditorState) {
		if ed == nil {
			return
		}
		p.buildAccountEditorModal(r, c, ed)
	})

	ui.DynamicOn(func() string {
		_ = p.settingsRev.Get()
		if p.deleteTarget == nil {
			return ""
		}
		return p.deleteTarget.ID
	}, func(delID string) {
		if delID == "" || p.deleteTarget == nil {
			return
		}
		p.buildAccountDeleteConfirm(c, *p.deleteTarget)
	})

	overlay.PopoverHost(func() bool {
		_ = p.settingsRev.Get()
		return p.accountEditor != nil && p.accountEditor.platOpen
	}, overlay.PopoverHostOptions{}, func() {
		if ed := p.accountEditor; ed != nil {
			p.buildPlatformPickerPopover(c, ed)
		}
	})
}

func (p *Plugin) buildAccountEditorModal(r ui.Reader[theme.Palette], c *ui.Context, ed *accountEditorState) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
	verifyingFn := p.settingsBool(func() bool { return ed.verifying })
	initM := prLocNow(c)
	titleFn := func() string {
		if ed.isEdit {
			return locales.PrSettingsEditAccount()
		}
		return locales.PrSettingsAddAccount()
	}

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "pr-acct-ed-backdrop",
		DialogKey:   "pr-acct-ed-dialog",
		Label:       func() string { return ui.Untrack(titleFn) },
		Width:       520,
		EstHeight:   470,
		BlockClose:  verifyingFn,
		BlockEscape: p.settingsBool(func() bool { return ed.platOpen || ed.verifying }),
		OnClose:     p.ResetSettingsOverlays,
		Body: func() {
			ui.Column().Key("pr-acct-ed-body").Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
				// 弹窗标题栏
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					ui.Text(titleFn).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(ink), s.Grow(1), s.MinWidth(0))
					action.IconButton(action.IconSpec{
						Key:        "pr-acct-ed-close",
						Icon:       icons.Close,
						Label:      prLocFn(c, locales.Messages.PrConfirmCancel),
						Size:       26,
						IconSize:   14,
						Disabled:   verifyingFn,
						ShrinkZero: true,
						OnClick:    p.ResetSettingsOverlays,
					})
				})

				// 1. 平台选择
				form.Field(form.FieldSpec{Key: "pr-ed-fld-plat", Label: initM.PrSettingsPlatform(), Required: true}, func() {
					form.Select(form.SelectSpec{
						Key:       "pr-ed-plat-sel",
						Label:     initM.PrSettingsPlatform(),
						Value:     p.settingsStr(func() string { return forge.MetaFor(ed.platform).DisplayName }),
						FillWidth: true,
						Open:      ed.platOpenSig.Get,
						Disabled:  ed.isEdit,
						Ref:       &ed.platAnchor,
						OnClick: func() {
							if ed.verifying {
								return
							}
							ed.platOpen = !ed.platOpen
							if ed.platOpenSig != nil {
								ed.platOpenSig.Set(ed.platOpen)
							}
							p.bumpSettings()
						},
					})
				})

				// 2. 实例地址
				form.Field(form.FieldSpec{Key: "pr-ed-fld-url", Label: initM.PrSettingsBaseURL(), Required: true}, func() {
					form.TextField(form.TextFieldSpec{
						BoxKey:      "pr-ed-url-box",
						InputKey:    "pr-ed-url-in",
						Value:       ed.baseURLSig,
						Label:       func() string { return initM.PrSettingsBaseURL() },
						Placeholder: func() string { return forge.MetaFor(ed.platform).DefaultBaseURL },
						Ref:         &ed.urlEl,
						OnChange:    func(v string) { ed.baseURL = v },
					})
				})

				// 3. 个人访问令牌（密码掩码、零回显）
				form.Field(form.FieldSpec{
					Key: "pr-ed-fld-tok", Label: initM.PrSettingsToken(), Hint: initM.PrSettingsTokenHint(), Required: !ed.isEdit,
				}, func() {
					buildPRPasswordField(r, c, ed, verifyingFn)
				})

				// 4. 所需权限与创建令牌链接
				ui.Column().Key("pr-ed-scopes-box").Style(
					s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space6), s.BorderWidth(1),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
					}),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
						ui.Text(prLocFn(c, locales.Messages.PrSettingsScopesLabel)).Style(
							s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.Grow(1), s.MinWidth(0),
						)
						action.Button(action.ButtonSpec{
							Key:     "pr-ed-create-tok-link",
							Label:   prLocFn(c, locales.Messages.PrSettingsCreateTokenLink),
							Icon:    icons.ExternalLink,
							Tone:    action.ToneGhost,
							Size:    action.SizeXS,
							OnClick: func() { p.openURL(forge.TokenCreateURL(ed.platform, ed.baseURL)) },
						})
					})
					ui.Text(func() string {
						_ = p.settingsRev.Get()
						meta := forge.MetaFor(ed.platform)
						if strings.HasPrefix(strings.ToLower(c.Locale()), "en") {
							return meta.ScopesEN
						}
						return meta.ScopesZH
					}).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(inkMuted))
				})

				// 5. 账号标签（可选）+ 内联错误提示
				form.Field(form.FieldSpec{Key: "pr-ed-fld-lbl", Label: initM.PrSettingsLabel()}, func() {
					form.TextField(form.TextFieldSpec{
						BoxKey:      "pr-ed-lbl-box",
						InputKey:    "pr-ed-lbl-in",
						Value:       ed.labelSig,
						Label:       func() string { return initM.PrSettingsLabel() },
						Placeholder: func() string { return forge.MetaFor(ed.platform).DisplayName },
						Ref:         &ed.labelEl,
						OnChange:    func(v string) { ed.label = v },
					})
				})
				ui.DynamicOn(p.settingsStr(func() string { return ed.errText }), func(errText string) {
					if errText != "" {
						ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.TextColor(danger))
					}
				})

				// 底部按钮：取消 + 验证并保存（主按钮居右下角最右侧）
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8), s.Padding(theme.Space4, 0, 0, 0)).Children(func() {
					action.Button(action.ButtonSpec{
						Key:      "pr-ed-cancel",
						Label:    prLocFn(c, locales.Messages.PrConfirmCancel),
						Tone:     action.ToneSecondary,
						Size:     action.SizeXL,
						Disabled: verifyingFn,
						OnClick:  p.ResetSettingsOverlays,
					})
					action.Button(action.ButtonSpec{
						Key: "pr-ed-save",
						Label: func() string {
							if verifyingFn() {
								return locales.PrSettingsVerifying()
							}
							return locales.PrSettingsVerifyAndSave()
						},
						Tone:     action.TonePrimary,
						Size:     action.SizeXL,
						Disabled: verifyingFn,
						OnClick:  func() { p.submitAccountEditor(prLocNow(c), ed) },
					})
				})
			})
		},
	})
}

func buildPRPasswordField(r ui.Reader[theme.Palette], c *ui.Context, ed *accountEditorState, verifyingFn func() bool) {
	box := ui.Row().Key("pr-ed-tok-box").Style(
		s.Width(s.Fill), s.Height(theme.HeightDefault), s.Padding(0, theme.Space8),
		s.Gap(theme.Space6), s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
				s.Hover(s.BorderColor(cur.InkFaint)), s.FocusWithin(s.BorderColor(cur.Accent)),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			)
		}),
	)
	box.Children(func() {
		tokIn := ui.TextInputBase(ed.tokenSig).
			Placeholder("ghp_... / glpat-... / ...").
			Password(true).
			OnChange(func() { ed.token = ed.tokenSig.Peek() })
		tokIn.Key("pr-ed-tok-in").
			Label(prLocFn(c, locales.Messages.PrSettingsToken)).
			Disabled(verifyingFn).
			Ref(&ed.tokenEl).
			Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontControl),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.TextColor(cur.Ink), s.CaretColor(cur.Ink), s.PlaceholderColor(cur.InkFaint))
				}),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func (p *Plugin) buildPlatformPickerPopover(c *ui.Context, ed *accountEditorState) {
	overlay.Popover(overlay.PopoverSpec{
		Key:       "pr-ed-plat-pop",
		Anchor:    ed.platAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     240,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     func() string { return prLocNow(c).PrSettingsPlatform() },
		OnClose: func() {
			ed.platOpen = false
			if ed.platOpenSig != nil {
				ed.platOpenSig.Set(false)
			}
			p.bumpSettings()
		},
		Body: func(_ ui.Element) {
			for _, plat := range forge.AllPlatforms {
				pl := plat
				pm := forge.MetaFor(pl)
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:              "pr-ed-plat-opt-" + string(pl),
					Title:            pm.DisplayName,
					Subtitle:         pm.DefaultBaseURL,
					Selected:         func() bool { return ed.platform == pl },
					ReserveCheckSlot: true,
					OnClick: func() {
						prevDefault := forge.MetaFor(ed.platform).DefaultBaseURL
						ed.platform = pl
						if strings.TrimSpace(ed.baseURL) == "" || strings.TrimSpace(ed.baseURL) == prevDefault {
							ed.baseURL = pm.DefaultBaseURL
							if ed.baseURLSig != nil {
								ed.baseURLSig.Set(ed.baseURL)
							}
						}
						ed.platOpen, ed.errText = false, ""
						if ed.platOpenSig != nil {
							ed.platOpenSig.Set(false)
						}
						p.bumpSettings()
					},
				})
			}
		},
	})
}

func (p *Plugin) submitAccountEditor(m locales.Messages, ed *accountEditorState) {
	svc := p.Service()
	if svc == nil || ed == nil || ed.verifying {
		return
	}
	draft := domain.AccountDraft{
		ID: ed.accountID, Platform: ed.platform, BaseURL: strings.TrimSpace(ed.baseURL),
		Token: strings.TrimSpace(ed.token), Label: strings.TrimSpace(ed.label), Enabled: ed.enabled,
	}
	ed.verifying, ed.errText = true, ""
	p.bumpSettings()

	run := func() {
		acct, err := svc.VerifyAndSaveAccount(p.activeCtx(), draft)
		p.dispatchUI(func() {
			cur := p.accountEditor
			if err != nil {
				if cur == ed {
					cur.verifying, cur.errText = false, err.Error()
				}
				p.requestRepaint()
				return
			}
			// 验证并保存成功后立即清空内存中的明文令牌草稿，绝不留存。
			if cur == ed {
				cur.token = ""
				if cur.tokenSig != nil {
					cur.tokenSig.Set("")
				}
				p.accountEditor = nil
			}
			p.notifyToast(m.PrSettingsVerifiedSaved(acct.DisplayTitle()), false)
			p.triggerRefreshAsync(true)
			p.requestRepaint()
		})
	}

	if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
		go run()
		return
	}
	run()
}

func (p *Plugin) buildAccountDeleteConfirm(c *ui.Context, acct domain.AccountView) {
	curM := prLocNow(c)
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "pr-acct-del-backdrop",
		DialogKey:    "pr-acct-del-dialog",
		Label:        curM.PrSettingsDeleteTitle(),
		Title:        curM.PrSettingsDeleteTitle(),
		Detail:       curM.PrSettingsDeleteDetail(acct.DisplayTitle()),
		CancelKey:    "pr-acct-del-cancel",
		CancelLabel:  func() string { return curM.PrConfirmCancel() },
		ConfirmKey:   "pr-acct-del-ok",
		ConfirmLabel: curM.PrSettingsDeleteBtn(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			p.deleteTarget = nil
			p.bumpSettings()
		},
		OnConfirm: func() {
			svc := p.Service()
			p.deleteTarget = nil
			if svc != nil {
				if err := svc.Store().Delete(acct.ID); err != nil {
					p.settingsErr = err.Error()
				} else {
					if p.filterAccount == acct.ID {
						p.filterAccount = ""
					}
					p.settingsErr = ""
					p.triggerRefreshAsync(true)
				}
			}
			p.bumpSettings()
		},
	})
}
