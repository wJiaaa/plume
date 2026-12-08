// sidebar_project_card.go 渲染侧栏项目悬停详情卡（项目名、会话数与全部源文件夹路径）。
package sessions

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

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

func hoverCardEnterTransition() motion.Spec {
	return motion.Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong},
			Opacity:   true,
			Pose:      true,
		},
		Enter:    s.Of(s.X(-4), s.Opacity(0)),
		HasEnter: true,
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
	proj project.Project,
	count int,
	anchor ui.Rect,
	leaving, reduced bool,
	topInset float32,
	p theme.Palette,
) {
	c := ui.Current()
	m := locales.In(c.Locale())
	folders := uniqueProjectFolders(proj)
	winSz := c.Size().Get()
	estH := a.SessionList.HoverCard.MeasuredH
	if estH <= 0 {
		estH = float32(72 + len(folders)*20)
	}
	x, y := computeHoverCardPosition(anchor, projectCardMaxWidth, estH, winSz.Width, winSz.Height, topInset)

	ui.Overlay(func() {
		attrs := []s.Attr{
			s.Position(s.Absolute), s.Left(x), s.Top(y),
			s.MinWidth(projectCardMinWidth), s.MaxWidth(projectCardMaxWidth),
			s.Padding(10, 12), s.Radius(p.RCard), s.Background(p.Float),
			s.BorderWidth(1), s.BorderColor(p.LineFloat), s.Overflow(s.Clip),
		}
		if leaving {
			attrs = append(attrs, s.Opacity(0))
		}
		card := ui.Column().Key("sidebar-project-card-" + proj.ID).Style(attrs...).IgnoreInput(true)
		p.ApplyPopoverShadow(card)
		if !reduced {
			p.Motion(card, hoverCardEnterTransition())
		}
		ui.Watch(card.Size().Get, func(sz, _ ui.Size) {
			if sz.Height > 0 {
				a.SessionList.HoverCard.MeasuredH = sz.Height
			}
		})

		card.Children(func() {
			ui.Text(proj.Name).Style(s.FontSize(14), s.TextColor(p.Ink), s.SingleLine(true))
			ui.Row().Style(s.Margin(4, 0, 0, 0), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.MessageSquare).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
				ui.Text(m.ProjectCardChats(count)).Style(s.FontSize(13), s.TextColor(p.InkMuted), s.SingleLine(true))
			})
			if len(folders) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Margin(8, 0, 0, 0), s.Gap(4)).Children(func() {
					for _, dir := range folders {
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start)).Children(func() {
							ui.Box().Style(s.Padding(3, 0, 0, 0), s.NoShrink(true)).Children(func() {
								ui.Icon(icons.Folder).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint))
							})
							ui.Text(dir).Style(s.FontSize(13), s.LineHeight(1.35), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
						})
					}
				})
			}
		})
	})
}
