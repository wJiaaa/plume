// settings_models_model_dialog.go 渲染新建/编辑模型弹窗（对齐 Electron ModelEditor）：ID、显示名、上限、能力、价格，可从模型目录一次性填值。
package main

import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/providers"
	"plume/internal/ui/feedback"
	"plume/internal/ui/form"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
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

func (a *app) buildModelEditorDialog(c *ui.Context, p palette, m locales.Messages) {
	d := a.settingsModels.modelModal
	if d == nil {
		return
	}
	closeModal := func() { a.settingsModels.modelModal = nil }

	// 显示名称还跟着模型 ID 走（没人改过）时一起变。
	if d.modelID != d.lastModelID {
		if strings.TrimSpace(d.name) == "" || d.name == d.lastModelID {
			d.name = d.modelID
		}
		if !d.imageTouched {
			d.imageOutput = llm.IsImageModelID(d.modelID)
		}
		d.lastModelID = d.modelID
	}

	title := m.ModelEditorAddTitle()
	if d.origModelID != "" {
		title = m.ModelEditorEditTitle()
	}
	trimmedID := strings.TrimSpace(d.modelID)
	ctxVal, ctxErr := strconv.Atoi(strings.TrimSpace(d.contextWindow))
	outVal, outErr := strconv.Atoi(strings.TrimSpace(d.maxOutputTokens))
	ctxOK := ctxErr == nil && ctxVal > 0 && ctxVal <= 100_000_000
	outOK := outErr == nil && outVal > 0 && outVal <= ctxVal

	var parsed [4]*float64
	var priceValid [4]bool
	pricesOK, pricingEmpty := true, true
	for i, raw := range d.prices {
		parsed[i], priceValid[i] = parseModelPrice(raw)
		pricesOK = pricesOK && priceValid[i]
		pricingEmpty = pricingEmpty && strings.TrimSpace(raw) == ""
	}
	isChatGPT := d.providerID == providers.ChatGPTProviderID
	pricingComplete := parsed[0] != nil && parsed[1] != nil
	pricingOK := isChatGPT || (pricesOK && (pricingComplete || pricingEmpty))
	limitsOK := d.imageOutput || (ctxOK && outOK)
	ready := trimmedID != "" && limitsOK && pricingOK
	stored := d.storedPricing
	if d.prices != d.pricesAtStore {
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
		next := d.base
		next.ModelID = trimmedID
		next.Name = strings.TrimSpace(d.name)
		if ctxOK && outOK {
			next.ContextWindow = ctxVal
			next.MaxOutputTokens = outVal
		}
		next.SupportsThinking = d.supportsThinking
		if d.supportsThinking && len(d.thinkingOptions) > 0 {
			next.ThinkingOptions = llm.EncodeThinkingOptions(d.thinkingOptions)
		} else {
			next.ThinkingOptions = nil
		}
		next.SupportsImages = d.supportsImages
		next.SupportsTools = d.supportsTools
		next.Pricing = pricing
		next.ImageOutput = nil
		if d.imageOutput != llm.IsImageModelID(trimmedID) {
			on := d.imageOutput
			next.ImageOutput = &on
		}
		next = llm.ApplyImageModelDefaults(next)
		if errMsg := a.saveProviderModel(d.providerID, next, d.origModelID); errMsg != "" {
			d.errText = errMsg
			return
		}
		closeModal()
	}

	_, winH := c.Size()
	overlay.ModalDialog(c, p.core, overlay.ModalDialogSpec{
		DialogKey: "model-editor-dialog",
		Label:     title,
		Width:     560,
		EstHeight: min(winH-48, 680),
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
				if d.errText != "" {
					feedback.Banner(c, p.core, feedback.BannerSpec{Key: "medit-err", Tone: feedback.BannerDanger, Icon: iconCircleAlert, Detail: d.errText})
				}
				// 这是一张表单：正文在固定上限里滚动，标题和按钮一直看得见。
				ui.Scroll(c.Key("medit-body-scroll")).FillWidth().MaxHeight(min(560, winH*0.58)).TrackScroll(&d.bodyScroll).Children(func() {
					ui.Column(c).FillWidth().Gap(theme.Space16).Padding(0, theme.Space2).Children(func() {
						a.buildModelEditorIdentity(c, d, submit, p, m)
						a.buildModelCatalogFill(c, d, trimmedID, p, m)
						if !d.imageOutput {
							a.buildModelEditorLimits(c, d, ctxOK, outOK, p, m)
						}
						a.settingsSectionBlock(c, m.ModelEditorCapabilities(), p, func() {
							reduced := a.reduceMotion(c)
							buildCapSwitchRow(c, "medit-cap-image-output", m.ModelCapImageOutput(), d.imageOutput, reduced, p, func(on bool) { d.imageTouched = true; d.imageOutput = on })
							if !d.imageOutput {
								buildCapSwitchRow(c, "medit-cap-think", m.ModelCapThinking(), d.supportsThinking, reduced, p, func(on bool) { d.supportsThinking = on })
								if d.supportsThinking {
									buildModelThinkingLevels(c, d, p, m)
								}
							}
							buildCapSwitchRow(c, "medit-cap-img", m.ModelCapImages(), d.supportsImages, reduced, p, func(on bool) { d.supportsImages = on })
							if !d.imageOutput {
								buildCapSwitchRow(c, "medit-cap-tools", m.ModelCapTools(), d.supportsTools, reduced, p, func(on bool) { d.supportsTools = on })
							}
						})
						if isChatGPT {
							feedback.Banner(c, p.core, feedback.BannerSpec{
								Key:    "medit-chatgpt-pricing-lock",
								Tone:   feedback.BannerInfo,
								Icon:   iconInfo,
								Detail: m.ProviderChatGPTPricingLocked(),
							})
						} else {
							buildModelEditorPrices(c, d, priceValid, pricesOK && !pricingComplete && !pricingEmpty, stored, pricingEmpty, p, m)
						}
					})
				})
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p.core, "medit-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					overlay.DialogActionButton(c, p.core, "medit-save", m.CommonSave(), overlay.DialogTonePrimary, !ready, submit)
				})
			})
		},
	})
}

func (a *app) buildModelEditorIdentity(c *ui.Context, d *modelEditorModalState, submit func(), p palette, m locales.Messages) {
	form.Field(c, p.core, form.FieldSpec{Key: "medit-id-f", Label: m.ModelEditorModelId(), Hint: m.ModelEditorModelIdHint(), Required: true}, func() {
		_, in := form.TextField(c, p.core, form.TextFieldSpec{
			BoxKey: "medit-id-box", InputKey: "medit-id-in", Value: &d.modelID, Label: m.ModelEditorModelId(),
			Placeholder: "deepseek-v4-flash", Height: theme.HeightForm, AutoFocus: true, Handle: &d.idH,
		})
		in.Font("monospace")
		if in.Submitted() {
			submit()
		}
	})
	form.Field(c, p.core, form.FieldSpec{Key: "medit-name-f", Label: m.ModelEditorDisplayName(), Hint: m.ModelEditorDisplayNameHint()}, func() {
		_, in := form.TextField(c, p.core, form.TextFieldSpec{
			BoxKey: "medit-name-box", InputKey: "medit-name-in", Value: &d.name, Label: m.ModelEditorDisplayName(),
			Placeholder: "DeepSeek V4 Flash", Height: theme.HeightForm, Handle: &d.nameH,
		})
		if in.Submitted() {
			submit()
		}
	})
}

func (a *app) buildModelEditorLimits(c *ui.Context, d *modelEditorModalState, ctxOK, outOK bool, p palette, m locales.Messages) {
	ui.Row(c).FillWidth().Gap(theme.Space12).Children(func() {
		limitField := func(key, label string, value *string, ok bool, handle *ui.Handle) {
			errText := ""
			if !ok && *value != "" {
				errText = m.ModelEditorInvalidNumber()
			}
			ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				form.Field(c, p.core, form.FieldSpec{Key: key + "-f", Label: label, Error: errText}, func() {
					_, in := form.TextField(c, p.core, form.TextFieldSpec{
						BoxKey: key + "-box", InputKey: key + "-in", Value: value, Label: label,
						Height: theme.HeightForm, Invalid: errText != "", Handle: handle,
					})
					in.Font("monospace")
				})
			})
		}
		limitField("medit-ctx", m.ModelEditorContextWindow(), &d.contextWindow, ctxOK, &d.ctxH)
		limitField("medit-out", m.ModelEditorMaxOutput(), &d.maxOutputTokens, outOK, &d.outH)
	})
}

func buildModelEditorPrices(
	c *ui.Context,
	d *modelEditorModalState,
	valid [4]bool,
	incomplete bool,
	stored *llm.ModelPricing,
	empty bool,
	p palette,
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
						form.Field(c, p.core, form.FieldSpec{Key: key + "-f", Label: labels[i], Error: errText}, func() {
							_, in := form.TextField(c, p.core, form.TextFieldSpec{
								BoxKey: key + "-box", InputKey: key + "-in", Value: &d.prices[i], Label: labels[i],
								Placeholder: m.ModelEditorPriceNotSet(), Height: theme.HeightForm, Invalid: errText != "",
							})
							in.Font("monospace")
						})
					})
				}
			})
		}
		status, statusCol := m.ModelEditorManualPrice(), p.inkFaint
		switch {
		case incomplete:
			status, statusCol = m.ModelEditorPriceIncomplete(), p.danger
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

func buildCapSwitchRow(c *ui.Context, key, label string, checked, reduced bool, p palette, onChange func(bool)) {
	ui.Row(c).FillWidth().Padding(theme.Space10, theme.Space12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(theme.FontControl).TextColor(p.ink).Grow(1).MinWidth(0)
		plumeSwitch(c, key, label, checked, reduced, p, onChange)
	})
}
