// ext_hub_skill_conflicts.go 渲染同名技能冲突的虚线框遮蔽对比卡片、
// 优胜来源 vs 被遮蔽来源逐行差异视图与一键「改用那个」覆写优胜者动作。
package extensions

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func buildSkillConflictsSection(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	conflicts []skills.ConflictGroup, lbl Labels, ic Icons,
) {
	ui.Column(c.Key("ext-skill-conflicts")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Icon(c, ic.Compare).Size(14, 14).TextColor(p.Warning).Shrink(0)
			ui.Text(c, lbl.ConflictSection).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			display.Badge(c, p, display.BadgeSpec{
				Text: fmt.Sprintf("%d 组冲突", len(conflicts)),
				Tone: display.BadgeWarning,
			})
		})
		for _, grp := range conflicts {
			buildShadowedConflictCard(c, p, st, host, grp, lbl)
		}
	})
}

// buildShadowedConflictCard 渲染同名遮蔽技能的虚线框对比卡片，支持展开逐行 diff 并一键「改用那个」。
func buildShadowedConflictCard(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	grp skills.ConflictGroup, lbl Labels,
) {
	dashCol := p.Warning.Alpha(theme.Lerp(0.45, 0.58, p.DarkMix))
	card := ui.Column(c.Key("ext-conflict-card-" + grp.Name)).FillWidth().
		Padding(theme.Space12).Gap(theme.Space8).Radius(p.RCard).Background(p.Card)
	card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		drawDashedBorder(painter, r, dashCol, 6, 4, 1.2)
	})
	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, grp.Name).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			display.Badge(c, p, display.BadgeSpec{Text: lbl.ConflictWinner, Tone: display.BadgeSuccess, Dot: true})
			ui.Text(c, scopeLabelSkill(grp.Winner.Scope, grp.Winner.Origin)).FontSize(theme.FontCaption).
				FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ui.Text(c, grp.Winner.Path).Font("monospace").FontSize(theme.FontLabel).
				TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
		})

		for _, sh := range grp.Shadowed {
			shadowed := sh
			diffOpen := st.DiffConflict != nil &&
				st.DiffConflict.SkillName == grp.Name &&
				st.DiffConflict.Shadowed.Path == shadowed.Path

			ui.Column(c.Key("ext-conflict-sh-"+shadowed.Path)).FillWidth().
				Padding(theme.Space8, theme.Space10).Gap(theme.Space6).
				Radius(p.RBtn).Background(p.Input).Border(1, p.LineSoft).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.ConflictShadowed, Tone: display.BadgeWarning})
					ui.Text(c, scopeLabelSkill(shadowed.Scope, shadowed.Origin)).FontSize(theme.FontCaption).
						FontWeight(theme.WeightMedium).TextColor(p.Ink)
					ui.Text(c, shadowed.Path).Font("monospace").FontSize(theme.FontLabel).
						TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)

					diffLbl := lbl.ConflictDiffBtn
					if diffOpen {
						diffLbl = lbl.ConflictHideDiff
					}
					action.Button(c, p, action.ButtonSpec{
						Key: "ext-conflict-diff-" + shadowed.Path, Label: diffLbl,
						Tone: action.ToneOutline, Size: action.SizeSM,
						OnClick: func() {
							if diffOpen {
								st.CloseConflictDiff()
								return
							}
							diffFn := host.OnDiffSkills
							if diffFn == nil {
								diffFn = skills.DiffSkillFiles
							}
							lines, err := diffFn(grp.Winner.Path, shadowed.Path)
							errText := ""
							if err != nil {
								errText = err.Error()
							}
							st.OpenConflictDiff(grp, shadowed, lines, errText)
						},
					})

					action.Button(c, p, action.ButtonSpec{
						Key: "ext-conflict-use-" + shadowed.Path, Label: lbl.ConflictUseThat,
						Tone: action.TonePrimary, Size: action.SizeSM,
						OnClick: func() {
							if host.OnSetPreferred == nil {
								return
							}
							if !applyHubErr(st, host.OnSetPreferred(grp.Name, shadowed.Path)) {
								return
							}
							st.ActionNotice = fmt.Sprintf("已将技能 %q 切换为来源 %s", grp.Name, shortPath(shadowed.Path))
							st.CloseConflictDiff()
						},
					})
				})

				if diffOpen {
					buildConflictDiffLines(c, p, st.DiffConflict)
				}
			})
		}
	})
}

func buildConflictDiffLines(c *ui.Context, p theme.Palette, diff *stateext.SkillConflictDiffState) {
	if diff == nil {
		return
	}
	if diff.LoadError != "" {
		ui.Text(c, "读取对比内容失败："+diff.LoadError).FontSize(theme.FontCaption).TextColor(p.Danger)
		return
	}
	ui.Column(c.Key("ext-conflict-diff-box-"+diff.Shadowed.Path)).FillWidth().
		Padding(theme.Space6, theme.Space8).Gap(theme.Space2).
		Radius(p.RSM).Background(p.CodeBg).Border(1, p.LineSoft).Children(func() {
		if len(diff.Lines) == 0 {
			ui.Text(c, "两份 SKILL.md 内容完全一致。").FontSize(theme.FontCaption).TextColor(p.InkMuted)
			return
		}
		limit := min(len(diff.Lines), 60)
		for i := range limit {
			ln := diff.Lines[i]
			prefix, bg, fg := " ", ui.Transparent, p.InkMuted
			switch ln.Op {
			case '-':
				prefix = "-"
				bg = p.Danger.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix))
				fg = p.Danger
			case '+':
				prefix = "+"
				bg = p.Ok.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix))
				fg = p.Ok
			}
			ui.Row(c).FillWidth().Padding(1, theme.Space4).Radius(p.RXS).Background(bg).Children(func() {
				ui.Text(c, prefix+" "+ln.Text).Font("monospace").FontSize(theme.FontLabel).
					LineHeight(1.35).TextColor(fg)
			})
		}
		if len(diff.Lines) > limit {
			ui.Text(c, fmt.Sprintf("… 还有 %d 行差异未展开", len(diff.Lines)-limit)).
				FontSize(theme.FontLabel).TextColor(p.InkFaint)
		}
	})
}

func drawDashedBorder(painter *ui.Painter, r ui.Rect, col ui.Color, dash, gap, stroke float32) {
	step := dash + gap
	if step <= 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	for x := r.X + 4; x < r.X+r.W-4; x += step {
		w := min(dash, r.X+r.W-4-x)
		painter.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: stroke}, col, 0)
		painter.Fill(ui.Rect{X: x, Y: r.Y + r.H - stroke, W: w, H: stroke}, col, 0)
	}
	for y := r.Y + 4; y < r.Y+r.H-4; y += step {
		h := min(dash, r.Y+r.H-4-y)
		painter.Fill(ui.Rect{X: r.X, Y: y, W: stroke, H: h}, col, 0)
		painter.Fill(ui.Rect{X: r.X + r.W - stroke, Y: y, W: stroke, H: h}, col, 0)
	}
}
