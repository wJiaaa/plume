// sidebar_row_style.go 桥接侧栏会话行与 SidebarRowStyleContributor 装饰插件：
// 负责汇总会话状态快照、渲染语义计时胶囊、未发送草稿图标与尾部组件，并计算外框底色、描边与悬停反馈属性。
package rail

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sidebarRowTitleColor(dec stateplugins.SidebarRowDecoration, p theme.Palette) s.Color {
	if dec.Active && dec.TitleColor != (s.Color{}) {
		return dec.TitleColor
	}
	return p.Ink
}

func (a *view) buildSidebarRowTrailing(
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
		sidebarsess.BuildThreadFoldedBadge(a.App, a.host.Sessions, opts.children, p, reduced)
	}
	if dec.Active && dec.Pill != nil {
		buildSidebarRowPill(rowKey, *dec.Pill, p)
	}
	if (!dec.Active || !dec.HideDefaultBadges) && a.RT != nil && a.RT.Plugins != nil {
		if badges := a.RT.Plugins.SidebarBadges(sidebarsess.SidebarSessionReq(a.App, summary, false), p, m); len(badges) > 0 {
			sidebarsess.BuildSidebarBadges(rowKey, badges, p)
		}
	}
	if dec.Active && dec.TrailingWidget != nil {
		dec.TrailingWidget(p, reduced)
	}
	showDraft := !selected && a.HasSessionDraft(summary.ID)
	if showDraft {
		tip := m.SidebarStatusDraft()
		ui.Box().Key(rowKey+"-draft").Style(
			s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center),
		).Label(tip).Tooltip(tip).Children(func() {
			ui.Icon(icons.PenLine).Style(s.Width(13), s.Height(13), s.TextColor(p.InkMuted))
		})
	} else if (!dec.Active || !dec.HideUpdatedAt) && summary.UpdatedAt > 0 {
		at := time.UnixMilli(summary.UpdatedAt)
		ui.Text(kit.SessionAgeFor(m, at, now)).Style(
			s.FontSize(12), s.TextColor(p.InkMuted), s.Margin(0, 0, 0, 4), s.SingleLine(true), s.NoShrink(true),
		).Tooltip(sidebarsess.SessionExactTime(at))
	}
}

func (a *view) resolveSidebarRowDecoration(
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
	return a.RT.Plugins.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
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

func buildSidebarRowPill(rowKey string, pill stateplugins.SidebarRowPill, p theme.Palette) {
	if pill.Text == "" && pill.Icon == nil {
		return
	}
	fg := pill.TextColor
	if fg == (s.Color{}) {
		fg = p.InkMuted
	}
	bg := pill.BgColor
	if bg == (s.Color{}) {
		bg = fg.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix))
	}
	attrs := []s.Attr{
		s.Height(20), s.Padding(0, 7), s.Radius(p.RPill), s.NoShrink(true),
		s.Align(s.Center), s.Gap(4), s.Background(bg),
	}
	if pill.BorderColor.A > 0 {
		attrs = append(attrs, s.BorderWidth(1), s.BorderColor(pill.BorderColor))
	}
	badge := ui.Row().Key(rowKey + "-style-pill").Style(attrs...)
	if pill.Tooltip != "" {
		badge.Tooltip(pill.Tooltip)
	}
	badge.Children(func() {
		if pill.Icon != nil {
			ui.Icon(pill.Icon).Style(s.Width(10), s.Height(10), s.TextColor(fg), s.NoShrink(true))
		}
		if pill.Text != "" {
			txtAttrs := []s.Attr{s.FontSize(11), s.FontWeight(600), s.TextColor(fg), s.SingleLine(true)}
			if pill.Mono {
				txtAttrs = append(txtAttrs, s.Font("monospace"))
			}
			ui.Text(pill.Text).Style(txtAttrs...)
		}
	})
}

func sidebarRowShellAttr(dec stateplugins.SidebarRowDecoration, selected, reveal, pressed bool, p theme.Palette) s.Attr {
	if !dec.Active {
		background := s.Transparent
		if pressed {
			background = p.Elevated
		} else if selected || reveal {
			background = p.CardHover
		}
		return s.Of(s.Radius(p.RBtn), s.Background(background), s.BorderWidth(0))
	}
	radius := p.RBtn
	if dec.Radius > 0 {
		radius = dec.Radius
	}
	bg := s.Transparent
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
		return s.Of(s.Radius(radius), s.Background(bg), s.BorderWidth(dec.BorderWidth), s.BorderColor(borderCol))
	}
	return s.Of(s.Radius(radius), s.Background(bg), s.BorderWidth(0))
}

// sessionStatusMark 画对齐旧 Plume SessionStatus 的 14×14 状态槽，并聚合隐藏子会话树冒泡状态。
func (a *view) sessionStatusMark(summary session.Summary, p theme.Palette) {
	m, rollup, visible := locales.In(ui.Current().Locale()), sidebarsess.SessionStatusRollup(a.App, a.host.Sessions, summary.ID), a.isSessionHighlighted(summary.ID)
	slot := ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center))
	switch {
	case rollup.WaitingCount > 0:
		slot.Tooltip(m.SidebarStatusApproval()).Children(func() { kit.StatusDot(7, p.Warning, false) })
	case rollup.RunningCount > 0:
		reduced, tip := a.ReduceMotion() || p.Reduced, m.SidebarStatusRunning()
		if rollup.ActiveRunCount == 0 && rollup.BackgroundCount > 0 {
			tip = "等待后台任务"
		}
		slot.Label(tip).Tooltip(tip).Children(func() {
			if a.Prefs.RunningIndicatorStyle() == "spinner" {
				anim.DrawActionSpinner(12, p.Accent, reduced)
				return
			}
			anim.DrawPlumeBreathe(12, p.Accent, p.Violet, reduced)
		})
	case !visible && rollup.HasFailed:
		slot.Tooltip(m.SidebarStatusFailedUnread()).Children(func() { kit.StatusDot(7, p.Danger, false) })
	case !visible && rollup.HasDone:
		slot.Tooltip(m.SidebarStatusDoneUnread()).Children(func() { kit.StatusDot(7, p.Ok, false) })
	case summary.Unread:
		slot.Tooltip(m.SidebarStatusUnread()).Children(func() { kit.StatusDot(7, p.Accent, false) })
	default:
		if a.host.SessionWorktreeMark != nil {
			if branch, detached, conflict, ok := a.host.SessionWorktreeMark(summary.ID); ok {
				tip, col := m.WtSidebarTip(branch), p.InkMuted
				if conflict {
					tip, col = m.WtSidebarConflictTip(branch), p.Warning
				} else if detached {
					tip, col = m.WtSidebarDetachedTip(branch), p.InkFaint
				}
				slot.Tooltip(tip).Children(func() {
					attrs := []s.Attr{s.Width(12), s.Height(12), s.TextColor(col)}
					if detached {
						attrs = append(attrs, s.Opacity(0.45))
					}
					ui.Icon(icons.GitFork).Style(attrs...)
				})
				return
			}
		}
		slot.Children(func() { kit.StatusDot(7, p.LineFloat, true) })
	}
}

func (a *view) isSessionHighlighted(sid string) bool {
	if sid == "" {
		return false
	}
	if a.host.IsSessionHighlightedInSidebar != nil {
		if a.host.IsSessionHighlightedInSidebar(sid) {
			return true
		}
	} else if a.CurrentID == sid {
		return true
	}
	return a.RT != nil && a.RT.Plugins != nil && slices.Contains(a.RT.Plugins.VisibleStageSessionIDs(), sid)
}
