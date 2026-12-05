// settings_overlays.go 实现 SettingsOverlayContributor：添加/编辑代码托管账号模态窗（先验证再保存、PAT 零回显、权限与建令牌链接）与删除确认弹窗。
package pullrequests

import (
	"strings"

	"github.com/egoist/mygo/ui"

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
	p.uiMu.Lock()
	p.accountEditor = ed
	p.settingsErr = ""
	p.uiMu.Unlock()
}

// HasSettingsOverlay 报告代码托管设置页当前是否展开添加/编辑模态窗或删除确认框。
func (p *Plugin) HasSettingsOverlay() bool {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	return p.accountEditor != nil || p.deleteTarget != nil
}

// ResetSettingsOverlays 在切离代码托管设置页或关闭设置弹窗时清理子浮层与未保存令牌草稿。
func (p *Plugin) ResetSettingsOverlays() {
	p.uiMu.Lock()
	if p.accountEditor != nil {
		p.accountEditor.token = ""
	}
	p.accountEditor = nil
	p.deleteTarget = nil
	p.uiMu.Unlock()
}

// BuildSettingsOverlays 渲染代码托管设置页的顶层模态窗与确认弹窗。
func (p *Plugin) BuildSettingsOverlays(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	p.uiMu.Lock()
	ed := p.accountEditor
	del := p.deleteTarget
	p.uiMu.Unlock()

	if ed != nil {
		p.buildAccountEditorModal(c, pal, m, ed)
		if ed.platOpen {
			p.buildPlatformPickerPopover(c, pal, m, ed)
		}
	}
	if del != nil {
		p.buildAccountDeleteConfirm(c, pal, m, *del)
	}
}

func (p *Plugin) buildAccountEditorModal(c *ui.Context, pal theme.Palette, m locales.Messages, ed *accountEditorState) {
	title := m.PrSettingsAddAccount()
	if ed.isEdit {
		title = m.PrSettingsEditAccount()
	}
	meta := forge.MetaFor(ed.platform)
	scopes := meta.ScopesZH
	if strings.HasPrefix(strings.ToLower(c.Locale()), "en") {
		scopes = meta.ScopesEN
	}

	overlay.ModalDialog(c, pal, overlay.ModalDialogSpec{
		BackdropKey: "pr-acct-ed-backdrop",
		DialogKey:   "pr-acct-ed-dialog",
		Label:       title,
		Width:       520,
		EstHeight:   470,
		BlockClose:  ed.verifying,
		BlockEscape: ed.platOpen || ed.verifying,
		OnClose: func() {
			p.ResetSettingsOverlays()
			c.Invalidate()
		},
		Body: func() {
			ui.Column(c.Key("pr-acct-ed-body")).FillWidth().Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				// 弹窗标题栏
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).
						TextColor(pal.Ink).Grow(1).MinWidth(0)
					action.IconButton(c, pal, action.IconSpec{
						Key:        "pr-acct-ed-close",
						Icon:       icons.Close,
						Label:      m.PrConfirmCancel(),
						Size:       26,
						IconSize:   14,
						Radius:     pal.RBtn,
						Disabled:   ed.verifying,
						ShrinkZero: true,
						OnClick: func() {
							p.ResetSettingsOverlays()
							c.Invalidate()
						},
					})
				})

				// 1. 平台选择
				form.Field(c, pal, form.FieldSpec{
					Key:      "pr-ed-fld-plat",
					Label:    m.PrSettingsPlatform(),
					Required: true,
				}, func() {
					form.Select(c, pal, form.SelectSpec{
						Key:       "pr-ed-plat-sel",
						Label:     m.PrSettingsPlatform(),
						Value:     meta.DisplayName,
						FillWidth: true,
						Open:      ed.platOpen,
						Disabled:  ed.verifying || ed.isEdit,
						Anchor:    &ed.platAnchor,
						OnClick: func() {
							ed.platOpen = !ed.platOpen
							c.Invalidate()
						},
					})
				})

				// 2. 实例地址
				form.Field(c, pal, form.FieldSpec{
					Key:      "pr-ed-fld-url",
					Label:    m.PrSettingsBaseURL(),
					Required: true,
				}, func() {
					form.TextField(c, pal, form.TextFieldSpec{
						BoxKey:      "pr-ed-url-box",
						InputKey:    "pr-ed-url-in",
						Value:       &ed.baseURL,
						Label:       m.PrSettingsBaseURL(),
						Placeholder: meta.DefaultBaseURL,
						Disabled:    ed.verifying,
						Handle:      &ed.urlHandle,
					})
				})

				// 3. 个人访问令牌（密码掩码、零回显）
				form.Field(c, pal, form.FieldSpec{
					Key:      "pr-ed-fld-tok",
					Label:    m.PrSettingsToken(),
					Hint:     m.PrSettingsTokenHint(),
					Required: !ed.isEdit,
				}, func() {
					_, tokIn := form.TextField(c, pal, form.TextFieldSpec{
						BoxKey:      "pr-ed-tok-box",
						InputKey:    "pr-ed-tok-in",
						Value:       &ed.token,
						Label:       m.PrSettingsToken(),
						Placeholder: "ghp_... / glpat-... / ...",
						Disabled:    ed.verifying,
						Handle:      &ed.tokenHandle,
					})
					tokIn.Password()
				})

				// 4. 所需权限与创建令牌链接
				ui.Column(c.Key("pr-ed-scopes-box")).FillWidth().Padding(theme.Space10, theme.Space12).
					Gap(theme.Space6).Radius(pal.RSM).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.PrSettingsScopesLabel()).FontSize(theme.FontLabel).
							FontWeight(theme.WeightMedium).TextColor(pal.Ink).Grow(1).MinWidth(0)
						action.Button(c, pal, action.ButtonSpec{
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
					ui.Text(c, scopes).FontSize(11.5).LineHeight(1.45).TextColor(pal.InkMuted)
				})

				// 5. 账号标签（可选）
				form.Field(c, pal, form.FieldSpec{
					Key:   "pr-ed-fld-lbl",
					Label: m.PrSettingsLabel(),
					Error: ed.errText,
				}, func() {
					form.TextField(c, pal, form.TextFieldSpec{
						BoxKey:      "pr-ed-lbl-box",
						InputKey:    "pr-ed-lbl-in",
						Value:       &ed.label,
						Label:       m.PrSettingsLabel(),
						Placeholder: meta.DisplayName,
						Disabled:    ed.verifying,
						Handle:      &ed.labelHandle,
					})
				})

				// 底部按钮：取消 + 验证并保存（主按钮居右下角最右侧）
				ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space8).Padding(theme.Space4, 0, 0, 0).Children(func() {
					overlay.DialogActionButton(c, pal, "pr-ed-cancel", m.PrConfirmCancel(), overlay.DialogToneSecondary, ed.verifying, func() {
						p.ResetSettingsOverlays()
						c.Invalidate()
					})
					saveLabel := m.PrSettingsVerifyAndSave()
					if ed.verifying {
						saveLabel = m.PrSettingsVerifying()
					}
					overlay.DialogActionButton(c, pal, "pr-ed-save", saveLabel, overlay.DialogTonePrimary, ed.verifying, func() {
						p.submitAccountEditor(c, m, ed)
					})
				})
			})
		},
	})
}

func (p *Plugin) buildPlatformPickerPopover(c *ui.Context, pal theme.Palette, m locales.Messages, ed *accountEditorState) {
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          "pr-ed-plat-pop",
		AnchorHandle: ed.platAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        240,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.PrSettingsPlatform(),
		OnClose: func() {
			ed.platOpen = false
			c.Invalidate()
		},
		Body: func(_ ui.Element) {
			for _, plat := range forge.AllPlatforms {
				pl := plat
				pm := forge.MetaFor(pl)
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:      "pr-ed-plat-opt-" + string(pl),
					Title:    pm.DisplayName,
					Subtitle: pm.DefaultBaseURL,
					Selected: ed.platform == pl,
					OnClick: func() {
						prevDefault := forge.MetaFor(ed.platform).DefaultBaseURL
						ed.platform = pl
						if strings.TrimSpace(ed.baseURL) == "" || strings.TrimSpace(ed.baseURL) == prevDefault {
							ed.baseURL = pm.DefaultBaseURL
						}
						ed.platOpen = false
						ed.errText = ""
						c.Invalidate()
					},
				})
			}
		},
	})
}

func (p *Plugin) submitAccountEditor(c *ui.Context, m locales.Messages, ed *accountEditorState) {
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
	if c != nil {
		c.Invalidate()
	}

	run := func() {
		acct, err := svc.VerifyAndSaveAccount(p.activeCtx(), draft)
		p.dispatchUI(func() {
			p.uiMu.Lock()
			cur := p.accountEditor
			if err != nil {
				if cur == ed {
					cur.verifying = false
					cur.errText = err.Error()
				}
				p.uiMu.Unlock()
				p.requestRepaint()
				return
			}
			// 验证并保存成功后立即清空内存中的明文令牌草稿，绝不留存。
			if cur == ed {
				cur.token = ""
				p.accountEditor = nil
			}
			p.uiMu.Unlock()

			p.notifyToast(m.PrSettingsVerifiedSaved(acct.DisplayTitle()), false)
			p.triggerRefreshAsync(true)
			p.requestRepaint()
		})
	}

	if p.app != nil && p.app.Update != nil {
		go run()
		return
	}
	run()
}

func (p *Plugin) buildAccountDeleteConfirm(c *ui.Context, pal theme.Palette, m locales.Messages, acct domain.AccountView) {
	overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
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
			p.uiMu.Lock()
			p.deleteTarget = nil
			p.uiMu.Unlock()
			c.Invalidate()
		},
		OnConfirm: func() {
			svc := p.Service()
			p.uiMu.Lock()
			p.deleteTarget = nil
			p.uiMu.Unlock()
			if svc != nil {
				if err := svc.Store().Delete(acct.ID); err != nil {
					p.uiMu.Lock()
					p.settingsErr = err.Error()
					p.uiMu.Unlock()
				} else {
					p.uiMu.Lock()
					if p.filterAccount == acct.ID {
						p.filterAccount = ""
					}
					p.settingsErr = ""
					p.uiMu.Unlock()
					p.triggerRefreshAsync(true)
				}
			}
			c.Invalidate()
		},
	})
}
