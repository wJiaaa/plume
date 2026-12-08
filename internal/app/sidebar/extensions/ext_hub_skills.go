// ext_hub_skills.go 按 Electron 原版（skills/src/ui.tsx + skills.css）1:1 渲染「插件市场 › 技能 › 已安装」：
// 可展开「查看/收起」失败与规范告警条、无框语义分组头（项目/个人/来自插件/其他目录）、
// 响应式 1/2/3 列等宽技能卡片网格（40px 图标、2 行说明截断、悬停淡入操作图标、禁用态淡化）与合集卡片。
package extensions

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

type skillDirGroup struct {
	id    string
	title string
	root  string
	items []skills.Skill
}

func buildSkillsTab(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, colsFn func() int, lbl Labels, ic Icons, reduced bool) {
	ui.Column().Key("ext-skills-installed").Style(style.Width(style.Fill), style.Padding(theme.Space20, 0, 0, 0), style.Gap(theme.Space24)).Children(func() {
		ui.Dynamic(func() {
			query := sig.SkillsQuery.Get()
			drillID := sig.DrillCollectionID.Get()
			cols := colsFn()
			_ = sig.Rev.Get()
			res := host.skillResult()

			buildSkillDiagnosticNotices(p, st, sig, res.Diagnostics, ic)

			allVisible := stateext.VisibleSkills(res, "")
			visible := stateext.VisibleSkills(res, query)
			allCols := stateext.VisibleCollections(res, query)
			conflicts := stateext.VisibleConflicts(res.Conflicts, query)

			if drillID != "" {
				buildSkillCollectionDrillView(p, st, sig, host, res, cols, allCols, visible, lbl, ic, reduced)
				return
			}
			if len(allVisible) == 0 && len(conflicts) == 0 {
				buildSkillsEmptyBox(p, "暂无已安装技能", lbl.SkillsEmpty, host.PersonalSkillsDir)
				return
			}
			if len(visible) == 0 && len(conflicts) == 0 {
				buildSkillsEmptyBox(p, lbl.SkillsNoMatch, fmt.Sprintf("搜索关键词：%q", strings.TrimSpace(query)), "")
				return
			}

			projectGroups, personalGroups, pluginBundles, otherGroups := partitionVisibleSkills(visible, host.PersonalSkillsDir)
			warnedByPath := indexWarnedDiagnostics(res.Diagnostics)

			for _, grp := range projectGroups {
				buildSkillDirSection(p, st, sig, host, cols, grp, warnedByPath, lbl, ic, reduced)
			}
			for _, grp := range personalGroups {
				buildSkillDirSection(p, st, sig, host, cols, grp, warnedByPath, lbl, ic, reduced)
			}
			if len(pluginBundles) > 0 {
				buildSkillPluginBundlesSection(p, st, sig, host, cols, pluginBundles, lbl, reduced)
			}
			for _, grp := range otherGroups {
				buildSkillDirSection(p, st, sig, host, cols, grp, warnedByPath, lbl, ic, reduced)
			}
			if len(conflicts) > 0 {
				buildSkillConflictsSection(p, st, sig, host, conflicts, lbl, ic)
			}
		})
	})
}

func buildSkillDirSection(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, cols int,
	grp skillDirGroup, warnedByPath map[string][]skills.SkillDiagnostic, lbl Labels, ic Icons, reduced bool,
) {
	anyOn := false
	for _, sk := range grp.items {
		if sk.Enabled {
			anyOn = true
			break
		}
	}
	colID := ""
	if len(grp.items) > 0 {
		colID = grp.items[0].Collection
	}
	toggleText := "全部开启"
	if anyOn {
		toggleText = "全部关闭"
	}
	ui.Column().Key("ext-skill-sec-" + grp.id).Style(style.Width(style.Fill)).Children(func() {
		extmarket.BuildShelfHeader(p, "ext-skill-hd-"+grp.id, grp.title, len(grp.items), grp.root, true, func() {
			if colID != "" && host.OnToggleCollection != nil {
				action.Button(p, action.ButtonSpec{
					Key: "ext-skill-group-toggle-" + grp.id, Label: toggleText,
					Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() { toggleCollection(st, sig, host, colID, !anyOn) },
				})
			}
			if grp.root != "" && host.OnOpenPath != nil {
				action.Button(p, action.ButtonSpec{
					Key: "ext-skill-group-dir-" + grp.id, Label: "打开目录",
					Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() { applyHubErr(st, host.OnOpenPath(grp.root)); sig.SyncFromState() },
				})
			}
		})
		extmarket.BuildCardGrid("ext-skill-grid-"+grp.id, cols, len(grp.items), func(idx int) {
			buildSkillCard(p, st, sig, host, grp.items[idx], warnedByPath[grp.items[idx].Path], lbl, ic, reduced)
		})
	})
}

func buildSkillPluginBundlesSection(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, cols int,
	bundles []skillDirGroup, lbl Labels, reduced bool,
) {
	ui.Column().Key("ext-skill-sec-plugins").Style(style.Width(style.Fill)).Children(func() {
		extmarket.BuildShelfHeader(p, "ext-skill-hd-plugins", "来自插件", len(bundles), "", false, nil)
		extmarket.BuildCardGrid("ext-skill-grid-plugins", cols, len(bundles), func(idx int) {
			buildSkillBundleCard(p, st, sig, host, bundles[idx], lbl, reduced)
		})
	})
}

func buildSkillBundleCard(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost,
	grp skillDirGroup, lbl Labels, reduced bool,
) {
	anyOn, colID, desc, bundleRoot, bundleID := false, grp.id, "", "", grp.id
	names := make([]string, 0, len(grp.items))
	for _, sk := range grp.items {
		if sk.Enabled {
			anyOn = true
		}
		names = append(names, sk.Name)
		if sk.Collection != "" {
			colID = sk.Collection
		}
		if sk.Plugin != nil {
			if desc == "" && sk.Plugin.Description != "" {
				desc = sk.Plugin.Description
			}
			if bundleRoot == "" && sk.Plugin.Root != "" {
				bundleRoot = filepath.Clean(sk.Plugin.Root)
			}
			if sk.Plugin.ID != "" {
				bundleID = sk.Plugin.ID
			}
		}
	}
	if desc == "" {
		desc = strings.Join(names, ", ")
	}
	dimmed := !anyOn
	card := ui.Row().Key("ext-skill-bundle-"+grp.id).Style(
		style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(92),
		style.Padding(theme.Space12, theme.Space12+2), style.Gap(theme.Space12),
		style.Radius(p.RCard), style.Align(style.Start),
		extmarket.CardInteractiveStyle(p, false),
	)
	card.Children(func() {
		extmarket.BuildEntryIcon(p, grp.title, st.Market.IconForEntryOrID(bundleID, bundleRoot, ""), 40, p.RBtn, dimmed)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space6), style.MinHeight(26)).Children(func() {
				openBtn := ui.ButtonBase().Key("ext-skill-bundle-open-"+grp.id).Style(style.Grow(1), style.MinWidth(0), style.Cursor(style.CursorPointer)).Label(grp.title)
				openBtn.OnClick(func() { st.EnterCollection(colID); sig.SyncFromState() })
				titleCol := p.Ink
				if dimmed {
					titleCol = p.Ink.Alpha(0.55)
				}
				openBtn.Children(func() {
					ui.Text(grp.title).Style(style.FontSize(theme.FontTitle), style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(titleCol), style.SingleLine(true), style.Width(style.Fill))
				})
				ui.Box().Style(style.Padding(1, theme.Space6), style.Radius(p.RXS), style.Background(p.Violet.Alpha(0.14)), style.NoShrink(true)).Children(func() {
					ui.Textf("%d 技能", len(grp.items)).Style(style.FontSize(theme.FontCaption), style.TextColor(p.Violet), style.SingleLine(true))
				})
				swSig := ui.NewSignal(anyOn)
				form.Switch(p, "ext-skill-col-sw-"+colID, grp.title+" "+lbl.CollectionEnableAll, swSig, reduced, func(next bool) {
					toggleCollection(st, sig, host, colID, next)
				})
			})
			descCol := p.InkMuted
			if dimmed {
				descCol = p.InkMuted.Alpha(0.55)
			}
			ui.Text(desc).Style(style.FontSize(theme.FontControl), style.LineHeight(1.48), style.TextColor(descCol), style.MaxLines(2))
		})
	})
}

func buildSkillCard(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost,
	sk skills.Skill, problems []skills.SkillDiagnostic, lbl Labels, ic Icons, reduced bool,
) {
	dimmed := !sk.Enabled
	card := ui.Row().Key("ext-skill-card-"+sk.Path).Group().Style(
		style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(92),
		style.Padding(theme.Space12, theme.Space12+2), style.Gap(theme.Space12),
		style.Radius(p.RCard), style.Align(style.Start),
		extmarket.CardInteractiveStyle(p, false),
	)
	card.Children(func() {
		extmarket.BuildEntryIcon(p, sk.Name, st.Market.IconForEntryOrID("", filepath.Dir(sk.Path), ""), 40, p.RBtn, dimmed)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space6), style.MinHeight(26)).Children(func() {
				titleCol := p.Ink
				if dimmed {
					titleCol = p.Ink.Alpha(0.55)
				}
				ui.Text(sk.Name).Style(style.FontSize(theme.FontTitle), style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(titleCol), style.SingleLine(true), style.Grow(1), style.MinWidth(0))

				// 对齐 Electron .skl-card-actions：常态透明度 0 不吵眼，悬停或聚焦平滑浮现且始终保留在可访问树中。
				ui.Row().Key("ext-skill-acts-"+sk.Path).Style(
					style.Align(style.Center), style.Gap(2), style.NoShrink(true),
					style.Opacity(0), style.GroupHover(style.Opacity(1)), style.FocusWithin(style.Opacity(1)),
					theme.HoverAttr(p.Animating),
				).Children(func() {
					if !sk.ReadOnly && (host.OnReadSkillFile != nil || host.OnSaveSkillFile != nil) {
						action.IconButton(p, action.IconSpec{
							Key: "ext-skill-edit-" + sk.Path, Icon: ic.Edit, Label: lbl.Edit + " " + sk.Name, Tooltip: lbl.Edit,
							Size: theme.HeightSM, IconSize: 13, Radius: p.RSM,
							OnClick: func() { openSkillEditor(st, sig, host, sk) },
						})
					} else if host.OnOpenPath != nil {
						action.IconButton(p, action.IconSpec{
							Key: "ext-skill-open-" + sk.Path, Icon: ic.ExternalLink, Label: lbl.OpenExternal + " " + sk.Name, Tooltip: lbl.OpenExternal,
							Size: theme.HeightSM, IconSize: 13, Radius: p.RSM,
							OnClick: func() { applyHubErr(st, host.OnOpenPath(sk.Path)); sig.SyncFromState() },
						})
					}
					if !sk.ReadOnly && !sk.Builtin && sk.Scope != skills.SkillScopePlugin && sk.Scope != skills.SkillScopeMagpie {
						action.IconButton(p, action.IconSpec{
							Key: "ext-skill-trash-" + sk.Path, Icon: ic.Trash, Label: lbl.SkillTrashConfirm + " " + sk.Name,
							Tooltip: lbl.SkillTrashConfirm, Tone: action.IconToneDangerHover, Size: theme.HeightSM, IconSize: 13, Radius: p.RSM,
							OnClick: func() {
								st.ActionError = ""
								st.OpenTrashConfirm(sk)
								sig.SyncFromState()
							},
						})
					}
				})
				swSig := ui.NewSignal(sk.Enabled)
				form.Switch(p, "ext-skill-sw-"+sk.Path, "启用技能 "+sk.Name, swSig, reduced, func(next bool) {
					if host.OnToggleSkill != nil {
						if !applyHubErr(st, host.OnToggleSkill(sk.Path, next)) {
							swSig.Set(sk.Enabled)
						}
						sig.SyncFromState()
					}
				})
			})

			if desc := strings.TrimSpace(sk.Description); desc != "" {
				descCol := p.InkMuted
				if dimmed {
					descCol = p.InkMuted.Alpha(0.55)
				}
				ui.Text(desc).Style(style.FontSize(theme.FontControl), style.LineHeight(1.48), style.TextColor(descCol), style.MaxLines(2))
			}

			if len(problems) > 0 || sk.ManualOnly {
				ui.Spacer().Style(style.MinHeight(theme.Space4))
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
					for _, prob := range problems {
						ui.Row().Style(style.Align(style.Center), style.Gap(3)).Tooltip(skillProblemText(prob)).Children(func() {
							ui.Icon(ic.Warning).Style(style.Width(11.5), style.Height(11.5), style.TextColor(p.Warning), style.NoShrink(true))
							ui.Text(shortProblemLabel(prob.Problem)).Style(style.FontSize(theme.FontCaption), style.TextColor(p.Warning), style.SingleLine(true))
						})
					}
					if sk.ManualOnly {
						display.Badge(p, display.BadgeSpec{Text: lbl.SkillManualOnly, Tone: display.BadgeInfo})
					}
				})
			}
		})
	})
}

func buildSkillCollectionDrillView(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, res skills.SkillLoadResult,
	cols int, allCols []skills.CollectionSummary, visible []skills.Skill, lbl Labels, ic Icons, reduced bool,
) {
	var target *skills.CollectionSummary
	for i := range allCols {
		if allCols[i].ID == st.DrillCollectionID {
			target = &allCols[i]
			break
		}
	}
	colSkills := stateext.SkillsInCollection(visible, st.DrillCollectionID)
	warnedByPath := indexWarnedDiagnostics(res.Diagnostics)

	ui.Row().Key("ext-skill-drill-bar").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space8)).Children(func() {
		action.Button(p, action.ButtonSpec{
			Key: "ext-skill-drill-back", Label: lbl.Back, Icon: ic.ChevronLeft,
			Tone: action.ToneOutline, Size: action.SizeSM,
			OnClick: func() { st.ExitCollection(); sig.SyncFromState() },
		})
		title := st.DrillCollectionID
		if target != nil && target.Label != "" {
			title = target.Label
		}
		ui.Text(title).Style(style.FontSize(theme.FontTitle), style.FontWeight(style.Weight(theme.WeightSemibold)), style.TextColor(p.Ink))
		ui.Spacer()
		if target != nil {
			allOn := target.AllEnabled || (len(colSkills) > 0 && countEnabledSkills(colSkills) == len(colSkills))
			swSig := ui.NewSignal(allOn)
			form.Switch(p, "ext-skill-drill-sw-"+target.ID, lbl.CollectionEnableAll, swSig, reduced, func(next bool) {
				toggleCollection(st, sig, host, target.ID, next)
			})
		}
	})
	if len(colSkills) == 0 {
		buildSkillsEmptyBox(p, lbl.SkillsNoMatch, "该合集下暂无符合当前搜索条件的可见技能。", "")
		return
	}
	extmarket.BuildCardGrid("ext-skill-drill-grid", cols, len(colSkills), func(idx int) {
		buildSkillCard(p, st, sig, host, colSkills[idx], warnedByPath[colSkills[idx].Path], lbl, ic, reduced)
	})
}

func buildSkillsEmptyBox(p theme.Palette, title, subtitle, monoDir string) {
	ui.Column().Key("ext-skills-empty-box").Style(style.Width(style.Fill), style.Padding(theme.Space32, theme.Space24), style.Gap(theme.Space8), style.Align(style.Center), style.Radius(p.RCard), style.BorderWidth(1), style.BorderColor(p.LineSoft)).Children(func() {
		ui.Text(title).Style(style.FontSize(theme.FontTitle), style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(p.Ink))
		if subtitle != "" {
			ui.Text(subtitle).Style(style.FontSize(theme.FontSmall), style.TextColor(p.InkMuted))
		}
		if monoDir != "" {
			ui.Text(monoDir).Style(style.Font("monospace"), style.FontSize(theme.FontCaption), style.TextColor(p.InkFaint))
		}
	})
}

func openSkillEditor(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, sk skills.Skill) {
	content := sk.Content
	if host.OnReadSkillFile != nil {
		raw, err := host.OnReadSkillFile(sk.Path)
		if !applyHubErr(st, err) {
			sig.SyncFromState()
			return
		}
		content = raw
	}
	st.ActionError = ""
	st.OpenSkillEditor(sk, content)
	sig.SyncFromState()
}

func toggleCollection(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, collectionID string, enabled bool) {
	if host.OnToggleCollection != nil {
		applyHubErr(st, host.OnToggleCollection(collectionID, enabled))
		sig.SyncFromState()
	}
}

func pickOr[T any](fn func() T, fallback T) T {
	if fn != nil {
		return fn()
	}
	return fallback
}

func (h HubHost) projects() []stateext.ProjectOption { return pickOr(h.ProjectsFunc, h.Projects) }
func (h HubHost) skillResult() skills.SkillLoadResult {
	return pickOr(h.SkillResultFunc, h.SkillResult)
}
func (h HubHost) connectors() []stateext.ConnectorItem { return pickOr(h.ConnectorsFunc, h.Connectors) }
func (h HubHost) pluginSources() []coremarket.ResolvedPluginSource {
	return pickOr(h.PluginSourcesFunc, h.PluginSources)
}
func (h HubHost) pluginMeta() map[string]stateext.InstalledPluginMeta {
	return pickOr(h.PluginMetaFunc, h.PluginMeta)
}
func (h HubHost) stewardActiveID() string {
	return pickOr(h.StewardActiveFunc, h.StewardActivePluginID)
}
func (h HubHost) stewardDisplayName() string {
	return pickOr(h.StewardDisplayNameFunc, h.StewardDisplayName)
}
