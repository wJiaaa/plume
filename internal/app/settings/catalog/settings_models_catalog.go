// settings_models_catalog.go 渲染供应商的模型列表区（对齐 Electron ProviderModels.tsx）及行操作/导入导出浮层菜单。
package catalog

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderModelsSection(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.SettingsModels
	// 仅 Magpie 外部网关同步的模型目录保持只读；ChatGPT 订阅通道允许正常增删改测模型。
	managed := prov.ID == setproviders.MagpieVirtualProviderID
	fetching := st.FetchingProviders[prov.ID]
	testingProvider := st.TestingProviders[prov.ID]

	ui.Column(c.Key("provider-models-sec-" + prov.ID)).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c.Key("provider-models-head-" + prov.ID)).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, m.ProviderModelsTitle()).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			if len(prov.Models) > 0 {
				ui.Text(c, fmt.Sprintf("%d", len(prov.Models))).FontSize(theme.FontCaption).FontFeatures("tnum").
					TextColor(p.InkFaint).Padding(0, 0, 0, theme.Space2)
			}
			ui.Spacer(c)

			if !managed && st.SelectingModels {
				pickedIDs := a.pickedProviderModelIDs(prov)
				allPicked := len(prov.Models) > 0 && len(pickedIDs) == len(prov.Models)
				selAllLbl := m.SettingsArchivedSelectAll()
				if allPicked {
					selAllLbl = m.SettingsArchivedDeselectAll()
				}
				action.Button(c, p, action.ButtonSpec{
					Key:   "models-sel-all",
					Label: selAllLbl,
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						if allPicked {
							st.SelectedModels = nil
							return
						}
						if st.SelectedModels == nil {
							st.SelectedModels = map[string]bool{}
						}
						for _, mod := range prov.Models {
							st.SelectedModels[mod.ModelID] = true
						}
					},
				})
				action.Button(c, p, action.ButtonSpec{
					Key:      "models-del-picked",
					Label:    m.ProviderModelsDeleteSelected(len(pickedIDs)),
					Icon:     icons.Trash2,
					Tone:     action.ToneDangerOutline,
					Size:     action.SizeSM,
					Disabled: len(pickedIDs) == 0,
					OnClick: func() {
						st.DeleteModelsConf = &state.ModelDeleteConfirmState{
							ProviderID: prov.ID,
							ModelIDs:   pickedIDs,
						}
					},
				})
				action.Button(c, p, action.ButtonSpec{
					Key:   "models-sel-done",
					Label: m.SettingsArchivedBatchDone(),
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						st.SelectingModels = false
						st.SelectedModels = nil
					},
				})
			} else if !managed {
				if !prov.ReadOnlyConnection {
					fetchLabel := m.ProviderModelsFetch()
					fetchIcon := icons.Download
					if fetching {
						fetchLabel = m.ProviderModelsFetching()
						fetchIcon = icons.RefreshCw
					}
					action.Button(c, p, action.ButtonSpec{
						Key:      "provider-fetch-models-" + prov.ID,
						Label:    fetchLabel,
						Icon:     fetchIcon,
						Tone:     action.ToneGhost,
						Size:     action.SizeSM,
						Disabled: fetching || testingProvider,
						OnClick:  func() { setproviders.RunProviderFetchModels(a.App, prov.ID) },
					})
				}
				action.Button(c, p, action.ButtonSpec{
					Key:     "provider-add-model-" + prov.ID,
					Label:   m.ProviderModelsAdd(),
					Icon:    icons.Plus,
					Tone:    action.ToneGhost,
					Size:    action.SizeSM,
					OnClick: func() { st.OpenModelModal(prov, nil) },
				})
				if len(prov.Models) > 1 {
					action.Button(c, p, action.ButtonSpec{
						Key:     "provider-select-models-" + prov.ID,
						Label:   m.ProviderModelsSelect(),
						Icon:    icons.CheckSquare,
						Tone:    action.ToneGhost,
						Size:    action.SizeSM,
						OnClick: func() { st.SelectingModels = true; st.SelectedModels = map[string]bool{} },
					})
				}
			}
		})

		if !managed && st.FetchError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "provider-fetch-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: st.FetchError,
			})
		}

		// 模型列表卡片（每行对齐 Electron ProviderModels.tsx：图标 + modelID + 别名 + 默认徽标 + 延迟 + 能力标记 + 窗口 + 测速/更多）
		ui.Column(c.Key("provider-models-card-"+prov.ID)).FillWidth().Radius(p.RCard).
			Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
			if len(prov.Models) == 0 {
				ui.Box(c).FillWidth().Padding(24, theme.Space16).Center().Children(func() {
					ui.Text(c, m.ProviderModelsEmpty()).FontSize(theme.FontControl).TextColor(p.InkFaint)
				})
				return
			}
			for i, mod := range prov.Models {
				a.buildProviderModelRow(c, prov, mod, i > 0, managed, p, m)
			}
		})
	})
}

func (a *view) pickedProviderModelIDs(prov llm.ProviderConfig) []string {
	out := make([]string, 0)
	for _, mod := range prov.Models {
		if a.SettingsModels.SelectedModels[mod.ModelID] {
			out = append(out, mod.ModelID)
		}
	}
	return out
}

func (a *view) buildProviderModelRow(
	c *ui.Context,
	prov llm.ProviderConfig,
	mod llm.ProviderModel,
	topDivider, managed bool,
	p theme.Palette,
	m locales.Messages,
) {
	st := &a.SettingsModels
	fullID := prov.ID + "/" + mod.ModelID
	activeModel, hasActive := a.ActiveModel()
	isImage := llm.IsImageModel(mod)
	isDefault := (isImage && setproviders.EffectiveImageModelID(a.App) == fullID) || (!isImage && hasActive && activeModel.Id == fullID)
	isStarred := a.IsModelStarred(fullID)
	brand := kit.BrandOfModel(mod.ModelID, mod.Name)
	alias := ""
	if mod.Name != "" && mod.Name != mod.ModelID {
		alias = mod.Name
	}
	testing := st.TestingModels[fullID]
	testRes, hasRes := st.ModelTestResults[fullID]
	selecting := !managed && st.SelectingModels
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
			if isDefault && !selecting {
				bg = p.Accent.Alpha(0.11)
			} else {
				bg = p.CardHover
			}
		}
		p.Hover(row.Background(bg))

		row.Children(func() {
			rowLabel := mod.ModelID
			if selecting {
				rowLabel = m.SettingsArchivedSelectItemLabel(mod.ModelID)
			} else if !managed {
				rowLabel = m.ProviderModelsEdit() + " " + mod.ModelID
			} else {
				rowLabel = m.SettingsModelsSelectRowLabel(mod.ModelID)
			}
			mainBtn := ui.ButtonBase(c.Key(rowKey+"-main")).Grow(1).MinWidth(0).Padding(theme.Space2, 0).
				Gap(theme.Space10).AlignItems(ui.Center).Justify(ui.Start).
				Label(rowLabel).Tooltip(mod.ModelID)
			if managed && !prov.Enabled {
				mainBtn.Disabled(true)
			} else {
				mainBtn.Cursor(ui.CursorPointer)
			}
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
					TextColor(p.Ink).SingleLine().MinWidth(0)
				if alias != "" {
					ui.Text(c, alias).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine().MinWidth(0)
				}
				if isDefault {
					display.Badge(c, p, display.BadgeSpec{
						Text:     m.ProviderModelsDefaultBadge(),
						Tone:     display.BadgeInfo,
						FontSize: theme.FontMicro,
					})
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
				if managed {
					if !prov.Enabled {
						return
					}
					if isImage {
						setproviders.SetImageModelID(a.App, fullID)
					} else {
						setproviders.SetDefaultModelID(a.App, fullID)
					}
					return
				}
				st.OpenModelModal(prov, &modSnap)
			})

			// 右侧对齐列：单模型测速结果 + 能力微图标 + 上下文窗口 + 测速钮 + 更多菜单
			ui.Row(c).Shrink(0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				if hasRes && !testing {
					dotCol, txtCol, txt := p.Ok, p.InkMuted, m.ProviderTestPassed()
					if testRes.OK && testRes.LatencyMs > 0 {
						txt = fmt.Sprintf("%dms", testRes.LatencyMs)
					} else if !testRes.OK {
						dotCol, txtCol, txt = p.Danger, p.Danger, m.ProviderTestFailed()
					}
					ui.Row(c).Shrink(0).Gap(theme.Space4).AlignItems(ui.Center).Tooltip(testRes.Message).Children(func() {
						feedback.StatusDot(c, 6, dotCol, false)
						ui.Text(c, txt).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).TextColor(txtCol).SingleLine()
					})
				}

				// 固定宽能力标记列（最多 4 项：生图/视觉输入/思考/工具），保证上下文窗口上下对齐
				ui.Row(c).Width(88).Shrink(0).Justify(ui.End).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
					if isImage {
						buildCapabilityPip(c, icons.Image, m.ModelCapImageOutput(), p.Accent)
					}
					if mod.SupportsImages {
						buildCapabilityPip(c, icons.Eye, m.ModelCapImages(), p.Accent)
					}
					if mod.SupportsThinking && !isImage {
						buildCapabilityPip(c, icons.Brain, m.ModelCapThinking(), p.Violet)
					}
					if mod.SupportsTools && !isImage {
						buildCapabilityPip(c, icons.Wrench, m.ModelCapTools(), p.Accent)
					}
				})

				// 生图模型没有上下文窗口，仅保留列宽，让右侧操作对齐。
				windowSlot := ui.Row(c).Width(48).Height(20).Shrink(0)
				if !isImage {
					winText := kit.FormatWindow(mod.ContextWindow)
					windowSlot.Radius(p.RXS).Background(p.Shell).Border(1, p.LineSoft).
						Center().Tooltip(m.SettingsModelsContextSuffix(winText)).Children(func() {
						ui.Text(c, winText).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).
							TextColor(p.InkMuted).SingleLine()
					})
				}

				if !selecting {
					if managed {
						starTip, starIc, starTone := m.ModelMenuFavoriteTooltip(), icons.Star, action.IconToneGhost
						if isStarred {
							starTip, starIc, starTone = m.ModelMenuUnfavoriteTooltip(), icons.StarFilled, action.IconToneActiveAccent
						}
						action.IconButton(c, p, action.IconSpec{
							Key:      rowKey + "-star",
							Icon:     starIc,
							Label:    starTip + " " + mod.ModelID,
							Tooltip:  starTip,
							Size:     theme.HeightCompact,
							IconSize: 13,
							Tone:     starTone,
							Active:   isStarred,
							OnClick:  func() { a.Bus.ToggleModelStar(fullID) },
						})
					} else {
						ui.Row(c).Shrink(0).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							testIc := icons.Play
							if testing {
								testIc = icons.RefreshCw
							}
							testTip := m.ProviderModelsTestOne()
							if isImage {
								testTip = m.ProviderModelsTestImage()
							}
							action.IconButton(c, p, action.IconSpec{
								Key:      rowKey + "-test",
								Icon:     testIc,
								Label:    m.ProviderModelsTestOne() + " " + mod.ModelID,
								Tooltip:  testTip,
								Size:     theme.HeightCompact,
								IconSize: 12,
								Tone:     action.IconToneGhost,
								Disabled: testing,
								OnClick:  func() { setproviders.RunProviderTest(a.App, prov.ID, modSnap.ModelID) },
							})
							menuOpen := st.RowMenuProviderID == prov.ID && st.RowMenuModelID == mod.ModelID
							moreBtn := action.IconButton(c, p, action.IconSpec{
								Key:         rowKey + "-more",
								Icon:        icons.MoreHorizontal,
								Label:       m.CommonMore() + " " + mod.ModelID,
								Tooltip:     m.CommonMore(),
								Size:        theme.HeightCompact,
								IconSize:    14,
								Tone:        action.IconToneGhost,
								Active:      menuOpen,
								HasExpanded: true,
								Expanded:    menuOpen,
								OnClick: func() {
									if menuOpen {
										st.RowMenuModelID = ""
										st.RowMenuProviderID = ""
										return
									}
									st.RowMenuProviderID = prov.ID
									st.RowMenuModelID = modSnap.ModelID
								},
							})
							moreBtn.Bind(st.RowMenuHandleFor(prov.ID, mod.ModelID))
						})
					}
				}
			})
		})

		if hasRes && !testRes.OK && !testing {
			ui.Row(c).FillWidth().Padding(0, theme.Space12, theme.Space8, 46).Children(func() {
				ui.Text(c, m.ProviderModelsConnectFailed()+testRes.Message).FontSize(theme.FontLabel).
					LineHeight(1.4).TextColor(p.Danger).MinWidth(0)
			})
		}
	})
}

func buildCapabilityPip(c *ui.Context, ic *ui.SVG, tip string, col ui.Color) {
	ui.Box(c).Size(20, 20).Radius(4).Background(col.Alpha(0.12)).Center().Tooltip(tip).Children(func() {
		ui.Icon(c, ic).Size(11, 11).TextColor(col)
	})
}
