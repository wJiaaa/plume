// render_settings.go 实现 native_settings 的仪表盘 + 分段多标签页渲染、KPI 指标条、告警横幅、进度网格与模型目录搜索。
package pluginsurface

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (st *State) buildNativeSettingsSurface(p Palette, surf Surface) {
	vm := parseSettingsViewModel(surf.Document)
	key := draftKey(surf.Owner, surf.Document.ID)
	draft := st.drafts[key]
	uiSt := st.settingsUIState(key)
	keyPrefix := surfaceKeyPrefix(surf)
	stableKey := fmt.Sprintf("pset-%s-%s", surf.Owner, surf.Document.ID)

	if !vm.dashboard {
		st.buildSimpleSettingsSurface(p, keyPrefix, stableKey, surf, vm, draft, uiSt)
		return
	}
	st.buildDashboardSettingsSurface(p, keyPrefix, stableKey, surf, vm, draft, uiSt)
}

func (st *State) buildSimpleSettingsSurface(
	p Palette, keyPrefix, stableKey string, surf Surface,
	vm settingsViewModel, draft *draftState, uiSt *nativeSettingsUIState,
) {
	doc := surf.Document
	attrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space10)}
	if doc.Disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	root := ui.Column().Key(keyPrefix).Style(attrs...)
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
			ui.Column().Key(keyPrefix+"-card").Style(
				s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
			).Children(func() {
				if hasHeader {
					renderSimpleSettingsHeader(p, keyPrefix, title, sub, badge)
				}
				for gi, grp := range vm.flatGroups {
					gKey := fmt.Sprintf("%s-g%d", keyPrefix, gi)
					if (hasHeader || gi > 0) && (grp.headerRow != nil || len(grp.nodes) > 0) {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
					}
					st.renderSettingsGroupContent(p, gKey, stableKey, surf, grp, draft, uiSt)
					if len(vm.flatGroups) > 1 && grp.primarySubmit != nil {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
						ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16)).Children(func() {
							st.buildSettingsSaveBar(p, gKey, surf, *grp.primarySubmit, draft)
						})
					}
				}
			})
		}
		st.buildValidationSummary(p, surf)
		if trailingSubmit != nil {
			st.buildSettingsSaveBar(p, keyPrefix+"-g0", surf, *trailingSubmit, draft)
		}
	})
}

func renderSimpleSettingsHeader(p Palette, keyPrefix, title, sub, badge string) {
	ui.Column().Key(keyPrefix+"-hd").Style(s.Width(s.Fill), s.Padding(theme.Space16, theme.Space16, theme.Space12, theme.Space16), s.Gap(theme.Space4)).Children(func() {
		if title != "" || badge != "" {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				if title != "" {
					ui.Text(title).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0))
				}
				if badge != "" {
					display.Badge(p, display.BadgeSpec{Key: keyPrefix + "-badge", Text: badge, Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
				}
			})
		}
		if sub != "" {
			ui.Text(sub).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
		}
	})
}

func (st *State) buildDashboardSettingsSurface(
	p Palette, keyPrefix, stableKey string, surf Surface,
	vm settingsViewModel, draft *draftState, uiSt *nativeSettingsUIState,
) {
	attrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space12)}
	if surf.Document.Disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	ui.Column().Key(stableKey + "-dash").Style(attrs...).Children(func() {
		if len(vm.kpis) > 0 {
			renderSettingsKPIStrip(p, keyPrefix+"-kpi", vm.kpis)
		}
		for i, alert := range vm.alerts {
			st.renderSettingsCallout(p, fmt.Sprintf("%s-alert-%d", keyPrefix, i), surf, alert, true)
		}
		if len(vm.preambleOther) > 0 {
			ui.Column().Key(keyPrefix+"-pre").Style(s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip)).Children(func() {
				st.renderSettingsGroupBody(p, keyPrefix+"-pre", stableKey+"-pre", surf, vm.preambleOther, draft, uiSt)
			})
		}

		tabLabels := make([]string, len(vm.tabs))
		for i, tab := range vm.tabs {
			tabLabels[i] = tab.label
		}

		ui.Row().Key(stableKey+"-tabbar").Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween), s.GapX(theme.Space12), s.GapY(theme.Space8)).Children(func() {
			form.Segmented(p, stableKey+"-tabs", uiSt.activeTab, tabLabels, false, p.Reduced)
			if len(vm.headerActions) > 0 {
				ui.Row().Key(keyPrefix+"-hdr-acts").Style(s.Align(s.Center), s.Wrap(true), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
					for i, btn := range vm.headerActions {
						st.renderSettingsToolbarButton(p, fmt.Sprintf("%s-hact-%d", keyPrefix, i), surf, btn)
					}
				})
			}
		})

		ui.DynamicOn(uiSt.activeTab.Get, func(activeIdx int) {
			if len(vm.tabs) == 0 {
				return
			}
			if activeIdx < 0 || activeIdx >= len(vm.tabs) {
				activeIdx = 0
			}
			tab := vm.tabs[activeIdx]
			tabKey := fmt.Sprintf("%s-tab%d", keyPrefix, activeIdx)
			ui.Column().Key(tabKey).Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
				for gi, grp := range tab.groups {
					gKey := fmt.Sprintf("%s-g%d", tabKey, gi)
					if grp.headerRow != nil || len(grp.nodes) > 0 {
						ui.Column().Key(gKey+"-card").Style(s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip)).Children(func() {
							st.renderSettingsGroupContent(p, gKey, stableKey, surf, grp, draft, uiSt)
						})
					}
					if grp.primarySubmit != nil {
						st.buildSettingsSaveBar(p, gKey, surf, *grp.primarySubmit, draft)
					}
				}
				st.buildValidationSummary(p, surf)
			})
		})
	})
}

func (st *State) renderSettingsGroupContent(
	p Palette, gKey, stableKey string, surf Surface,
	grp settingsGroup, draft *draftState, uiSt *nativeSettingsUIState,
) {
	if grp.headerRow != nil {
		st.renderSettingsGroupHeader(p, gKey, surf, *grp.headerRow)
		if len(grp.nodes) > 0 {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
		}
	}
	if len(grp.nodes) > 0 {
		st.renderSettingsGroupBody(p, gKey, stableKey, surf, grp.nodes, draft, uiSt)
	}
}

func renderSettingsKPIStrip(p Palette, key string, kpis []uischema.Node) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Stretch), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip)).Children(func() {
		for i, kpi := range kpis {
			if i > 0 {
				ui.Box().Style(s.Width(1), s.Margin(theme.Space10, 0), s.Background(p.LineSoft), s.NoShrink(true))
			}
			val, _ := kpi.StringValue()
			tip := strings.TrimSpace(kpi.Tooltip)
			cell := ui.Column().Key(fmt.Sprintf("%s-c%d", key, i)).Style(s.Grow(1), s.MinWidth(0), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space4))
			if tip != "" {
				cell.Tooltip(tip)
			} else if val != "" {
				cell.Tooltip(val)
			}
			cell.Children(func() {
				ui.Text(kpi.Key).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(val).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(nodeTextColor(p, kpi.Tone, false)), s.SingleLine(true), s.Ellipsis("…"))
				if tip != "" {
					ui.Text(tip).Style(s.FontSize(11), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"))
				}
			})
		}
	})
}

func (st *State) renderSettingsCallout(p Palette, key string, surf Surface, n uischema.Node, topLevel bool) {
	accent, bg, border := calloutColors(p, n.EffectiveTone())
	radius := p.RBtn
	if topLevel {
		radius = p.RCard
	}
	cmd := extractInlineCommand(n.Text)
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space10), s.Align(s.Start), s.Radius(radius), s.Background(bg), s.BorderWidth(1), s.BorderColor(border)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Margin(6, 0, 0, 0), s.Background(accent), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if n.Title != "" {
				ui.Text(n.Title).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			}
			if n.Text != "" {
				ui.Text(n.Text).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
			}
			if len(n.Children) > 0 {
				st.buildNodes(p, key, surf, n.Children, false)
			}
		})
		if cmd != "" {
			action.CopyButton(p, action.CopySpec{Key: key + "-copy", Label: "复制命令", Tooltip: "复制 " + cmd, Text: cmd, Size: theme.HeightSM, IdleBg: p.Card, HoverBg: p.CardHover})
		}
	})
}

func (st *State) renderSettingsGroupHeader(p Palette, gKey string, surf Surface, row uischema.Node) {
	ui.Row().Key(gKey+"-hd").Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8), s.Grow(1), s.MinWidth(0), s.Wrap(true)).Children(func() {
			for i, ch := range row.Children {
				if ch.Kind == uischema.NodeButton {
					continue
				}
				chKey := fmt.Sprintf("%s-hd-l%d", gKey, i)
				switch ch.Kind {
				case uischema.NodeBadge:
					renderBadgeNode(p, chKey, ch)
				case uischema.NodeText:
					renderTextNode(p, chKey, ch, true)
				default:
					st.buildNodes(p, chKey, surf, []uischema.Node{ch}, true)
				}
			}
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
			for i, ch := range row.Children {
				if ch.Kind == uischema.NodeButton {
					st.renderSettingsToolbarButton(p, fmt.Sprintf("%s-hd-b%d", gKey, i), surf, ch)
				}
			}
		})
	})
}

func (st *State) renderSettingsGroupBody(
	p Palette, gKey, stableKey string, surf Surface,
	nodes []uischema.Node, draft *draftState, uiSt *nativeSettingsUIState,
) {
	if modelTotal := countModelKVs(nodes); modelTotal >= 4 {
		st.renderSettingsModelDirectory(p, gKey, stableKey, surf, nodes, draft, uiSt, modelTotal)
		return
	}
	rendered := 0
	for i := 0; i < len(nodes); {
		if rendered > 0 {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
		}
		if nodes[i].Kind == uischema.NodeProgress {
			j := i + 1
			for j < len(nodes) && nodes[j].Kind == uischema.NodeProgress {
				j++
			}
			renderSettingsProgressGrid(p, fmt.Sprintf("%s-pg%d", gKey, i), nodes[i:j])
			rendered++
			i = j
			continue
		}
		st.renderSettingsNodeRow(p, fmt.Sprintf("%s-n%d", gKey, i), stableKey, surf, nodes[i], draft)
		rendered++
		i++
	}
}

func (st *State) renderSettingsModelDirectory(
	p Palette, gKey, stableKey string, surf Surface,
	nodes []uischema.Node, draft *draftState, uiSt *nativeSettingsUIState, total int,
) {
	ui.Row().Key(stableKey+"-msearch-bar").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space8),
	).Children(func() {
		form.SearchBox(p, form.SearchBoxSpec{
			BoxKey: stableKey + "-msearch-box", InputKey: stableKey + "-msearch-in", ClearKey: stableKey + "-msearch-clr",
			Query: uiSt.modelQuery, Label: "筛选模型", Placeholder: "筛选模型名称或 ID…", ClearLabel: "清除筛选", Height: theme.HeightMD,
		})
		ui.Text(func() string {
			q := strings.ToLower(strings.TrimSpace(uiSt.modelQuery.Get()))
			if q == "" {
				return fmt.Sprintf("%d", total)
			}
			matched := 0
			for _, n := range nodes {
				if id, _, ok := splitModelKV(n); ok && matchesModelQuery(n, id, q) {
					matched++
				}
			}
			return fmt.Sprintf("%d / %d", matched, total)
		}).Style(
			s.Font("monospace"), s.FontFeatures("tnum"),
			s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true),
		)
	})

	ui.DynamicOn(uiSt.modelQuery.Get, func(rawQ string) {
		query := strings.ToLower(strings.TrimSpace(rawQ))
		renderedModels := 0
		for i, n := range nodes {
			id, tags, ok := splitModelKV(n)
			if !ok {
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
				st.renderSettingsNodeRow(p, fmt.Sprintf("%s-n%d", gKey, i), stableKey, surf, n, draft)
				continue
			}
			if !matchesModelQuery(n, id, query) {
				continue
			}
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
			renderSettingsModelRow(p, fmt.Sprintf("%s-m%d", gKey, i), n, id, tags)
			renderedModels++
		}
		if renderedModels == 0 {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
			ui.Column().Key(gKey+"-mempty").Style(
				s.Width(s.Fill), s.Padding(theme.Space20, theme.Space16), s.Align(s.Center), s.Gap(theme.Space8),
			).Children(func() {
				ui.Text("未找到匹配的模型").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
				if rawQ != "" {
					action.Button(p, action.ButtonSpec{
						Key: gKey + "-mclear", Label: "清除筛选", Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() { uiSt.modelQuery.Set("") },
					})
				}
			})
		}
	})
}

func renderSettingsProgressGrid(p Palette, key string, items []uischema.Node) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16), s.GapX(theme.Space16), s.GapY(theme.Space12)).Children(func() {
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
			ui.Column().Key(pKey).Style(s.Basis(240), s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
					ui.Text(n.Label).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					ui.Text(pctText).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
				})
				ui.Box().Key(pKey+"-track").Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(p.Line), s.Overflow(s.Clip)).Children(func() {
					ui.Box().Key(pKey+"-fill").Style(s.Height(6), s.Width(s.Percent(widthPct)), s.Radius(3), s.Background(barCol))
				})
				if tip := strings.TrimSpace(n.Tooltip); tip != "" {
					ui.Text(tip).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
				}
			})
		}
	})
}
