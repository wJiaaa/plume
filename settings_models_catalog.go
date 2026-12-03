// settings_models_catalog.go 渲染供应商的模型列表区（对齐 Electron ProviderModels.tsx）及行操作/导入导出浮层菜单。
package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/action"
	"plume/internal/ui/data"
	"plume/internal/ui/feedback"
	"plume/internal/ui/theme"
)

func (a *app) buildProviderModelsSection(c *ui.Context, prov llm.ProviderConfig, p palette, m locales.Messages) {
	st := &a.settingsModels
	// 仅 Magpie 外部网关同步的模型目录保持只读；ChatGPT 订阅通道允许正常增删改测模型。
	managed := prov.ID == magpieVirtualProviderID
	fetching := st.fetchingProviders[prov.ID]
	testingProvider := st.testingProviders[prov.ID]

	ui.Column(c.Key("provider-models-sec-" + prov.ID)).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c.Key("provider-models-head-" + prov.ID)).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, m.ProviderModelsTitle()).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.ink)
			if len(prov.Models) > 0 {
				ui.Text(c, fmt.Sprintf("%d", len(prov.Models))).FontSize(theme.FontCaption).FontFeatures("tnum").
					TextColor(p.inkFaint).Padding(0, 0, 0, theme.Space2)
			}
			ui.Spacer(c)

			if !managed && st.selectingModels {
				pickedIDs := a.pickedProviderModelIDs(prov)
				allPicked := len(prov.Models) > 0 && len(pickedIDs) == len(prov.Models)
				selAllLbl := m.SettingsArchivedSelectAll()
				if allPicked {
					selAllLbl = m.SettingsArchivedDeselectAll()
				}
				action.Button(c, p.core, action.ButtonSpec{
					Key:   "models-sel-all",
					Label: selAllLbl,
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						if allPicked {
							st.selectedModels = nil
							return
						}
						if st.selectedModels == nil {
							st.selectedModels = map[string]bool{}
						}
						for _, mod := range prov.Models {
							st.selectedModels[mod.ModelID] = true
						}
					},
				})
				action.Button(c, p.core, action.ButtonSpec{
					Key:      "models-del-picked",
					Label:    m.ProviderModelsDeleteSelected(len(pickedIDs)),
					Icon:     iconTrash2,
					Tone:     action.ToneDangerOutline,
					Size:     action.SizeSM,
					Disabled: len(pickedIDs) == 0,
					OnClick: func() {
						st.deleteModelsConf = &modelDeleteConfirmState{
							providerID: prov.ID,
							modelIDs:   pickedIDs,
						}
					},
				})
				action.Button(c, p.core, action.ButtonSpec{
					Key:   "models-sel-done",
					Label: m.SettingsArchivedBatchDone(),
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						st.selectingModels = false
						st.selectedModels = nil
					},
				})
			} else if !managed {
				if !prov.ReadOnlyConnection {
					fetchLabel := m.ProviderModelsFetch()
					fetchIcon := iconDownload
					if fetching {
						fetchLabel = m.ProviderModelsFetching()
						fetchIcon = iconRefreshCw
					}
					action.Button(c, p.core, action.ButtonSpec{
						Key:      "provider-fetch-models-" + prov.ID,
						Label:    fetchLabel,
						Icon:     fetchIcon,
						Tone:     action.ToneGhost,
						Size:     action.SizeSM,
						Disabled: fetching || testingProvider,
						OnClick:  func() { a.runProviderFetchModels(prov.ID) },
					})
				}
				action.Button(c, p.core, action.ButtonSpec{
					Key:     "provider-add-model-" + prov.ID,
					Label:   m.ProviderModelsAdd(),
					Icon:    iconPlus,
					Tone:    action.ToneGhost,
					Size:    action.SizeSM,
					OnClick: func() { st.openModelModal(prov, nil) },
				})
				if len(prov.Models) > 1 {
					action.Button(c, p.core, action.ButtonSpec{
						Key:     "provider-select-models-" + prov.ID,
						Label:   m.ProviderModelsSelect(),
						Icon:    iconCheckSquare,
						Tone:    action.ToneGhost,
						Size:    action.SizeSM,
						OnClick: func() { st.selectingModels = true; st.selectedModels = map[string]bool{} },
					})
				}
			}
		})

		if !managed && st.fetchError != "" {
			feedback.Banner(c, p.core, feedback.BannerSpec{
				Key:    "provider-fetch-error",
				Tone:   feedback.BannerDanger,
				Icon:   iconCircleAlert,
				Detail: st.fetchError,
			})
		}

		// 模型列表卡片（每行对齐 Electron ProviderModels.tsx：图标 + modelID + 别名 + 默认徽标 + 延迟 + 能力标记 + 窗口 + 测速/更多）
		ui.Column(c.Key("provider-models-card-"+prov.ID)).FillWidth().Radius(p.rCard).
			Background(p.card).Border(1, p.lineSoft).Clip().Children(func() {
			if len(prov.Models) == 0 {
				ui.Box(c).FillWidth().Padding(24, theme.Space16).Center().Children(func() {
					ui.Text(c, m.ProviderModelsEmpty()).FontSize(theme.FontControl).TextColor(p.inkFaint)
				})
				return
			}
			for i, mod := range prov.Models {
				a.buildProviderModelRow(c, prov, mod, i > 0, managed, p, m)
			}
		})
	})
}

func (a *app) pickedProviderModelIDs(prov llm.ProviderConfig) []string {
	out := make([]string, 0)
	for _, mod := range prov.Models {
		if a.settingsModels.selectedModels[mod.ModelID] {
			out = append(out, mod.ModelID)
		}
	}
	return out
}

func (a *app) buildProviderModelRow(
	c *ui.Context,
	prov llm.ProviderConfig,
	mod llm.ProviderModel,
	topDivider, managed bool,
	p palette,
	m locales.Messages,
) {
	st := &a.settingsModels
	fullID := prov.ID + "/" + mod.ModelID
	activeModel, hasActive := a.activeModel()
	isImage := llm.IsImageModel(mod)
	isDefault := (isImage && a.effectiveImageModelID() == fullID) || (!isImage && hasActive && activeModel.id == fullID)
	isStarred := a.isModelStarred(fullID)
	brand := brandOfModel(mod.ModelID, mod.Name)
	alias := ""
	if mod.Name != "" && mod.Name != mod.ModelID {
		alias = mod.Name
	}
	testing := st.testingModels[fullID]
	testRes, hasRes := st.modelTestResults[fullID]
	selecting := !managed && st.selectingModels
	checked := st.selectedModels[mod.ModelID]
	rowKey := "pmrow-" + prov.ID + "-" + mod.ModelID

	wrap := ui.Column(c.Key(rowKey + "-wrap")).FillWidth()
	if topDivider {
		wrap.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
	}
	wrap.Children(func() {
		row := ui.Row(c.Key(rowKey)).FillWidth().Padding(theme.Space8, theme.Space10, theme.Space8, theme.Space12).
			Gap(theme.Space8).AlignItems(ui.Center)
		bg := ui.Transparent
		if isDefault && !selecting {
			bg = p.accent.Alpha(0.06)
		}
		if row.Hovered() {
			if isDefault && !selecting {
				bg = p.accent.Alpha(0.11)
			} else {
				bg = p.cardHover
			}
		}
		p.hover(row.Background(bg))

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
					cbIcon, cbCol := iconSquare, p.inkFaint
					if checked {
						cbIcon, cbCol = iconCheckSquare, p.accent
					}
					ui.Icon(c, cbIcon).Size(15, 15).TextColor(cbCol).Shrink(0)
				}
				ui.Box(c).Size(24, 24).Radius(p.rSM).Background(p.shell).Border(1, p.lineSoft).Center().Shrink(0).Children(func() {
					buildModelBrandIcon(c, brand, 13, p)
				})
				ui.Text(c, mod.ModelID).Font("monospace").FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
					TextColor(p.ink).SingleLine().MinWidth(0)
				if alias != "" {
					ui.Text(c, alias).FontSize(theme.FontCaption).TextColor(p.inkMuted).SingleLine().MinWidth(0)
				}
				if isDefault {
					data.Badge(c, p.core, data.BadgeSpec{
						Text:     m.ProviderModelsDefaultBadge(),
						Tone:     data.BadgeInfo,
						FontSize: theme.FontMicro,
					})
				}
			})
			modSnap := mod
			mainBtn.OnClick(func() {
				if selecting {
					if st.selectedModels == nil {
						st.selectedModels = map[string]bool{}
					}
					if st.selectedModels[modSnap.ModelID] {
						delete(st.selectedModels, modSnap.ModelID)
					} else {
						st.selectedModels[modSnap.ModelID] = true
					}
					return
				}
				if managed {
					if !prov.Enabled {
						return
					}
					if isImage {
						a.setImageModelID(fullID)
					} else {
						a.setDefaultModelID(fullID)
					}
					return
				}
				st.openModelModal(prov, &modSnap)
			})

			// 右侧对齐列：单模型测速结果 + 能力微图标 + 上下文窗口 + 测速钮 + 更多菜单
			ui.Row(c).Shrink(0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				if hasRes && !testing {
					dotCol, txtCol, txt := p.ok, p.inkMuted, m.ProviderTestPassed()
					if testRes.OK && testRes.LatencyMs > 0 {
						txt = fmt.Sprintf("%dms", testRes.LatencyMs)
					} else if !testRes.OK {
						dotCol, txtCol, txt = p.danger, p.danger, m.ProviderTestFailed()
					}
					ui.Row(c).Shrink(0).Gap(theme.Space4).AlignItems(ui.Center).Tooltip(testRes.Message).Children(func() {
						feedback.StatusDot(c, 6, dotCol, false)
						ui.Text(c, txt).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).TextColor(txtCol).SingleLine()
					})
				}

				// 固定宽能力标记列（最多 4 项：生图/视觉输入/思考/工具），保证上下文窗口上下对齐
				ui.Row(c).Width(88).Shrink(0).Justify(ui.End).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
					if isImage {
						buildCapabilityPip(c, iconImage, m.ModelCapImageOutput(), p.accent)
					}
					if mod.SupportsImages {
						buildCapabilityPip(c, iconEye, m.ModelCapImages(), p.accent)
					}
					if mod.SupportsThinking && !isImage {
						buildCapabilityPip(c, iconBrain, m.ModelCapThinking(), p.violet)
					}
					if mod.SupportsTools && !isImage {
						buildCapabilityPip(c, iconWrench, m.ModelCapTools(), p.accent)
					}
				})

				// 生图模型没有上下文窗口，仅保留列宽，让右侧操作对齐。
				windowSlot := ui.Row(c).Width(48).Height(20).Shrink(0)
				if !isImage {
					winText := formatWindow(mod.ContextWindow)
					windowSlot.Radius(p.rXS).Background(p.shell).Border(1, p.lineSoft).
						Center().Tooltip(m.SettingsModelsContextSuffix(winText)).Children(func() {
						ui.Text(c, winText).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).
							TextColor(p.inkMuted).SingleLine()
					})
				}

				if !selecting {
					if managed {
						starTip, starIc, starTone := m.ModelMenuFavoriteTooltip(), iconStar, action.IconToneGhost
						if isStarred {
							starTip, starIc, starTone = m.ModelMenuUnfavoriteTooltip(), iconStarFilled, action.IconToneActiveAccent
						}
						action.IconButton(c, p.core, action.IconSpec{
							Key:      rowKey + "-star",
							Icon:     starIc,
							Label:    starTip + " " + mod.ModelID,
							Tooltip:  starTip,
							Size:     theme.HeightCompact,
							IconSize: 13,
							Tone:     starTone,
							Active:   isStarred,
							OnClick:  func() { a.toggleModelStar(fullID) },
						})
					} else {
						ui.Row(c).Shrink(0).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							testIc := iconPlay
							if testing {
								testIc = iconRefreshCw
							}
							testTip := m.ProviderModelsTestOne()
							if isImage {
								testTip = m.ProviderModelsTestImage()
							}
							action.IconButton(c, p.core, action.IconSpec{
								Key:      rowKey + "-test",
								Icon:     testIc,
								Label:    m.ProviderModelsTestOne() + " " + mod.ModelID,
								Tooltip:  testTip,
								Size:     theme.HeightCompact,
								IconSize: 12,
								Tone:     action.IconToneGhost,
								Disabled: testing,
								OnClick:  func() { a.runProviderTest(prov.ID, modSnap.ModelID) },
							})
							menuOpen := st.rowMenuProviderID == prov.ID && st.rowMenuModelID == mod.ModelID
							moreBtn := action.IconButton(c, p.core, action.IconSpec{
								Key:         rowKey + "-more",
								Icon:        iconMoreHorizontal,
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
										st.rowMenuModelID = ""
										st.rowMenuProviderID = ""
										return
									}
									st.rowMenuProviderID = prov.ID
									st.rowMenuModelID = modSnap.ModelID
								},
							})
							moreBtn.Bind(st.rowMenuHandleFor(prov.ID, mod.ModelID))
						})
					}
				}
			})
		})

		if hasRes && !testRes.OK && !testing {
			ui.Row(c).FillWidth().Padding(0, theme.Space12, theme.Space8, 46).Children(func() {
				ui.Text(c, m.ProviderModelsConnectFailed()+testRes.Message).FontSize(theme.FontLabel).
					LineHeight(1.4).TextColor(p.danger).MinWidth(0)
			})
		}
	})
}

func buildCapabilityPip(c *ui.Context, ic *ui.SVG, tip string, col ui.Color) {
	ui.Box(c).Size(20, 20).Radius(4).Background(col.Alpha(0.12)).Center().Tooltip(tip).Children(func() {
		ui.Icon(c, ic).Size(11, 11).TextColor(col)
	})
}
