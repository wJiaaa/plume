// settings_models_catalog_row.go 渲染供应商单个模型列表行（品牌图标、能力标记、上下文列、星标与更多菜单触发）。
package catalog

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderModelRow(
	prov llm.ProviderConfig,
	mod llm.ProviderModel,
	topDivider, managed bool,
	p theme.Palette,
	m locales.Messages,
) {
	st := &a.Settings.SettingsModels
	fullID := prov.ID + "/" + mod.ModelID
	activeModel, hasActive := a.ActiveModel()
	isImage := llm.IsImageModel(mod)
	isDefault := (isImage && setproviders.EffectiveImageModelID(a.App, a.host.Providers) == fullID) || (!isImage && hasActive && activeModel.Id == fullID)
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

	wrapAttrs := []s.Attr{s.Width(s.Fill)}
	if topDivider {
		wrapAttrs = append(wrapAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	ui.Column().Key(rowKey + "-wrap").Style(wrapAttrs...).Children(func() {
		baseBg := s.Transparent
		hoverBg := p.CardHover
		if isDefault && !selecting {
			baseBg = p.Accent.Alpha(0.06)
			hoverBg = p.Accent.Alpha(0.11)
		}
		ui.Row().Key(rowKey).Style(
			s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10, theme.Space8, theme.Space12),
			s.Gap(theme.Space8), s.Align(s.Center),
			s.Background(baseBg),
			s.Hover(s.Background(hoverBg)),
			theme.HoverAttr(p.Animating),
		).Children(func() {
			rowLabel := mod.ModelID
			if selecting {
				rowLabel = m.SettingsArchivedSelectItemLabel(mod.ModelID)
			} else if !managed {
				rowLabel = m.ProviderModelsEdit() + " " + mod.ModelID
			} else {
				rowLabel = m.SettingsModelsSelectRowLabel(mod.ModelID)
			}
			mainAttrs := []s.Attr{
				s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Padding(theme.Space2, 0),
				s.Gap(theme.Space10), s.Align(s.Center), s.Justify(s.Start),
			}
			disabled := managed && !prov.Enabled
			if !disabled {
				mainAttrs = append(mainAttrs, s.Cursor(s.CursorPointer))
			}
			mainBtn := ui.ButtonBase().Key(rowKey + "-main").Style(mainAttrs...).
				Disabled(disabled).Label(rowLabel).Tooltip(mod.ModelID)
			mainBtn.Children(func() {
				if selecting {
					cbIcon, cbCol := icons.Square, p.InkFaint
					if checked {
						cbIcon, cbCol = icons.CheckSquare, p.Accent
					}
					ui.Icon(cbIcon).Style(s.Width(15), s.Height(15), s.TextColor(cbCol), s.NoShrink(true))
				}
				ui.Box().Style(
					s.Width(24), s.Height(24), s.Radius(p.RSM),
					s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Children(func() {
					kit.BuildModelBrandIcon(brand, 13, p)
				})
				ui.Text(mod.ModelID).Style(
					s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
					s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
				if alias != "" {
					ui.Text(alias).Style(
						s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted),
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
				}
				if isDefault {
					display.Badge(p, display.BadgeSpec{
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
					a.Signals.Notify(kit.DomainSettings)
					return
				}
				if managed {
					if !prov.Enabled {
						return
					}
					if isImage {
						setproviders.SetImageModelID(a.App, fullID)
					} else {
						setproviders.SetDefaultModelID(a.App, a.host.Providers, fullID)
					}
					return
				}
				st.OpenModelModal(prov, &modSnap)
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			})

			// 右侧对齐列：单模型测速结果 + 能力微图标 + 上下文窗口 + 测速钮 + 更多菜单
			ui.Row().Style(s.NoShrink(true), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				if hasRes && !testing {
					dotCol, txtCol, txt := p.Ok, p.InkMuted, m.ProviderTestPassed()
					if testRes.OK && testRes.LatencyMs > 0 {
						txt = fmt.Sprintf("%dms", testRes.LatencyMs)
					} else if !testRes.OK {
						dotCol, txtCol, txt = p.Danger, p.Danger, m.ProviderTestFailed()
					}
					ui.Row().Style(s.NoShrink(true), s.Gap(theme.Space4), s.Align(s.Center)).Tooltip(testRes.Message).Children(func() {
						feedback.StatusDot(6, dotCol, false)
						ui.Text(txt).Style(
							s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontMicro),
							s.TextColor(txtCol), s.SingleLine(true),
						)
					})
				}

				// 固定宽能力标记列（最多 4 项：生图/视觉输入/思考/工具），编辑栏偏窄时按实际标记收缩释放模型名空间
				winSize := ui.Current().Size()
				ui.Row().Style(
					s.NoShrink(true), s.Justify(s.End), s.Gap(theme.Space4), s.Align(s.Center),
					s.When(func() bool {
						_, detailW, _ := kit.SettingsModelsLayoutWidths(winSize.Get().Width)
						return detailW >= 560
					}, s.Width(88)),
				).Children(func() {
					if isImage {
						buildCapabilityPip(icons.Image, m.ModelCapImageOutput(), p.Accent)
					}
					if mod.SupportsImages {
						buildCapabilityPip(icons.Eye, m.ModelCapImages(), p.Accent)
					}
					if mod.SupportsThinking && !isImage {
						buildCapabilityPip(icons.Brain, m.ModelCapThinking(), p.Violet)
					}
					if mod.SupportsTools && !isImage {
						buildCapabilityPip(icons.Wrench, m.ModelCapTools(), p.Accent)
					}
				})

				// 生图模型或未声明上下文窗口的模型仅保留列宽，让右侧操作对齐。
				winText := ""
				if !isImage {
					winText = kit.FormatWindow(mod.ContextWindow)
				}
				if winText == "" {
					ui.Row().Style(s.Width(48), s.Height(20), s.NoShrink(true))
				} else {
					ui.Row().Style(
						s.Width(48), s.Height(20), s.NoShrink(true),
						s.Radius(p.RXS), s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft),
						s.Align(s.Center), s.Justify(s.Center),
					).Tooltip(m.SettingsModelsContextSuffix(winText)).Children(func() {
						ui.Text(winText).Style(
							s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontMicro),
							s.TextColor(p.InkMuted), s.SingleLine(true),
						)
					})
				}

				if !selecting {
					a.buildProviderModelRowActions(prov, modSnap, rowKey, fullID, isImage, isStarred, testing, managed, p, m)
				}
			})
		})

		if hasRes && !testRes.OK && !testing {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, theme.Space12, theme.Space8, 46)).Children(func() {
				ui.Text(m.ProviderModelsConnectFailed()+testRes.Message).Style(
					s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(p.Danger), s.MinWidth(0),
				)
			})
		}
	})
}

func (a *view) buildProviderModelRowActions(
	prov llm.ProviderConfig,
	mod llm.ProviderModel,
	rowKey, fullID string,
	isImage, isStarred, testing, managed bool,
	p theme.Palette,
	m locales.Messages,
) {
	st := &a.Settings.SettingsModels
	if managed {
		starTip, starIc, starTone := m.ModelMenuFavoriteTooltip(), icons.Star, action.IconToneGhost
		if isStarred {
			starTip, starIc, starTone = m.ModelMenuUnfavoriteTooltip(), icons.StarFilled, action.IconToneActiveAccent
		}
		action.IconButton(p, action.IconSpec{
			Key:      rowKey + "-star",
			Icon:     starIc,
			Label:    starTip + " " + mod.ModelID,
			Tooltip:  starTip,
			Size:     theme.HeightCompact,
			IconSize: 13,
			Tone:     starTone,
			Active:   isStarred,
			OnClick: func() {
				if a.host.ToggleModelStar != nil {
					a.host.ToggleModelStar(fullID)
				}
				a.Signals.Notify(kit.DomainSettings)
			},
		})
		return
	}
	ui.Row().Style(s.NoShrink(true), s.Gap(theme.Space2), s.Align(s.Center)).Children(func() {
		setproviders.BuildModelTestButton(a.App, a.host.Providers, rowKey+"-test", prov.ID, mod.ModelID, isImage, testing, p, m)
		menuOpen := st.RowMenuProviderID == prov.ID && st.RowMenuModelID == mod.ModelID
		action.IconButton(p, action.IconSpec{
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
			Ref:         st.RowMenuHandleFor(prov.ID, mod.ModelID),
			OnClick: func() {
				if st.RowMenuProviderID == prov.ID && st.RowMenuModelID == mod.ModelID {
					st.RowMenuModelID = ""
					st.RowMenuProviderID = ""
				} else {
					st.RowMenuProviderID = prov.ID
					st.RowMenuModelID = mod.ModelID
				}
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			},
		})
	})
}

func buildCapabilityPip(ic *ui.SVG, tip string, col s.Color) {
	ui.Box().Style(
		s.Width(20), s.Height(20), s.Radius(4), s.Background(col.Alpha(0.12)),
		s.Align(s.Center), s.Justify(s.Center),
	).Tooltip(tip).Children(func() {
		ui.Icon(ic).Style(s.Width(11), s.Height(11), s.TextColor(col))
	})
}
