// card.go 实现对话流原生子智能体任务卡 BuildTaskCard：极简无边框 24px 单行点击直达面板，
// 支持流式参数预览、实时账本增量刷新、审批态头像表情与派发前错误降级展示。
package subagentcards

import (
	"cmp"
	"fmt"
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

type taskAvatarKey struct {
	taskID   string
	agent    string
	roleSlot int
}

// BuildTaskCard 渲染对话流中的原生子智能体任务卡（须在 UI 主线程调用，零嵌套滚动条、零 RPC）。
func BuildTaskCard(spec CardSpec, host Host) {
	r := theme.Reader()
	c := ui.Current()
	alive := true

	initSnap := ParseTaskCardSnapshot(spec, host.EngineMeta)
	if host.GetTask != nil && (initSnap.ID != "" || initSnap.ToolCallID != "") {
		if live, ok := host.GetTask(initSnap.ParentSessionID, initSnap.ID, initSnap.ToolCallID); ok {
			live.Agent = collabdata.CleanNativeAgentDisplay(live.Agent, live.Provider, host.EngineMeta)
			initSnap = live
		}
	}
	snapSig := ui.NewSignal(&initSnap)
	snapMemo := ui.NewMemoFunc(func() collabdata.TaskSnapshot { return *snapSig.Get() }, collabdata.TaskSnapshot.Equal)
	cardHover := ui.NewSignal(false)

	var unsub func()
	if host.WatchTasks != nil && host.GetTask != nil {
		unsub = host.WatchTasks(c, func() {
			if !alive {
				return
			}
			cur := *snapSig.Peek()
			if live, ok := host.GetTask(cur.ParentSessionID, cur.ID, cur.ToolCallID); ok {
				live.Agent = collabdata.CleanNativeAgentDisplay(live.Agent, live.Provider, host.EngineMeta)
				if !live.Equal(cur) {
					next := live
					snapSig.Set(&next)
				}
			}
		})
	}
	ui.OnCleanup(func() {
		alive = false
		if unsub != nil {
			unsub()
		}
	})

	cardKey := fmt.Sprintf("subagents-taskcard-%s-%s",
		collabdata.SanitizeKey(cmp.Or(spec.PaneID, "main")),
		collabdata.SanitizeKey(cmp.Or(spec.CallID, initSnap.ToolCallID, initSnap.ID, "card")),
	)
	isFallbackErr := func() bool {
		sn := snapMemo.Get()
		return (spec.IsError || sn.State == delivery.TaskFailed) &&
			strings.TrimSpace(sn.ID) == "" &&
			!collabdata.IsNativeSubagentTool(spec.ToolName)
	}
	openTask := func() {
		if host.OpenTask == nil {
			return
		}
		sn := snapMemo.Peek()
		host.OpenTask(OpenTaskReq{
			ParentSessionID: cmp.Or(sn.ParentSessionID, strings.TrimSpace(spec.SessionID)),
			TaskID:          sn.ID,
			ChildSessionID:  sn.ChildSessionID,
			ToolCallID:      cmp.Or(sn.ToolCallID, strings.TrimSpace(spec.CallID)),
			Agent:           sn.Agent,
		})
	}

	ui.DynamicOn(isFallbackErr, func(fallback bool) {
		if fallback {
			buildTaskCardErrorFallback(r, cardKey+"-err", spec.ToolName, snapMemo)
			return
		}
		buildTaskCardMainButton(r, host, cardKey, snapMemo, cardHover, openTask)
	})
}

func buildTaskCardErrorFallback(
	r ui.Reader[theme.Palette],
	key string,
	toolName string,
	snapMemo *ui.Memo[collabdata.TaskSnapshot],
) {
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
	ui.Row().Key(key).Style(
		s.Height(24), s.Align(s.Center), s.Gap(theme.Space6), s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)),
	).Children(func() {
		ui.Icon(icons.TriangleAlert).Style(s.Width(13), s.Height(13), s.TextColor(danger), s.NoShrink(true))
		ui.Text(cmp.Or(strings.TrimSpace(toolName), "task")).Style(
			s.Font("monospace"), s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
			s.TextColor(s.Palette.Danger), s.SingleLine(true), s.NoShrink(true),
		)
		ui.Text(func() string {
			sn := snapMemo.Get()
			return cmp.Or(strings.TrimSpace(sn.Error), strings.TrimSpace(sn.Description), locales.SubagentsCardDispatchFailed())
		}).Style(
			s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
			s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
	})
}

func buildTaskCardMainButton(
	r ui.Reader[theme.Palette],
	host Host,
	cardKey string,
	snapMemo *ui.Memo[collabdata.TaskSnapshot],
	cardHover *ui.Signal[bool],
	onOpen func(),
) {
	labelFn := func() string {
		sn := snapMemo.Get()
		return sn.Agent + " · " + cmp.Or(strings.TrimSpace(sn.Description), locales.SubagentsSubtaskFallback())
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:     cardKey,
		Label:   labelFn,
		Tooltip: locales.SubagentsCardViewInPanel,
		Tone:    primitive.ToneBare,
		Radius:  primitive.RadiusSM,
		Height:  24,
		Padding: s.Padding(0, theme.Space4, 0, 0),
		Align:   s.Center,
		ExtraStyle: []s.Attr{
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Hover(s.Background(cur.CardHover.Alpha(0.6))) }),
			theme.HoverOf(r),
		},
		OnHover: cardHover.Set,
		OnClick: onOpen,
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
				buildTaskCardAvatar(host, cardKey, snapMemo, cardHover)
				ui.Text(func() string { return snapMemo.Get().Agent }).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)))
					}),
				)
				ui.Box().Style(s.Width(2), s.Height(2), s.Radius(1), s.NoShrink(true),
					s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.55) })))
				ui.Text(func() string {
					return cmp.Or(strings.TrimSpace(snapMemo.Get().Description), locales.SubagentsSubtaskFallback())
				}).Style(s.FontSize(theme.FontCaption), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					s.TextColor(func() s.Color {
						cur := r.Get()
						if snapMemo.Get().State == delivery.TaskFailed {
							return cur.Danger
						}
						return cur.Ink
					}))
			})
		},
	})
}

func buildTaskCardAvatar(
	host Host,
	cardKey string,
	snapMemo *ui.Memo[collabdata.TaskSnapshot],
	cardHover *ui.Signal[bool],
) {
	ui.DynamicOn(func() taskAvatarKey {
		sn := snapMemo.Get()
		return taskAvatarKey{taskID: sn.ID, agent: sn.Agent, roleSlot: sn.RoleSlot}
	}, func(_ taskAvatarKey) {
		sn := snapMemo.Peek()
		role := collabdata.NormalizeAgentName(sn.Agent)
		var base display.Avatar
		var found bool
		if host.RoleAvatars != nil {
			base, found = host.RoleAvatars()[role]
		}
		if !found {
			base = display.HashedAvatar(role, nil)
		}
		av := display.DistinctAvatarVariant(base, sn.RoleSlot)
		display.AgentAvatarAnimated(cardKey+"-av", av, 16, func() display.AvatarMood {
			cur := snapMemo.Get()
			waiting := cur.WaitingApproval
			if !waiting && cur.State.IsActive() && !cur.IsReadOnly() &&
				host.ChildLiveMeta != nil && strings.TrimSpace(cur.ChildSessionID) != "" {
				waiting = host.ChildLiveMeta(strings.TrimSpace(cur.ChildSessionID)).WaitingApproval
			}
			return AvatarMoodForTask(cur.State, waiting)
		}, cardHover)
	})
}
