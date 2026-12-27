// providers_managed.go 实现外部插件托管模型供应商的异步保存/移除、模型列表编辑、运行期动态令牌挂载与终局暂停联动。
package providers

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) findPluginProvider(id string) (llm.ProviderConfig, bool) {
	for _, p := range a.app.PluginProviders {
		if p.ID == id {
			return p, true
		}
	}
	return llm.ProviderConfig{}, false
}

func (a *view) managedProviderBusy(id string) bool {
	if id == "" {
		return false
	}
	return a.app.Settings.SettingsModels.ManagedBusy[id]
}

func (a *view) setManagedProviderBusy(id string, busy bool) {
	if id == "" {
		return
	}
	if busy {
		if a.app.Settings.SettingsModels.ManagedBusy == nil {
			a.app.Settings.SettingsModels.ManagedBusy = map[string]bool{}
		}
		a.app.Settings.SettingsModels.ManagedBusy[id] = true
		return
	}
	delete(a.app.Settings.SettingsModels.ManagedBusy, id)
}

func (a *view) attachManagedTokenSource(cfg *llm.ProviderConfig, managedBy string) {
	if cfg == nil || cfg.TokenSource != nil {
		return
	}
	mb := strings.TrimSpace(managedBy)
	if mb == "" {
		return
	}
	reg := a.app.ProviderRegistry
	if reg == nil {
		return
	}
	if regCfg, ok := reg.Provider(cfg.ID); ok && regCfg.TokenSource != nil {
		cfg.TokenSource = regCfg.TokenSource
	}
}

func (a *view) updateManagedProvider(id string, mutate func(*llm.ProviderConfig)) {
	if a.managedProviderBusy(id) {
		return
	}
	cur, ok := a.findPluginProvider(id)
	if !ok {
		return
	}
	cand := cur
	mutate(&cand)
	if cand.Route == llm.ProviderRouteChatGPTPlan {
		for i := range cand.Models {
			cand.Models[i].Pricing = llm.ZeroPricing()
		}
	}
	clean, err := llm.ValidateProvider(cand)
	if err != nil {
		a.app.Settings.SettingsModels.SaveError = err.Error()
		a.app.Settings.SettingsModels.BumpPageRev()
		return
	}
	a.persistManagedProvider(clean, nil)
}

func (a *view) saveManagedProviderModel(providerID string, next llm.ProviderModel, origModelID string) string {
	if a.managedProviderBusy(providerID) {
		return locales.ProviderNotFound()
	}
	cur, ok := a.findPluginProvider(providerID)
	if !ok {
		return locales.ProviderNotFound()
	}
	if cur.Route == llm.ProviderRouteChatGPTPlan {
		next.Pricing = llm.ZeroPricing()
	}
	models := append([]llm.ProviderModel(nil), cur.Models...)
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
	cand := cur
	cand.Models = models
	clean, err := llm.ValidateProvider(cand)
	if err != nil {
		return err.Error()
	}
	onSuccess := func() {
		if origModelID != "" && origModelID != next.ModelID {
			oldFull := providerID + "/" + origModelID
			newFull := providerID + "/" + next.ModelID
			changedPref := false
			if a.app.Prefs.Model() == oldFull {
				a.app.Prefs.SetModel(newFull)
				changedPref = true
			}
			if a.app.Prefs.ImageModel() == oldFull {
				a.app.Prefs.SetImageModel(newFull)
				changedPref = true
			}
			if changedPref {
				a.app.SavePreferences()
			}
		}
		if a.app.Prefs.Model() == "" && len(a.app.Models) > 0 {
			a.setDefaultModelID(providerID + "/" + next.ModelID)
		}
	}
	if err := a.persistManagedProvider(clean, onSuccess); err != nil {
		return err.Error()
	}
	return ""
}

func (a *view) deleteManagedProviderModels(providerID string, modelIDs []string) {
	if a.managedProviderBusy(providerID) || len(modelIDs) == 0 {
		return
	}
	cur, ok := a.findPluginProvider(providerID)
	if !ok {
		return
	}
	drop := make(map[string]bool, len(modelIDs))
	for _, id := range modelIDs {
		drop[id] = true
	}
	kept := make([]llm.ProviderModel, 0, len(cur.Models))
	for _, m := range cur.Models {
		if !drop[m.ModelID] {
			kept = append(kept, m)
		}
	}
	cand := cur
	cand.Models = kept
	clean, err := llm.ValidateProvider(cand)
	if err != nil {
		a.app.Settings.SettingsModels.SaveError = err.Error()
		a.app.Settings.SettingsModels.BumpPageRev()
		return
	}
	_ = a.persistManagedProvider(clean, nil)
}

func (a *view) persistManagedProvider(clean llm.ProviderConfig, onSuccess func()) error {
	reg := a.app.ProviderRegistry
	if reg == nil {
		return providers.ErrSourceNotFound
	}
	id := clean.ID
	a.setManagedProviderBusy(id, true)
	a.app.Settings.SettingsModels.SaveError = ""
	a.app.Settings.SettingsModels.BumpPageRev()

	applyResult := func(err error) {
		a.setManagedProviderBusy(id, false)
		if err != nil {
			a.app.Settings.SettingsModels.SaveError = err.Error()
			a.app.Settings.SettingsModels.BumpPageRev()
			return
		}
		a.app.Settings.SettingsModels.SaveError = ""
		a.syncPluginProvidersFromRegistry()
		if onSuccess != nil {
			onSuccess()
		}
		a.notifyPopoutWindows()
		a.app.Settings.SettingsModels.BumpPageRev()
	}

	var update func(func())
	if a.app.RT != nil {
		update = a.app.RT.DispatchFn()
	}
	if update == nil {
		err := reg.SaveProvider(clean)
		applyResult(err)
		return err
	}
	// 因为外部插件 provider.save 跨进程 RPC 可能耗时，所以放到后台执行再切回主线程更新 UI 状态。
	go func() {
		err := reg.SaveProvider(clean)
		update(func() { applyResult(err) })
	}()
	return nil
}

func (a *view) deleteManagedProvider(id string) {
	if a.managedProviderBusy(id) {
		return
	}
	reg := a.app.ProviderRegistry
	if reg == nil {
		return
	}
	a.setManagedProviderBusy(id, true)
	a.app.Settings.SettingsModels.SaveError = ""
	a.app.Settings.SettingsModels.BumpPageRev()

	applyResult := func(err error) {
		a.setManagedProviderBusy(id, false)
		if err != nil {
			a.app.Settings.SettingsModels.SaveError = err.Error()
			a.app.Settings.SettingsModels.BumpPageRev()
			return
		}
		a.clearProviderTestResult(id)
		a.syncPluginProvidersFromRegistry()
		if a.app.Settings.SettingsModels.SelectedID == id {
			next := ""
			if all := a.allDisplayProviders(); len(all) > 0 {
				next = all[0].ID
			}
			a.selectSettingsProvider(next)
		}
		a.notifyPopoutWindows()
		a.app.Settings.SettingsModels.BumpPageRev()
	}

	var update func(func())
	if a.app.RT != nil {
		update = a.app.RT.DispatchFn()
	}
	if update == nil {
		applyResult(reg.RemoveProvider(id))
		return
	}
	// 因为外部插件 provider.remove 可能伴随令牌吊销网络请求，所以放到后台执行再切回主线程刷新。
	go func() {
		err := reg.RemoveProvider(id)
		update(func() { applyResult(err) })
	}()
}

func (a *view) handleManagedTurnFailure(providerID string, fail llm.Failure) {
	reg := a.app.ProviderRegistry
	if reg == nil || providerID == "" {
		return
	}
	applyHandled := func(handled bool, nErr error) {
		if nErr != nil || !handled {
			return
		}
		a.syncPluginProvidersFromRegistry()
		a.notifyPopoutWindows()
		a.app.PushToast(ui.Toast{Title: locales.ProviderManagedPausedToast(), Type: "warning"})
	}
	var update func(func())
	if a.app.RT != nil {
		update = a.app.RT.DispatchFn()
	}
	if update == nil {
		handled, nErr := reg.NotifyFailure(providerID, fail)
		applyHandled(handled, nErr)
		return
	}
	go func() {
		handled, nErr := reg.NotifyFailure(providerID, fail)
		update(func() { applyHandled(handled, nErr) })
	}()
}

// buildReadOnlyProviderConnectionCard 按与普通供应商一致的三行表单骨架渲染只读托管连接配置（锁定不可编辑 + 同行测速入口）。
func (a *view) buildReadOnlyProviderConnectionCard(
	prov llm.ProviderConfig,
	testing, hasTestRes bool,
	testRes llm.ProviderTestResult,
) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	table.SectionBlock(locales.ProviderConnectionSection, nil, func() {
		kit.BuildProviderFieldRow("Base URL", "", func() {
			buildLockedFieldBox("readonly-url-box-"+prov.ID, r, func() {
				ui.Text(prov.BaseURL).Style(
					s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				).Selectable()
				ui.Icon(icons.Lock).Style(s.Width(13), s.Height(13), s.TextColor(inkFaint), s.NoShrink(true))
			})
		})

		winSize := ui.Current().Size()
		buildReadOnlyFieldRow(locales.ProviderApiFormat, func() {
			ui.DynamicOn(func() bool {
				_, detailW, _ := kit.SettingsModelsLayoutWidths(winSize.Get().Width)
				return detailW < 440
			}, func(compactSeg bool) {
				buildReadOnlyAPISegmented("readonly-api-seg-"+prov.ID, prov.API, compactSeg, r)
			})
		})

		kit.BuildProviderFieldRow("API Key", "", func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(theme.Space8), s.GapY(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Row().Key("readonly-key-field-group-"+prov.ID).Style(
					s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Align(s.Center),
				).Children(func() {
					buildLockedFieldBox("readonly-key-box-"+prov.ID, r, func() {
						ui.Text("••••••••••••").Style(
							s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						)
						ui.Icon(icons.Lock).Style(s.Width(13), s.Height(13), s.TextColor(inkFaint), s.NoShrink(true))
					})
				})
				ui.Row().Key("readonly-key-actions-"+prov.ID).Style(
					s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center), s.NoShrink(true), s.MaxWidth(s.Percent(100)),
				).Children(func() {
					a.buildProviderTestButton(prov.ID, testing, hasTestRes, testRes, nil)
				})
			})
		})

		a.buildProviderTestFeedback(prov.ID, testing, hasTestRes, testRes)
	})
}

func buildReadOnlyFieldRow(labelFn func() string, control func()) {
	ui.Row().Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
		s.GapX(theme.Space12), s.GapY(theme.Space6), s.Align(s.Start),
	).Children(func() {
		ui.Row().Style(s.Width(84), s.MinHeight(theme.HeightForm), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			ui.Text(labelFn).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
		})
		ui.Column().Style(s.Grow(1), s.Basis(320), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(theme.HeightForm), s.MinWidth(0), s.Align(s.Center)).Children(control)
		})
	})
}

func buildLockedFieldBox(key string, r ui.Reader[theme.Palette], children func()) {
	ui.Row().Key(key).Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space8), s.Gap(theme.Space8),
		s.BorderWidth(1), s.Align(s.Center), s.Opacity(0.76),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(cur.Input),
				s.BorderColor(cur.Line),
			)
		}),
	).Children(children)
}

var readOnlyAPIFormats = []struct {
	api   llm.APIFormat
	label string
}{
	{llm.APIOpenAIResponses, "Responses"},
	{llm.APIOpenAIChat, "Chat Completions"},
	{llm.APIAnthropicMessages, "Messages"},
}

func buildReadOnlyAPISegmented(key string, active llm.APIFormat, compact bool, r ui.Reader[theme.Palette]) {
	trackH := theme.HeightDefault
	cellH := theme.HeightCompact
	padX := theme.Space12
	fontSize := theme.FontSmall
	if compact {
		trackH = theme.HeightSM
		cellH = 20
		padX = theme.Space8
		fontSize = theme.FontLabel
	}
	outerRad := func(cur theme.Palette) float32 {
		if compact {
			return primitive.ResolveRadius(cur, primitive.RadiusSM)
		}
		return primitive.ResolveRadius(cur, primitive.RadiusBtn)
	}
	ui.Row().Key(key).Style(
		s.Height(trackH), s.Padding(2), s.Gap(2), s.Align(s.Center),
		s.BorderWidth(0.5), s.NoShrink(true), s.Opacity(0.72),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			d := cur.DarkMix
			return s.Of(
				s.Radius(outerRad(cur)),
				s.Background(cur.Ink.Alpha(theme.Lerp(0.065, 0.09, d))),
				s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.05, 0.06, d))),
			)
		}),
	).Children(func() {
		for _, opt := range readOnlyAPIFormats {
			isActive := opt.api == active
			ui.Row().Style(
				s.Height(cellH), s.Padding(0, padX),
				s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(0.5),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					rad := max(float32(0), outerRad(cur)-2)
					if isActive {
						return s.Of(
							s.Radius(rad),
							s.Background(cur.SettingsCard),
							s.BorderColor(cur.SettingsCardBorder),
							s.TextColor(cur.Ink),
						)
					}
					return s.Of(
						s.Radius(rad),
						s.BorderColor(s.Transparent),
						s.TextColor(cur.IconMuted),
					)
				}),
			).Children(func() {
				ui.Text(opt.label).Style(s.FontSize(fontSize), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
			})
		}
	})
}
