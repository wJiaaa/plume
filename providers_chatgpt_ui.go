// providers_chatgpt_ui.go 提供 plume.chatgpt 订阅 OAuth 的浏览器回调注入、异步登录/换号流程与已登录账号摘要缓存。
package main

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/providers"
	"plume/internal/ui/action"
	"plume/internal/ui/feedback"
	"plume/internal/ui/theme"
)

func (a *app) openOAuthBrowserURL(rawURL string) error {
	if a.openExternalURL != nil {
		return a.openExternalURL(rawURL)
	}
	return mygo.Shell.OpenExternal(rawURL)
}

func formatChatGPTAccountLabel(st providers.ChatGPTAuthState) string {
	email := strings.TrimSpace(st.AccountEmail)
	ws := strings.TrimSpace(st.WorkspaceID)
	switch {
	case email != "" && ws != "":
		return email + " (" + ws + ")"
	case email != "":
		return email
	case ws != "":
		return ws
	default:
		return strings.TrimSpace(st.AccountSub)
	}
}

func (a *app) refreshChatGPTAccountLabel() {
	src := a.ensureChatGPTSource()
	if src == nil || src.OAuth() == nil {
		a.chatgptAccountLabel = ""
		return
	}
	st, connected, err := src.OAuth().Load()
	if err != nil || !connected {
		a.chatgptAccountLabel = ""
		return
	}
	a.chatgptAccountLabel = formatChatGPTAccountLabel(st)
}

func (a *app) startChatGPTOAuth() {
	if a.settingsModels.chatgptAuthorizing {
		return
	}
	src := a.ensureChatGPTSource()
	if src == nil || src.OAuth() == nil {
		return
	}
	a.settingsModels.chatgptAuthorizing = true
	oauth := src.OAuth()
	parentCtx := a.lifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	update := a.update
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 3*time.Minute)
		defer cancel()
		st, err := oauth.Authorize(ctx)
		update(func() {
			a.settingsModels.chatgptAuthorizing = false
			if err != nil {
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			a.chatgptAccountLabel = formatChatGPTAccountLabel(st)
			a.refreshChatGPTProviders()
			a.rebuildModels()
			a.selectSettingsProvider(providers.ChatGPTProviderID)
			a.pushToast(ui.Toast{
				Title: locales.ProviderChatGPTConnectedToast(),
				Type:  "success",
			})
		})
	}()
}

// buildReadOnlyProviderConnectionCard 渲染只读托管通道（如 ChatGPT OAuth 订阅）的连接卡片。
func (a *app) buildReadOnlyProviderConnectionCard(
	c *ui.Context,
	prov llm.ProviderConfig,
	testing, hasTestRes bool,
	testRes llm.ProviderTestResult,
	p palette,
	m locales.Messages,
) {
	a.settingsSectionBlock(c, m.ProviderConnectionSection(), p, func() {
		if prov.Route == llm.ProviderRouteChatGPTPlan && a.chatgptAccountLabel != "" {
			buildProviderFieldRow(c, m.ProviderChatGPTAccountLabel(), "", p, func() {
				ui.Text(c, a.chatgptAccountLabel).FontSize(theme.FontControl).TextColor(p.ink).SingleLine()
			})
		}
		buildProviderFieldRow(c, "Base URL", m.ProviderReadOnlyHint(), p, func() {
			ui.Text(c, prov.BaseURL).Font("monospace").FontSize(theme.FontControl).TextColor(p.inkMuted).SingleLine()
		})
		buildProviderFieldRow(c, m.ProviderApiFormat(), "", p, func() {
			ui.Text(c, llm.APIFormatLabel(prov.API)).FontSize(theme.FontControl).TextColor(p.inkMuted).SingleLine()
		})
		ui.Row(c).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			a.buildProviderTestButton(c, prov.ID, testing, hasTestRes, testRes, p, m, nil)
			if prov.Route == llm.ProviderRouteChatGPTPlan {
				switchLabel := m.ProviderChatGPTSwitchAccount()
				if a.settingsModels.chatgptAuthorizing {
					switchLabel = m.ProviderChatGPTConnecting()
				}
				action.Button(c, p.core, action.ButtonSpec{
					Key:      "provider-switch-account-" + prov.ID,
					Label:    switchLabel,
					Icon:     iconRefreshCw,
					Tone:     action.ToneOutline,
					Size:     action.SizeLG,
					Disabled: a.settingsModels.chatgptAuthorizing,
					OnClick:  a.startChatGPTOAuth,
				})
				action.Button(c, p.core, action.ButtonSpec{
					Key:     "provider-usage-link-" + prov.ID,
					Label:   m.ProviderUsageLink(),
					Icon:    iconExternalLink,
					Tone:    action.ToneGhost,
					Size:    action.SizeLG,
					OnClick: func() { c.Services().OpenURL(providers.ChatGPTUsageURL) },
				})
			}
		})
		if hasTestRes && !testRes.OK && !testing {
			ui.Box(c).FillWidth().Padding(0, theme.Space16, theme.Space12, theme.Space16).Children(func() {
				feedback.Banner(c, p.core, feedback.BannerSpec{
					Key:    "provider-ro-test-err-" + prov.ID,
					Tone:   feedback.BannerDanger,
					Icon:   iconCircleAlert,
					Detail: testRes.Message,
				})
			})
		}
	})
}
