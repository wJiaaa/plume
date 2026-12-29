// settings_models_model_catalog.go 渲染模型编辑弹窗里的「从模型目录填入」（对齐 Electron ModelCatalog）：搜索目录或按 ID 自动建议，选中即填值。
package catalog

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const catalogSearchLimit = 30

func (a *view) buildModelCatalogFill(
	d *setproviders.ModelEditorModalState,
	trimmedID func() string,
	onFilled func(),
) {
	querySig := ui.NewSignal(d.CatalogQuery)
	scrollSt := kit.EnsureScroll(&d.CatalogScroll)
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	hasSearchResults := ui.NewMemo(func() bool {
		q := strings.TrimSpace(querySig.Get())
		return q != "" && len(catalog.SearchCatalog(q, catalogSearchLimit)) > 0
	})
	missingResults := ui.NewMemo(func() bool {
		q := strings.TrimSpace(querySig.Get())
		return q != "" && !hasSearchResults.Get()
	})

	ui.Column().Key("medit-catalog").Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space8), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.BorderColor(cur.Line))
		}),
	).Children(func() {
		ui.Text(locales.CatalogFill).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
		ui.Text(locales.CatalogFillDetail).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(inkFaint))
		form.TextField(form.TextFieldSpec{
			BoxKey:      "medit-catalog-box",
			InputKey:    "medit-catalog-in",
			ClearKey:    "medit-catalog-clear",
			Value:       querySig,
			Label:       locales.CatalogSearch,
			Placeholder: locales.CatalogSearchPlaceholder,
			ClearLabel:  locales.ModelMenuClearSearch,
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
		ui.DynamicOn(func() string {
			if strings.TrimSpace(querySig.Get()) != "" {
				return ""
			}
			if trimmedID != nil {
				return strings.TrimSpace(trimmedID())
			}
			return strings.TrimSpace(d.ModelID)
		}, func(tid string) {
			if tid == "" {
				return
			}
			// 没搜索时，按模型 ID 和 Base URL 自动找到的那条作为建议，一下就能填。
			if entry, ok := catalog.CatalogModelFor(d.BaseURL, tid); ok {
				buildCatalogResultRow(d, querySig, entry, locales.CatalogSuggested, onFilled)
			}
		})
		ui.Show(missingResults, func() {
			ui.Text(locales.CatalogMissing).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.Padding(theme.Space4, 0))
		})
		ui.Show(hasSearchResults, func() {
			layout.NativeScroll("medit-catalog-scroll", scrollSt, layout.NativeScrollOptions{
				MaxHeight:   192,
				GuardNested: true,
				TopInset:    4,
				BottomInset: func() float32 { return 4 },
				OnScrollElement: func(sc ui.Element) {
					sc.Label(locales.CatalogResults)
				},
			}, func() {
				ui.DynamicOn(func() string {
					return strings.TrimSpace(querySig.Get())
				}, func(q string) {
					results := catalog.SearchCatalog(q, catalogSearchLimit)
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						for _, entry := range results {
							buildCatalogResultRow(d, querySig, entry, nil, onFilled)
						}
					})
				})
			})
		})
	})
}

func buildCatalogResultRow(
	d *setproviders.ModelEditorModalState,
	querySig *ui.Signal[string],
	entry catalog.CatalogEntry,
	prefixFn func() string,
	onFilled func(),
) {
	r := theme.Reader()
	winStr := kit.FormatWindow(entry.Model.ContextWindow)
	model := entry.Model
	titleFn := func() string {
		if prefixFn != nil {
			return prefixFn() + model.ID
		}
		return model.ID
	}
	detailFn := func() string {
		price := locales.CatalogNoPrice()
		if model.InputPrice != nil && model.OutputPrice != nil {
			price = locales.CatalogPrice(strconv.FormatFloat(*model.InputPrice, 'f', -1, 64), strconv.FormatFloat(*model.OutputPrice, 'f', -1, 64))
		}
		return entry.ProviderID + " · " + winStr + " · " + price
	}
	action.RowSurface(primitive.ClickableBoxSpec{
		Key:     "medit-catalog-row-" + entry.ProviderID + "/" + entry.Model.ID,
		Label:   func() string { return titleFn() + " " + detailFn() },
		Tone:    primitive.ToneBare,
		Radius:  primitive.RadiusBtn,
		Padding: s.Padding(theme.Space8),
		Gap:     theme.Space2,
		ExtraStyle: []s.Attr{
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Hover(s.Background(cur.Accent.Alpha(0.10))), theme.HoverAttr(cur.Animating))
			}),
		},
		OnClick: func() {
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
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Text(titleFn).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text), s.MinWidth(0))
				ui.Text(detailFn).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			})
		},
	})
}
