// ext_hub_skill_conflicts.go 渲染 Electron 1:1 风格的底部虚线框同名技能遮蔽折叠区、
// 优胜来源 vs 被遮蔽来源逐行差异视图与一键「改用那个」，并集中托管技能诊断文案映射。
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

func buildSkillDiagnosticNotices(c *ui.Context, p theme.Palette, st *stateext.HubState, diags []skills.SkillDiagnostic, ic Icons) {
	var failed, warned []skills.SkillDiagnostic
	failedFiles, warnedFiles := map[string]bool{}, map[string]bool{}
	for _, d := range diags {
		if d.Problem == skills.SkillProblemShadowed {
			continue
		}
		if d.Warning {
			warned = append(warned, d)
			warnedFiles[d.Path] = true
		} else {
			failed = append(failed, d)
			failedFiles[d.Path] = true
		}
	}
	if len(failed) > 0 {
		buildExpandableDiagNotice(
			c, p, "ext-skills-diag-failed", p.Danger, ic.Alert,
			fmt.Sprintf("%d 个技能加载失败，已跳过", len(failedFiles)),
			failed, &st.Market.DiagFailedOpen,
		)
	}
	if len(warned) > 0 {
		buildExpandableDiagNotice(
			c, p, "ext-skills-diag-warn", p.Warning, ic.Warning,
			fmt.Sprintf("%d 个技能有描述规范提示", len(warnedFiles)),
			warned, &st.Market.DiagWarnOpen,
		)
	}
}

func buildExpandableDiagNotice(
	c *ui.Context, p theme.Palette, key string, tone ui.Color, icon *ui.SVG,
	title string, items []skills.SkillDiagnostic, open *bool,
) {
	toggleLbl := "查看"
	if *open {
		toggleLbl = "收起"
	}
	ui.Column(c.Key(key)).FillWidth().Padding(theme.Space6, theme.Space8, theme.Space6, theme.Space12).
		Gap(theme.Space4).Radius(p.RBtn).Background(tone.Alpha(0.09)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icon).Size(14, 14).TextColor(tone).Shrink(0)
			ui.Text(c, title).FontSize(theme.FontSmall).TextColor(p.InkMuted).Grow(1).MinWidth(0)
			action.Button(c, p, action.ButtonSpec{
				Key: key + "-toggle", Label: toggleLbl, Tone: action.ToneGhost, Size: action.SizeSM,
				OnClick: func() { *open = !*open },
			})
		})
		if *open {
			for i, d := range items {
				ui.Row(c.Key(fmt.Sprintf("%s-item-%d", key, i))).FillWidth().Padding(2, 0, 2, 22).Children(func() {
					ui.Text(c, fmt.Sprintf("%s — %s", d.Path, skillProblemText(d))).
						FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
				})
			}
		}
	})
}

func buildSkillConflictsSection(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	conflicts []skills.ConflictGroup, lbl Labels, ic Icons,
) {
	dashCol := p.Line.Alpha(theme.Lerp(0.85, 0.95, p.DarkMix))
	open := st.Market.ConflictsOpen || st.DiffConflict != nil

	box := ui.Column(c.Key("ext-skill-conflicts")).FillWidth().
		Padding(theme.Space4, theme.Space16).Gap(theme.Space10).Radius(p.RCard)
	if open {
		box.Padding(theme.Space4, theme.Space16, theme.Space12, theme.Space16)
	}
	box.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		drawDashedBorder(painter, r, dashCol, 6, 4, 1)
	})
	box.Children(func() {
		headBtn := ui.ButtonBase(c.Key("ext-skill-conflicts-head")).FillWidth().Height(38).
			Cursor(ui.CursorPointer).Label(lbl.ConflictSection)
		headBtn.OnClick(func() {
			if st.DiffConflict != nil {
				st.CloseConflictDiff()
				st.Market.ConflictsOpen = false
				return
			}
			st.Market.ConflictsOpen = !st.Market.ConflictsOpen
		})
		headBtn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				rot := float32(0)
				if open {
					rot = 90
				}
				ui.Icon(c, ic.Chevron).Size(13, 13).TextColor(p.InkMuted).Rotate(rot).Shrink(0)
				ui.Text(c, fmt.Sprintf("%d 组%s", len(conflicts), lbl.ConflictSection)).
					FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
			})
		})
		if open {
			for _, grp := range conflicts {
				buildShadowedConflictCard(c, p, st, host, grp, lbl)
			}
		}
	})
}

// buildShadowedConflictCard 渲染单组同名遮蔽技能对比行，支持展开逐行 diff 并一键「改用那个」。
func buildShadowedConflictCard(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	grp skills.ConflictGroup, lbl Labels,
) {
	ui.Column(c.Key("ext-conflict-card-"+grp.Name)).FillWidth().
		Padding(theme.Space10, theme.Space12).Gap(theme.Space8).
		Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, grp.Name).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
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
	if r.W <= 0 || r.H <= 0 || dash <= 0 {
		return
	}
	step := dash + gap
	for x := r.X + 6; x < r.X+r.W-6; x += step {
		w := min(dash, r.X+r.W-6-x)
		painter.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: stroke}, col, 0)
		painter.Fill(ui.Rect{X: x, Y: r.Y + r.H - stroke, W: w, H: stroke}, col, 0)
	}
	for y := r.Y + 6; y < r.Y+r.H-6; y += step {
		h := min(dash, r.Y+r.H-6-y)
		painter.Fill(ui.Rect{X: r.X, Y: y, W: stroke, H: h}, col, 0)
		painter.Fill(ui.Rect{X: r.X + r.W - stroke, Y: y, W: stroke, H: h}, col, 0)
	}
}

func indexWarnedDiagnostics(diags []skills.SkillDiagnostic) map[string][]skills.SkillDiagnostic {
	out := map[string][]skills.SkillDiagnostic{}
	for _, d := range diags {
		if d.Warning {
			out[d.Path] = append(out[d.Path], d)
		}
	}
	return out
}

func skillProblemText(d skills.SkillDiagnostic) string {
	switch d.Problem {
	case skills.SkillProblemUnclosed:
		return "Frontmatter 缺少闭合 --- 分隔线"
	case skills.SkillProblemInvalidYAML:
		return "Frontmatter YAML 解析失败：" + d.Detail
	case skills.SkillProblemNoDescription:
		return "缺少必填的 description 字段"
	case skills.SkillProblemLongDescription:
		return "description 长度超过 1024 字符上限"
	case skills.SkillProblemShortDescription:
		return "description 少于 40 字符（建议写明触发场景）"
	case skills.SkillProblemBadName:
		return "技能名称格式不合法：" + d.Detail
	case skills.SkillProblemSymlink:
		return "检测到符号链接，已出于安全原因跳过"
	case skills.SkillProblemUnreadable:
		return "无法读取文件：" + d.Detail
	default:
		if d.Detail != "" {
			return d.Detail
		}
		return string(d.Problem)
	}
}

func shortProblemLabel(p skills.SkillProblem) string {
	switch p {
	case skills.SkillProblemShortDescription:
		return "描述偏短"
	case skills.SkillProblemLongDescription:
		return "描述超长"
	default:
		return "规范提示"
	}
}
