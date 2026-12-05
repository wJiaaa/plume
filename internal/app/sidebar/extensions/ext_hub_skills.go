// ext_hub_skills.go 按 Electron 原版（skills/src/ui.tsx + skills.css）1:1 渲染「插件市场 › 技能 › 已安装」：
// 可展开「查看/收起」失败与规范告警条、无框语义分组头（项目/个人/来自插件/其他目录）、
// 响应式 1/2/3 列等宽技能卡片网格（40px 6 色首字母标记、2 行说明截断、悬停淡入操作图标、禁用态淡化）与合集卡片。
package extensions

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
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

func buildSkillsTab(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, cols int, lbl Labels, ic Icons, reduced bool) {
	ui.Column(c.Key("ext-skills-installed")).FillWidth().Padding(theme.Space20, 0, 0, 0).Gap(theme.Space24).Children(func() {
		buildSkillDiagnosticNotices(c, p, st, host.SkillResult.Diagnostics, ic)

		allVisible := stateext.VisibleSkills(host.SkillResult, "")
		visible := stateext.VisibleSkills(host.SkillResult, st.SkillsQuery)
		allCols := stateext.VisibleCollections(host.SkillResult, st.SkillsQuery)
		conflicts := stateext.VisibleConflicts(host.SkillResult.Conflicts, st.SkillsQuery)

		if st.DrillCollectionID != "" {
			buildSkillCollectionDrillView(c, p, st, host, cols, allCols, visible, lbl, ic, reduced)
			return
		}
		if len(allVisible) == 0 && len(conflicts) == 0 {
			buildSkillsEmptyBox(c, p, "暂无已安装技能", lbl.SkillsEmpty, host.PersonalSkillsDir)
			return
		}
		if len(visible) == 0 && len(conflicts) == 0 {
			buildSkillsEmptyBox(c, p, lbl.SkillsNoMatch, fmt.Sprintf("搜索关键词：%q", strings.TrimSpace(st.SkillsQuery)), "")
			return
		}

		projectGroups, personalGroups, pluginBundles, otherGroups := partitionVisibleSkills(visible, host.PersonalSkillsDir)
		warnedByPath := indexWarnedDiagnostics(host.SkillResult.Diagnostics)

		for _, grp := range projectGroups {
			buildSkillDirSection(c, p, st, host, cols, grp, warnedByPath, lbl, ic, reduced)
		}
		for _, grp := range personalGroups {
			buildSkillDirSection(c, p, st, host, cols, grp, warnedByPath, lbl, ic, reduced)
		}
		if len(pluginBundles) > 0 {
			buildSkillPluginBundlesSection(c, p, st, host, cols, pluginBundles, lbl, reduced)
		}
		for _, grp := range otherGroups {
			buildSkillDirSection(c, p, st, host, cols, grp, warnedByPath, lbl, ic, reduced)
		}
		if len(conflicts) > 0 {
			buildSkillConflictsSection(c, p, st, host, conflicts, lbl, ic)
		}
	})
}

func buildSkillDirSection(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, cols int,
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
	ui.Column(c.Key("ext-skill-sec-" + grp.id)).FillWidth().Children(func() {
		extmarket.BuildShelfHeader(c, p, "ext-skill-hd-"+grp.id, grp.title, len(grp.items), grp.root, true, func() {
			if colID != "" && host.OnToggleCollection != nil {
				action.Button(c, p, action.ButtonSpec{
					Key: "ext-skill-group-toggle-" + grp.id, Label: toggleText,
					Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() { toggleCollection(st, host, colID, !anyOn) },
				})
			}
			if grp.root != "" && host.OnOpenPath != nil {
				action.Button(c, p, action.ButtonSpec{
					Key: "ext-skill-group-dir-" + grp.id, Label: "打开目录",
					Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() { applyHubErr(st, host.OnOpenPath(grp.root)) },
				})
			}
		})
		extmarket.BuildCardGrid(c, "ext-skill-grid-"+grp.id, cols, len(grp.items), func(idx int) {
			buildSkillCard(c, p, st, host, grp.items[idx], warnedByPath[grp.items[idx].Path], lbl, ic, reduced)
		})
	})
}

func buildSkillPluginBundlesSection(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, cols int,
	bundles []skillDirGroup, lbl Labels, reduced bool,
) {
	ui.Column(c.Key("ext-skill-sec-plugins")).FillWidth().Children(func() {
		extmarket.BuildShelfHeader(c, p, "ext-skill-hd-plugins", "来自插件", len(bundles), "", false, nil)
		extmarket.BuildCardGrid(c, "ext-skill-grid-plugins", cols, len(bundles), func(idx int) {
			buildSkillBundleCard(c, p, st, host, bundles[idx], lbl, reduced)
		})
	})
}

func buildSkillBundleCard(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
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
	card := ui.Row(c.Key("ext-skill-bundle-"+grp.id)).FillWidth().FillHeight().MinHeight(92).
		Padding(theme.Space12, theme.Space12+2).Gap(theme.Space12).Radius(p.RCard).AlignItems(ui.Start)
	bg, border := extmarket.CardSurfaceColors(p, card.Hovered(), false)
	p.Hover(card.Background(bg).Border(1, border))

	card.Children(func() {
		extmarket.BuildEntryIcon(c, p, grp.title, st.Market.IconForEntryOrID(bundleID, bundleRoot, ""), 40, p.RBtn, dimmed)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).MinHeight(26).Children(func() {
				openBtn := ui.ButtonBase(c.Key("ext-skill-bundle-open-" + grp.id)).Grow(1).MinWidth(0).
					Cursor(ui.CursorPointer).Label(grp.title)
				openBtn.OnClick(func() { st.EnterCollection(colID) })
				titleCol := p.Ink
				if dimmed {
					titleCol = p.Ink.Alpha(0.55)
				}
				openBtn.Children(func() {
					ui.Text(c, grp.title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
						TextColor(titleCol).SingleLine().FillWidth()
				})
				ui.Box(c).Padding(1, theme.Space6).Radius(p.RXS).Background(p.Violet.Alpha(0.14)).Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprintf("%d 技能", len(grp.items))).FontSize(theme.FontLabel).TextColor(p.Violet).SingleLine()
				})
				form.Switch(c, p, "ext-skill-col-sw-"+colID, grp.title+" "+lbl.CollectionEnableAll, anyOn, reduced, func(next bool) {
					toggleCollection(st, host, colID, next)
				})
			})
			descCol := p.InkMuted
			if dimmed {
				descCol = p.InkMuted.Alpha(0.55)
			}
			ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.42).TextColor(descCol).MaxLines(2)
		})
	})
}

func buildSkillCard(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	sk skills.Skill, problems []skills.SkillDiagnostic, lbl Labels, ic Icons, reduced bool,
) {
	dimmed := !sk.Enabled
	card := ui.Row(c.Key("ext-skill-card-"+sk.Path)).FillWidth().FillHeight().MinHeight(92).
		Padding(theme.Space12, theme.Space12+2).Gap(theme.Space12).Radius(p.RCard).AlignItems(ui.Start)
	hovered := card.Hovered()
	bg, border := extmarket.CardSurfaceColors(p, hovered, false)
	p.Hover(card.Background(bg).Border(1, border))

	card.Children(func() {
		extmarket.BuildEntryIcon(c, p, sk.Name, st.Market.IconForEntryOrID("", filepath.Dir(sk.Path), ""), 40, p.RBtn, dimmed)

		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).MinHeight(26).Children(func() {
				titleCol := p.Ink
				if dimmed {
					titleCol = p.Ink.Alpha(0.55)
				}
				ui.Text(c, sk.Name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
					TextColor(titleCol).SingleLine().Grow(1).MinWidth(0)

				// 对齐 Electron .skl-card-actions：常态透明度 0 不吵眼，悬停平滑浮现且始终保留在焦点/可访问树中。
				actRow := ui.Row(c.Key("ext-skill-acts-" + sk.Path)).AlignItems(ui.Center).Gap(2).Shrink(0)
				actAlpha := float32(0)
				if hovered {
					actAlpha = 1
				}
				actRow.Opacity(actAlpha).Children(func() {
					if !sk.ReadOnly && (host.OnReadSkillFile != nil || host.OnSaveSkillFile != nil) {
						action.IconButton(c, p, action.IconSpec{
							Key: "ext-skill-edit-" + sk.Path, Icon: ic.Edit, Label: lbl.Edit + " " + sk.Name, Tooltip: lbl.Edit,
							Size: theme.HeightSM, IconSize: 13, Radius: p.RSM,
							OnClick: func() { openSkillEditor(st, host, sk) },
						})
					} else if host.OnOpenPath != nil {
						action.IconButton(c, p, action.IconSpec{
							Key: "ext-skill-open-" + sk.Path, Icon: ic.ExternalLink, Label: lbl.OpenExternal + " " + sk.Name, Tooltip: lbl.OpenExternal,
							Size: theme.HeightSM, IconSize: 13, Radius: p.RSM,
							OnClick: func() { applyHubErr(st, host.OnOpenPath(sk.Path)) },
						})
					}
					if !sk.ReadOnly && !sk.Builtin && sk.Scope != skills.SkillScopePlugin && sk.Scope != skills.SkillScopeMagpie {
						action.IconButton(c, p, action.IconSpec{
							Key: "ext-skill-trash-" + sk.Path, Icon: ic.Trash, Label: lbl.SkillTrashConfirm + " " + sk.Name,
							Tooltip: lbl.SkillTrashConfirm, Tone: action.IconToneDangerHover, Size: theme.HeightSM, IconSize: 13, Radius: p.RSM,
							OnClick: func() {
								st.ActionError = ""
								st.OpenTrashConfirm(sk)
							},
						})
					}
				})
				form.Switch(c, p, "ext-skill-sw-"+sk.Path, "启用技能 "+sk.Name, sk.Enabled, reduced, func(next bool) {
					if host.OnToggleSkill != nil {
						applyHubErr(st, host.OnToggleSkill(sk.Path, next))
					}
				})
			})

			if desc := strings.TrimSpace(sk.Description); desc != "" {
				descCol := p.InkMuted
				if dimmed {
					descCol = p.InkMuted.Alpha(0.55)
				}
				ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.42).TextColor(descCol).MaxLines(2)
			}

			if len(problems) > 0 || sk.ManualOnly {
				ui.Spacer(c).MinHeight(theme.Space4)
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					for _, prob := range problems {
						ui.Row(c).AlignItems(ui.Center).Gap(3).Tooltip(skillProblemText(prob)).Children(func() {
							ui.Icon(c, ic.Warning).Size(11.5, 11.5).TextColor(p.Warning).Shrink(0)
							ui.Text(c, shortProblemLabel(prob.Problem)).FontSize(theme.FontLabel).TextColor(p.Warning).SingleLine()
						})
					}
					if sk.ManualOnly {
						display.Badge(c, p, display.BadgeSpec{Text: lbl.SkillManualOnly, Tone: display.BadgeInfo})
					}
				})
			}
		})
	})
}

func buildSkillCollectionDrillView(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, cols int,
	allCols []skills.CollectionSummary, visible []skills.Skill, lbl Labels, ic Icons, reduced bool,
) {
	var target *skills.CollectionSummary
	for i := range allCols {
		if allCols[i].ID == st.DrillCollectionID {
			target = &allCols[i]
			break
		}
	}
	colSkills := stateext.SkillsInCollection(visible, st.DrillCollectionID)
	warnedByPath := indexWarnedDiagnostics(host.SkillResult.Diagnostics)

	ui.Row(c.Key("ext-skill-drill-bar")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		action.Button(c, p, action.ButtonSpec{
			Key: "ext-skill-drill-back", Label: lbl.Back, Icon: ic.ChevronLeft,
			Tone: action.ToneOutline, Size: action.SizeSM, OnClick: st.ExitCollection,
		})
		title := st.DrillCollectionID
		if target != nil && target.Label != "" {
			title = target.Label
		}
		ui.Text(c, title).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
		ui.Spacer(c)
		if target != nil {
			allOn := target.AllEnabled || (len(colSkills) > 0 && countEnabledSkills(colSkills) == len(colSkills))
			form.Switch(c, p, "ext-skill-drill-sw-"+target.ID, lbl.CollectionEnableAll, allOn, reduced, func(next bool) {
				toggleCollection(st, host, target.ID, next)
			})
		}
	})
	if len(colSkills) == 0 {
		buildSkillsEmptyBox(c, p, lbl.SkillsNoMatch, "该合集下暂无符合当前搜索条件的可见技能。", "")
		return
	}
	extmarket.BuildCardGrid(c, "ext-skill-drill-grid", cols, len(colSkills), func(idx int) {
		buildSkillCard(c, p, st, host, colSkills[idx], warnedByPath[colSkills[idx].Path], lbl, ic, reduced)
	})
}

func buildSkillsEmptyBox(c *ui.Context, p theme.Palette, title, subtitle, monoDir string) {
	ui.Column(c.Key("ext-skills-empty-box")).FillWidth().Padding(theme.Space32, theme.Space24).
		Gap(theme.Space8).AlignItems(ui.Center).Radius(p.RCard).Border(1, p.LineSoft).Children(func() {
		ui.Text(c, title).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(theme.FontSmall).TextColor(p.InkMuted)
		}
		if monoDir != "" {
			ui.Text(c, monoDir).Font("monospace").FontSize(theme.FontCaption).TextColor(p.InkFaint)
		}
	})
}

func partitionVisibleSkills(list []skills.Skill, personalDir string) (proj, personal, plugins, others []skillDirGroup) {
	cleanPersonal := ""
	if strings.TrimSpace(personalDir) != "" {
		cleanPersonal = filepath.Clean(personalDir)
	}
	indexOf := map[string]int{}
	add := func(dst *[]skillDirGroup, key, title, root string, sk skills.Skill) {
		if idx, ok := indexOf[key]; ok {
			(*dst)[idx].items = append((*dst)[idx].items, sk)
			return
		}
		indexOf[key] = len(*dst)
		*dst = append(*dst, skillDirGroup{id: key, title: title, root: root, items: []skills.Skill{sk}})
	}
	for _, sk := range list {
		switch {
		case sk.Scope == skills.SkillScopePlugin && sk.Plugin != nil:
			label := strings.TrimSpace(sk.Plugin.Label)
			if label == "" {
				label = sk.Plugin.CollectionID()
			}
			add(&plugins, "plg:"+sk.Plugin.CollectionID(), label, sk.Root, sk)
		case sk.Scope == skills.SkillScopeWorkspace:
			add(&proj, "ws:"+sk.Root, "项目技能", sk.Root, sk)
		case sk.Scope == skills.SkillScopeUser && (sk.Origin == skills.SkillOriginPlume || (cleanPersonal != "" && filepath.Clean(sk.Root) == cleanPersonal)):
			add(&personal, "per:"+sk.Root, "个人技能", sk.Root, sk)
		default:
			title := "其他目录"
			if sk.Scope == skills.SkillScopeMagpie {
				title = "Magpie 资源库"
			}
			add(&others, "oth:"+sk.Root, title, sk.Root, sk)
		}
	}
	return proj, personal, plugins, others
}

func openSkillEditor(st *stateext.HubState, host HubHost, sk skills.Skill) {
	content := sk.Content
	if host.OnReadSkillFile != nil {
		raw, err := host.OnReadSkillFile(sk.Path)
		if !applyHubErr(st, err) {
			return
		}
		content = raw
	}
	st.ActionError = ""
	st.OpenSkillEditor(sk, content)
}

func toggleCollection(st *stateext.HubState, host HubHost, collectionID string, enabled bool) {
	if host.OnToggleCollection != nil {
		applyHubErr(st, host.OnToggleCollection(collectionID, enabled))
	}
}

func countEnabledSkills(list []skills.Skill) int {
	cnt := 0
	for _, s := range list {
		if s.Enabled {
			cnt++
		}
	}
	return cnt
}
