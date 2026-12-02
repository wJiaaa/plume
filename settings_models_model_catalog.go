// settings_models_model_catalog.go 渲染模型编辑弹窗里的「从模型目录填入」（对齐 Electron ModelCatalog）：搜索目录或按 ID 自动建议，选中即填值。
package main

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/form"
	"plume/internal/ui/theme"
)

const catalogSearchLimit = 30

func (a *app) buildModelCatalogFill(c *ui.Context, d *modelEditorModalState, trimmedID string, p palette, m locales.Messages) {
	query := strings.TrimSpace(d.catalogQuery)
	ui.Column(c.Key("medit-catalog")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).
		Radius(p.rBtn).Border(1, p.line).Children(func() {
		ui.Text(c, m.CatalogFill()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.ink)
		ui.Text(c, m.CatalogFillDetail()).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(p.inkFaint)
		form.TextField(c, p.core, form.TextFieldSpec{
			BoxKey: "medit-catalog-box", InputKey: "medit-catalog-in", ClearKey: "medit-catalog-clear",
			Value: &d.catalogQuery, Label: m.CatalogSearch(), Placeholder: m.CatalogSearchPlaceholder(),
			ClearLabel: m.ModelMenuClearSearch(), PrefixIcon: iconSearch, Clearable: true,
			Height: theme.HeightForm, Handle: &d.catalogH,
		})
		if query == "" {
			if trimmedID == "" {
				return
			}
			// 没搜索时，按模型 ID 和 Base URL 自动找到的那条作为建议，一下就能填。
			if entry, ok := llm.CatalogModelFor(d.baseURL, trimmedID); ok {
				buildCatalogResultRow(c, d, entry, m.CatalogSuggested(), p, m)
			}
			return
		}
		results := llm.SearchCatalog(query, catalogSearchLimit)
		if len(results) == 0 {
			ui.Text(c, m.CatalogMissing()).FontSize(theme.FontLabel).TextColor(p.inkMuted).Padding(theme.Space4, 0)
			return
		}
		ui.Scroll(c.Key("medit-catalog-scroll")).FillWidth().MaxHeight(192).TrackScroll(&d.catalogScroll).Label(m.CatalogResults()).Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for _, entry := range results {
					buildCatalogResultRow(c, d, entry, "", p, m)
				}
			})
		})
	})
}

func buildCatalogResultRow(c *ui.Context, d *modelEditorModalState, entry llm.CatalogEntry, prefix string, p palette, m locales.Messages) {
	price := m.CatalogNoPrice()
	if entry.Model.InputPrice != nil && entry.Model.OutputPrice != nil {
		price = m.CatalogPrice(strconv.FormatFloat(*entry.Model.InputPrice, 'f', -1, 64), strconv.FormatFloat(*entry.Model.OutputPrice, 'f', -1, 64))
	}
	detail := entry.ProviderID + " · " + formatWindow(entry.Model.ContextWindow) + " · " + price
	row := ui.ButtonBase(c.Key("medit-catalog-row-" + entry.ProviderID + "/" + entry.Model.ID)).FillWidth().
		Padding(theme.Space8).Radius(p.rBtn).Gap(theme.Space2).Cursor(ui.CursorPointer).
		Label(prefix + entry.Model.ID + " " + detail)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.accent.Alpha(0.10)
	}
	p.hover(row.Background(bg)).Children(func() {
		ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
			ui.Text(c, prefix+entry.Model.ID).FontSize(theme.FontControl).TextColor(p.ink).MinWidth(0)
			ui.Text(c, detail).FontSize(theme.FontLabel).TextColor(p.inkMuted).MinWidth(0)
		})
	})
	model := entry.Model
	row.OnClick(func() {
		// 只是填一次，之后怎么改都行；模型 ID 和显示名不动。
		filled := llm.ApplyCatalogFill(llm.ProviderModel{}, model)
		d.contextWindow = formatInt(filled.ContextWindow)
		d.maxOutputTokens = formatInt(filled.MaxOutputTokens)
		d.supportsThinking = filled.SupportsThinking
		d.thinkingOptions = llm.DecodeThinkingOptions(filled.ThinkingOptions)
		d.supportsImages = filled.SupportsImages
		d.supportsTools = filled.SupportsTools
		if !d.imageTouched {
			d.imageOutput = llm.IsImageModelID(strings.TrimSpace(d.modelID))
		}
		d.setStoredPricing(filled.Pricing)
		d.catalogQuery = ""
	})
}
