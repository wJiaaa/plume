// settings_models_model_catalog.go 渲染模型编辑弹窗里的「从模型目录填入」（对齐 Electron ModelCatalog）：搜索目录或按 ID 自动建议，选中即填值。
package catalog

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const catalogSearchLimit = 30

func (a *view) buildModelCatalogFill(
	d *state.ModelEditorModalState,
	trimmedID func() string,
	onFilled func(),
	p theme.Palette,
	m locales.Messages,
) {
	querySig := ui.NewSignal(d.CatalogQuery)
	scrollSt := kit.EnsureScroll(&d.CatalogScroll)

	ui.Column().Key("medit-catalog").Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space8),
		s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.Line),
	).Children(func() {
		ui.Text(m.CatalogFill()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
		ui.Text(m.CatalogFillDetail()).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(p.InkFaint))
		form.TextField(p, form.TextFieldSpec{
			BoxKey:      "medit-catalog-box",
			InputKey:    "medit-catalog-in",
			ClearKey:    "medit-catalog-clear",
			Value:       querySig,
			Label:       m.CatalogSearch(),
			Placeholder: m.CatalogSearchPlaceholder(),
			ClearLabel:  m.ModelMenuClearSearch(),
			PrefixIcon:  icons.Search,
			Clearable:   true,
			Height:      theme.HeightForm,
			Ref:         &d.CatalogH,
			OnChange: func(v string) {
				d.CatalogQuery = v
			},
			OnClear: func() {
				d.CatalogQuery = ""
			},
		})
		ui.Dynamic(func() {
			query := strings.TrimSpace(querySig.Get())
			tid := strings.TrimSpace(d.ModelID)
			if trimmedID != nil {
				tid = strings.TrimSpace(trimmedID())
			}
			if query == "" {
				if tid == "" {
					return
				}
				// 没搜索时，按模型 ID 和 Base URL 自动找到的那条作为建议，一下就能填。
				if entry, ok := catalog.CatalogModelFor(d.BaseURL, tid); ok {
					buildCatalogResultRow(d, querySig, entry, m.CatalogSuggested(), onFilled, p, m)
				}
				return
			}
			results := catalog.SearchCatalog(query, catalogSearchLimit)
			if len(results) == 0 {
				ui.Text(m.CatalogMissing()).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted), s.Padding(theme.Space4, 0))
				return
			}
			layout.NativeScroll(p, "medit-catalog-scroll", scrollSt, layout.NativeScrollOptions{
				MaxHeight:   192,
				Label:       m.CatalogResults(),
				GuardNested: true,
				Reduced:     a.ReduceMotion(),
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					for _, entry := range results {
						buildCatalogResultRow(d, querySig, entry, "", onFilled, p, m)
					}
				})
			})
		})
	})
}

func buildCatalogResultRow(
	d *state.ModelEditorModalState,
	querySig *ui.Signal[string],
	entry catalog.CatalogEntry,
	prefix string,
	onFilled func(),
	p theme.Palette,
	m locales.Messages,
) {
	price := m.CatalogNoPrice()
	if entry.Model.InputPrice != nil && entry.Model.OutputPrice != nil {
		price = m.CatalogPrice(strconv.FormatFloat(*entry.Model.InputPrice, 'f', -1, 64), strconv.FormatFloat(*entry.Model.OutputPrice, 'f', -1, 64))
	}
	detail := entry.ProviderID + " · " + kit.FormatWindow(entry.Model.ContextWindow) + " · " + price
	row := ui.ButtonBase().Key("medit-catalog-row-"+entry.ProviderID+"/"+entry.Model.ID).Style(
		s.Width(s.Fill), s.Padding(theme.Space8), s.Radius(p.RBtn), s.Gap(theme.Space2),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.Accent.Alpha(0.10))),
		theme.HoverAttr(p.Animating),
	).Label(prefix + entry.Model.ID + " " + detail)
	row.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
			ui.Text(prefix+entry.Model.ID).Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.MinWidth(0))
			ui.Text(detail).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted), s.MinWidth(0))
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
		querySig.Set("")
		if onFilled != nil {
			onFilled()
		}
	})
}
