// sidebar_row_style.go 桥接侧栏会话行与 SidebarRowStyleContributor 装饰插件：
// 负责汇总会话状态快照、渲染语义计时胶囊与尾部组件，并把外框底色、描边与悬停反馈应用到行容器。
package rail

import (
	"time"

	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sidebarRowTitleColor(dec stateplugins.SidebarRowDecoration, p theme.Palette) ui.Color {
	if dec.Active && dec.TitleColor != (ui.Color{}) {
		return dec.TitleColor
	}
	return p.Ink
}

func (a *view) buildSidebarRowTrailing(
	c *ui.Context,
	rowKey string,
	summary session.Summary,
	opts sessionRowOpts,
	selected, collapsed bool,
	dec stateplugins.SidebarRowDecoration,
	reduced bool,
	now time.Time,
	p theme.Palette,
	m locales.Messages,
) {
	if len(opts.children) > 0 && collapsed {
		sidebarsess.BuildThreadFoldedBadge(a.App, a.host.Sessions, c, opts.children, p, reduced)
	}
	if dec.Active && dec.Pill != nil {
		buildSidebarRowPill(c, rowKey, *dec.Pill, p)
	}
	if (!dec.Active || !dec.HideDefaultBadges) && a.RT != nil && a.RT.Plugins != nil {
		if badges := a.RT.Plugins.SidebarBadges(sidebarsess.SidebarSessionReq(a.App, summary, false), p, m); len(badges) > 0 {
			sidebarsess.BuildSidebarBadges(c, rowKey, badges, p)
		}
	}
	if dec.Active && dec.TrailingWidget != nil {
		dec.TrailingWidget(c, p, reduced)
	}
	showDraft := !selected && a.HasSessionDraft(summary.ID)
	if showDraft {
		tip := m.SidebarStatusDraft()
		ui.Box(c.Key(rowKey+"-draft")).Size(14, 14).Shrink(0).Center().Label(tip).Tooltip(tip).Children(func() {
			ui.Icon(c, icons.PenLine).Size(13, 13).TextColor(p.InkMuted)
		})
	} else if (!dec.Active || !dec.HideUpdatedAt) && summary.UpdatedAt > 0 {
		at := time.UnixMilli(summary.UpdatedAt)
		ui.Text(c, kit.SessionAgeFor(m, at, now)).FontSize(12).TextColor(p.InkMuted).SingleLine().Shrink(0).Tooltip(sidebarsess.SessionExactTime(at))
	}
}

func (a *view) resolveSidebarRowDecoration(
	c *ui.Context,
	summary session.Summary,
	opts sessionRowOpts,
	selected, hovered, pressed, reveal, reduced bool,
	now time.Time,
	p theme.Palette,
	m locales.Messages,
) stateplugins.SidebarRowDecoration {
	if a.RT == nil || a.RT.Plugins == nil {
		return stateplugins.SidebarRowDecoration{}
	}
	rollup := sidebarsess.SessionStatusRollup(a.App, a.host.Sessions, summary.ID)
	status := mapRollupToRowStatus(rollup, selected)
	dec := a.RT.Plugins.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID:       summary.ID,
		ParentID:        summary.ParentID(),
		ProjectID:       summary.ProjectID,
		Title:           summary.Title,
		Status:          status,
		ActiveRunCount:  rollup.ActiveRunCount,
		BackgroundCount: rollup.BackgroundCount,
		WaitingCount:    rollup.WaitingCount,
		Selected:        selected,
		Visible:         selected,
		Hovered:         hovered,
		Pressed:         pressed,
		RevealActions:   reveal,
		Nested:          opts.nested,
		Pinned:          summary.Pinned,
		Unread:          summary.Unread,
		HasChildren:     len(opts.children) > 0,
		ReducedMotion:   reduced,
		Now:             now,
	}, p, m)
	if dec.Active && dec.RefreshAfter > 0 {
		c.After(dec.RefreshAfter)
	}
	return dec
}

func mapRollupToRowStatus(rollup sidebarsess.SessionRollupStatus, visible bool) stateplugins.SidebarRowStatus {
	switch {
	case rollup.WaitingCount > 0:
		return stateplugins.SidebarRowApproval
	case rollup.RunningCount > 0:
		return stateplugins.SidebarRowRunning
	case !visible && rollup.HasFailed:
		return stateplugins.SidebarRowFailed
	case !visible && rollup.HasDone:
		return stateplugins.SidebarRowDone
	default:
		return stateplugins.SidebarRowIdle
	}
}

func buildSidebarRowPill(c *ui.Context, rowKey string, pill stateplugins.SidebarRowPill, p theme.Palette) {
	if pill.Text == "" && pill.Icon == nil {
		return
	}
	fg := pill.TextColor
	if fg == (ui.Color{}) {
		fg = p.InkMuted
	}
	bg := pill.BgColor
	if bg == (ui.Color{}) {
		bg = fg.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix))
	}
	badge := ui.Row(c.Key(rowKey+"-style-pill")).Height(20).Padding(0, 7).Radius(p.RPill).Shrink(0).
		AlignItems(ui.Center).Gap(4).Background(bg)
	if pill.BorderColor.A > 0 {
		badge.Border(1, pill.BorderColor)
	}
	if pill.Tooltip != "" {
		badge.Tooltip(pill.Tooltip)
	}
	badge.Children(func() {
		if pill.Icon != nil {
			ui.Icon(c, pill.Icon).Size(10, 10).TextColor(fg).Shrink(0)
		}
		if pill.Text != "" {
			txt := ui.Text(c, pill.Text).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
			if pill.Mono {
				txt.Font("monospace")
			}
		}
	})
}

func applySidebarRowShellStyle(
	shell ui.Element,
	dec stateplugins.SidebarRowDecoration,
	selected, reveal, pressed bool,
	p theme.Palette,
) {
	if !dec.Active {
		background := ui.Transparent
		if pressed {
			background = p.Elevated
		} else if selected || reveal {
			background = p.CardHover
		}
		p.Hover(shell.Background(background))
		return
	}
	if dec.Radius > 0 {
		shell.Radius(dec.Radius)
	}
	bg := ui.Transparent
	if dec.HasBackground {
		bg = dec.Background
	}
	switch {
	case pressed:
		if bg.A > 0 {
			bg = bg.MixOklab(p.Ink, theme.Lerp(0.08, 0.12, p.DarkMix))
		} else {
			bg = p.Elevated
		}
	case reveal:
		if bg.A > 0 {
			bg = bg.MixOklab(p.Ink, theme.Lerp(0.04, 0.07, p.DarkMix))
		} else {
			bg = p.CardHover
		}
	case selected && bg.A == 0:
		bg = p.CardHover
	}
	if dec.BorderWidth > 0 && dec.BorderColor.A > 0 {
		borderCol := dec.BorderColor
		if selected || reveal {
			borderCol = borderCol.MixOklab(p.Ink, theme.Lerp(0.08, 0.10, p.DarkMix))
		}
		shell.Border(dec.BorderWidth, borderCol)
	}
	p.Hover(shell.Background(bg))
}
