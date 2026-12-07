// rows.go 渲染 9 大生命周期事件分组容器与单条钩子行（含匹配词、模式、超时、后台标记、项目信任徽标与操作按钮）。
package hooks

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corehooks "plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func buildEventGroups(p theme.Palette, st *State, host Host, grouped map[corehooks.Event][]HookEntry, lbl Labels, ic Icons) {
	ui.Column().Key("hooks-event-groups").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		for _, ev := range corehooks.AllEvents {
			items := grouped[ev]
			if !st.ShowAllEvents && len(items) == 0 {
				continue
			}
			buildSingleEventGroup(p, st, host, ev, items, lbl, ic)
		}
	})
}

func buildSingleEventGroup(p theme.Palette, st *State, host Host, ev corehooks.Event, items []HookEntry, lbl Labels, ic Icons) {
	ui.Column().Key("hooks-group-"+string(ev)).Style(
		s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
		s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
	).Children(func() {
		// 分组头：事件名 + 条数 + 说明 + 快捷添加
		ui.Row().Key("hooks-group-head-"+string(ev)).Style(
			s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space8),
			s.Background(p.Elevated.Alpha(theme.Lerp(0.45, 0.35, p.DarkMix))),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Text(string(ev)).Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
					ui.Text(strconv.Itoa(len(items))).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
				})
				if desc := lbl.EventDescriptions[ev]; desc != "" {
					ui.Text(desc).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"))
				}
			})
			action.IconButton(p, action.IconSpec{
				Key:      "hooks-group-add-" + string(ev),
				Icon:     ic.Add,
				Label:    lbl.AddForEvent(ev),
				Tooltip:  lbl.AddForEvent(ev),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					st.openEditorCreate(ev)
				},
			})
		})

		if len(items) == 0 {
			ui.Row().Key("hooks-group-empty-"+string(ev)).Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space16),
				s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0),
			).Children(func() {
				ui.Text(lbl.EmptyEventHint).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
			})
			return
		}

		for _, raw := range items {
			entry := raw
			buildHookRow(p, st, host, entry, lbl, ic)
		}
	})
}

func buildHookRow(p theme.Palette, st *State, host Host, entry HookEntry, lbl Labels, ic Icons) {
	rowKey := fmt.Sprintf("hooks-row-%s-%d-%d", entry.Event, entry.GroupIndex, entry.HookIndex)
	row := ui.Row().Key(rowKey).Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
		s.Align(s.Center), s.GapX(theme.Space12), s.GapY(theme.Space8),
		s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover.Alpha(0.6))),
		theme.HoverAttr(p.Animating),
	)

	name := entry.DisplayName()
	matcherText := strings.TrimSpace(entry.Matcher)
	if matcherText == "" {
		matcherText = lbl.MatcherAll
	}
	modeText := lbl.ModeShell
	if entry.Definition.EffectiveMode() == corehooks.ModeProcess {
		modeText = lbl.ModeProcess
	}
	timeoutSec := int(entry.Definition.EffectiveTimeout() / time.Second)
	cmdPreview := entry.Definition.Command
	if entry.Definition.EffectiveMode() == corehooks.ModeProcess && len(entry.Definition.Args) > 0 {
		cmdPreview = cmdPreview + " " + formatArgs(entry.Definition.Args)
	}

	row.Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
				ui.Text(name).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				display.Badge(p, display.BadgeSpec{Text: matcherText, Tone: display.BadgeNeutral})
				display.Badge(p, display.BadgeSpec{Text: modeText, Tone: display.BadgeInfo})
				display.Badge(p, display.BadgeSpec{Text: lbl.TimeoutSeconds(timeoutSec), Tone: display.BadgeNeutral})
				if entry.Definition.IsAsync() {
					display.Badge(p, display.BadgeSpec{Text: lbl.AsyncBadge, Tone: display.BadgeInfo})
				}
				if !entry.Definition.IsEnabled() {
					display.Badge(p, display.BadgeSpec{Text: lbl.DisabledBadge, Tone: display.BadgeNeutral})
				}
				if entry.Scope == corehooks.ScopeProject {
					buildTrustBadge(p, entry.Trust, lbl)
				}
			})
			ui.Text(cmdPreview).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true), s.Ellipsis("…"))
		})

		ui.Row().Key(rowKey+"-acts").Style(s.Wrap(true), s.MaxWidth(s.Percent(100)), s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
			if entry.Scope == corehooks.ScopeProject {
				if entry.Trust != corehooks.TrustApproved {
					action.Button(p, action.ButtonSpec{
						Key:     rowKey + "-approve",
						Label:   lbl.ApproveAction,
						Tooltip: lbl.ApproveNamed(name),
						Icon:    ic.Approve,
						Tone:    action.ToneOutline,
						Size:    action.SizeSM,
						OnClick: func() {
							_ = SetProjectHookTrust(st, host, entry.Fingerprint, true) // 错误写入 st.ActionError 横幅。
						},
					})
				}
				if entry.Trust != corehooks.TrustRejected {
					action.Button(p, action.ButtonSpec{
						Key:     rowKey + "-reject",
						Label:   lbl.RejectAction,
						Tooltip: lbl.RejectNamed(name),
						Icon:    ic.Reject,
						Tone:    action.ToneDangerOutline,
						Size:    action.SizeSM,
						OnClick: func() {
							_ = SetProjectHookTrust(st, host, entry.Fingerprint, false) // 错误写入 st.ActionError 横幅。
						},
					})
				}
			}
			action.IconButton(p, action.IconSpec{
				Key:      rowKey + "-edit",
				Icon:     ic.Edit,
				Label:    lbl.EditNamed(name),
				Tooltip:  lbl.EditNamed(name),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					st.openEditorEdit(entry)
				},
			})
			action.IconButton(p, action.IconSpec{
				Key:      rowKey + "-del",
				Icon:     ic.Delete,
				Label:    lbl.DeleteNamed(name),
				Tooltip:  lbl.DeleteNamed(name),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneDangerHover,
				OnClick: func() {
					st.setDeleteTarget(&DeleteTarget{
						Event:      entry.Event,
						GroupIndex: entry.GroupIndex,
						HookIndex:  entry.HookIndex,
						Name:       name,
						Command:    entry.Definition.Command,
					})
				},
			})
		})
	})
}

func buildTrustBadge(p theme.Palette, trust corehooks.TrustStatus, lbl Labels) {
	switch trust {
	case corehooks.TrustApproved:
		display.Badge(p, display.BadgeSpec{Text: lbl.TrustApproved, Tone: display.BadgeSuccess, Dot: true})
	case corehooks.TrustRejected:
		display.Badge(p, display.BadgeSpec{Text: lbl.TrustRejected, Tone: display.BadgeDanger, Dot: true})
	default:
		display.Badge(p, display.BadgeSpec{Text: lbl.TrustPending, Tone: display.BadgeWarning, Dot: true})
	}
}
