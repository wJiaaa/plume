// settings_models_model_catalog.go 渲染模型编辑弹窗里的「从模型目录填入」（对齐 Electron ModelCatalog）：搜索目录或按 ID 自动建议，选中即填值。
package catalog

import (
	"plume/internal/app/state/kit"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const catalogSearchLimit = 30

func (a *view) buildModelCatalogFill(c *ui.Context, d *state.ModelEditorModalState, trimmedID string, p theme.Palette, m locales.Messages) {
	query := strings.TrimSpace(d.CatalogQuery)
	ui.Column(c.Key("medit-catalog")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).
		Radius(p.RBtn).Border(1, p.Line).Children(func() {
		ui.Text(c, m.CatalogFill()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		ui.Text(c, m.CatalogFillDetail()).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(p.InkFaint)
		form.TextField(c, p, form.TextFieldSpec{
			BoxKey: "medit-catalog-box", InputKey: "medit-catalog-in", ClearKey: "medit-catalog-clear",
			Value: &d.CatalogQuery, Label: m.CatalogSearch(), Placeholder: m.CatalogSearchPlaceholder(),
			ClearLabel: m.ModelMenuClearSearch(), PrefixIcon: icons.Search, Clearable: true,
			Height: theme.HeightForm, Handle: &d.CatalogH,
		})
		if query == "" {
			if trimmedID == "" {
				return
			}
			// 没搜索时，按模型 ID 和 Base URL 自动找到的那条作为建议，一下就能填。
			if entry, ok := catalog.CatalogModelFor(d.BaseURL, trimmedID); ok {
				buildCatalogResultRow(c, d, entry, m.CatalogSuggested(), p, m)
			}
			return
		}
		results := catalog.SearchCatalog(query, catalogSearchLimit)
		if len(results) == 0 {
			ui.Text(c, m.CatalogMissing()).FontSize(theme.FontLabel).TextColor(p.InkMuted).Padding(theme.Space4, 0)
			return
		}
		layout.NativeScroll(c, p, "medit-catalog-scroll", &d.CatalogScroll, layout.NativeScrollOptions{
			MaxHeight:   192,
			Label:       m.CatalogResults(),
			GuardNested: true,
			Reduced:     a.ReduceMotion(c),
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c).FillWidth().Children(func() {
				for _, entry := range results {
					buildCatalogResultRow(c, d, entry, "", p, m)
				}
			})
		})
	})
}

func buildCatalogResultRow(c *ui.Context, d *state.ModelEditorModalState, entry catalog.CatalogEntry, prefix string, p theme.Palette, m locales.Messages) {
	price := m.CatalogNoPrice()
	if entry.Model.InputPrice != nil && entry.Model.OutputPrice != nil {
		price = m.CatalogPrice(strconv.FormatFloat(*entry.Model.InputPrice, 'f', -1, 64), strconv.FormatFloat(*entry.Model.OutputPrice, 'f', -1, 64))
	}
	detail := entry.ProviderID + " · " + kit.FormatWindow(entry.Model.ContextWindow) + " · " + price
	row := ui.ButtonBase(c.Key("medit-catalog-row-" + entry.ProviderID + "/" + entry.Model.ID)).FillWidth().
		Padding(theme.Space8).Radius(p.RBtn).Gap(theme.Space2).Cursor(ui.CursorPointer).
		Label(prefix + entry.Model.ID + " " + detail)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.Accent.Alpha(0.10)
	}
	p.Hover(row.Background(bg)).Children(func() {
		ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
			ui.Text(c, prefix+entry.Model.ID).FontSize(theme.FontControl).TextColor(p.Ink).MinWidth(0)
			ui.Text(c, detail).FontSize(theme.FontLabel).TextColor(p.InkMuted).MinWidth(0)
		})
	})
	model := entry.Model
	row.OnClick(func() {
		// 只是填一次，之后怎么改都行；模型 ID 和显示名不动。
		filled := catalog.ApplyCatalogFill(llm.ProviderModel{}, model)
		d.ContextWindow = kit.FormatInt(filled.ContextWindow)
		d.MaxOutputTokens = kit.FormatInt(filled.MaxOutputTokens)
		d.SupportsThinking = filled.SupportsThinking
		d.ThinkingOptions = llm.DecodeThinkingOptions(filled.ThinkingOptions)
		d.SupportsImages = filled.SupportsImages
		d.SupportsTools = filled.SupportsTools
		if !d.ImageTouched {
			d.ImageOutput = llm.IsImageModelID(strings.TrimSpace(d.ModelID))
		}
		d.SetStoredPricing(filled.Pricing)
		d.CatalogQuery = ""
	})
}
