// sidebar_project_card.go 渲染侧栏项目悬停详情卡（项目名、会话数与全部源文件夹路径）。
package sessions

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/anim"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	projectCardMinWidth = float32(220)
	projectCardMaxWidth = float32(340)
)

func computeHoverCardPosition(anchor ui.Rect, cardW, cardH, winW, winH, topInset float32) (x, y float32) {
	right := anchor.X + anchor.W + HoverCardGap
	left := right
	if winW > 0 && right+cardW > winW-HoverCardGap {
		left = anchor.X - HoverCardGap - cardW
	}
	x = max(HoverCardGap, left)
	minTop := max(HoverCardGap, topInset+HoverCardGap)
	desired := max(minTop, anchor.Y-6)
	if winH > 0 && cardH > 0 {
		maxTop := max(minTop, winH-cardH-HoverCardGap)
		y = min(desired, maxTop)
	} else {
		y = desired
	}
	return x, y
}

func hoverCardEnterTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseOutStrong,
		Enter:    &ui.Motion{X: -4, Opacity: 0},
	}
}

func uniqueProjectFolders(proj project.Project) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(proj.Folders)+1)
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		out = append(out, dir)
	}
	add(proj.Path)
	for _, f := range proj.Folders {
		add(f)
	}
	return out
}

// buildProjectHoverCard 渲染对齐旧版 ProjectCard.tsx 的项目悬停卡，不挂嵌套 Tooltip。
func (a *view) buildProjectHoverCard(
	c *ui.Context,
	proj project.Project,
	count int,
	anchor ui.Rect,
	leaving, reduced bool,
	topInset float32,
	p theme.Palette,
) {
	m := locales.In(c.Locale())
	folders := uniqueProjectFolders(proj)
	winW, winH := c.Size()
	estH := a.SessionList.HoverCard.MeasuredH
	if estH <= 0 {
		estH = float32(72 + len(folders)*20)
	}
	x, y := computeHoverCardPosition(anchor, projectCardMaxWidth, estH, winW, winH, topInset)

	ui.Overlay(c, func() {
		card := ui.Column(c.Key("sidebar-project-card-"+proj.ID)).Absolute().Left(x).Top(y).
			MinWidth(projectCardMinWidth).MaxWidth(projectCardMaxWidth).Padding(10, 12).
			Radius(p.RCard).Background(p.Float).Border(1, p.LineFloat).Clip().IgnoreInput(true)
		p.ApplyPopoverShadow(card)
		p.Motion(card, hoverCardEnterTransition())
		targetOpacity := float32(1)
		if leaving {
			targetOpacity = 0
		}
		alpha := anim.AnimateToOrJump(card, "card-alpha", targetOpacity, ui.Animation{
			Duration: HoverCardLeaveDuration,
			Ease:     motion.EaseOutStrong,
		}, reduced)
		if alpha < 1 {
			card.Opacity(alpha)
		}
		if b := card.Bounds(); b.H > 0 {
			a.SessionList.HoverCard.MeasuredH = b.H
		}

		card.Children(func() {
			ui.Text(c, proj.Name).FontSize(14).TextColor(p.Ink).SingleLine()
			ui.Row(c).Margin(4, 0, 0, 0).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.MessageSquare).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, m.ProjectCardChats(count)).FontSize(13).TextColor(p.InkMuted).SingleLine()
			})
			if len(folders) > 0 {
				ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Gap(4).Children(func() {
					for _, dir := range folders {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Start).Children(func() {
							ui.Box(c).Padding(3, 0, 0, 0).Shrink(0).Children(func() {
								ui.Icon(c, icons.Folder).Size(12, 12).TextColor(p.InkFaint)
							})
							ui.Text(c, dir).FontSize(13).LineHeight(1.35).TextColor(p.InkMuted).Grow(1).MinWidth(0)
						})
					}
				})
			}
		})
	})
}
