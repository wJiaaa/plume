// settings_models_fetch.go 渲染拉取模型弹窗（对齐 Electron FetchModelsModal/FetchModelsRows）：端点列出的模型与已配置的并排，可加可删可手动输入。
package catalog

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildFetchModelsDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	d := a.Settings.SettingsModels.FetchModal
	if d == nil {
		return
	}
	prov := setproviders.FindDisplayProvider(a.App, d.ProviderID)
	if prov == nil {
		a.Settings.SettingsModels.FetchModal = nil
		return
	}
	closeModal := func() { a.Settings.SettingsModels.FetchModal = nil }

	rows := BuildFetchSyncRows(d.Listed, prov.Models, d.Custom)
	query := d.Search
	var shownCfg, shownAvail []FetchSyncRow
	for _, row := range rows.Configured {
		if FetchRowMatches(row, query) {
			shownCfg = append(shownCfg, row)
		}
	}
	for _, row := range rows.Available {
		if FetchRowMatches(row, query) {
			shownAvail = append(shownAvail, row)
		}
	}
	toAdd, toRemove := FetchChangeOf(rows, d.Unchecked)
	edits := len(toAdd) + len(toRemove)
	canAdd := IsNewFetchModelName(query, rows)
	trimmedQuery := strings.TrimSpace(query)
	listedCount := len(cleanModelIDs(d.Listed))
	setChecked := func(ids []string, checked bool) {
		for _, id := range ids {
			if checked {
				delete(d.Unchecked, id)
			} else {
				d.Unchecked[id] = true
			}
		}
	}
	addTyped := func() {
		if !canAdd {
			return
		}
		d.Custom = append(d.Custom, trimmedQuery)
		// 取消勾选后又敲了一遍：要的是加进来，所以它勾着出现。
		setChecked([]string{trimmedQuery}, true)
		d.Search = ""
	}
	apply := func() {
		setproviders.ApplyFetchedModels(a.App, a.host.Providers, d.ProviderID, toAdd, toRemove)
		closeModal()
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		DialogKey: "fetch-models-dialog",
		Label:     m.FetchModelsTitle(),
		Width:     540,
		EstHeight: 520,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.FetchModelsTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					display.Badge(c, p, display.BadgeSpec{Text: m.FetchModelsTotalCount(listedCount), Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
				})

				form.TextField(c, p, form.TextFieldSpec{
					BoxKey:      "fetch-models-search-box",
					InputKey:    "fetch-models-search-in",
					ClearKey:    "fetch-models-search-clear",
					Value:       &d.Search,
					Label:       m.FetchModelsSearch(),
					Placeholder: m.FetchModelsSearch(),
					ClearLabel:  m.ModelMenuClearSearch(),
					PrefixIcon:  icons.Search,
					Clearable:   true,
					AutoFocus:   true,
					Height:      theme.HeightForm,
					FontSize:    theme.FontControl,
					Handle:      &d.SearchH,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							addTyped()
							return true
						}
						// Esc 先清空搜索，空了再关弹窗：焦点一打开就在这个框里，输入框拦下的按键弹窗听不到。
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							if d.Search != "" {
								k.SetText("")
								d.Search = ""
							} else {
								closeModal()
							}
							return true
						}
						return false
					},
				})

				ui.Column(c).FillWidth().Height(300).Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
					layout.NativeScroll(c, p, "fetch-models-scroll", &d.Scroll, layout.NativeScrollOptions{
						Reduced:     a.ReduceMotion(c),
						TopInset:    4,
						BottomInset: 4,
					}, func() {
						ui.Column(c).FillWidth().Padding(theme.Space8).Gap(theme.Space6).Children(func() {
							if canAdd {
								buildFetchAddRow(c, trimmedQuery, addTyped, p, m)
							}
							if len(shownCfg) > 0 {
								buildFetchGroup(c, "cfg", m.FetchModelsAddedGroup(), shownCfg, prov.BaseURL, d.Unchecked, setChecked, p, m)
							}
							if len(shownAvail) > 0 {
								buildFetchGroup(c, "avail", m.FetchModelsAvailableGroup(), shownAvail, prov.BaseURL, d.Unchecked, setChecked, p, m)
							}
							emptyText := ""
							switch {
							case trimmedQuery == "" && len(rows.Available) == 0 && listedCount == 0:
								emptyText = m.FetchModelsNoneListed()
							case trimmedQuery == "" && len(rows.Available) == 0:
								emptyText = m.FetchModelsNothingNew()
							case trimmedQuery != "" && !canAdd && len(shownCfg) == 0 && len(shownAvail) == 0:
								emptyText = m.FetchModelsNoMatch()
							}
							if emptyText != "" {
								ui.Text(c, emptyText).FontSize(theme.FontCaption).LineHeight(1.5).TextColor(p.InkFaint).
									Padding(theme.Space12, theme.Space8)
							}
						})
					})
				})

				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
						if edits == 0 {
							ui.Text(c, m.FetchModelsNoChanges()).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
							return
						}
						if len(toAdd) > 0 {
							ui.Text(c, m.FetchModelsToAdd(len(toAdd))).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.Accent).SingleLine()
						}
						if len(toAdd) > 0 && len(toRemove) > 0 {
							ui.Text(c, "·").FontSize(theme.FontCaption).TextColor(p.InkFaint)
						}
						if len(toRemove) > 0 {
							ui.Text(c, m.FetchModelsToRemove(len(toRemove))).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.Danger).SingleLine()
						}
					})
					overlay.DialogActionButton(c, p, "fetch-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					applyLabel, applyTone := m.FetchModelsApply(), overlay.DialogTonePrimary
					switch {
					case edits == 0:
					case len(toRemove) == 0:
						applyLabel = m.FetchModelsApplyAdd(len(toAdd))
					case len(toAdd) == 0:
						applyLabel, applyTone = m.FetchModelsApplyRemove(len(toRemove)), overlay.DialogToneDanger
					default:
						applyLabel = m.FetchModelsApplyBoth(edits)
					}
					overlay.DialogActionButton(c, p, "fetch-apply", applyLabel, applyTone, edits == 0, apply)
				})
			})
		},
	})
}

// buildFetchAddRow 把搜索变成「添加这个模型」：放在最上面，因为它就是对输入的回答，回车也一样。
func buildFetchAddRow(c *ui.Context, name string, onAdd func(), p theme.Palette, m locales.Messages) {
	row := ui.ButtonBase(c.Key("fetch-add-typed")).FillWidth().Height(34).Padding(0, theme.Space10).
		Radius(p.RBtn).Gap(theme.Space10).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Label(m.FetchModelsAddTyped() + " " + name)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg)).Children(func() {
		ui.Icon(c, icons.Plus).Size(14, 14).TextColor(p.Accent).Shrink(0)
		ui.Text(c, name).Font("monospace").FontSize(theme.FontControl).TextColor(p.Ink).SingleLine().MinWidth(0)
		ui.Spacer(c)
		ui.Text(c, m.FetchModelsAddTyped()).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine().Shrink(0)
		ui.Box(c).Padding(0, theme.Space4).Radius(p.RXS).Border(1, p.LineSoft).Shrink(0).Children(func() {
			ui.Text(c, "↵").FontSize(theme.FontCaption).TextColor(p.InkFaint)
		})
	})
	row.OnClick(onAdd)
}

// buildFetchGroup 渲染带标题的一组行，各组各有全选：两组取消勾选的意思相反（删掉已配置的 / 跳过新列出的），不能共用一颗。
func buildFetchGroup(
	c *ui.Context,
	groupKey, title string,
	rows []FetchSyncRow,
	baseURL string,
	unchecked map[string]bool,
	setChecked func([]string, bool),
	p theme.Palette,
	m locales.Messages,
) {
	ids := make([]string, 0, len(rows))
	allOn := true
	for _, row := range rows {
		ids = append(ids, row.ModelID)
		if unchecked[row.ModelID] {
			allOn = false
		}
	}
	ui.Column(c.Key("fetch-grp-" + groupKey)).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c).FillWidth().Height(28).Padding(0, theme.Space6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
			ui.Text(c, fmt.Sprintf("%d", len(rows))).FontSize(theme.FontMicro).FontFeatures("tnum").
				TextColor(p.InkFaint).Padding(0, 0, 0, theme.Space6)
			ui.Spacer(c)
			if len(rows) > 1 {
				toggleLbl := m.SettingsArchivedSelectAll()
				if allOn {
					toggleLbl = m.SettingsArchivedDeselectAll()
				}
				action.Button(c, p, action.ButtonSpec{
					Key:     "fetch-all-" + groupKey,
					Label:   toggleLbl,
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: func() { setChecked(ids, !allOn) },
				})
			}
		})
		for _, row := range rows {
			buildFetchModelRow(c, groupKey, row, baseURL, !unchecked[row.ModelID], setChecked, p, m)
		}
	})
}

// buildFetchModelRow 一行就是一行而不是卡片；勾上不上色，应用后这一行会做什么只在不显而易见时用字说。
func buildFetchModelRow(
	c *ui.Context,
	groupKey string,
	row FetchSyncRow,
	baseURL string,
	checked bool,
	setChecked func([]string, bool),
	p theme.Palette,
	m locales.Messages,
) {
	mid := row.ModelID
	removing := row.Existing != nil && !checked
	// 已配置的显示它自己的窗口；新的显示导入时会写的那个，出自同一次目录查询。
	window := ""
	image := false
	if row.Existing != nil {
		image = llm.IsImageModel(*row.Existing)
		window = kit.FormatWindow(row.Existing.ContextWindow)
	} else {
		model := catalog.DefaultProviderModel(baseURL, mid)
		image = llm.IsImageModel(model)
		window = kit.FormatWindow(model.ContextWindow)
	}
	if image {
		window = ""
	}
	name := mid
	if row.Existing != nil {
		name = row.Existing.Name
	}
	btn := ui.ButtonBase(c.Key("fetch-row-"+groupKey+"-"+mid)).FillWidth().Height(32).Padding(0, theme.Space8).
		Radius(p.RSM).Gap(theme.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(mid).Checked(checked)
	bg := ui.Transparent
	if btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg)).Children(func() {
		cbIc, cbCol := icons.Square, p.InkFaint
		if checked {
			cbIc, cbCol = icons.CheckSquare, p.Accent
		}
		ui.Icon(c, cbIc).Size(14, 14).TextColor(cbCol).Shrink(0)
		kit.BuildModelBrandIcon(c, kit.BrandOfModel(mid, name), 13, p)
		label := ui.Text(c, mid).Font("monospace").FontSize(theme.FontCaption).TextColor(p.Ink).SingleLine().MinWidth(0)
		if removing {
			label.TextColor(p.InkFaint).Strikethrough()
		}
		switch {
		case image:
			display.Badge(c, p, display.BadgeSpec{Text: m.ModelCapImageOutput(), Tone: display.BadgeInfo, FontSize: theme.FontMicro})
		case removing:
			display.Badge(c, p, display.BadgeSpec{Text: m.FetchModelsWillRemove(), Tone: display.BadgeDanger, FontSize: theme.FontMicro})
		case row.Custom:
			display.Badge(c, p, display.BadgeSpec{Text: m.FetchModelsTyped(), Tone: display.BadgeInfo, FontSize: theme.FontMicro})
		case row.Existing != nil && !row.Listed:
			display.Badge(c, p, display.BadgeSpec{Text: m.FetchModelsUnlisted(), Tone: display.BadgeNeutral, FontSize: theme.FontMicro}).
				Tooltip(m.FetchModelsUnlistedDetail())
		}
		ui.Spacer(c)
		ui.Text(c, window).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).TextColor(p.InkFaint).Shrink(0)
	})
	btn.OnClick(func() { setChecked([]string{mid}, !checked) })
}
