// settings_models_model_dialog.go 渲染新建/编辑模型弹窗（对齐 Electron ModelEditor）：ID、显示名、上限、能力、价格，可从模型目录一次性填值。
package models

import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	setcatalog "plume/internal/app/settings/catalog"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
)

// parseModelPrice 解析一个价格框：空是「未设置」，否则要是有限且不为负的数。
func parseModelPrice(raw string) (value *float64, ok bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, true
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
		return nil, false
	}
	return &v, true
}

func (a *view) buildModelEditorDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	d := a.Settings.SettingsModels.ModelModal
	if d == nil {
		return
	}
	closeModal := func() { a.Settings.SettingsModels.ModelModal = nil }

	// 显示名称还跟着模型 ID 走（没人改过）时一起变。
	if d.ModelID != d.LastModelID {
		if strings.TrimSpace(d.Name) == "" || d.Name == d.LastModelID {
			d.Name = d.ModelID
		}
		if !d.ImageTouched {
			d.ImageOutput = llm.IsImageModelID(d.ModelID)
		}
		d.LastModelID = d.ModelID
	}

	title := m.ModelEditorAddTitle()
	if d.OrigModelID != "" {
		title = m.ModelEditorEditTitle()
	}
	trimmedID := strings.TrimSpace(d.ModelID)
	ctxVal, ctxErr := strconv.Atoi(strings.TrimSpace(d.ContextWindow))
	outVal, outErr := strconv.Atoi(strings.TrimSpace(d.MaxOutputTokens))
	ctxOK := ctxErr == nil && ctxVal > 0 && ctxVal <= 100_000_000
	outOK := outErr == nil && outVal > 0 && outVal <= ctxVal

	var parsed [4]*float64
	var priceValid [4]bool
	pricesOK, pricingEmpty := true, true
	for i, raw := range d.Prices {
		parsed[i], priceValid[i] = parseModelPrice(raw)
		pricesOK = pricesOK && priceValid[i]
		pricingEmpty = pricingEmpty && strings.TrimSpace(raw) == ""
	}
	isChatGPT := d.ProviderID == providers.ChatGPTProviderID
	pricingComplete := parsed[0] != nil && parsed[1] != nil
	pricingOK := isChatGPT || (pricesOK && (pricingComplete || pricingEmpty))
	limitsOK := d.ImageOutput || (ctxOK && outOK)
	ready := trimmedID != "" && limitsOK && pricingOK
	stored := d.StoredPricing
	if d.Prices != d.PricesAtStore {
		stored = nil
	}

	submit := func() {
		if !ready {
			return
		}
		pricing := stored
		if pricing == nil && pricingComplete {
			pricing = &llm.ModelPricing{Input: *parsed[0], Output: *parsed[1], CacheRead: parsed[2], CacheWrite: parsed[3], Source: llm.PricingSourceManual}
		}
		next := d.Base
		next.ModelID = trimmedID
		next.Name = strings.TrimSpace(d.Name)
		if ctxOK && outOK {
			next.ContextWindow = ctxVal
			next.MaxOutputTokens = outVal
		}
		next.SupportsThinking = d.SupportsThinking
		if d.SupportsThinking && len(d.ThinkingOptions) > 0 {
			next.ThinkingOptions = llm.EncodeThinkingOptions(d.ThinkingOptions)
		} else {
			next.ThinkingOptions = nil
		}
		next.SupportsImages = d.SupportsImages
		next.SupportsTools = d.SupportsTools
		next.Pricing = pricing
		next.ImageOutput = nil
		if d.ImageOutput != llm.IsImageModelID(trimmedID) {
			on := d.ImageOutput
			next.ImageOutput = &on
		}
		next = llm.ApplyImageModelDefaults(next)
		var errMsg string
		if d.ProviderID == setproviders.MagpieVirtualProviderID {
			errMsg = a.saveMagpieModel(next, d.OrigModelID)
		} else {
			errMsg = setproviders.SaveProviderModel(a.App, a.host.Providers, d.ProviderID, next, d.OrigModelID)
		}
		if errMsg != "" {
			d.ErrText = errMsg
			return
		}
		closeModal()
	}

	_, winH := c.Size()
	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		DialogKey: "model-editor-dialog",
		Label:     title,
		Width:     560,
		EstHeight: min(winH-48, 680),
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				if d.ErrText != "" {
					feedback.Banner(c, p, feedback.BannerSpec{Key: "medit-err", Tone: feedback.BannerDanger, Icon: icons.CircleAlert, Detail: d.ErrText})
				}
				// 这是一张表单：正文在固定上限里滚动，标题和按钮一直看得见。
				anim.NativeScroll(c, p, "medit-body-scroll", &d.BodyScroll, anim.NativeScrollOptions{
					MaxHeight:   min(560, winH*0.58),
					Reduced:     a.ReduceMotion(c),
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					ui.Column(c).FillWidth().Gap(theme.Space16).Padding(0, theme.Space2).Children(func() {
						a.buildModelEditorIdentity(c, d, submit, p, m)
						setcatalog.BuildModelCatalogFill(a.App, a.host.catalogHost(), c, d, trimmedID, p, m)
						if !d.ImageOutput {
							a.buildModelEditorLimits(c, d, ctxOK, outOK, p, m)
						}
						kit.SettingsSectionBlock(c, m.ModelEditorCapabilities(), p, func() {
							reduced := a.ReduceMotion(c)
							buildCapSwitchRow(c, "medit-cap-image-output", m.ModelCapImageOutput(), d.ImageOutput, reduced, p, func(on bool) { d.ImageTouched = true; d.ImageOutput = on })
							if !d.ImageOutput {
								buildCapSwitchRow(c, "medit-cap-think", m.ModelCapThinking(), d.SupportsThinking, reduced, p, func(on bool) { d.SupportsThinking = on })
								if d.SupportsThinking {
									buildModelThinkingLevels(c, d, p, m)
								}
							}
							buildCapSwitchRow(c, "medit-cap-img", m.ModelCapImages(), d.SupportsImages, reduced, p, func(on bool) { d.SupportsImages = on })
							if !d.ImageOutput {
								buildCapSwitchRow(c, "medit-cap-tools", m.ModelCapTools(), d.SupportsTools, reduced, p, func(on bool) { d.SupportsTools = on })
							}
						})
						if isChatGPT {
							feedback.Banner(c, p, feedback.BannerSpec{
								Key:    "medit-chatgpt-pricing-lock",
								Tone:   feedback.BannerInfo,
								Icon:   icons.Info,
								Detail: m.ProviderChatGPTPricingLocked(),
							})
						} else {
							buildModelEditorPrices(c, d, priceValid, pricesOK && !pricingComplete && !pricingEmpty, stored, pricingEmpty, p, m)
						}
					})
				})
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "medit-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					overlay.DialogActionButton(c, p, "medit-save", m.CommonSave(), overlay.DialogTonePrimary, !ready, submit)
				})
			})
		},
	})
}

func (a *view) buildModelEditorIdentity(c *ui.Context, d *state.ModelEditorModalState, submit func(), p theme.Palette, m locales.Messages) {
	form.Field(c, p, form.FieldSpec{Key: "medit-id-f", Label: m.ModelEditorModelId(), Hint: m.ModelEditorModelIdHint(), Required: true}, func() {
		_, in := form.TextField(c, p, form.TextFieldSpec{
			BoxKey: "medit-id-box", InputKey: "medit-id-in", Value: &d.ModelID, Label: m.ModelEditorModelId(),
			Placeholder: "deepseek-v4-flash", Height: theme.HeightForm, AutoFocus: true, Handle: &d.IdH,
		})
		in.Font("monospace")
		if in.Submitted() {
			submit()
		}
	})
	form.Field(c, p, form.FieldSpec{Key: "medit-name-f", Label: m.ModelEditorDisplayName(), Hint: m.ModelEditorDisplayNameHint()}, func() {
		_, in := form.TextField(c, p, form.TextFieldSpec{
			BoxKey: "medit-name-box", InputKey: "medit-name-in", Value: &d.Name, Label: m.ModelEditorDisplayName(),
			Placeholder: "DeepSeek V4 Flash", Height: theme.HeightForm, Handle: &d.NameH,
		})
		if in.Submitted() {
			submit()
		}
	})
}

func (a *view) buildModelEditorLimits(c *ui.Context, d *state.ModelEditorModalState, ctxOK, outOK bool, p theme.Palette, m locales.Messages) {
	ui.Row(c).FillWidth().Gap(theme.Space12).Children(func() {
		limitField := func(key, label string, value *string, ok bool, handle *ui.Handle) {
			errText := ""
			if !ok {
				errText = m.ModelEditorInvalidNumber()
			}
			ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				form.Field(c, p, form.FieldSpec{Key: key + "-f", Label: label, Error: errText}, func() {
					_, in := form.TextField(c, p, form.TextFieldSpec{
						BoxKey: key + "-box", InputKey: key + "-in", Value: value, Label: label,
						Height: theme.HeightForm, Invalid: errText != "", Handle: handle,
					})
					in.Font("monospace")
				})
			})
		}
		limitField("medit-ctx", m.ModelEditorContextWindow(), &d.ContextWindow, ctxOK, &d.CtxH)
		limitField("medit-out", m.ModelEditorMaxOutput(), &d.MaxOutputTokens, outOK, &d.OutH)
	})
}

func buildModelEditorPrices(
	c *ui.Context,
	d *state.ModelEditorModalState,
	valid [4]bool,
	incomplete bool,
	stored *llm.ModelPricing,
	empty bool,
	p theme.Palette,
	m locales.Messages,
) {
	labels := [4]string{m.ModelEditorInputPrice(), m.ModelEditorOutputPrice(), m.ModelEditorCacheReadPrice(), m.ModelEditorCacheWritePrice()}
	ui.Column(c.Key("medit-prices")).FillWidth().Gap(theme.Space10).Children(func() {
		for rowStart := 0; rowStart < 4; rowStart += 2 {
			ui.Row(c).FillWidth().Gap(theme.Space12).Children(func() {
				for i := rowStart; i < rowStart+2; i++ {
					key := "medit-price-" + strconv.Itoa(i)
					errText := ""
					if !valid[i] {
						errText = m.ModelEditorInvalidPrice()
					}
					ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						form.Field(c, p, form.FieldSpec{Key: key + "-f", Label: labels[i], Error: errText}, func() {
							_, in := form.TextField(c, p, form.TextFieldSpec{
								BoxKey: key + "-box", InputKey: key + "-in", Value: &d.Prices[i], Label: labels[i],
								Placeholder: m.ModelEditorPriceNotSet(), Height: theme.HeightForm, Invalid: errText != "",
							})
							in.Font("monospace")
						})
					})
				}
			})
		}
		status, statusCol := m.ModelEditorManualPrice(), p.InkFaint
		switch {
		case incomplete:
			status, statusCol = m.ModelEditorPriceIncomplete(), p.Danger
		case empty:
			status = m.ModelEditorNoPriceDetail()
		case stored != nil && stored.Source == llm.PricingSourceCatalog:
			status = m.ModelEditorCatalogPrice()
			if len(stored.Tiers) > 0 {
				status += m.ModelEditorCatalogTiers(len(stored.Tiers))
			}
		}
		ui.Text(c, status).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(statusCol)
	})
}

func buildCapSwitchRow(c *ui.Context, key, label string, checked, reduced bool, p theme.Palette, onChange func(bool)) {
	ui.Row(c).FillWidth().Padding(theme.Space10, theme.Space12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0)
		kit.PlumeSwitch(c, key, label, checked, reduced, p, onChange)
	})
}
