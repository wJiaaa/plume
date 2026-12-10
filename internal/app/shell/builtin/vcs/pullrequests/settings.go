// settings.go 实现 SettingsContributor（设置 › 代码托管）：账号列表、零回显令牌状态、启用/停用切换与编辑删除入口。
package pullrequests

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"slices"
	"strings"
	"unicode/utf8"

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
func (p *Plugin) BuildSettingsBody(_ locales.Messages) {
	svc := p.Service()
	if svc == nil {
		return
	}
	p.ensureSignals()
	c, r := ui.Current(), theme.Reader()

	acctsMemo := ui.NewMemoFunc(func() []domain.AccountView {
		_ = p.settingsRev.Get()
		return svc.Store().List()
	}, slices.Equal)

	ui.Column().Key("pr-settings-body").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		ui.Show(p.settingsBool(func() bool { return svc.Store().VaultUnreadable() }), func() {
			feedback.Banner(feedback.BannerSpec{
				Key:   "pr-settings-vault-warn",
				Tone:  feedback.BannerWarning,
				Icon:  icons.ShieldAlert,
				Title: locales.PrSettingsVaultWarning,
			})
		})
		ui.DynamicOn(p.settingsStr(func() string { return p.settingsErr }), func(errMsg string) {
			if errMsg == "" {
				return
			}
			feedback.Banner(feedback.BannerSpec{
				Key:   "pr-settings-err",
				Tone:  feedback.BannerDanger,
				Icon:  icons.CircleAlert,
				Title: func() string { return errMsg },
			})
		})

		// 顶部操作栏：添加账号按钮 + 前往拉取请求页。
		ui.Row().Key("pr-settings-top-actions").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			action.Button(action.ButtonSpec{
				Key:     "pr-settings-add-btn",
				Label:   prLocFn(c, locales.Messages.PrSettingsAddAccount),
				Icon:    icons.Plus,
				Tone:    action.TonePrimary,
				Size:    action.SizeMD,
				OnClick: func() { p.openAccountEditor(nil) },
			})
			ui.Show(func() bool { return len(acctsMemo.Get()) > 0 }, func() {
				action.Button(action.ButtonSpec{
					Key:     "pr-settings-open-page-btn",
					Label:   prLocFn(c, locales.Messages.PrCmdOpenTitle),
					Icon:    icons.GitPullRequestArrow,
					Tone:    action.ToneOutline,
					Size:    action.SizeMD,
					OnClick: func() { p.OpenPullRequestsPage("") },
				})
			})
			ui.Spacer()
		})

		ui.Show(func() bool { return len(acctsMemo.Get()) == 0 }, func() {
			display.Card(display.CardSpec{Key: "pr-settings-empty-card"}, func() {
				ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(prLocFn(c, locales.Messages.PrSettingsNoAccounts)).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.5),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)
				})
			})
		})

		ui.Show(func() bool { return len(acctsMemo.Get()) > 0 }, func() {
			ui.Column().Key("pr-settings-acct-list").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
				ui.For(acctsMemo, func(a domain.AccountView) string { return a.ID }, func(acct domain.AccountView) {
					p.buildAccountCard(r, c, acct)
				})
			})
		})
	})
}

func (p *Plugin) buildAccountCard(r ui.Reader[theme.Palette], c *ui.Context, a domain.AccountView) {
	meta := forge.MetaFor(a.Platform)
	curM := prLocNow(c)
	tokText, tokTone := curM.PrSettingsTokenSaved(), display.BadgeSuccess
	if !a.HasToken {
		tokText, tokTone = curM.PrSettingsTokenMissing(), display.BadgeWarning
	}
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	enabledSig := ui.NewSignal(a.Enabled)

	display.Card(display.CardSpec{Key: "pr-acct-card-" + a.ID}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			buildInitialAvatar(r, a.Username, 32)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
					ui.Text(a.DisplayTitle()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.SingleLine(true))
					display.Badge(display.BadgeSpec{
						Key:  "pr-acct-plat-" + a.ID,
						Text: func() string { return meta.DisplayName },
						Tone: display.BadgeNeutral,
					})
					display.Badge(display.BadgeSpec{
						Key:  "pr-acct-tok-" + a.ID,
						Text: func() string { return tokText },
						Tone: tokTone,
						Dot:  true,
					})
				})
				sub := a.BaseURL
				if a.Username != "" {
					sub = fmt.Sprintf("@%s · %s", a.Username, a.BaseURL)
				}
				ui.Text(sub).Style(s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.SingleLine(true))
			})

			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				form.Switch("pr-acct-sw-"+a.ID, a.DisplayTitle(), enabledSig, func(next bool) {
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
				action.IconButton(action.IconSpec{
					Key:        "pr-acct-edit-" + a.ID,
					Icon:       icons.Pencil,
					Label:      prLocFn(c, locales.Messages.PrSettingsEditAccount),
					Tooltip:    prLocFn(c, locales.Messages.PrSettingsEditAccount),
					Size:       28,
					IconSize:   14,
					ShrinkZero: true,
					OnClick: func() {
						cp := a
						p.openAccountEditor(&cp)
					},
				})
				action.IconButton(action.IconSpec{
					Key:        "pr-acct-del-" + a.ID,
					Icon:       icons.Trash2,
					Label:      prLocFn(c, locales.Messages.PrSettingsDeleteBtn),
					Tooltip:    prLocFn(c, locales.Messages.PrSettingsDeleteBtn),
					Size:       28,
					IconSize:   14,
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

func (p *Plugin) buildAvatar(r ui.Reader[theme.Palette], name, avatarURL, baseURL string, size float32) {
	if bmp := p.cachedAvatarBitmap(avatarURL, baseURL); bmp != nil {
		ui.Box().Style(
			s.Width(size), s.Height(size), s.Radius(size/2), s.Overflow(s.Clip), s.NoShrink(true),
			s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Card })),
		).Children(func() {
			ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
		return
	}
	buildInitialAvatar(r, name, size)
}

func (p *Plugin) cachedAvatarBitmap(avatarURL, baseURL string) *ui.Bitmap {
	u := strings.TrimSpace(avatarURL)
	if u == "" || p.app == nil || p.app.RT == nil || !p.app.RT.HasDispatch() {
		return nil
	}
	cacheKey := strings.TrimSpace(baseURL) + "\x00" + u
	if bmp, ok := p.avatarBitmaps[cacheKey]; ok {
		return bmp
	}
	if p.avatarAsked[cacheKey] {
		return nil
	}
	p.avatarAsked[cacheKey] = true
	svc := p.Service()
	if svc == nil {
		return nil
	}
	go func() {
		raw, ok := svc.FetchAvatarCached(p.activeCtx(), u, baseURL)
		if !ok || len(raw) == 0 {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return
		}
		bmp := ui.NewBitmap(img)
		p.dispatchUI(func() {
			p.avatarBitmaps[cacheKey] = bmp
			p.requestRepaint()
		})
	}()
	return nil
}

func buildInitialAvatar(r ui.Reader[theme.Palette], name string, size float32) {
	initial := "?"
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		rn, _ := utf8.DecodeRuneInString(trimmed)
		initial = strings.ToUpper(string(rn))
	}
	ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(size/2), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Card })),
	).Children(func() {
		ui.Text(initial).Style(
			s.FontSize(max(float32(9), size*0.54)), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
	})
}

func prStatusIconAndColor(pal theme.Palette, item forge.PRSummary) (*ui.SVG, s.Color) {
	switch strings.ToUpper(item.State) {
	case "MERGED":
		return icons.GitMerge, pal.Violet
	case "CLOSED":
		return icons.GitPullRequestClosed, pal.Danger
	default:
		if item.Draft {
			return icons.GitPullRequestDraft, pal.InkFaint
		}
		return icons.GitPullRequest, pal.Ok
	}
}

func prCheckDotColor(pal theme.Palette, st forge.CheckState) s.Color {
	switch st {
	case forge.CheckSuccess:
		return pal.Ok
	case forge.CheckFailure:
		return pal.Danger
	default:
		return pal.InkFaint
	}
}

func prVerdictColor(pal theme.Palette, st string) s.Color {
	switch strings.ToUpper(st) {
	case "APPROVED":
		return pal.Ok
	case "CHANGES_REQUESTED":
		return pal.Danger
	default:
		return pal.InkFaint
	}
}
