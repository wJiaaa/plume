// settings_models_fetch.go 渲染拉取模型弹窗（对齐 Electron FetchModelsModal/FetchModelsRows）：端点列出的模型与已配置的并排，可加可删可手动输入。
package catalog

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildFetchModelsDialog(p theme.Palette, m locales.Messages) {
	ui.DynamicOn(func() *state.FetchModelsModalState {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsModels.FetchModal
	}, func(d *state.FetchModelsModalState) {
		if d == nil {
			return
		}
		prov := setproviders.FindDisplayProvider(a.App, d.ProviderID)
		if prov == nil {
			return
		}
		a.buildFetchModelsDialogBody(d, prov.BaseURL, p, m)
	})
}

func (a *view) buildFetchModelsDialogBody(d *state.FetchModelsModalState, baseURL string, p theme.Palette, m locales.Messages) {
	closeModal := func() {
		a.Settings.SettingsModels.FetchModal = nil
		a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	}
	searchSig := ui.NewSignal(d.Search)
	listRev := ui.NewSignal(uint64(0))
	bump := func() { listRev.Set(listRev.Peek() + 1) }

	setChecked := func(ids []string, checked bool) {
		if d.Unchecked == nil {
			d.Unchecked = map[string]bool{}
		}
		for _, id := range ids {
			if checked {
				delete(d.Unchecked, id)
			} else {
				d.Unchecked[id] = true
			}
		}
		bump()
	}

	computeRows := func() FetchSyncRows {
		var configured []llm.ProviderModel
		if cur := setproviders.FindDisplayProvider(a.App, d.ProviderID); cur != nil {
			configured = cur.Models
		}
		return BuildFetchSyncRows(d.Listed, configured, d.Custom)
	}

	addTyped := func() {
		rows := computeRows()
		query := searchSig.Peek()
		if !IsNewFetchModelName(query, rows) {
			return
		}
		trimmed := strings.TrimSpace(query)
		d.Custom = append(d.Custom, trimmed)
		// 取消勾选后又敲了一遍：要的是加进来，所以它勾着出现。
		setChecked([]string{trimmed}, true)
		d.Search = ""
		searchSig.Set("")
	}

	listedCount := len(cleanModelIDs(d.Listed))
	scrollSt := kit.EnsureScroll(&d.Scroll)

	overlay.ModalDialog(p, overlay.ModalDialogSpec{
		DialogKey: "fetch-models-dialog",
		Label:     m.FetchModelsTitle(),
		Width:     540,
		EstHeight: 520,
		OnClose:   closeModal,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Text(m.FetchModelsTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
					display.Badge(p, display.BadgeSpec{Text: m.FetchModelsTotalCount(listedCount), Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
				})

				form.TextField(p, form.TextFieldSpec{
					BoxKey:      "fetch-models-search-box",
					InputKey:    "fetch-models-search-in",
					ClearKey:    "fetch-models-search-clear",
					Value:       searchSig,
					Label:       m.FetchModelsSearch(),
					Placeholder: m.FetchModelsSearch(),
					ClearLabel:  m.ModelMenuClearSearch(),
					PrefixIcon:  icons.Search,
					Clearable:   true,
					AutoFocus:   true,
					Height:      theme.HeightForm,
					FontSize:    theme.FontControl,
					Ref:         &d.SearchH,
					OnChange: func(v string) {
						d.Search = v
					},
					OnClear: func() {
						d.Search = ""
					},
					OnTextKey: func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							addTyped()
							return true
						}
						// Esc 先清空搜索，空了再关弹窗：焦点一打开就在这个框里，输入框拦下的按键弹窗听不到。
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							if searchSig.Peek() != "" {
								k.SetText("")
								d.Search = ""
								searchSig.Set("")
							} else {
								closeModal()
							}
							return true
						}
						return false
					},
				})

				ui.Column().Style(
					s.Width(s.Fill), s.Height(300), s.Radius(p.RCard),
					s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
				).Children(func() {
					layout.NativeScroll(p, "fetch-models-scroll", scrollSt, layout.NativeScrollOptions{
						Reduced:     a.ReduceMotion(),
						TopInset:    4,
						BottomInset: 4,
					}, func() {
						ui.Dynamic(func() {
							query := searchSig.Get()
							_ = listRev.Get()
							_ = a.Signals.Watch(kit.DomainSettings)
							rows := computeRows()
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
							canAdd := IsNewFetchModelName(query, rows)
							trimmedQuery := strings.TrimSpace(query)

							ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space8), s.Gap(theme.Space6)).Children(func() {
								if canAdd {
									buildFetchAddRow(trimmedQuery, addTyped, p, m)
								}
								if len(shownCfg) > 0 {
									buildFetchGroup("cfg", m.FetchModelsAddedGroup(), shownCfg, baseURL, d.Unchecked, setChecked, p, m)
								}
								if len(shownAvail) > 0 {
									buildFetchGroup("avail", m.FetchModelsAvailableGroup(), shownAvail, baseURL, d.Unchecked, setChecked, p, m)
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
									ui.Text(emptyText).Style(
										s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(p.InkFaint),
										s.Padding(theme.Space12, theme.Space8),
									)
								}
							})
						})
					})
				})

				ui.Dynamic(func() {
					_ = listRev.Get()
					_ = a.Signals.Watch(kit.DomainSettings)
					rows := computeRows()
					toAdd, toRemove := FetchChangeOf(rows, d.Unchecked)
					edits := len(toAdd) + len(toRemove)
					apply := func() {
						setproviders.ApplyFetchedModels(a.App, a.host.Providers, d.ProviderID, toAdd, toRemove)
						closeModal()
					}

					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
							if edits == 0 {
								ui.Text(m.FetchModelsNoChanges()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
								return
							}
							if len(toAdd) > 0 {
								ui.Text(m.FetchModelsToAdd(len(toAdd))).Style(
									s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.Accent), s.SingleLine(true),
								)
							}
							if len(toAdd) > 0 && len(toRemove) > 0 {
								ui.Text("·").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
							}
							if len(toRemove) > 0 {
								ui.Text(m.FetchModelsToRemove(len(toRemove))).Style(
									s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.Danger), s.SingleLine(true),
								)
							}
						})
						overlay.DialogActionButton(p, "fetch-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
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
						overlay.DialogActionButton(p, "fetch-apply", applyLabel, applyTone, edits == 0, apply)
					})
				})
			})
		},
	})
}

// buildFetchAddRow 把搜索变成「添加这个模型」：放在最上面，因为它就是对输入的回答，回车也一样。
func buildFetchAddRow(name string, onAdd func(), p theme.Palette, m locales.Messages) {
	row := ui.ButtonBase().Key("fetch-add-typed").Style(
		s.Width(s.Fill), s.Height(34), s.Padding(0, theme.Space10),
		s.Radius(p.RBtn), s.Gap(theme.Space10), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(m.FetchModelsAddTyped() + " " + name)
	row.Children(func() {
		ui.Icon(icons.Plus).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent), s.NoShrink(true))
		ui.Text(name).Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.SingleLine(true), s.MinWidth(0))
		ui.Spacer()
		ui.Text(m.FetchModelsAddTyped()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
		ui.Box().Style(s.Padding(0, theme.Space4), s.Radius(p.RXS), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.NoShrink(true)).Children(func() {
			ui.Text("↵").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
		})
	})
	row.OnClick(onAdd)
}

// buildFetchGroup 渲染带标题的一组行，各组各有全选：两组取消勾选的意思相反（删掉已配置的 / 跳过新列出的），不能共用一颗。
func buildFetchGroup(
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
	ui.Column().Key("fetch-grp-"+groupKey).Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Padding(0, theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted))
			ui.Text(fmt.Sprintf("%d", len(rows))).Style(
				s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
				s.TextColor(p.InkFaint), s.Padding(0, 0, 0, theme.Space6),
			)
			ui.Spacer()
			if len(rows) > 1 {
				toggleLbl := m.SettingsArchivedSelectAll()
				if allOn {
					toggleLbl = m.SettingsArchivedDeselectAll()
				}
				action.Button(p, action.ButtonSpec{
					Key:     "fetch-all-" + groupKey,
					Label:   toggleLbl,
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: func() { setChecked(ids, !allOn) },
				})
			}
		})
		for _, row := range rows {
			buildFetchModelRow(groupKey, row, baseURL, !unchecked[row.ModelID], setChecked, p, m)
		}
	})
}

// buildFetchModelRow 一行就是一行而不是卡片；勾上不上色，应用后这一行会做什么只在不显而易见时用字说。
func buildFetchModelRow(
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
	btn := ui.ButtonBase().Key("fetch-row-"+groupKey+"-"+mid).Style(
		s.Width(s.Fill), s.Height(32), s.Padding(0, theme.Space8),
		s.Radius(p.RSM), s.Gap(theme.Space8), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(mid).Checked(checked)
	btn.Children(func() {
		cbIc, cbCol := icons.Square, p.InkFaint
		if checked {
			cbIc, cbCol = icons.CheckSquare, p.Accent
		}
		ui.Icon(cbIc).Style(s.Width(14), s.Height(14), s.TextColor(cbCol), s.NoShrink(true))
		kit.BuildModelBrandIcon(kit.BrandOfModel(mid, name), 13, p)
		lblAttrs := []s.Attr{s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.Ink), s.SingleLine(true), s.MinWidth(0)}
		if removing {
			lblAttrs = append(lblAttrs, s.TextColor(p.InkFaint), s.Strikethrough(true))
		}
		ui.Text(mid).Style(lblAttrs...)
		switch {
		case image:
			display.Badge(p, display.BadgeSpec{Text: m.ModelCapImageOutput(), Tone: display.BadgeInfo, FontSize: theme.FontMicro})
		case removing:
			display.Badge(p, display.BadgeSpec{Text: m.FetchModelsWillRemove(), Tone: display.BadgeDanger, FontSize: theme.FontMicro})
		case row.Custom:
			display.Badge(p, display.BadgeSpec{Text: m.FetchModelsTyped(), Tone: display.BadgeInfo, FontSize: theme.FontMicro})
		case row.Existing != nil && !row.Listed:
			display.Badge(p, display.BadgeSpec{Text: m.FetchModelsUnlisted(), Tone: display.BadgeNeutral, FontSize: theme.FontMicro}).
				Tooltip(m.FetchModelsUnlistedDetail())
		}
		ui.Spacer()
		ui.Text(window).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.NoShrink(true))
	})
	btn.OnClick(func() { setChecked([]string{mid}, !checked) })
}
