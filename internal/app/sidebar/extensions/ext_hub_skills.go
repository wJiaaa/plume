// ext_hub_skills.go 渲染扩展中心「技能」子页主体：诊断横幅、按合集卡片分组、合集下钻、
// 整组/单条启停开关、内置技能常驻隐藏以及单条编辑与移至废纸篓入口。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func buildSkillsTab(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons, reduced bool) {
	buildSkillDiagnosticsBanner(c, p, host.SkillResult.Diagnostics, ic)

	allVisible := stateext.VisibleSkills(host.SkillResult, "")
	visible := stateext.VisibleSkills(host.SkillResult, st.SkillsQuery)
	cols := stateext.VisibleCollections(host.SkillResult, st.SkillsQuery)
	conflicts := stateext.VisibleConflicts(host.SkillResult.Conflicts, st.SkillsQuery)

	if st.DrillCollectionID != "" {
		buildSkillCollectionDrillView(c, p, st, host, cols, visible, lbl, ic, reduced)
		return
	}

	if len(allVisible) == 0 && len(conflicts) == 0 {
		feedback.EmptyState(c, p, feedback.EmptySpec{
			Key: "ext-skills-empty", Icon: ic.Skills, Title: "暂无已安装技能", Subtitle: lbl.SkillsEmpty,
		})
		return
	}
	if len(visible) == 0 && len(conflicts) == 0 {
		feedback.EmptyState(c, p, feedback.EmptySpec{
			Key: "ext-skills-nomatch", Icon: ic.Search, Title: lbl.SkillsNoMatch,
			Subtitle: fmt.Sprintf("搜索关键词：%q", strings.TrimSpace(st.SkillsQuery)),
		})
		return
	}

	renderedPaths := make(map[string]bool, len(visible))
	for _, col := range cols {
		colSkills := stateext.SkillsInCollection(visible, col.ID)
		if len(colSkills) == 0 && strings.TrimSpace(st.SkillsQuery) != "" {
			continue
		}
		for _, s := range colSkills {
			renderedPaths[s.Path] = true
		}
		buildSkillCollectionCard(c, p, st, host, col, colSkills, lbl, ic, reduced)
	}

	var ungrouped []skills.Skill
	for _, s := range visible {
		if !renderedPaths[s.Path] {
			ungrouped = append(ungrouped, s)
		}
	}
	if len(ungrouped) > 0 {
		enabledCnt := countEnabledSkills(ungrouped)
		fallbackCol := skills.CollectionSummary{
			ID: "ungrouped", Label: "其他已安装技能",
			Total: len(ungrouped), EnabledCnt: enabledCnt, AllEnabled: enabledCnt == len(ungrouped),
		}
		buildSkillCollectionCard(c, p, st, host, fallbackCol, ungrouped, lbl, ic, reduced)
	}

	if len(conflicts) > 0 {
		buildSkillConflictsSection(c, p, st, host, conflicts, lbl, ic)
	}
}

func buildSkillDiagnosticsBanner(c *ui.Context, p theme.Palette, diags []skills.SkillDiagnostic, ic Icons) {
	errCnt, warnCnt := 0, 0
	for _, d := range diags {
		if d.Problem == skills.SkillProblemShadowed {
			continue
		}
		if d.Warning {
			warnCnt++
		} else {
			errCnt++
		}
	}
	if errCnt == 0 && warnCnt == 0 {
		return
	}
	tone, icon := feedback.BannerWarning, ic.Warning
	if errCnt > 0 {
		tone, icon = feedback.BannerDanger, ic.Alert
	}
	feedback.Banner(c, p, feedback.BannerSpec{
		Key: "ext-skills-diag-banner", Tone: tone, Icon: icon,
		Detail: fmt.Sprintf("检测到 %d 条技能加载错误、%d 条描述规范告警，请检查对应 SKILL.md。", errCnt, warnCnt),
	})
}

func buildSkillCollectionDrillView(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	cols []skills.CollectionSummary, visible []skills.Skill, lbl Labels, ic Icons, reduced bool,
) {
	var target *skills.CollectionSummary
	for i := range cols {
		if cols[i].ID == st.DrillCollectionID {
			target = &cols[i]
			break
		}
	}
	colSkills := stateext.SkillsInCollection(visible, st.DrillCollectionID)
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
		feedback.EmptyState(c, p, feedback.EmptySpec{
			Key: "ext-skill-drill-empty", Icon: ic.Skills, Title: lbl.SkillsNoMatch, Subtitle: "该合集下暂无符合当前搜索条件的可见技能。",
		})
		return
	}
	ui.Column(c.Key("ext-skill-drill-list")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		for i, sk := range colSkills {
			buildSkillRow(c, p, st, host, sk, i > 0, lbl, ic, reduced)
		}
	})
}

func buildSkillCollectionCard(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	col skills.CollectionSummary, items []skills.Skill, lbl Labels, ic Icons, reduced bool,
) {
	expanded := st.IsCollectionExpanded(col.ID)
	enabledCnt, total := countEnabledSkills(items), len(items)
	if total == 0 {
		total, enabledCnt = col.Total, col.EnabledCnt
	}
	allOn := total > 0 && enabledCnt == total
	title := strings.TrimSpace(col.Label)
	if title == "" {
		title = col.ID
	}

	ui.Column(c.Key("ext-skill-col-"+col.ID)).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		ui.Row(c.Key("ext-skill-col-head-"+col.ID)).FillWidth().
			Padding(theme.Space10, theme.Space12).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			toggleBtn := ui.ButtonBase(c.Key("ext-skill-col-exp-"+col.ID)).Grow(1).MinWidth(0).
				Padding(theme.Space2, theme.Space4).Radius(p.RSM).Cursor(ui.CursorPointer).
				Label(title).Expanded(expanded)
			bg := ui.Transparent
			if toggleBtn.Hovered() {
				bg = p.CardHover
			}
			p.Hover(toggleBtn.Background(bg))
			toggleBtn.OnClick(func() { st.ToggleCollectionExpanded(col.ID) })
			toggleBtn.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).MinWidth(0).Children(func() {
					rot := float32(0)
					if expanded {
						rot = 90
					}
					ui.Icon(c, ic.Chevron).Size(13, 13).TextColor(p.InkMuted).Rotate(rot).Shrink(0)
					ui.Text(c, title).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine()
					display.Badge(c, p, display.BadgeSpec{Text: fmt.Sprintf("%d/%d", enabledCnt, total), Tone: display.BadgeNeutral})
					if col.ReadOnly {
						display.Badge(c, p, display.BadgeSpec{Text: lbl.ReadOnly, Tone: display.BadgeNeutral, Outlined: true})
					}
					if col.Root != "" {
						ui.Text(c, shortPath(col.Root)).Font("monospace").FontSize(theme.FontCaption).
							TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
					}
				})
			})
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-skill-col-drill-" + col.ID, Label: "详情", Tone: action.ToneGhost, Size: action.SizeSM,
				OnClick: func() { st.EnterCollection(col.ID) },
			})
			form.Switch(c, p, "ext-skill-col-sw-"+col.ID, title+" "+lbl.CollectionEnableAll, allOn, reduced, func(next bool) {
				toggleCollection(st, host, col.ID, next)
			})
		})

		if expanded && len(items) > 0 {
			ui.Column(c.Key("ext-skill-col-body-" + col.ID)).FillWidth().Children(func() {
				for _, sk := range items {
					buildSkillRow(c, p, st, host, sk, true, lbl, ic, reduced)
				}
			})
		}
	})
}

func buildSkillRow(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	sk skills.Skill, topDivider bool, lbl Labels, ic Icons, reduced bool,
) {
	row := ui.Row(c.Key("ext-skill-row-"+sk.Path)).FillWidth().
		Padding(theme.Space10, theme.Space12).AlignItems(ui.Center).Gap(theme.Space10)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, sk.Name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
				display.Badge(c, p, display.BadgeSpec{Text: scopeLabelSkill(sk.Scope, sk.Origin), Tone: display.BadgeNeutral})
				if sk.ManualOnly {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.SkillManualOnly, Tone: display.BadgeInfo})
				}
			})
			if desc := strings.TrimSpace(sk.Description); desc != "" {
				ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
			}
			ui.Text(c, sk.Path).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
		})

		if !sk.ReadOnly && (host.OnReadSkillFile != nil || host.OnSaveSkillFile != nil) {
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-skill-edit-" + sk.Path, Icon: ic.Edit, Label: lbl.Edit + " " + sk.Name, Tooltip: lbl.Edit,
				Size: theme.HeightMD, IconSize: 13.5,
				OnClick: func() {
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
				},
			})
		}

		if !sk.ReadOnly && !sk.Builtin && sk.Scope != skills.SkillScopePlugin && sk.Scope != skills.SkillScopeMagpie {
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-skill-trash-" + sk.Path, Icon: ic.Trash, Label: lbl.SkillTrashConfirm + " " + sk.Name,
				Tooltip: lbl.SkillTrashConfirm, Tone: action.IconToneDangerHover, Size: theme.HeightMD, IconSize: 13.5,
				OnClick: func() {
					st.ActionError = ""
					st.OpenTrashConfirm(sk)
				},
			})
		}

		form.Switch(c, p, "ext-skill-sw-"+sk.Path, "启用技能 "+sk.Name, sk.Enabled, reduced, func(next bool) {
			if host.OnToggleSkill != nil {
				applyHubErr(st, host.OnToggleSkill(sk.Path, next))
			}
		})
	})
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
