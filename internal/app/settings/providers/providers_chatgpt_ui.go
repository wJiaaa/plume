// providers_chatgpt_ui.go 提供 plume.chatgpt 订阅 OAuth 的浏览器回调注入、异步登录/换号流程与已登录账号摘要缓存。
package providers

import (
	"context"
	"plume/internal/app/state/kit"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) openOAuthBrowserURL(rawURL string) error {
	if a.OpenExternalURL != nil {
		return a.OpenExternalURL(rawURL)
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

func (a *view) refreshChatGPTAccountLabel() {
	src := a.ensureChatGPTSource()
	if src == nil || src.OAuth() == nil {
		a.ChatgptAccountLabel = ""
		return
	}
	st, connected, err := src.OAuth().Load()
	if err != nil || !connected {
		a.ChatgptAccountLabel = ""
		return
	}
	a.ChatgptAccountLabel = formatChatGPTAccountLabel(st)
}

func (a *view) startChatGPTOAuth() {
	if a.chatGPTBusy() {
		return
	}
	src := a.ensureChatGPTSource()
	if src == nil || src.OAuth() == nil {
		return
	}
	a.SettingsModels.ChatgptAuthorizing = true
	oauth := src.OAuth()
	parentCtx := a.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	update := a.Update
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 3*time.Minute)
		defer cancel()
		st, err := oauth.Authorize(ctx)
		update(func() {
			a.SettingsModels.ChatgptAuthorizing = false
			if err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			a.ChatgptAccountLabel = formatChatGPTAccountLabel(st)
			a.refreshChatGPTProviders()
			a.rebuildModels()
			a.selectSettingsProvider(providers.ChatGPTProviderID)
			a.PushToast(ui.Toast{
				Title: locales.ProviderChatGPTConnectedToast(),
				Type:  "success",
			})
		})
	}()
}

// buildReadOnlyProviderConnectionCard 渲染只读托管通道（如 ChatGPT OAuth 订阅）的连接卡片。
func (a *view) buildReadOnlyProviderConnectionCard(
	c *ui.Context,
	prov llm.ProviderConfig,
	testing, hasTestRes bool,
	testRes llm.ProviderTestResult,
	p theme.Palette,
	m locales.Messages,
) {
	kit.SettingsSectionBlock(c, m.ProviderConnectionSection(), p, func() {
		if prov.Route == llm.ProviderRouteChatGPTPlan && a.ChatgptAccountLabel != "" {
			kit.BuildProviderFieldRow(c, m.ProviderChatGPTAccountLabel(), "", p, func() {
				ui.Text(c, a.ChatgptAccountLabel).FontSize(theme.FontControl).TextColor(p.Ink).SingleLine()
			})
		}
		kit.BuildProviderFieldRow(c, "Base URL", m.ProviderReadOnlyHint(), p, func() {
			ui.Text(c, prov.BaseURL).Font("monospace").FontSize(theme.FontControl).TextColor(p.InkMuted).SingleLine()
		})
		kit.BuildProviderFieldRow(c, m.ProviderApiFormat(), "", p, func() {
			ui.Text(c, llm.APIFormatLabel(prov.API)).FontSize(theme.FontControl).TextColor(p.InkMuted).SingleLine()
		})
		ui.Row(c).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			a.buildProviderTestButton(c, prov.ID, testing, hasTestRes, testRes, p, m, nil)
			if prov.Route == llm.ProviderRouteChatGPTPlan {
				switchLabel := m.ProviderChatGPTSwitchAccount()
				if a.SettingsModels.ChatgptAuthorizing {
					switchLabel = m.ProviderChatGPTConnecting()
				}
				action.Button(c, p, action.ButtonSpec{
					Key:      "provider-switch-account-" + prov.ID,
					Label:    switchLabel,
					Icon:     icons.RefreshCw,
					Tone:     action.ToneOutline,
					Size:     action.SizeLG,
					Disabled: a.chatGPTBusy(),
					OnClick:  a.startChatGPTOAuth,
				})
				action.Button(c, p, action.ButtonSpec{
					Key:     "provider-usage-link-" + prov.ID,
					Label:   m.ProviderUsageLink(),
					Icon:    icons.ExternalLink,
					Tone:    action.ToneGhost,
					Size:    action.SizeLG,
					OnClick: func() { c.Services().OpenURL(providers.ChatGPTUsageURL) },
				})
			}
		})
		if hasTestRes && !testRes.OK && !testing {
			ui.Box(c).FillWidth().Padding(0, theme.Space16, theme.Space12, theme.Space16).Children(func() {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "provider-ro-test-err-" + prov.ID,
					Tone:   feedback.BannerDanger,
					Icon:   icons.CircleAlert,
					Detail: testRes.Message,
				})
			})
		}
	})
}

func (a *view) chatGPTBusy() bool {
	return a.SettingsModels.ChatgptAuthorizing || a.SettingsModels.ChatgptDeleting
}

func (a *view) updateChatGPTProvider(mutate func(*llm.ProviderConfig)) {
	if a.SettingsModels.ChatgptDeleting {
		return
	}
	src := a.ensureChatGPTSource()
	if src == nil {
		return
	}
	list, err := src.List()
	if err != nil || len(list) == 0 {
		return
	}
	cand := list[0]
	mutate(&cand)
	if err := src.Save(cand); err != nil {
		a.SettingsModels.SaveError = err.Error()
		return
	}
	a.SettingsModels.SaveError = ""
	a.refreshChatGPTProviders()
	a.rebuildModels()
}

func (a *view) saveChatGPTModel(next llm.ProviderModel, origModelID string) string {
	if a.SettingsModels.ChatgptDeleting {
		return locales.ProviderNotFound()
	}
	src := a.ensureChatGPTSource()
	if src == nil {
		return locales.ProviderNotFound()
	}
	list, err := src.List()
	if err != nil || len(list) == 0 {
		return locales.ProviderNotFound()
	}
	cand := list[0]
	next.Pricing = llm.ZeroPricing()
	models := append([]llm.ProviderModel(nil), cand.Models...)
	replaced := false
	if origModelID != "" {
		for i := range models {
			if models[i].ModelID == origModelID {
				models[i] = next
				replaced = true
				break
			}
		}
	}
	if !replaced {
		models = append(models, next)
	}
	cand.Models = models
	if err := src.Save(cand); err != nil {
		return err.Error()
	}
	if origModelID != "" && origModelID != next.ModelID && a.Prefs.Model == providers.ChatGPTProviderID+"/"+origModelID {
		a.Prefs.Model = providers.ChatGPTProviderID + "/" + next.ModelID
		a.SavePreferences()
	}
	a.refreshChatGPTProviders()
	a.rebuildModels()
	return ""
}

func (a *view) deleteChatGPTModels(modelIDs []string) {
	if a.SettingsModels.ChatgptDeleting {
		return
	}
	src := a.ensureChatGPTSource()
	if src == nil || len(modelIDs) == 0 {
		return
	}
	list, err := src.List()
	if err != nil || len(list) == 0 {
		return
	}
	drop := make(map[string]bool, len(modelIDs))
	for _, id := range modelIDs {
		drop[id] = true
	}
	cand := list[0]
	kept := make([]llm.ProviderModel, 0, len(cand.Models))
	for _, m := range cand.Models {
		if !drop[m.ModelID] {
			kept = append(kept, m)
		}
	}
	cand.Models = kept
	if err := src.Save(cand); err != nil {
		a.SettingsModels.SaveError = err.Error()
		return
	}
	a.SettingsModels.SaveError = ""
	a.refreshChatGPTProviders()
	a.rebuildModels()
}

func (a *view) deleteChatGPTProvider() {
	if a.chatGPTBusy() {
		return
	}
	src := a.ensureChatGPTSource()
	if src == nil {
		return
	}
	a.SettingsModels.ChatgptDeleting = true
	a.SettingsModels.SaveError = ""
	parentCtx := a.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	applyResult := func(err error) {
		a.SettingsModels.ChatgptDeleting = false
		if err != nil {
			a.SettingsModels.SaveError = err.Error()
			return
		}
		delete(a.SettingsModels.ProviderTestResults, providers.ChatGPTProviderID)
		a.ChatgptAccountLabel = ""
		a.refreshChatGPTProviders()
		a.rebuildModels()
		// 仅当用户当前仍停留在 ChatGPT 供应商时才切选下一项，绝不强抢已切走编辑的其它供应商草稿。
		if a.SettingsModels.SelectedID == providers.ChatGPTProviderID {
			next := ""
			if all := a.allDisplayProviders(); len(all) > 0 {
				next = all[0].ID
			}
			a.selectSettingsProvider(next)
		}
		a.Bus.NotifyPopoutWindows()
	}
	update := a.Update
	if update == nil {
		ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
		defer cancel()
		applyResult(src.RemoveContext(ctx, providers.ChatGPTProviderID))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
		defer cancel()
		err := src.RemoveContext(ctx, providers.ChatGPTProviderID)
		update(func() { applyResult(err) })
	}()
}
