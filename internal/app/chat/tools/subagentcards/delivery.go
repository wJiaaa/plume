// delivery.go 实现对话流原生子智能体后台回报交付行 BuildDeliveryRow（原 V13b），
// 支持单条紧凑头像行、多条 14px 叠堆头像展开、通用非子智能体回退行与点击跳转目标子智能体面板。
package subagentcards

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type deliveryPileKey struct {
	taskID     string
	agent      string
	state      delivery.TaskState
	stopReason string
}

// BuildDeliveryRow 渲染对话流中的子智能体后台回报交付行（须在 UI 主线程调用，零 RPC）。
func BuildDeliveryRow(spec DeliverySpec, host Host) {
	r := theme.Reader()
	initSnap := ParseDeliveryRowSnapshot(spec)
	snapSig := ui.NewSignal(&initSnap)
	snapMemo := ui.NewMemoFunc(func() collabdata.DeliveryRowSnapshot { return *snapSig.Get() }, collabdata.DeliveryRowSnapshot.Equal)
	hovered := ui.NewSignal(false)

	rowKey := fmt.Sprintf("subagents-delivery-%s-%s",
		collabdata.SanitizeKey(cmp.Or(spec.PaneID, "main")),
		collabdata.SanitizeKey(cmp.Or(spec.ToolCallID, spec.SourceSession, fmt.Sprintf("seq-%d", spec.MessageSeq))),
	)
	openDelivery := func() {
		if host.OpenTask == nil {
			return
		}
		sn := snapMemo.Peek()
		var first collabdata.DeliveryEntry
		if len(sn.Entries) > 0 {
			first = sn.Entries[0]
		}
		host.OpenTask(OpenTaskReq{
			ParentSessionID: cmp.Or(sn.SessionID, strings.TrimSpace(spec.SessionID)),
			TaskID:          first.TaskID,
			ChildSessionID:  cmp.Or(first.SessionID, sn.SourceSession),
			ToolCallID:      sn.ToolCallID,
			Agent:           first.Agent,
		})
	}

	ui.DynamicOn(func() bool { return snapMemo.Get().IsSubagentDelivery() }, func(isSub bool) {
		if !isSub {
			buildGenericDeliveryRow(r, rowKey+"-generic", snapMemo)
			return
		}
		buildSubagentDeliveryRow(r, host, rowKey, snapMemo, hovered, openDelivery)
	})
}

func buildGenericDeliveryRow(r ui.Reader[theme.Palette], key string, snapMemo *ui.Memo[collabdata.DeliveryRowSnapshot]) {
	faint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(key).Style(
		s.Height(24), s.Align(s.Center), s.Gap(theme.Space6), s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)),
	).Children(func() {
		ui.Icon(icons.CornerRightDown).Style(s.Width(13), s.Height(13), s.TextColor(faint), s.NoShrink(true))
		ui.Text(func() string {
			sn := snapMemo.Get()
			return cmp.Or(sn.Summary, sn.Body, sn.DeliveryKind, locales.SubagentsDeliveryBackgroundGeneric())
		}).Style(
			s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
	})
}

func buildSubagentDeliveryRow(
	r ui.Reader[theme.Palette],
	host Host,
	rowKey string,
	snapMemo *ui.Memo[collabdata.DeliveryRowSnapshot],
	hovered *ui.Signal[bool],
	onOpen func(),
) {
	tooltipFn := func() string { return deliveryTooltipText(snapMemo.Get()) }
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:     rowKey,
		Label:   tooltipFn,
		Tooltip: tooltipFn,
		Tone:    primitive.ToneBare,
		Radius:  primitive.RadiusSM,
		Height:  24,
		Align:   s.Center,
		ExtraStyle: []s.Attr{
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), theme.HoverOf(r),
		},
		OnHover: hovered.Set,
		OnClick: onOpen,
		Children: func(st primitive.InteractiveState) {
			ui.DynamicOn(func() int { return len(snapMemo.Get().Entries) }, func(count int) {
				switch {
				case count > 1:
					buildMultiDeliveryContent(r, host, rowKey, snapMemo, st.Hovered)
				case count == 1:
					buildSingleDeliveryContent(r, host, rowKey, snapMemo, hovered)
				default:
					buildFallbackDeliveryContent(r, rowKey, snapMemo, hovered)
				}
			})
		},
	})
}

func buildSingleDeliveryContent(
	r ui.Reader[theme.Palette],
	host Host,
	rowKey string,
	snapMemo *ui.Memo[collabdata.DeliveryRowSnapshot],
	hovered *ui.Signal[bool],
) {
	faint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	hasDescMemo := ui.NewMemo(func() bool {
		sn := snapMemo.Get()
		return len(sn.Entries) > 0 && cmp.Or(strings.TrimSpace(sn.Entries[0].Description), strings.TrimSpace(sn.Summary)) != ""
	})
	isFailMemo := ui.NewMemo(func() bool {
		entries := snapMemo.Get().Entries
		if len(entries) == 0 {
			return false
		}
		_, isFail := deliveryEntryMoodAndFailed(entries[0])
		return isFail
	})
	ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
		ui.DynamicOn(func() [2]string {
			entries := snapMemo.Get().Entries
			if len(entries) == 0 {
				return [2]string{}
			}
			return [2]string{entries[0].TaskID, entries[0].Agent}
		}, func(k [2]string) {
			if k[0] == "" && k[1] == "" {
				return
			}
			av := resolveRoleAvatar(host, k[1])
			display.AgentAvatarAnimated(rowKey+"-av", av, 14, func() display.AvatarMood {
				cur := snapMemo.Get().Entries
				if len(cur) == 0 {
					return display.AvatarMoodDone
				}
				mood, _ := deliveryEntryMoodAndFailed(cur[0])
				return mood
			}, hovered)
		})
		ui.Text(func() string {
			entries := snapMemo.Get().Entries
			if len(entries) == 0 {
				return ""
			}
			return locales.SubagentsDeliveryFromOne(collabdata.NormalizeAgentName(entries[0].Agent))
		}).Style(deliveryLabelAttrs(r)...)
		ui.Show(hasDescMemo.Get, func() {
			buildDeliveryDot(r)
			ui.Text(func() string {
				sn := snapMemo.Get()
				if len(sn.Entries) == 0 {
					return ""
				}
				return cmp.Or(strings.TrimSpace(sn.Entries[0].Description), strings.TrimSpace(sn.Summary))
			}).Style(s.FontSize(theme.FontCaption), s.TextColor(faint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		})
		ui.Show(isFailMemo.Get, func() {
			ui.Text(func() string {
				entries := snapMemo.Get().Entries
				if len(entries) == 0 {
					return ""
				}
				return deliveryEntryOutcomeText(entries[0])
			}).Style(deliveryFailAttrs()...)
		})
		buildDeliveryChevron(r)
	})
}

func buildMultiDeliveryContent(
	r ui.Reader[theme.Palette],
	host Host,
	rowKey string,
	snapMemo *ui.Memo[collabdata.DeliveryRowSnapshot],
	hoveredFn func() bool,
) {
	faint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	failedCountMemo := ui.NewMemo(func() int {
		count := 0
		for _, e := range snapMemo.Get().Entries {
			if _, isFail := deliveryEntryMoodAndFailed(e); isFail {
				count++
			}
		}
		return count
	})
	ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
		ui.DynamicOnFunc(func() []deliveryPileKey {
			entries := snapMemo.Get().Entries
			keys := make([]deliveryPileKey, len(entries))
			for i, e := range entries {
				keys[i] = deliveryPileKey{taskID: e.TaskID, agent: e.Agent, state: e.State, stopReason: e.StopReason}
			}
			return keys
		}, func(_ []deliveryPileKey) {
			entries := snapMemo.Peek().Entries
			roleSlots := make(map[string]int, len(entries))
			items := make([]display.AvatarPileItem, 0, len(entries))
			for idx, e := range entries {
				role := collabdata.NormalizeAgentName(e.Agent)
				slot := roleSlots[role]
				roleSlots[role] = slot + 1
				mood, _ := deliveryEntryMoodAndFailed(e)
				items = append(items, display.AvatarPileItem{
					ID:     cmp.Or(e.TaskID, fmt.Sprintf("e-%d", idx)) + ":" + role,
					Avatar: display.DistinctAvatarVariant(resolveRoleAvatar(host, role), slot),
					Mood:   mood,
				})
			}
			display.AvatarPile(display.AvatarPileOptions{
				Key: rowKey + "-pile", Items: items, Size: 14, Max: 4, Expanded: hoveredFn,
			})
		}, slices.Equal)
		ui.Text(func() string {
			return locales.SubagentsDeliveryFromMany(len(snapMemo.Get().Entries))
		}).Style(deliveryLabelAttrs(r)...)
		buildDeliveryDot(r)
		ui.Text(func() string {
			entries := snapMemo.Get().Entries
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, "@"+collabdata.NormalizeAgentName(e.Agent))
			}
			return strings.Join(names, " · ")
		}).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(faint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.Show(func() bool { return failedCountMemo.Get() > 0 }, func() {
			ui.Text(func() string {
				return locales.SubagentsDeliveryFailedCount(failedCountMemo.Get())
			}).Style(deliveryFailAttrs()...)
		})
		buildDeliveryChevron(r)
	})
}

func buildFallbackDeliveryContent(
	r ui.Reader[theme.Palette],
	rowKey string,
	snapMemo *ui.Memo[collabdata.DeliveryRowSnapshot],
	hovered *ui.Signal[bool],
) {
	ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
		av := display.HashedAvatar("general", nil)
		display.AgentAvatarAnimated(rowKey+"-fallback-av", av, 14, func() display.AvatarMood {
			mood, _ := deliveryEntryMoodAndFailed(collabdata.DeliveryEntry{State: delivery.TaskState(snapMemo.Get().Status)})
			return mood
		}, hovered)
		ui.Text(func() string {
			return cmp.Or(snapMemo.Get().Summary, locales.SubagentsDeliveryFromGeneric())
		}).Style(deliveryLabelAttrs(r)...)
		buildDeliveryChevron(r)
	})
}

func resolveRoleAvatar(host Host, rawAgent string) display.Avatar {
	role := collabdata.NormalizeAgentName(rawAgent)
	if host.RoleAvatars != nil {
		if av, ok := host.RoleAvatars()[role]; ok {
			return av
		}
	}
	return display.HashedAvatar(role, nil)
}

func deliveryEntryState(e collabdata.DeliveryEntry) delivery.TaskState {
	switch strings.ToLower(strings.TrimSpace(string(e.State))) {
	case "queued":
		return delivery.TaskQueued
	case "running":
		return delivery.TaskRunning
	case "failed", "error":
		return delivery.TaskFailed
	case "stopped", "cancelled", "canceled":
		return delivery.TaskStopped
	default:
		return delivery.TaskDone
	}
}

func deliveryEntryMoodAndFailed(e collabdata.DeliveryEntry) (display.AvatarMood, bool) {
	st := deliveryEntryState(e)
	sr := strings.ToLower(strings.TrimSpace(e.StopReason))
	if st == delivery.TaskFailed {
		return display.AvatarMoodFailed, true
	}
	if st == delivery.TaskStopped || (sr != "" && sr != "done" && sr != "completed") {
		return display.AvatarMoodStopped, false
	}
	return display.AvatarMoodDone, false
}

func deliveryEntryOutcomeText(e collabdata.DeliveryEntry) string {
	st := deliveryEntryState(e)
	sr := strings.ToLower(strings.TrimSpace(e.StopReason))
	if st == delivery.TaskFailed {
		return locales.SubagentsDeliveryOutcomeFailed()
	}
	if st == delivery.TaskStopped || (sr != "" && sr != "done" && sr != "completed") {
		return locales.SubagentsDeliveryOutcomeIncomplete()
	}
	return ""
}

func deliveryTooltipText(sn collabdata.DeliveryRowSnapshot) string {
	if len(sn.Entries) == 0 {
		return cmp.Or(sn.Summary, locales.SubagentsDeliveryFromGeneric())
	}
	lines := make([]string, 0, len(sn.Entries))
	fallback := ""
	if len(sn.Entries) == 1 {
		fallback = sn.Summary
	}
	for _, e := range sn.Entries {
		label := cmp.Or(strings.TrimSpace(e.Description), strings.TrimSpace(fallback))
		outcome := deliveryEntryOutcomeText(e)
		if outcome == "" && strings.TrimSpace(string(e.State)) != "" {
			outcome = collabdata.TaskStateLabel(deliveryEntryState(e))
		}
		agent := collabdata.NormalizeAgentName(e.Agent)
		head := "@" + agent
		if label != "" {
			head = locales.SubagentsDeliveryTooltipOne(label, agent)
		}
		if outcome != "" {
			head = head + " — " + outcome
		}
		lines = append(lines, head)
	}
	return strings.Join(lines, "\n")
}

func deliveryLabelAttrs(r ui.Reader[theme.Palette]) []s.Attr {
	return []s.Attr{
		s.FontSize(theme.FontCaption), s.SingleLine(true), s.NoShrink(true),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)))
		}),
	}
}

func deliveryFailAttrs() []s.Attr {
	return []s.Attr{s.FontSize(theme.FontLabel), s.TextColor(s.Palette.Danger), s.SingleLine(true), s.NoShrink(true)}
}

func buildDeliveryDot(r ui.Reader[theme.Palette]) {
	ui.Box().Style(
		s.Width(2), s.Height(2), s.Radius(1), s.NoShrink(true),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.45) })),
	)
}

func buildDeliveryChevron(r ui.Reader[theme.Palette]) {
	faint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(faint), s.NoShrink(true))
}
