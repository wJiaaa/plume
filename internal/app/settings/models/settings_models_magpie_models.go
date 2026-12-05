// settings_models_magpie_models.go 实现 Magpie 网关模型目录的可编辑列表渲染、credentials.json 原子写回、
// 单/批量模型增删改与远程拉取刷新，确保所有变更不落盘到 settings.json 且保存后立即刷新生效。
package models

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) saveMagpieModel(next llm.ProviderModel, origModelID string) string {
	if !a.Gateway.Connected {
		return locales.ProviderNotFound()
	}
	id := strings.TrimSpace(next.ModelID)
	if id == "" {
		return "模型 ID 不能为空。"
	}
	name := strings.TrimSpace(next.Name)
	if name == "" {
		name = id
	}
	orig := strings.TrimSpace(origModelID)
	for _, m := range a.Gateway.Models {
		if m.ID == id && m.ID != orig {
			return fmt.Sprintf("模型 %q 已存在。", id)
		}
	}

	nextGW := a.Gateway
	models := make([]magpie.Model, 0, len(a.Gateway.Models)+1)
	replaced := false
	entry := magpie.Model{ID: id, Name: name, Context: next.ContextWindow}
	for _, m := range a.Gateway.Models {
		if orig != "" && m.ID == orig {
			models = append(models, entry)
			replaced = true
			continue
		}
		models = append(models, m)
	}
	if !replaced {
		models = append(models, entry)
	}
	nextGW.Models = models
	if orig != "" && orig != id && nextGW.DefaultModel == orig {
		nextGW.DefaultModel = id
	}
	if a.DataDir != "" {
		if err := magpie.Write(a.DataDir, nextGW); err != nil {
			return err.Error()
		}
	}
	if orig != "" && orig != id {
		oldFull := setproviders.MagpieVirtualProviderID + "/" + orig
		newFull := setproviders.MagpieVirtualProviderID + "/" + id
		changedPref := false
		if a.Prefs.Model == oldFull {
			a.Prefs.Model, changedPref = newFull, true
		}
		if a.Prefs.ImageModel == oldFull {
			a.Prefs.ImageModel, changedPref = newFull, true
		}
		if changedPref {
			a.SavePreferences()
		}
	}
	a.applyMagpieGatewayUpdate(nextGW)
	return ""
}

func (a *view) deleteMagpieModels(modelIDs []string) {
	if !a.Gateway.Connected || len(modelIDs) == 0 {
		return
	}
	drop := make(map[string]bool, len(modelIDs))
	for _, id := range modelIDs {
		drop[id] = true
	}
	nextGW := a.Gateway
	kept := make([]magpie.Model, 0, len(a.Gateway.Models))
	for _, m := range a.Gateway.Models {
		if !drop[m.ID] {
			kept = append(kept, m)
		}
	}
	nextGW.Models = kept
	if drop[nextGW.DefaultModel] {
		nextGW.DefaultModel = ""
	}
	if a.DataDir != "" {
		if err := magpie.Write(a.DataDir, nextGW); err != nil {
			a.Settings.SettingsModels.SaveError = err.Error()
			return
		}
	}
	a.applyMagpieGatewayUpdate(nextGW)
}

func (a *view) fetchMagpieModels() {
	if !a.Gateway.Connected {
		return
	}
	st := &a.Settings.SettingsModels
	if st.FetchingProviders == nil {
		st.FetchingProviders = map[string]bool{}
	}
	if st.FetchingProviders[setproviders.MagpieVirtualProviderID] {
		return
	}
	st.FetchingProviders[setproviders.MagpieVirtualProviderID] = true
	st.FetchError = ""

	gwSnap := a.Gateway
	client := a.ProviderHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	rt := a.RT
	run := func(async bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		fetched, err := magpie.FetchModels(ctx, gwSnap, client)
		finish := func() {
			delete(a.Settings.SettingsModels.FetchingProviders, setproviders.MagpieVirtualProviderID)
			if err != nil {
				if a.Settings.SettingsModels.SelectedID == setproviders.MagpieVirtualProviderID {
					a.Settings.SettingsModels.FetchError = err.Error()
				}
				return
			}
			if len(fetched) == 0 {
				a.PushToast(ui.Toast{Title: "未从 Magpie 网关拉取到新模型", Type: "info"})
				return
			}
			a.updateMagpieGateway(func(gw *magpie.Gateway) {
				gw.Models = mergeMagpieFetchedModels(gw.Models, fetched)
			})
			a.PushToast(ui.Toast{Title: fmt.Sprintf("已同步 %d 个 Magpie 模型", len(fetched)), Type: "success"})
		}
		if async {
			rt.Dispatch(finish)
			return
		}
		finish()
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

func mergeMagpieFetchedModels(existing, fetched []magpie.Model) []magpie.Model {
	byID := make(map[string]magpie.Model, len(existing))
	for _, m := range existing {
		byID[m.ID] = m
	}
	out := make([]magpie.Model, 0, len(fetched))
	for _, m := range fetched {
		if prev, ok := byID[m.ID]; ok {
			if m.Context <= 0 && prev.Context > 0 {
				m.Context = prev.Context
			}
			if m.Name == m.ID && prev.Name != "" && prev.Name != prev.ID {
				m.Name = prev.Name
			}
		}
		out = append(out, m)
	}
	return out
}

func (a *view) buildMagpieModelsSection(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	fetching := st.FetchingProviders[prov.ID]
	testingProvider := st.TestingProviders[prov.ID]
	canEdit := a.Gateway.Connected

	ui.Column(c.Key("magpie-models-sec")).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c.Key("magpie-models-head")).FillWidth().Wrap().Justify(ui.SpaceBetween).AlignItems(ui.Center).GapX(theme.Space6).GapY(theme.Space6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, m.ProviderModelsTitle()).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				if len(prov.Models) > 0 {
					ui.Text(c, fmt.Sprintf("%d", len(prov.Models))).FontSize(theme.FontCaption).FontFeatures("tnum").
						TextColor(p.InkFaint).Padding(0, 0, 0, theme.Space2)
				}
			})
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).MaxWidthPercent(100).Children(func() {
				if canEdit && st.SelectingModels {
					picked := a.pickedMagpieModelIDs(prov)
					allPicked := len(prov.Models) > 0 && len(picked) == len(prov.Models)
					selAllLbl := m.SettingsArchivedSelectAll()
					if allPicked {
						selAllLbl = m.SettingsArchivedDeselectAll()
					}
					action.Button(c, p, action.ButtonSpec{
						Key: "magpie-sel-all", Label: selAllLbl, Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() {
							if allPicked {
								st.SelectedModels = nil
								return
							}
							st.SelectedModels = map[string]bool{}
							for _, mod := range prov.Models {
								st.SelectedModels[mod.ModelID] = true
							}
						},
					})
					action.Button(c, p, action.ButtonSpec{
						Key: "magpie-del-picked", Label: m.ProviderModelsDeleteSelected(len(picked)),
						Icon: icons.Trash2, Tone: action.ToneDangerOutline, Size: action.SizeSM, Disabled: len(picked) == 0,
						OnClick: func() {
							st.DeleteModelsConf = &state.ModelDeleteConfirmState{ProviderID: prov.ID, ModelIDs: picked}
						},
					})
					action.Button(c, p, action.ButtonSpec{
						Key: "magpie-sel-done", Label: m.SettingsArchivedBatchDone(), Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() { st.SelectingModels = false; st.SelectedModels = nil },
					})
				} else if canEdit {
					setproviders.BuildFetchModelsButton(a.App, c, "magpie-fetch-models", fetching, testingProvider, p, m, a.fetchMagpieModels)
					action.Button(c, p, action.ButtonSpec{
						Key: "magpie-add-model", Label: m.ProviderModelsAdd(), Icon: icons.Plus,
						Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() { st.OpenModelModal(prov, nil) },
					})
					if len(prov.Models) > 1 {
						action.Button(c, p, action.ButtonSpec{
							Key: "magpie-select-models", Label: m.ProviderModelsSelect(), Icon: icons.CheckSquare,
							Tone: action.ToneGhost, Size: action.SizeSM,
							OnClick: func() { st.SelectingModels = true; st.SelectedModels = map[string]bool{} },
						})
					}
				}
			})
		})

		if st.FetchError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key: "magpie-fetch-error", Tone: feedback.BannerDanger, Icon: icons.CircleAlert, Detail: st.FetchError,
			})
		}

		ui.Column(c.Key("magpie-models-card")).FillWidth().Radius(p.RCard).
			Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
			if len(prov.Models) == 0 {
				ui.Box(c).FillWidth().Padding(24, theme.Space16).Center().Children(func() {
					ui.Text(c, m.ProviderModelsEmpty()).FontSize(theme.FontControl).TextColor(p.InkFaint)
				})
				return
			}
			for i, mod := range prov.Models {
				a.buildMagpieModelRow(c, prov, mod, i > 0, canEdit, p, m)
			}
		})
	})
}

func (a *view) pickedMagpieModelIDs(prov llm.ProviderConfig) []string {
	var out []string
	for _, mod := range prov.Models {
		if a.Settings.SettingsModels.SelectedModels[mod.ModelID] {
			out = append(out, mod.ModelID)
		}
	}
	return out
}

func (a *view) buildMagpieModelRow(c *ui.Context, prov llm.ProviderConfig, mod llm.ProviderModel, topDivider, canEdit bool, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	fullID := prov.ID + "/" + mod.ModelID
	activeModel, hasActive := a.ActiveModel()
	isImage := llm.IsImageModel(mod)
	isDefault := (isImage && setproviders.EffectiveImageModelID(a.App, a.host.Providers) == fullID) || (!isImage && hasActive && activeModel.Id == fullID)
	brand := kit.BrandOfModel(mod.ModelID, mod.Name)
	alias := ""
	if mod.Name != "" && mod.Name != mod.ModelID {
		alias = mod.Name
	}
	selecting := canEdit && st.SelectingModels
	checked := st.SelectedModels[mod.ModelID]
	rowKey := "pmrow-" + prov.ID + "-" + mod.ModelID

	wrap := ui.Column(c.Key(rowKey + "-wrap")).FillWidth()
	if topDivider {
		wrap.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	wrap.Children(func() {
		row := ui.Row(c.Key(rowKey)).FillWidth().Padding(theme.Space8, theme.Space10, theme.Space8, theme.Space12).
			Gap(theme.Space8).AlignItems(ui.Center)
		bg := ui.Transparent
		if isDefault && !selecting {
			bg = p.Accent.Alpha(0.06)
		}
		if row.Hovered() {
			bg = p.CardHover
		}
		p.Hover(row.Background(bg)).Children(func() {
			rowLabel := m.ProviderModelsEdit() + " " + mod.ModelID
			if selecting {
				rowLabel = m.SettingsArchivedSelectItemLabel(mod.ModelID)
			}
			mainBtn := ui.ButtonBase(c.Key(rowKey+"-main")).Grow(1).MinWidth(0).Clip().Padding(theme.Space2, 0).
				Gap(theme.Space10).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).
				Label(rowLabel).Tooltip(mod.ModelID)
			mainBtn.Children(func() {
				if selecting {
					cbIcon, cbCol := icons.Square, p.InkFaint
					if checked {
						cbIcon, cbCol = icons.CheckSquare, p.Accent
					}
					ui.Icon(c, cbIcon).Size(15, 15).TextColor(cbCol).Shrink(0)
				}
				ui.Box(c).Size(24, 24).Radius(p.RSM).Background(p.Shell).Border(1, p.LineSoft).Center().Shrink(0).Children(func() {
					kit.BuildModelBrandIcon(c, brand, 13, p)
				})
				ui.Text(c, mod.ModelID).Font("monospace").FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
					TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
				if alias != "" {
					ui.Text(c, alias).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine().Shrink(1).MinWidth(0)
				}
				if isDefault {
					display.Badge(c, p, display.BadgeSpec{Text: m.ProviderModelsDefaultBadge(), Tone: display.BadgeInfo, FontSize: theme.FontMicro})
				}
			})
			modSnap := mod
			mainBtn.OnClick(func() {
				if selecting {
					if st.SelectedModels == nil {
						st.SelectedModels = map[string]bool{}
					}
					if st.SelectedModels[modSnap.ModelID] {
						delete(st.SelectedModels, modSnap.ModelID)
					} else {
						st.SelectedModels[modSnap.ModelID] = true
					}
					return
				}
				if canEdit {
					st.OpenModelModal(prov, &modSnap)
				}
			})

			ui.Row(c).Shrink(0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				if !isImage {
					winText := kit.FormatWindow(mod.ContextWindow)
					ui.Row(c).Width(48).Height(20).Shrink(0).Radius(p.RXS).Background(p.Shell).Border(1, p.LineSoft).Center().Children(func() {
						ui.Text(c, winText).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine()
					})
				}
				if !selecting && canEdit {
					menuOpen := st.RowMenuProviderID == prov.ID && st.RowMenuModelID == mod.ModelID
					moreBtn := action.IconButton(c, p, action.IconSpec{
						Key: rowKey + "-more", Icon: icons.MoreHorizontal, Label: m.CommonMore() + " " + mod.ModelID,
						Tooltip: m.CommonMore(), Size: theme.HeightCompact, IconSize: 14, Tone: action.IconToneGhost,
						Active: menuOpen, HasExpanded: true, Expanded: menuOpen,
						OnClick: func() {
							if menuOpen {
								st.RowMenuModelID, st.RowMenuProviderID = "", ""
								return
							}
							st.RowMenuProviderID, st.RowMenuModelID = prov.ID, modSnap.ModelID
						},
					})
					moreBtn.Bind(st.RowMenuHandleFor(prov.ID, mod.ModelID))
				}
			})
		})
	})
}
