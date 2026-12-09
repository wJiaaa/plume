// settings_overlays.go 实现 SettingsOverlayContributor：添加/编辑代码托管账号模态窗（先验证再保存、PAT 零回显、权限与建令牌链接）与删除确认弹窗。
package pullrequests

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) openAccountEditor(existing *domain.AccountView) {
	ed := &accountEditorState{
		platform: forge.PlatformGitHub,
		baseURL:  forge.MetaFor(forge.PlatformGitHub).DefaultBaseURL,
		enabled:  true,
	}
	if existing != nil {
		ed.isEdit = true
		ed.accountID = existing.ID
		ed.platform = existing.Platform
		ed.baseURL = existing.BaseURL
		ed.label = existing.Label
		ed.enabled = existing.Enabled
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
func (p *Plugin) BuildSettingsOverlays(pal theme.Palette, m locales.Messages) {
	p.ensureSignals()
	ui.DynamicOn(p.settingsRev.Get, func(uint64) {
		p.inBuild = true
		defer func() { p.inBuild = false }()

		if ed := p.accountEditor; ed != nil {
			p.buildAccountEditorModal(pal, m, ed)
		}
		if del := p.deleteTarget; del != nil {
			p.buildAccountDeleteConfirm(pal, m, *del)
		}
	})
	overlay.PopoverHost(pal, func() bool {
		_ = p.settingsRev.Get()
		return p.accountEditor != nil && p.accountEditor.platOpen
	}, overlay.PopoverHostOptions{}, func() {
		if ed := p.accountEditor; ed != nil {
			p.buildPlatformPickerPopover(pal, m, ed)
		}
	})
}

func (p *Plugin) buildAccountEditorModal(pal theme.Palette, m locales.Messages, ed *accountEditorState) {
	title := m.PrSettingsAddAccount()
	if ed.isEdit {
		title = m.PrSettingsEditAccount()
	}
	meta := forge.MetaFor(ed.platform)
	scopes := meta.ScopesZH
	if strings.HasPrefix(strings.ToLower(ui.Current().Locale()), "en") {
		scopes = meta.ScopesEN
	}

	overlay.ModalDialog(pal, overlay.ModalDialogSpec{
		BackdropKey: "pr-acct-ed-backdrop",
		DialogKey:   "pr-acct-ed-dialog",
		Label:       title,
		Width:       520,
		EstHeight:   470,
		BlockClose:  ed.verifying,
		BlockEscape: ed.platOpen || ed.verifying,
		OnClose:     p.ResetSettingsOverlays,
		Body: func() {
			ui.Column().Key("pr-acct-ed-body").Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
				// 弹窗标题栏
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
						s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0),
					)
					action.IconButton(pal, action.IconSpec{
						Key:        "pr-acct-ed-close",
						Icon:       icons.Close,
						Label:      m.PrConfirmCancel(),
						Size:       26,
						IconSize:   14,
						Radius:     pal.RBtn,
						Disabled:   ed.verifying,
						ShrinkZero: true,
						OnClick:    p.ResetSettingsOverlays,
					})
				})

				// 1. 平台选择
				form.Field(pal, form.FieldSpec{
					Key:      "pr-ed-fld-plat",
					Label:    m.PrSettingsPlatform(),
					Required: true,
				}, func() {
					form.Select(pal, form.SelectSpec{
						Key:       "pr-ed-plat-sel",
						Label:     m.PrSettingsPlatform(),
						Value:     meta.DisplayName,
						FillWidth: true,
						Open:      ed.platOpenSig,
						Disabled:  ed.verifying || ed.isEdit,
						Ref:       &ed.platAnchor,
						OnClick: func() {
							ed.platOpen = !ed.platOpen
							if ed.platOpenSig != nil {
								ed.platOpenSig.Set(ed.platOpen)
							}
							p.bumpSettings()
						},
					})
				})

				// 2. 实例地址
				form.Field(pal, form.FieldSpec{
					Key:      "pr-ed-fld-url",
					Label:    m.PrSettingsBaseURL(),
					Required: true,
				}, func() {
					form.TextField(pal, form.TextFieldSpec{
						BoxKey:      "pr-ed-url-box",
						InputKey:    "pr-ed-url-in",
						Value:       ed.baseURLSig,
						Label:       m.PrSettingsBaseURL(),
						Placeholder: meta.DefaultBaseURL,
						Disabled:    ed.verifying,
						Ref:         &ed.urlEl,
						OnChange:    func(v string) { ed.baseURL = v },
					})
				})

				// 3. 个人访问令牌（密码掩码、零回显）
				form.Field(pal, form.FieldSpec{
					Key:      "pr-ed-fld-tok",
					Label:    m.PrSettingsToken(),
					Hint:     m.PrSettingsTokenHint(),
					Required: !ed.isEdit,
				}, func() {
					buildPRPasswordField(pal, ed, m.PrSettingsToken())
				})

				// 4. 所需权限与创建令牌链接
				ui.Column().Key("pr-ed-scopes-box").Style(
					s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12),
					s.Gap(theme.Space6), s.Radius(pal.RSM), s.Background(pal.Card),
					s.BorderWidth(1), s.BorderColor(pal.LineSoft),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
						ui.Text(m.PrSettingsScopesLabel()).Style(
							s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
							s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0),
						)
						action.Button(pal, action.ButtonSpec{
							Key:   "pr-ed-create-tok-link",
							Label: m.PrSettingsCreateTokenLink(),
							Icon:  icons.ExternalLink,
							Tone:  action.ToneGhost,
							Size:  action.SizeXS,
							OnClick: func() {
								p.openURL(forge.TokenCreateURL(ed.platform, ed.baseURL))
							},
						})
					})
					ui.Text(scopes).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(pal.InkMuted))
				})

				// 5. 账号标签（可选）
				form.Field(pal, form.FieldSpec{
					Key:   "pr-ed-fld-lbl",
					Label: m.PrSettingsLabel(),
					Error: ed.errText,
				}, func() {
					form.TextField(pal, form.TextFieldSpec{
						BoxKey:      "pr-ed-lbl-box",
						InputKey:    "pr-ed-lbl-in",
						Value:       ed.labelSig,
						Label:       m.PrSettingsLabel(),
						Placeholder: meta.DisplayName,
						Disabled:    ed.verifying,
						Ref:         &ed.labelEl,
						OnChange:    func(v string) { ed.label = v },
					})
				})

				// 底部按钮：取消 + 验证并保存（主按钮居右下角最右侧）
				ui.Row().Style(
					s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8), s.Padding(theme.Space4, 0, 0, 0),
				).Children(func() {
					overlay.DialogActionButton(pal, "pr-ed-cancel", m.PrConfirmCancel(), overlay.DialogToneSecondary, ed.verifying, p.ResetSettingsOverlays)
					saveLabel := m.PrSettingsVerifyAndSave()
					if ed.verifying {
						saveLabel = m.PrSettingsVerifying()
					}
					overlay.DialogActionButton(pal, "pr-ed-save", saveLabel, overlay.DialogTonePrimary, ed.verifying, func() {
						p.submitAccountEditor(m, ed)
					})
				})
			})
		},
	})
}

func buildPRPasswordField(pal theme.Palette, ed *accountEditorState, label string) {
	box := ui.Row().Key("pr-ed-tok-box").Style(
		s.Width(s.Fill), s.Height(theme.HeightDefault), s.Padding(0, theme.Space8),
		s.Gap(theme.Space6), s.Radius(pal.RBtn), s.Background(pal.Input),
		s.BorderWidth(1), s.BorderColor(pal.Line), s.Align(s.Center),
		s.Hover(s.BorderColor(pal.InkFaint)), s.FocusWithin(s.BorderColor(pal.Accent)),
		theme.HoverWithAttr(motion.FieldFocusSpec(), pal.Animating),
	)
	box.Children(func() {
		tokIn := ui.TextInputBase(ed.tokenSig).
			Placeholder("ghp_... / glpat-... / ...").
			Password(true).
			OnChange(func() { ed.token = ed.tokenSig.Peek() })
		tokIn.Key("pr-ed-tok-in").
			Label(label).
			Disabled(ed.verifying).
			Ref(&ed.tokenEl).
			Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontControl),
				s.TextColor(pal.Ink), s.CaretColor(pal.Ink), s.PlaceholderColor(pal.InkFaint),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func (p *Plugin) buildPlatformPickerPopover(pal theme.Palette, m locales.Messages, ed *accountEditorState) {
	overlay.Popover(pal, overlay.PopoverSpec{
		Key:       "pr-ed-plat-pop",
		Anchor:    ed.platAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     240,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     m.PrSettingsPlatform(),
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
				overlay.MenuItem(pal, overlay.MenuItemSpec{
					Key:              "pr-ed-plat-opt-" + string(pl),
					Title:            pm.DisplayName,
					Subtitle:         pm.DefaultBaseURL,
					Selected:         ed.platform == pl,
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
						ed.platOpen = false
						if ed.platOpenSig != nil {
							ed.platOpenSig.Set(false)
						}
						ed.errText = ""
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
		ID:       ed.accountID,
		Platform: ed.platform,
		BaseURL:  strings.TrimSpace(ed.baseURL),
		Token:    strings.TrimSpace(ed.token),
		Label:    strings.TrimSpace(ed.label),
		Enabled:  ed.enabled,
	}
	ed.verifying = true
	ed.errText = ""
	p.bumpSettings()

	run := func() {
		acct, err := svc.VerifyAndSaveAccount(p.activeCtx(), draft)
		p.dispatchUI(func() {
			cur := p.accountEditor
			if err != nil {
				if cur == ed {
					cur.verifying = false
					cur.errText = err.Error()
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

func (p *Plugin) buildAccountDeleteConfirm(pal theme.Palette, m locales.Messages, acct domain.AccountView) {
	overlay.ConfirmDialog(pal, overlay.ConfirmDialogSpec{
		BackdropKey:  "pr-acct-del-backdrop",
		DialogKey:    "pr-acct-del-dialog",
		Label:        m.PrSettingsDeleteTitle(),
		Title:        m.PrSettingsDeleteTitle(),
		Detail:       m.PrSettingsDeleteDetail(acct.DisplayTitle()),
		CancelKey:    "pr-acct-del-cancel",
		CancelLabel:  m.PrConfirmCancel(),
		ConfirmKey:   "pr-acct-del-ok",
		ConfirmLabel: m.PrSettingsDeleteBtn(),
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
