// settings.go 实现 SettingsContributor（设置 › 代码托管）：账号列表、零回显令牌状态、启用/停用切换与编辑删除入口。
package pullrequests

import (
	"fmt"

	s "github.com/egoist/mygo/style"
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
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	svc := p.Service()
	if svc == nil {
		return
	}
	p.ensureSignals()

	ui.Column().Key("pr-settings-body").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		ui.DynamicOn(p.settingsRev.Get, func(uint64) {
			p.inBuild = true
			defer func() { p.inBuild = false }()

			reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
			accounts := svc.Store().List()
			vaultUnreadable := svc.Store().VaultUnreadable()
			settingsErr := p.settingsErr

			if vaultUnreadable {
				feedback.Banner(pal, feedback.BannerSpec{
					Key:   "pr-settings-vault-warn",
					Tone:  feedback.BannerWarning,
					Icon:  icons.ShieldAlert,
					Title: m.PrSettingsVaultWarning(),
				})
			}
			if settingsErr != "" {
				feedback.Banner(pal, feedback.BannerSpec{
					Key:   "pr-settings-err",
					Tone:  feedback.BannerDanger,
					Icon:  icons.CircleAlert,
					Title: settingsErr,
				})
			}

			// 顶部操作栏：添加账号按钮 + 前往拉取请求页
			ui.Row().Key("pr-settings-top-actions").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				action.Button(pal, action.ButtonSpec{
					Key:   "pr-settings-add-btn",
					Label: m.PrSettingsAddAccount(),
					Icon:  icons.Plus,
					Tone:  action.TonePrimary,
					Size:  action.SizeMD,
					OnClick: func() {
						p.openAccountEditor(nil)
					},
				})
				if len(accounts) > 0 {
					action.Button(pal, action.ButtonSpec{
						Key:   "pr-settings-open-page-btn",
						Label: m.PrCmdOpenTitle(),
						Icon:  icons.GitPullRequestArrow,
						Tone:  action.ToneOutline,
						Size:  action.SizeMD,
						OnClick: func() {
							p.OpenPullRequestsPage("")
						},
					})
				}
				ui.Spacer()
			})

			if len(accounts) == 0 {
				display.Card(pal, display.CardSpec{Key: "pr-settings-empty-card"}, func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(m.PrSettingsNoAccounts()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(pal.InkMuted))
					})
				})
				return
			}

			ui.Column().Key("pr-settings-acct-list").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
				for _, acct := range accounts {
					p.buildAccountCard(pal, m, acct, reduced)
				}
			})
		})
	})
}

func (p *Plugin) buildAccountCard(pal theme.Palette, m locales.Messages, acct domain.AccountView, reduced bool) {
	a := acct
	meta := forge.MetaFor(a.Platform)
	tokText := m.PrSettingsTokenSaved()
	tokTone := display.BadgeSuccess
	if !a.HasToken {
		tokText = m.PrSettingsTokenMissing()
		tokTone = display.BadgeWarning
	}

	display.Card(pal, display.CardSpec{Key: "pr-acct-card-" + a.ID}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			buildInitialAvatar(pal, a.Username, 32)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
					ui.Text(a.DisplayTitle()).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true),
					)
					display.Badge(pal, display.BadgeSpec{
						Key:  "pr-acct-plat-" + a.ID,
						Text: meta.DisplayName,
						Tone: display.BadgeNeutral,
					})
					display.Badge(pal, display.BadgeSpec{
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
				ui.Text(sub).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted), s.SingleLine(true))
			})

			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				form.Switch(pal, "pr-acct-sw-"+a.ID, a.DisplayTitle(), ui.NewSignal(a.Enabled), reduced, func(next bool) {
					svc := p.Service()
					if svc == nil {
						return
					}
					if _, err := svc.Store().SetEnabled(a.ID, next); err != nil {
						p.settingsErr = err.Error()
					} else {
						p.settingsErr = ""
						p.triggerRefreshAsync(false)
					}
					p.bumpSettings()
				})
				action.IconButton(pal, action.IconSpec{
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
					},
				})
				action.IconButton(pal, action.IconSpec{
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
						p.deleteTarget = &cp
						p.bumpSettings()
					},
				})
			})
		})
	})
}
