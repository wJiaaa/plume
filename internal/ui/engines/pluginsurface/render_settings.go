// render_settings.go 实现 native_settings 的仪表盘 + 分段多标签页渲染、KPI 指标条、告警横幅、进度网格与模型目录搜索。
package pluginsurface

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (st *State) buildNativeSettingsSurface(c *ui.Context, p Palette, s Surface) {
	vm := parseSettingsViewModel(s.Document)
	key := draftKey(s.Owner, s.Document.ID)
	draft := st.drafts[key]
	uiSt := st.settingsUIState(key)
	keyPrefix := surfaceKeyPrefix(s)
	stableKey := fmt.Sprintf("pset-%s-%s", s.Owner, s.Document.ID)

	if !vm.dashboard {
		st.buildSimpleSettingsSurface(c, p, keyPrefix, stableKey, s, vm, draft, uiSt)
		return
	}
	st.buildDashboardSettingsSurface(c, p, keyPrefix, stableKey, s, vm, draft, uiSt)
}

func (st *State) buildSimpleSettingsSurface(
	c *ui.Context, p Palette, keyPrefix, stableKey string, s Surface,
	vm settingsViewModel, draft *draftState, uiSt *nativeSettingsUIState,
) {
	doc := s.Document
	root := ui.Column(c.Key(keyPrefix)).FillWidth().Gap(theme.Space10)
	if doc.Disabled {
		root.Opacity(0.55)
	}
	if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
		root.Tooltip(tip)
	}
	root.Children(func() {
		title := strings.TrimSpace(doc.Title)
		sub := strings.TrimSpace(doc.Subtitle)
		badge := strings.TrimSpace(doc.Badge)
		hasHeader := title != "" || sub != "" || badge != ""

		var trailingSubmit *uischema.Node
		if len(vm.flatGroups) == 1 && vm.flatGroups[0].primarySubmit != nil {
			trailingSubmit = vm.flatGroups[0].primarySubmit
		}

		if hasHeader || len(vm.flatGroups) > 0 {
			ui.Column(c.Key(keyPrefix+"-card")).FillWidth().
				Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
				if hasHeader {
					renderSimpleSettingsHeader(c, p, keyPrefix, title, sub, badge)
				}
				for gi, grp := range vm.flatGroups {
					gKey := fmt.Sprintf("%s-g%d", keyPrefix, gi)
					if (hasHeader || gi > 0) && (grp.headerRow != nil || len(grp.nodes) > 0) {
						ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
					}
					st.renderSettingsGroupContent(c, p, gKey, stableKey, s, grp, draft, uiSt)
					if len(vm.flatGroups) > 1 && grp.primarySubmit != nil {
						ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
						ui.Box(c).FillWidth().Padding(theme.Space10, theme.Space16).Children(func() {
							st.buildSettingsSaveBar(c, p, gKey, s, *grp.primarySubmit, draft)
						})
					}
				}
			})
		}
		st.buildValidationSummary(c, p, s)
		if trailingSubmit != nil {
			st.buildSettingsSaveBar(c, p, keyPrefix+"-g0", s, *trailingSubmit, draft)
		}
	})
}

func renderSimpleSettingsHeader(c *ui.Context, p Palette, keyPrefix, title, sub, badge string) {
	ui.Column(c.Key(keyPrefix+"-hd")).FillWidth().
		Padding(theme.Space16, theme.Space16, theme.Space12, theme.Space16).
		Gap(theme.Space4).Children(func() {
		if title != "" || badge != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				if title != "" {
					ui.Text(c, title).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).
						TextColor(p.Ink).Grow(1).MinWidth(0)
				}
				if badge != "" {
					display.Badge(c, p, display.BadgeSpec{
						Key: keyPrefix + "-badge", Text: badge, Tone: display.BadgeNeutral, FontSize: theme.FontMicro,
					})
				}
			})
		}
		if sub != "" {
			ui.Text(c, sub).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		}
	})
}

func (st *State) buildDashboardSettingsSurface(
	c *ui.Context, p Palette, keyPrefix, stableKey string, s Surface,
	vm settingsViewModel, draft *draftState, uiSt *nativeSettingsUIState,
) {
	root := ui.Column(c.Key(stableKey + "-dash")).FillWidth().Gap(theme.Space12)
	if s.Document.Disabled {
		root.Opacity(0.55)
	}
	root.Children(func() {
		if len(vm.kpis) > 0 {
			renderSettingsKPIStrip(c, p, keyPrefix+"-kpi", vm.kpis)
		}
		for i, alert := range vm.alerts {
			st.renderSettingsCallout(c, p, fmt.Sprintf("%s-alert-%d", keyPrefix, i), s, alert, true)
		}
		if len(vm.preambleOther) > 0 {
			ui.Column(c.Key(keyPrefix+"-pre")).FillWidth().
				Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
				st.renderSettingsGroupBody(c, p, keyPrefix+"-pre", stableKey+"-pre", s, vm.preambleOther, draft, uiSt)
			})
		}

		if uiSt.activeTab < 0 || uiSt.activeTab >= len(vm.tabs) {
			uiSt.activeTab = 0
		}
		tabLabels := make([]string, len(vm.tabs))
		for i, tab := range vm.tabs {
			tabLabels[i] = tab.label
		}

		ui.Row(c.Key(stableKey + "-tabbar")).FillWidth().Wrap().
			AlignItems(ui.Center).Justify(ui.SpaceBetween).
			GapX(theme.Space12).GapY(theme.Space8).Children(func() {
			form.Segmented(c, p, stableKey+"-tabs", &uiSt.activeTab, tabLabels, false, p.Reduced)
			if len(vm.headerActions) > 0 {
				ui.Row(c.Key(keyPrefix + "-hdr-acts")).AlignItems(ui.Center).Wrap().Gap(theme.Space6).Shrink(0).Children(func() {
					for i, btn := range vm.headerActions {
						st.renderSettingsToolbarButton(c, p, fmt.Sprintf("%s-hact-%d", keyPrefix, i), s, btn)
					}
				})
			}
		})

		tab := vm.tabs[uiSt.activeTab]
		tabKey := fmt.Sprintf("%s-tab%d", keyPrefix, uiSt.activeTab)
		ui.Column(c.Key(tabKey)).FillWidth().Gap(theme.Space12).Children(func() {
			for gi, grp := range tab.groups {
				gKey := fmt.Sprintf("%s-g%d", tabKey, gi)
				if grp.headerRow != nil || len(grp.nodes) > 0 {
					ui.Column(c.Key(gKey+"-card")).FillWidth().
						Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
						st.renderSettingsGroupContent(c, p, gKey, stableKey, s, grp, draft, uiSt)
					})
				}
				if grp.primarySubmit != nil {
					st.buildSettingsSaveBar(c, p, gKey, s, *grp.primarySubmit, draft)
				}
			}
			st.buildValidationSummary(c, p, s)
		})
	})
}

func (st *State) renderSettingsGroupContent(
	c *ui.Context, p Palette, gKey, stableKey string, s Surface,
	grp settingsGroup, draft *draftState, uiSt *nativeSettingsUIState,
) {
	if grp.headerRow != nil {
		st.renderSettingsGroupHeader(c, p, gKey, s, *grp.headerRow)
		if len(grp.nodes) > 0 {
			ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
		}
	}
	if len(grp.nodes) > 0 {
		st.renderSettingsGroupBody(c, p, gKey, stableKey, s, grp.nodes, draft, uiSt)
	}
}

func renderSettingsKPIStrip(c *ui.Context, p Palette, key string, kpis []uischema.Node) {
	ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Stretch).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
		for i, kpi := range kpis {
			if i > 0 {
				ui.Box(c).Width(1).Margin(theme.Space10, 0).Background(p.LineSoft).Shrink(0)
			}
			val, _ := kpi.StringValue()
			tip := strings.TrimSpace(kpi.Tooltip)
			cell := ui.Column(c.Key(fmt.Sprintf("%s-c%d", key, i))).
				Grow(1).MinWidth(0).Padding(theme.Space12, theme.Space16).Gap(theme.Space4)
			if tip != "" {
				cell.Tooltip(tip)
			} else if val != "" {
				cell.Tooltip(val)
			}
			cell.Children(func() {
				ui.Text(c, kpi.Key).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Ellipsis("…")
				ui.Text(c, val).Font("monospace").FontFeatures("tnum").
					FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).
					TextColor(nodeTextColor(p, kpi.Tone, false)).SingleLine().Ellipsis("…")
				if tip != "" {
					ui.Text(c, tip).FontSize(11).TextColor(p.InkFaint).SingleLine().Ellipsis("…")
				}
			})
		}
	})
}

func (st *State) renderSettingsCallout(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, topLevel bool) {
	accent, bg, border := calloutColors(p, n.EffectiveTone())
	radius := p.RBtn
	if topLevel {
		radius = p.RCard
	}
	cmd := extractInlineCommand(n.Text)
	ui.Row(c.Key(key)).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space10).
		AlignItems(ui.Start).Radius(radius).Background(bg).Border(1, border).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Margin(6, 0, 0, 0).Background(accent).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			if n.Title != "" {
				ui.Text(c, n.Title).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			}
			if n.Text != "" {
				ui.Text(c, n.Text).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
			}
			if len(n.Children) > 0 {
				st.buildNodes(c, p, key, s, n.Children, false)
			}
		})
		if cmd != "" {
			action.CopyButton(c, p, action.CopySpec{
				Key: key + "-copy", Label: "复制命令", Tooltip: "复制 " + cmd,
				Text: cmd, Size: theme.HeightSM, IdleBg: p.Card, HoverBg: p.CardHover,
			})
		}
	})
}

func (st *State) renderSettingsGroupHeader(c *ui.Context, p Palette, gKey string, s Surface, row uischema.Node) {
	ui.Row(c.Key(gKey+"-hd")).FillWidth().Padding(theme.Space10, theme.Space16).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space8).Wrap().Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Grow(1).MinWidth(0).Wrap().Children(func() {
			for i, ch := range row.Children {
				if ch.Kind == uischema.NodeButton {
					continue
				}
				chKey := fmt.Sprintf("%s-hd-l%d", gKey, i)
				switch ch.Kind {
				case uischema.NodeBadge:
					renderBadgeNode(c, p, chKey, ch)
				case uischema.NodeText:
					renderTextNode(c, p, chKey, ch, true)
				default:
					st.buildNodes(c, p, chKey, s, []uischema.Node{ch}, true)
				}
			}
		})
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
			for i, ch := range row.Children {
				if ch.Kind == uischema.NodeButton {
					st.renderSettingsToolbarButton(c, p, fmt.Sprintf("%s-hd-b%d", gKey, i), s, ch)
				}
			}
		})
	})
}

func (st *State) renderSettingsGroupBody(
	c *ui.Context, p Palette, gKey, stableKey string, s Surface,
	nodes []uischema.Node, draft *draftState, uiSt *nativeSettingsUIState,
) {
	if modelTotal := countModelKVs(nodes); modelTotal >= 4 {
		st.renderSettingsModelDirectory(c, p, gKey, stableKey, s, nodes, draft, uiSt, modelTotal)
		return
	}
	rendered := 0
	for i := 0; i < len(nodes); {
		if rendered > 0 {
			ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
		}
		if nodes[i].Kind == uischema.NodeProgress {
			j := i + 1
			for j < len(nodes) && nodes[j].Kind == uischema.NodeProgress {
				j++
			}
			renderSettingsProgressGrid(c, p, fmt.Sprintf("%s-pg%d", gKey, i), nodes[i:j])
			rendered++
			i = j
			continue
		}
		st.renderSettingsNodeRow(c, p, fmt.Sprintf("%s-n%d", gKey, i), stableKey, s, nodes[i], draft)
		rendered++
		i++
	}
}

func (st *State) renderSettingsModelDirectory(
	c *ui.Context, p Palette, gKey, stableKey string, s Surface,
	nodes []uischema.Node, draft *draftState, uiSt *nativeSettingsUIState, total int,
) {
	query := strings.ToLower(strings.TrimSpace(uiSt.modelQuery))
	matched := 0
	for _, n := range nodes {
		if id, _, ok := splitModelKV(n); ok && matchesModelQuery(n, id, query) {
			matched++
		}
	}

	ui.Row(c.Key(stableKey+"-msearch-bar")).FillWidth().
		Padding(theme.Space10, theme.Space16).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		form.SearchBox(c, p, form.SearchBoxSpec{
			BoxKey: stableKey + "-msearch-box", InputKey: stableKey + "-msearch-in", ClearKey: stableKey + "-msearch-clr",
			Query: &uiSt.modelQuery, Label: "筛选模型", Placeholder: "筛选模型名称或 ID…", ClearLabel: "清除筛选", Height: theme.HeightMD,
		})
		countText := fmt.Sprintf("%d", total)
		if query != "" {
			countText = fmt.Sprintf("%d / %d", matched, total)
		}
		ui.Text(c, countText).Font("monospace").FontFeatures("tnum").
			FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Shrink(0)
	})

	renderedModels := 0
	for i, n := range nodes {
		id, tags, ok := splitModelKV(n)
		if !ok {
			ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
			st.renderSettingsNodeRow(c, p, fmt.Sprintf("%s-n%d", gKey, i), stableKey, s, n, draft)
			continue
		}
		if !matchesModelQuery(n, id, query) {
			continue
		}
		ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
		renderSettingsModelRow(c, p, fmt.Sprintf("%s-m%d", gKey, i), n, id, tags)
		renderedModels++
	}

	if renderedModels == 0 {
		ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
		ui.Column(c.Key(gKey+"-mempty")).FillWidth().Padding(theme.Space20, theme.Space16).
			AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, "未找到匹配的模型").FontSize(theme.FontCaption).TextColor(p.InkFaint)
			if uiSt.modelQuery != "" {
				action.Button(c, p, action.ButtonSpec{
					Key: gKey + "-mclear", Label: "清除筛选", Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() { uiSt.modelQuery = "" },
				})
			}
		})
	}
}

func renderSettingsProgressGrid(c *ui.Context, p Palette, key string, items []uischema.Node) {
	ui.Row(c.Key(key)).FillWidth().Wrap().Padding(theme.Space12, theme.Space16).
		GapX(theme.Space16).GapY(theme.Space12).Children(func() {
		for i, n := range items {
			pKey := fmt.Sprintf("%s-p%d", key, i)
			fillCol := progressToneColor(p, n.Tone)
			pctText := "进行中"
			widthPct := float32(36)
			barCol := fillCol.Alpha(theme.Lerp(0.55, 0.70, p.DarkMix))
			if !n.Indeterminate {
				ratio := progressRatio(n)
				pctText = fmt.Sprintf("%d%%", int(ratio*100+0.5))
				widthPct = ratio * 100
				barCol = fillCol
			}
			ui.Column(c.Key(pKey)).Basis(240).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space8).Children(func() {
					ui.Text(c, n.Label).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
						TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					ui.Text(c, pctText).Font("monospace").FontFeatures("tnum").
						FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
						TextColor(p.InkMuted).SingleLine().Shrink(0)
				})
				ui.Box(c.Key(pKey + "-track")).FillWidth().Height(6).Radius(3).Background(p.Line).Clip().Children(func() {
					ui.Box(c.Key(pKey + "-fill")).Height(6).WidthPercent(widthPct).Radius(3).Background(barCol)
				})
				if tip := strings.TrimSpace(n.Tooltip); tip != "" {
					ui.Text(c, tip).FontSize(theme.FontLabel).TextColor(p.InkFaint)
				}
			})
		}
	})
}
