// sidebar_row_style.go 合并原生卡片与外部 session_mark，按主题渲染会话行、状态点和尾标。
package rail

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/rail/sessioncards"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type statusMarkKey struct {
	mark      sidebarsess.GroupActivityMark
	activeRun int
	bgCount   int
	visible   bool
	unread    bool
	runStyle  string
	wtBranch  string
	wtDet     bool
	wtConf    bool
	wtOK      bool
	locale    string
}

func (a *view) sessionWorktreeMark(sessionID string) (branch string, detached, conflict, ok bool) {
	if a.host.Worktree != nil {
		// 仅读取协调器原子指针内存快照，零 Git 与磁盘 I/O，严禁阻塞 UI 主线程。
		return a.host.Worktree.SessionMark(sessionID)
	}
	if a.host.SessionWorktreeMark != nil {
		return a.host.SessionWorktreeMark(sessionID)
	}
	return "", false, false, false
}

func (a *view) computeStatusMarkKey(summary session.Summary, locale string) statusMarkKey {
	rollup := sidebarsess.SessionStatusRollup(a.app, a.host.Sessions, summary.ID)
	k := statusMarkKey{
		mark: rollup.Mark, activeRun: rollup.ActiveRunCount, bgCount: rollup.BackgroundCount,
		visible: a.isSessionHighlighted(summary.ID), unread: summary.Unread,
		runStyle: a.app.Prefs.RunningIndicatorStyle(), locale: locale,
	}
	k.wtBranch, k.wtDet, k.wtConf, k.wtOK = a.sessionWorktreeMark(summary.ID)
	return k
}

type rowDecorations struct {
	primary pluginsurface.SessionRowDecoration
	extra   pluginsurface.SessionRowDecoration
}

func (a *view) sessionRowDecorations(id string, c *ui.Context) rowDecorations {
	_ = a.app.SidebarSignals().WatchSessions()
	var card sessioncards.Decoration
	if read := a.host.SessionCardDecoration; read != nil {
		card = read(id, a.app.Prefs.SessionCardsShowTimer(), a.app.Prefs.SessionCardsClearDoneOnView())
		if card.Status == sessioncards.WaitingApproval {
			tip := locales.In(c.Locale()).SidebarStatusApproval()
			return rowDecorations{primary: pluginsurface.SessionRowDecoration{
				Active: true, Tone: pluginsurface.ToneWarning,
				HasPill: card.PillText != "", PillText: card.PillText, PillMono: true, PillTooltip: tip,
				TrailingIcon: "circle-help", TrailingTooltip: tip,
				HideLeadingStatus: true, HideUpdatedAt: true,
			}}
		}
		// 运行中保留宿主呼吸或旋转指示器，不订阅外部行装饰。
		if card.Status == sessioncards.Running {
			return rowDecorations{}
		}
	}

	_ = a.app.PluginsSignals().WatchSessionMark()
	var mark pluginsurface.SessionRowDecoration
	if store := a.app.PluginSurfaces; store != nil {
		_ = store.Rev()
		mark, _ = store.SessionRowDecoration(id)
	}
	if mark.Active || card.Status != 0 {
		// 热停用后仍须保护宿主状态点，包括隐藏子会话冒泡的审批与运行状态。
		status := sidebarsess.SessionStatusRollup(a.app, a.host.Sessions, id)
		switch status.Mark {
		case sidebarsess.GroupMarkApproval:
			mark.HideLeadingStatus = false
			return rowDecorations{primary: mark}
		case sidebarsess.GroupMarkRunning:
			return rowDecorations{}
		}
	}
	if card.Status != sessioncards.Done && card.Status != sessioncards.DoneViewed {
		return rowDecorations{primary: mark}
	}

	// 完成态独占绿框和首个胶囊。外部胶囊和尾标保留自己的色调、提示与徽章隐藏策略。
	m := locales.In(c.Locale())
	tip := m.SidebarStatusDoneUnread()
	if card.Status == sessioncards.DoneViewed {
		tip = m.SessionCardsDone()
	}
	done := pluginsurface.SessionRowDecoration{
		Active: true, Tone: pluginsurface.ToneSuccess,
		HasPill: true, PillIcon: "check", PillText: card.PillText, PillMono: true, PillTooltip: tip,
		HideLeadingStatus: true, HideUpdatedAt: true, HideDefaultBadges: mark.HideDefaultBadges,
	}
	if mark.Active && !mark.HasPill && mark.TrailingIcon == "" {
		// 仅声明行色时，用同色图标保留外部标记。
		mark.TrailingIcon = "puzzle"
		if mark.TrailingTooltip == "" {
			mark.TrailingTooltip = mark.Owner
		}
	}
	return rowDecorations{primary: done, extra: mark}
}

type sessionRowToneStyle struct {
	bg            s.Color
	border        s.Color
	pillText      s.Color
	pillBg        s.Color
	pillBorder    s.Color
	trailingColor s.Color
}

func resolveSessionRowToneStyle(tone pluginsurface.SessionMarkTone, p theme.Palette) sessionRowToneStyle {
	switch tone {
	case pluginsurface.ToneWarning:
		c := p.Warning
		return sessionRowToneStyle{
			bg:            c.Alpha(theme.Lerp(0.10, 0.15, p.DarkMix)),
			border:        c.Alpha(theme.Lerp(0.38, 0.50, p.DarkMix)),
			pillText:      c.MixOklab(p.Ink, theme.Lerp(0.12, 0, p.DarkMix)),
			pillBg:        c.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix)),
			pillBorder:    c.Alpha(theme.Lerp(0.44, 0.56, p.DarkMix)),
			trailingColor: c.MixOklab(p.Icon, theme.Lerp(0.18, 0.28, p.DarkMix)),
		}
	case pluginsurface.ToneSuccess:
		c := p.Ok
		return sessionRowToneStyle{
			bg:            c.Alpha(theme.Lerp(0.09, 0.14, p.DarkMix)),
			border:        c.Alpha(theme.Lerp(0.34, 0.46, p.DarkMix)),
			pillText:      c.MixOklab(p.Ink, theme.Lerp(0.28, 0, p.DarkMix)),
			pillBg:        c.Alpha(theme.Lerp(0.11, 0.17, p.DarkMix)),
			pillBorder:    c.Alpha(theme.Lerp(0.42, 0.54, p.DarkMix)),
			trailingColor: c.MixOklab(p.Icon, theme.Lerp(0.18, 0.28, p.DarkMix)),
		}
	case pluginsurface.ToneDanger:
		c := p.Danger
		return sessionRowToneStyle{
			bg:            c.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix)),
			border:        c.Alpha(theme.Lerp(0.30, 0.42, p.DarkMix)),
			pillText:      c,
			pillBg:        c.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix)),
			pillBorder:    c.Alpha(theme.Lerp(0.36, 0.48, p.DarkMix)),
			trailingColor: c.MixOklab(p.Icon, theme.Lerp(0.18, 0.28, p.DarkMix)),
		}
	default:
		// ToneInfo 与 ToneNeutral 均映射到主题强调色。
		c := p.Accent
		return sessionRowToneStyle{
			bg:            c.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix)),
			border:        c.Alpha(theme.Lerp(0.30, 0.42, p.DarkMix)),
			pillText:      c,
			pillBg:        c.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix)),
			pillBorder:    c.Alpha(theme.Lerp(0.36, 0.48, p.DarkMix)),
			trailingColor: c.MixOklab(p.Icon, theme.Lerp(0.18, 0.28, p.DarkMix)),
		}
	}
}

func resolveSessionMarkIcon(name string) *ui.SVG {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "":
		return nil
	case "check":
		return icons.Check
	case "circle-help", "help-circle":
		return icons.CircleHelp
	case "clock":
		return icons.Clock
	case "sparkles":
		return icons.Sparkles
	case "bell":
		return icons.Bell
	case "alert-circle", "circle-alert":
		return icons.CircleAlert
	case "alert-triangle", "triangle-alert":
		return icons.TriangleAlert
	case "info":
		return icons.Info
	case "check-circle":
		return icons.CheckCircle
	case "x-circle":
		return icons.XCircle
	case "git", "git-branch":
		return icons.GitBranch
	case "git-fork":
		return icons.GitFork
	case "terminal":
		return icons.Terminal
	case "code":
		return icons.Code2
	case "pin":
		return icons.Pin
	case "folder":
		return icons.FolderOpen
	case "file":
		return icons.FileText
	case "search":
		return icons.Search
	case "settings":
		return icons.Settings
	case "globe":
		return icons.Globe
	case "wrench":
		return icons.Wrench
	case "download":
		return icons.Download
	default:
		return icons.Puzzle
	}
}

type sidebarTrailKey struct {
	sel         bool
	col         bool
	showDraft   bool
	showAge     bool
	reduced     bool
	decorations rowDecorations
	foldedSig   uint64
	badgesSig   uint64
	boundProj   string
	locale      string
}

func (a *view) computeSidebarTrailKey(
	summary session.Summary,
	opts sessionRowOpts,
	selected, collapsed bool,
	decorations rowDecorations,
	reduced bool,
	locale string,
) sidebarTrailKey {
	m := locales.In(locale)
	k := sidebarTrailKey{
		sel:         selected,
		col:         collapsed,
		showDraft:   !selected && a.app.HasSessionDraft(summary.ID),
		reduced:     reduced,
		decorations: decorations,
		locale:      locale,
	}
	// 仅在行折叠时才需汇总子会话徽章，避免未折叠行无谓触发树索引查询。
	if collapsed && opts.childrenFn != nil {
		if children := opts.childrenFn(); len(children) > 0 {
			h := uint64(14695981039346656037)
			h = kit.FnvMixUint64(h, uint64(len(children)))
			for _, ch := range children {
				r := sidebarsess.SessionStatusRollup(a.app, a.host.Sessions, ch.ID)
				h = kit.FnvMixString(h, string(r.Mark))
				h = kit.FnvMixUint64(h, uint64(r.WaitingCount))
				h = kit.FnvMixUint64(h, uint64(r.RunningCount))
			}
			k.foldedSig = h
		}
	}
	dec := decorations.primary
	if (!dec.Active || !dec.HideDefaultBadges) && a.host.SidebarBadges != nil {
		if badges := a.host.SidebarBadges(sidebarsess.SidebarSessionReq(a.app, summary, false), m); len(badges) > 0 {
			h := uint64(14695981039346656037)
			h = kit.FnvMixUint64(h, uint64(len(badges)))
			for _, b := range badges {
				h = kit.FnvMixString(h, b.Key)
				h = kit.FnvMixString(h, b.Label)
				h = kit.FnvMixString(h, b.Tooltip)
				h = kit.FnvMixBool(h, b.Icon != nil)
				h = kit.FnvMixBool(h, b.Muted)
				h = kit.FnvMixUint64(h, uint64(b.Color.R)<<24|uint64(b.Color.G)<<16|uint64(b.Color.B)<<8|uint64(b.Color.A))
			}
			k.badgesSig = h
		}
	}
	if opts.sourceKind == "group" {
		k.boundProj = sidebarsess.ProjectNameForSession(a.app, summary)
	}
	k.showAge = !k.showDraft && (!dec.Active || !dec.HideUpdatedAt) && summary.UpdatedAt > 0
	return k
}

func (a *view) buildSidebarRowTrailing(
	c *ui.Context, rowKey string, summary session.Summary, opts sessionRowOpts,
	selected, collapsed bool, decorations rowDecorations, reduced bool,
	fixedNow time.Time, r ui.Reader[theme.Palette], m locales.Messages,
) {
	if opts.childrenFn != nil && collapsed {
		if children := ui.Untrack(opts.childrenFn); len(children) > 0 {
			sidebarsess.BuildThreadFoldedBadge(a.app, a.host.Sessions, children, reduced)
		}
	}
	dec := decorations.primary
	if dec.Active && dec.HasPill {
		buildSidebarRowPill(rowKey, dec, r)
	}
	if decorations.extra.HasPill {
		buildSidebarRowPill(rowKey+"-external", decorations.extra, r)
	}
	if (!dec.Active || !dec.HideDefaultBadges) && a.host.SidebarBadges != nil {
		if badges := a.host.SidebarBadges(sidebarsess.SidebarSessionReq(a.app, summary, false), m); len(badges) > 0 {
			sidebarsess.BuildSidebarBadges(rowKey, badges)
		}
	}
	if dec.Active && dec.TrailingIcon != "" {
		buildSidebarRowTrailingIcon(rowKey, dec, r)
	}
	if decorations.extra.TrailingIcon != "" {
		buildSidebarRowTrailingIcon(rowKey+"-external", decorations.extra, r)
	}
	if opts.sourceKind == "group" {
		if projName := sidebarsess.ProjectNameForSession(a.app, summary); projName != "" {
			ui.Text(projName).Key(rowKey+"-bound-proj").Style(
				s.FontSize(10.5), s.LineHeight(1.2), s.Padding(1, 5), s.MaxWidth(64),
				s.SingleLine(true), s.NoShrink(true),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.TextColor(cur.InkMuted), s.Radius(4), s.Background(cur.Ink.Alpha(0.07)))
				}),
			).Tooltip(projName)
		}
	}
	showDraft := !selected && a.app.HasSessionDraft(summary.ID)
	if showDraft {
		tip := m.SidebarStatusDraft()
		ui.Box().Key(rowKey+"-draft").Style(
			s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center),
		).Label(tip).Tooltip(tip).Children(func() {
			ui.Icon(icons.PenLine).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted))
		})
	} else if (!dec.Active || !dec.HideUpdatedAt) && summary.UpdatedAt > 0 {
		// 因为 30 秒时间滴答仅影响行尾相对时间文本，所以将其收敛到独立响应式 ui.Text，
		// 避免定时刷新唤醒整行尾标 ui.DynamicOn 重算与重建。
		ui.Text(func() string {
			_ = a.app.SidebarSignals().WatchSessions()
			cur := a.latestSessionSummary(summary)
			if cur.UpdatedAt <= 0 {
				return ""
			}
			return kit.SessionAgeFor(locales.In(c.Locale()), time.UnixMilli(cur.UpdatedAt), a.sessionAgeNow(c, fixedNow))
		}).Style(
			s.FontSize(12), s.LineHeight(1.2), s.FontFeatures("tnum"),
			s.TextColor(s.Palette.TextMuted), s.Margin(0, 0, 0, 4), s.SingleLine(true), s.NoShrink(true),
		).Tooltip(func() string {
			_ = a.app.SidebarSignals().WatchSessions()
			cur := a.latestSessionSummary(summary)
			if cur.UpdatedAt <= 0 {
				return ""
			}
			return sidebarsess.SessionExactTime(time.UnixMilli(cur.UpdatedAt))
		})
	}
}

func buildSidebarRowTrailingIcon(rowKey string, dec pluginsurface.SessionRowDecoration, r ui.Reader[theme.Palette]) {
	svg := resolveSessionMarkIcon(dec.TrailingIcon)
	if svg == nil {
		return
	}
	box := ui.Box().Key(rowKey+"-mark-trailing").Style(
		s.Width(14), s.Height(14), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
	)
	if tip := strings.TrimSpace(dec.TrailingTooltip); tip != "" {
		box.Label(tip).Tooltip(tip)
	}
	tone := dec.Tone
	box.Children(func() {
		ui.Icon(svg).Style(
			s.Width(14), s.Height(14), s.NoShrink(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
				return resolveSessionRowToneStyle(tone, cur).trailingColor
			})),
		)
	})
}

func buildSidebarRowPill(rowKey string, dec pluginsurface.SessionRowDecoration, r ui.Reader[theme.Palette]) {
	pillIcon := resolveSessionMarkIcon(dec.PillIcon)
	if dec.PillText == "" && pillIcon == nil {
		return
	}
	tone := dec.Tone
	fgFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
		return resolveSessionRowToneStyle(tone, cur).pillText
	})
	attrs := []s.Attr{
		s.Height(20), s.Padding(0, 7), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Gap(4),
		s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			ts := resolveSessionRowToneStyle(tone, cur)
			return s.Of(s.Radius(cur.RPill), s.Background(ts.pillBg), s.BorderColor(ts.pillBorder))
		}),
	}
	badge := ui.Row().Key(rowKey + "-style-pill").Style(attrs...)
	if dec.PillTooltip != "" {
		badge.Tooltip(dec.PillTooltip)
	}
	badge.Children(func() {
		if pillIcon != nil {
			ui.Icon(pillIcon).Style(s.Width(10), s.Height(10), s.TextColor(fgFn), s.NoShrink(true))
		}
		if dec.PillText != "" {
			txtAttrs := []s.Attr{
				s.FontSize(11), s.FontWeight(600), s.LineHeight(1), s.FontFeatures("tnum"),
				s.TextColor(fgFn), s.SingleLine(true),
			}
			if dec.PillMono {
				txtAttrs = append(txtAttrs, s.Font("monospace"))
			}
			ui.Text(dec.PillText).Style(txtAttrs...)
		}
	})
}

func sidebarRowShellAttr(dec pluginsurface.SessionRowDecoration, selected, reveal, pressed bool, p theme.Palette) s.Attr {
	if !dec.Active {
		background := s.Transparent
		if pressed {
			background = p.Elevated
		} else if selected || reveal {
			background = p.CardHover
		}
		return s.Of(s.Radius(p.RBtn), s.Background(background), s.BorderWidth(0))
	}
	ts := resolveSessionRowToneStyle(dec.Tone, p)
	bg := ts.bg
	switch {
	case pressed:
		bg = bg.MixOklab(p.Ink, theme.Lerp(0.08, 0.12, p.DarkMix))
	case reveal:
		bg = bg.MixOklab(p.Ink, theme.Lerp(0.04, 0.07, p.DarkMix))
	}
	borderCol := ts.border
	if selected || reveal {
		borderCol = borderCol.MixOklab(p.Ink, theme.Lerp(0.08, 0.10, p.DarkMix))
	}
	return s.Of(s.Radius(p.RBtn), s.Background(bg), s.BorderWidth(1), s.BorderColor(borderCol))
}

func reactiveStatusDot(size float32, col func() s.Color, hollow bool) ui.Element {
	attrs := []s.Attr{
		s.Width(size), s.Height(size), s.Radius(size / 2),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	}
	if hollow {
		attrs = append(attrs, s.BorderWidth(1.2), s.BorderColor(col))
	} else {
		attrs = append(attrs, s.Background(col))
	}
	return ui.Box().Style(attrs...)
}

// sessionStatusMark 画对齐旧 Plume SessionStatus 的 14×14 状态槽，并聚合隐藏子会话树冒泡状态。
func (a *view) sessionStatusMark(summary session.Summary, sk statusMarkKey, r ui.Reader[theme.Palette]) {
	m := locales.In(sk.locale)
	rollup := sidebarsess.SessionStatusRollup(a.app, a.host.Sessions, summary.ID)
	visible := sk.visible
	slot := ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center))
	switch {
	case rollup.WaitingCount > 0:
		slot.Tooltip(m.SidebarStatusApproval()).Children(func() {
			reactiveStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning }), false)
		})
	case rollup.ActiveRunCount > 0:
		reduced, tip := a.app.ReduceMotion() || r.Peek().Reduced, m.SidebarStatusRunning()
		accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
		violet := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Violet })
		slot.Label(tip).Tooltip(tip).Children(func() {
			if sk.runStyle == "spinner" {
				anim.DrawActionSpinner(12, accent, reduced)
				return
			}
			anim.DrawPlumeBreathe(12, accent, violet, reduced)
		})
	case !visible && rollup.HasFailed:
		slot.Tooltip(m.SidebarStatusFailedUnread()).Children(func() {
			reactiveStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger }), false)
		})
	case !visible && rollup.HasDone:
		slot.Tooltip(m.SidebarStatusDoneUnread()).Children(func() {
			reactiveStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok }), false)
		})
	case summary.Unread:
		slot.Tooltip(m.SidebarStatusUnread()).Children(func() {
			reactiveStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent }), false)
		})
	default:
		if branch, detached, conflict, ok := a.sessionWorktreeMark(summary.ID); ok {
			tip := m.WtSidebarTip(branch)
			if conflict {
				tip = m.WtSidebarConflictTip(branch)
			} else if detached {
				tip = m.WtSidebarDetachedTip(branch)
			}
			colFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
				if conflict {
					return cur.Warning
				}
				if detached {
					return cur.InkFaint
				}
				return cur.InkMuted
			})
			slot.Tooltip(tip).Children(func() {
				attrs := []s.Attr{s.Width(12), s.Height(12), s.TextColor(colFn)}
				if detached {
					attrs = append(attrs, s.Opacity(0.45))
				}
				ui.Icon(icons.GitFork).Style(attrs...)
			})
			return
		}
		slot.Children(func() {
			reactiveStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color {
				return cur.InkFaint.Alpha(theme.Lerp(0.58, 0.52, cur.DarkMix))
			}), true)
		})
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
	} else if a.app.CurrentID == sid {
		return true
	}
	return slices.Contains(a.app.VisibleStageSessionIDs(), sid)
}

func (a *view) buildProjectSortAction(keyPrefix string) {
	sortOpen := func() bool {
		_ = a.app.SidebarSignals().WatchMenus()
		return a.app.SessionList.ProjectSortMenuOpen
	}
	sortBtn := action.IconButton(action.IconSpec{
		Key:         keyPrefix + "sec-projects-sort",
		Icon:        icons.ListFilter,
		Label:       locales.SidebarProjectListSettings,
		Tooltip:     locales.SidebarProjectListSettings,
		Size:        22,
		IconSize:    13,
		Radius:      theme.Peek().RBtn,
		Active:      sortOpen,
		Expanded:    sortOpen,
		HasExpanded: true,
		OnClick: func() {
			next := !a.app.SessionList.ProjectSortMenuOpen
			a.app.MainWindow().CloseTransientPopovers()
			a.app.SessionList.ProjectSortMenuOpen = next
			a.app.SidebarSignals().BumpMenus()
		},
	})
	sessState := a.sessionsState()
	if prev := sessState.ProjectSortBtnHandle(); prev != sortBtn {
		sessState.SetProjectSortBtnHandle(sortBtn)
		if a.app.SessionList.ProjectSortMenuOpen {
			ui.Current().Post(a.app.SidebarSignals().BumpMenus)
		}
	}
}
