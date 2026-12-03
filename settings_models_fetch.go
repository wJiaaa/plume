// settings_models_fetch.go 渲染拉取模型弹窗（对齐 Electron FetchModelsModal/FetchModelsRows）：端点列出的模型与已配置的并排，可加可删可手动输入。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/action"
	"plume/internal/ui/data"
	"plume/internal/ui/form"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
)

func (a *app) buildFetchModelsDialog(c *ui.Context, p palette, m locales.Messages) {
	d := a.settingsModels.fetchModal
	if d == nil {
		return
	}
	prov := a.findDisplayProvider(d.providerID)
	if prov == nil {
		a.settingsModels.fetchModal = nil
		return
	}
	closeModal := func() { a.settingsModels.fetchModal = nil }

	rows := buildFetchSyncRows(d.listed, prov.Models, d.custom)
	query := d.search
	var shownCfg, shownAvail []fetchSyncRow
	for _, row := range rows.configured {
		if fetchRowMatches(row, query) {
			shownCfg = append(shownCfg, row)
		}
	}
	for _, row := range rows.available {
		if fetchRowMatches(row, query) {
			shownAvail = append(shownAvail, row)
		}
	}
	toAdd, toRemove := fetchChangeOf(rows, d.unchecked)
	edits := len(toAdd) + len(toRemove)
	canAdd := isNewFetchModelName(query, rows)
	trimmedQuery := strings.TrimSpace(query)
	listedCount := len(cleanModelIDs(d.listed))
	setChecked := func(ids []string, checked bool) {
		for _, id := range ids {
			if checked {
				delete(d.unchecked, id)
			} else {
				d.unchecked[id] = true
			}
		}
	}
	addTyped := func() {
		if !canAdd {
			return
		}
		d.custom = append(d.custom, trimmedQuery)
		// 取消勾选后又敲了一遍：要的是加进来，所以它勾着出现。
		setChecked([]string{trimmedQuery}, true)
		d.search = ""
	}
	apply := func() {
		a.applyFetchedModels(d.providerID, toAdd, toRemove)
		closeModal()
	}

	overlay.ModalDialog(c, p.core, overlay.ModalDialogSpec{
		DialogKey: "fetch-models-dialog",
		Label:     m.FetchModelsTitle(),
		Width:     540,
		EstHeight: 520,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.FetchModelsTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
					data.Badge(c, p.core, data.BadgeSpec{Text: m.FetchModelsTotalCount(listedCount), Tone: data.BadgeNeutral, FontSize: theme.FontMicro})
				})

				form.TextField(c, p.core, form.TextFieldSpec{
					BoxKey:      "fetch-models-search-box",
					InputKey:    "fetch-models-search-in",
					ClearKey:    "fetch-models-search-clear",
					Value:       &d.search,
					Label:       m.FetchModelsSearch(),
					Placeholder: m.FetchModelsSearch(),
					ClearLabel:  m.ModelMenuClearSearch(),
					PrefixIcon:  iconSearch,
					Clearable:   true,
					AutoFocus:   true,
					Height:      theme.HeightForm,
					FontSize:    theme.FontControl,
					Handle:      &d.searchH,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							addTyped()
							return true
						}
						// Esc 先清空搜索，空了再关弹窗：焦点一打开就在这个框里，输入框拦下的按键弹窗听不到。
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							if d.search != "" {
								k.SetText("")
								d.search = ""
							} else {
								closeModal()
							}
							return true
						}
						return false
					},
				})

				ui.Column(c).FillWidth().Height(300).Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).Clip().Children(func() {
					ui.Scroll(c.Key("fetch-models-scroll")).Grow(1).MinHeight(0).FillWidth().TrackScroll(&d.scroll).Children(func() {
						ui.Column(c).FillWidth().Padding(theme.Space8).Gap(theme.Space6).Children(func() {
							if canAdd {
								buildFetchAddRow(c, trimmedQuery, addTyped, p, m)
							}
							if len(shownCfg) > 0 {
								buildFetchGroup(c, "cfg", m.FetchModelsAddedGroup(), shownCfg, prov.BaseURL, d.unchecked, setChecked, p, m)
							}
							if len(shownAvail) > 0 {
								buildFetchGroup(c, "avail", m.FetchModelsAvailableGroup(), shownAvail, prov.BaseURL, d.unchecked, setChecked, p, m)
							}
							emptyText := ""
							switch {
							case trimmedQuery == "" && len(rows.available) == 0 && listedCount == 0:
								emptyText = m.FetchModelsNoneListed()
							case trimmedQuery == "" && len(rows.available) == 0:
								emptyText = m.FetchModelsNothingNew()
							case trimmedQuery != "" && !canAdd && len(shownCfg) == 0 && len(shownAvail) == 0:
								emptyText = m.FetchModelsNoMatch()
							}
							if emptyText != "" {
								ui.Text(c, emptyText).FontSize(theme.FontCaption).LineHeight(1.5).TextColor(p.inkFaint).
									Padding(theme.Space12, theme.Space8)
							}
						})
					})
				})

				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
						if edits == 0 {
							ui.Text(c, m.FetchModelsNoChanges()).FontSize(theme.FontCaption).TextColor(p.inkFaint).SingleLine()
							return
						}
						if len(toAdd) > 0 {
							ui.Text(c, m.FetchModelsToAdd(len(toAdd))).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.accent).SingleLine()
						}
						if len(toAdd) > 0 && len(toRemove) > 0 {
							ui.Text(c, "·").FontSize(theme.FontCaption).TextColor(p.inkFaint)
						}
						if len(toRemove) > 0 {
							ui.Text(c, m.FetchModelsToRemove(len(toRemove))).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.danger).SingleLine()
						}
					})
					overlay.DialogActionButton(c, p.core, "fetch-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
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
					overlay.DialogActionButton(c, p.core, "fetch-apply", applyLabel, applyTone, edits == 0, apply)
				})
			})
		},
	})
}

// buildFetchAddRow 把搜索变成「添加这个模型」：放在最上面，因为它就是对输入的回答，回车也一样。
func buildFetchAddRow(c *ui.Context, name string, onAdd func(), p palette, m locales.Messages) {
	row := ui.ButtonBase(c.Key("fetch-add-typed")).FillWidth().Height(34).Padding(0, theme.Space10).
		Radius(p.rBtn).Gap(theme.Space10).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Label(m.FetchModelsAddTyped() + " " + name)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.cardHover
	}
	p.hover(row.Background(bg)).Children(func() {
		ui.Icon(c, iconPlus).Size(14, 14).TextColor(p.accent).Shrink(0)
		ui.Text(c, name).Font("monospace").FontSize(theme.FontControl).TextColor(p.ink).SingleLine().MinWidth(0)
		ui.Spacer(c)
		ui.Text(c, m.FetchModelsAddTyped()).FontSize(theme.FontCaption).TextColor(p.inkFaint).SingleLine().Shrink(0)
		ui.Box(c).Padding(0, theme.Space4).Radius(p.rXS).Border(1, p.lineSoft).Shrink(0).Children(func() {
			ui.Text(c, "↵").FontSize(theme.FontCaption).TextColor(p.inkFaint)
		})
	})
	row.OnClick(onAdd)
}

// buildFetchGroup 渲染带标题的一组行，各组各有全选：两组取消勾选的意思相反（删掉已配置的 / 跳过新列出的），不能共用一颗。
func buildFetchGroup(
	c *ui.Context,
	groupKey, title string,
	rows []fetchSyncRow,
	baseURL string,
	unchecked map[string]bool,
	setChecked func([]string, bool),
	p palette,
	m locales.Messages,
) {
	ids := make([]string, 0, len(rows))
	allOn := true
	for _, row := range rows {
		ids = append(ids, row.modelID)
		if unchecked[row.modelID] {
			allOn = false
		}
	}
	ui.Column(c.Key("fetch-grp-" + groupKey)).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c).FillWidth().Height(28).Padding(0, theme.Space6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.inkMuted)
			ui.Text(c, fmt.Sprintf("%d", len(rows))).FontSize(theme.FontMicro).FontFeatures("tnum").
				TextColor(p.inkFaint).Padding(0, 0, 0, theme.Space6)
			ui.Spacer(c)
			if len(rows) > 1 {
				toggleLbl := m.SettingsArchivedSelectAll()
				if allOn {
					toggleLbl = m.SettingsArchivedDeselectAll()
				}
				action.Button(c, p.core, action.ButtonSpec{
					Key:     "fetch-all-" + groupKey,
					Label:   toggleLbl,
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: func() { setChecked(ids, !allOn) },
				})
			}
		})
		for _, row := range rows {
			buildFetchModelRow(c, groupKey, row, baseURL, !unchecked[row.modelID], setChecked, p, m)
		}
	})
}

// buildFetchModelRow 一行就是一行而不是卡片；勾上不上色，应用后这一行会做什么只在不显而易见时用字说。
func buildFetchModelRow(
	c *ui.Context,
	groupKey string,
	row fetchSyncRow,
	baseURL string,
	checked bool,
	setChecked func([]string, bool),
	p palette,
	m locales.Messages,
) {
	mid := row.modelID
	removing := row.existing != nil && !checked
	// 已配置的显示它自己的窗口；新的显示导入时会写的那个，出自同一次目录查询。
	window := ""
	image := false
	if row.existing != nil {
		image = llm.IsImageModel(*row.existing)
		window = formatWindow(row.existing.ContextWindow)
	} else {
		model := llm.DefaultProviderModel(baseURL, mid)
		image = llm.IsImageModel(model)
		window = formatWindow(model.ContextWindow)
	}
	if image {
		window = ""
	}
	name := mid
	if row.existing != nil {
		name = row.existing.Name
	}
	btn := ui.ButtonBase(c.Key("fetch-row-"+groupKey+"-"+mid)).FillWidth().Height(32).Padding(0, theme.Space8).
		Radius(p.rSM).Gap(theme.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(mid).Checked(checked)
	bg := ui.Transparent
	if btn.Hovered() {
		bg = p.cardHover
	}
	p.hover(btn.Background(bg)).Children(func() {
		cbIc, cbCol := iconSquare, p.inkFaint
		if checked {
			cbIc, cbCol = iconCheckSquare, p.accent
		}
		ui.Icon(c, cbIc).Size(14, 14).TextColor(cbCol).Shrink(0)
		buildModelBrandIcon(c, brandOfModel(mid, name), 13, p)
		label := ui.Text(c, mid).Font("monospace").FontSize(theme.FontCaption).TextColor(p.ink).SingleLine().MinWidth(0)
		if removing {
			label.TextColor(p.inkFaint).Strikethrough()
		}
		switch {
		case image:
			data.Badge(c, p.core, data.BadgeSpec{Text: m.ModelCapImageOutput(), Tone: data.BadgeInfo, FontSize: theme.FontMicro})
		case removing:
			data.Badge(c, p.core, data.BadgeSpec{Text: m.FetchModelsWillRemove(), Tone: data.BadgeDanger, FontSize: theme.FontMicro})
		case row.custom:
			data.Badge(c, p.core, data.BadgeSpec{Text: m.FetchModelsTyped(), Tone: data.BadgeInfo, FontSize: theme.FontMicro})
		case row.existing != nil && !row.listed:
			data.Badge(c, p.core, data.BadgeSpec{Text: m.FetchModelsUnlisted(), Tone: data.BadgeNeutral, FontSize: theme.FontMicro}).
				Tooltip(m.FetchModelsUnlistedDetail())
		}
		ui.Spacer(c)
		ui.Text(c, window).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).TextColor(p.inkFaint).Shrink(0)
	})
	btn.OnClick(func() { setChecked([]string{mid}, !checked) })
}
