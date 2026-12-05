// settings.go 实现 SettingsContributor（设置 › 代码托管）：账号列表、零回显令牌状态、启用/停用切换与编辑删除入口。
package pullrequests

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildSettingsBody 渲染「设置 › 代码托管」页面主体。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	svc := p.Service()
	if svc == nil {
		return
	}
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	accounts := svc.Store().List()
	vaultUnreadable := svc.Store().VaultUnreadable()

	p.uiMu.Lock()
	settingsErr := p.settingsErr
	p.uiMu.Unlock()

	ui.Column(c.Key("pr-settings-body")).FillWidth().Gap(theme.Space16).Children(func() {
		if vaultUnreadable {
			feedback.Banner(c, pal, feedback.BannerSpec{
				Key:   "pr-settings-vault-warn",
				Tone:  feedback.BannerWarning,
				Icon:  icons.ShieldAlert,
				Title: m.PrSettingsVaultWarning(),
			})
		}
		if settingsErr != "" {
			feedback.Banner(c, pal, feedback.BannerSpec{
				Key:   "pr-settings-err",
				Tone:  feedback.BannerDanger,
				Icon:  icons.CircleAlert,
				Title: settingsErr,
			})
		}

		// 顶部操作栏：添加账号按钮 + 前往拉取请求页
		ui.Row(c.Key("pr-settings-top-actions")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:   "pr-settings-add-btn",
				Label: m.PrSettingsAddAccount(),
				Icon:  icons.Plus,
				Tone:  action.TonePrimary,
				Size:  action.SizeMD,
				OnClick: func() {
					p.openAccountEditor(nil)
					c.Invalidate()
				},
			})
			if len(accounts) > 0 {
				action.Button(c, pal, action.ButtonSpec{
					Key:   "pr-settings-open-page-btn",
					Label: m.PrCmdOpenTitle(),
					Icon:  icons.GitPullRequestArrow,
					Tone:  action.ToneOutline,
					Size:  action.SizeMD,
					OnClick: func() {
						p.OpenPullRequestsPage(c, "")
					},
				})
			}
			ui.Spacer(c)
		})

		if len(accounts) == 0 {
			display.Card(c, pal, display.CardSpec{Key: "pr-settings-empty-card"}, func() {
				ui.Box(c).FillWidth().Padding(theme.Space20).Center().Children(func() {
					ui.Text(c, m.PrSettingsNoAccounts()).FontSize(theme.FontCaption).
						LineHeight(1.5).TextColor(pal.InkMuted)
				})
			})
			return
		}

		ui.Column(c.Key("pr-settings-acct-list")).FillWidth().Gap(theme.Space10).Children(func() {
			for _, acct := range accounts {
				p.buildAccountCard(c, pal, m, acct, reduced)
			}
		})
	})
}

func (p *Plugin) buildAccountCard(c *ui.Context, pal theme.Palette, m locales.Messages, acct domain.AccountView, reduced bool) {
	a := acct
	meta := forge.MetaFor(a.Platform)
	tokText := m.PrSettingsTokenSaved()
	tokTone := display.BadgeSuccess
	if !a.HasToken {
		tokText = m.PrSettingsTokenMissing()
		tokTone = display.BadgeWarning
	}

	display.Card(c, pal, display.CardSpec{Key: "pr-acct-card-" + a.ID}, func() {
		ui.Row(c).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
			buildInitialAvatar(c, pal, a.Username, 32)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
					ui.Text(c, a.DisplayTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
						TextColor(pal.Ink).SingleLine()
					display.Badge(c, pal, display.BadgeSpec{
						Key:  "pr-acct-plat-" + a.ID,
						Text: meta.DisplayName,
						Tone: display.BadgeNeutral,
					})
					display.Badge(c, pal, display.BadgeSpec{
						Key:  "pr-acct-tok-" + a.ID,
						Text: tokText,
						Tone: tokTone,
						Dot:  true,
					})
				})
				sub := a.BaseURL
				if a.Username != "" {
					sub = fmt.Sprintf("@%s · %s", a.Username, a.BaseURL)
				}
				ui.Text(c, sub).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine()
			})

			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				form.Switch(c, pal, "pr-acct-sw-"+a.ID, a.DisplayTitle(), a.Enabled, reduced, func(next bool) {
					svc := p.Service()
					if svc == nil {
						return
					}
					if _, err := svc.Store().SetEnabled(a.ID, next); err != nil {
						p.uiMu.Lock()
						p.settingsErr = err.Error()
						p.uiMu.Unlock()
					} else {
						p.uiMu.Lock()
						p.settingsErr = ""
						p.uiMu.Unlock()
						p.triggerRefreshAsync(false)
					}
					c.Invalidate()
				})
				action.IconButton(c, pal, action.IconSpec{
					Key:        "pr-acct-edit-" + a.ID,
					Icon:       icons.Pencil,
					Label:      m.PrSettingsEditAccount(),
					Tooltip:    m.PrSettingsEditAccount(),
					Size:       28,
					IconSize:   14,
					Radius:     pal.RBtn,
					ShrinkZero: true,
					OnClick: func() {
						cp := a
						p.openAccountEditor(&cp)
						c.Invalidate()
					},
				})
				action.IconButton(c, pal, action.IconSpec{
					Key:        "pr-acct-del-" + a.ID,
					Icon:       icons.Trash2,
					Label:      m.PrSettingsDeleteBtn(),
					Tooltip:    m.PrSettingsDeleteBtn(),
					Size:       28,
					IconSize:   14,
					Radius:     pal.RBtn,
					Tone:       action.IconToneGhost,
					ShrinkZero: true,
					OnClick: func() {
						cp := a
						p.uiMu.Lock()
						p.deleteTarget = &cp
						p.uiMu.Unlock()
						c.Invalidate()
					},
				})
			})
		})
	})
}
