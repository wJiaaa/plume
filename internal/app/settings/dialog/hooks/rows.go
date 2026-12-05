// rows.go 渲染 9 大生命周期事件分组容器与单条钩子行（含匹配词、模式、超时、后台标记、项目信任徽标与操作按钮）。
package hooks

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	corehooks "plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func buildEventGroups(
	c *ui.Context,
	p theme.Palette,
	st *State,
	host Host,
	grouped map[corehooks.Event][]HookEntry,
	lbl Labels,
	ic Icons,
) {
	ui.Column(c.Key("hooks-event-groups")).FillWidth().Gap(theme.Space12).Children(func() {
		for _, ev := range corehooks.AllEvents {
			items := grouped[ev]
			if !st.ShowAllEvents && len(items) == 0 {
				continue
			}
			buildSingleEventGroup(c, p, st, host, ev, items, lbl, ic)
		}
	})
}

func buildSingleEventGroup(
	c *ui.Context,
	p theme.Palette,
	st *State,
	host Host,
	ev corehooks.Event,
	items []HookEntry,
	lbl Labels,
	ic Icons,
) {
	ui.Column(c.Key("hooks-group-"+string(ev))).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		// 分组头：事件名 + 条数 + 说明 + 快捷添加
		ui.Row(c.Key("hooks-group-head-"+string(ev))).FillWidth().Padding(theme.Space10, theme.Space16).
			AlignItems(ui.Center).Gap(theme.Space8).Background(p.Elevated.Alpha(theme.Lerp(0.45, 0.35, p.DarkMix))).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Text(c, string(ev)).Font("monospace").FontSize(theme.FontControl).
						FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					ui.Text(c, strconv.Itoa(len(items))).Font("monospace").FontFeatures("tnum").
						FontSize(theme.FontCaption).TextColor(p.InkFaint)
				})
				if desc := lbl.EventDescriptions[ev]; desc != "" {
					ui.Text(c, desc).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Ellipsis("…")
				}
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      "hooks-group-add-" + string(ev),
				Icon:     ic.Add,
				Label:    lbl.AddForEvent(ev),
				Tooltip:  lbl.AddForEvent(ev),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					st.Editor.OpenCreate(ev)
				},
			})
		})

		if len(items) == 0 {
			ui.Row(c.Key("hooks-group-empty-"+string(ev))).FillWidth().Padding(theme.Space8, theme.Space16).
				BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Text(c, lbl.EmptyEventHint).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			})
			return
		}

		for _, raw := range items {
			entry := raw
			buildHookRow(c, p, st, host, entry, lbl, ic)
		}
	})
}

func buildHookRow(
	c *ui.Context,
	p theme.Palette,
	st *State,
	host Host,
	entry HookEntry,
	lbl Labels,
	ic Icons,
) {
	rowKey := fmt.Sprintf("hooks-row-%s-%d-%d", entry.Event, entry.GroupIndex, entry.HookIndex)
	row := ui.Row(c.Key(rowKey)).FillWidth().Wrap().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Center).GapX(theme.Space12).GapY(theme.Space8).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.CardHover.Alpha(0.6)
	}
	p.Hover(row.Background(bg))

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
		ui.Column(c).Grow(1).Basis(200).MinWidth(0).MaxWidthPercent(100).Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
				ui.Text(c, name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				display.Badge(c, p, display.BadgeSpec{Text: matcherText, Tone: display.BadgeNeutral})
				display.Badge(c, p, display.BadgeSpec{Text: modeText, Tone: display.BadgeInfo})
				display.Badge(c, p, display.BadgeSpec{Text: lbl.TimeoutSeconds(timeoutSec), Tone: display.BadgeNeutral})
				if entry.Definition.IsAsync() {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.AsyncBadge, Tone: display.BadgeInfo})
				}
				if !entry.Definition.IsEnabled() {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.DisabledBadge, Tone: display.BadgeNeutral})
				}
				if entry.Scope == corehooks.ScopeProject {
					buildTrustBadge(c, p, entry.Trust, lbl)
				}
			})
			ui.Text(c, cmdPreview).Font("monospace").FontSize(theme.FontCaption).
				TextColor(p.InkMuted).SingleLine().Ellipsis("…")
		})

		ui.Row(c.Key(rowKey + "-acts")).Wrap().MaxWidthPercent(100).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
			if entry.Scope == corehooks.ScopeProject {
				if entry.Trust != corehooks.TrustApproved {
					action.Button(c, p, action.ButtonSpec{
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
					action.Button(c, p, action.ButtonSpec{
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
			action.IconButton(c, p, action.IconSpec{
				Key:      rowKey + "-edit",
				Icon:     ic.Edit,
				Label:    lbl.EditNamed(name),
				Tooltip:  lbl.EditNamed(name),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					st.Editor.OpenEdit(entry)
				},
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      rowKey + "-del",
				Icon:     ic.Delete,
				Label:    lbl.DeleteNamed(name),
				Tooltip:  lbl.DeleteNamed(name),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneDangerHover,
				OnClick: func() {
					st.DeleteTarget = &DeleteTarget{
						Event:      entry.Event,
						GroupIndex: entry.GroupIndex,
						HookIndex:  entry.HookIndex,
						Name:       name,
						Command:    entry.Definition.Command,
					}
				},
			})
		})
	})
}

func buildTrustBadge(c *ui.Context, p theme.Palette, trust corehooks.TrustStatus, lbl Labels) {
	switch trust {
	case corehooks.TrustApproved:
		display.Badge(c, p, display.BadgeSpec{Text: lbl.TrustApproved, Tone: display.BadgeSuccess, Dot: true})
	case corehooks.TrustRejected:
		display.Badge(c, p, display.BadgeSpec{Text: lbl.TrustRejected, Tone: display.BadgeDanger, Dot: true})
	default:
		display.Badge(c, p, display.BadgeSpec{Text: lbl.TrustPending, Tone: display.BadgeWarning, Dot: true})
	}
}
