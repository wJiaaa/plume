// panel.go 实现 plume.subagents 的 PanelTabContributor（右侧「子 Agent / Subagents」面板，快捷键 ⌥⌘U）：
// 彻底移除顶部筛选下拉菜单，重塑为搭载 #002 AI Mascot 的纯净单智能体详情头（常驻零重建）+
// 内嵌 SteerMode ChildPane 与流内简报/报告尾。
package subagents

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	"plume/internal/app/shell/builtin/collab/subagents/nativeview"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func panelPaneID(tabID int) string { return fmt.Sprintf("subagents-tab-%d", tabID) }

// PanelSpecs 声明右侧「子 Agent / Subagents」单实例面板规格（使用 Bot 图标，对齐 Electron）。
func (p *Plugin) PanelSpecs(m locales.Messages) []stateplugins.PluginPanelSpec {
	if !p.enabled.Load() {
		return nil
	}
	msg := bundleFor(m)
	desc := msg.PanelDesc
	if p.app != nil {
		if waitTip := p.waitingApprovalSummary(p.app.ActiveSessionID(), msg); waitTip != "" {
			desc = waitTip
		}
	}
	return []stateplugins.PluginPanelSpec{{
		Kind: domain.PanelKind, Title: msg.PanelTitle, Description: desc, Icon: icons.Bot,
		ShortcutHint: panelShortcutHint(), TailKey: ui.KeyU, Multiple: false, Order: 30,
		Available: func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session },
	}}
}

// CleanupPanelTab 在关闭子 Agent 标签页时释放对应 ChildPane 审批认领与窗格状态。
func (p *Plugin) CleanupPanelTab(tabID int, kind string) {
	if kind != domain.PanelKind {
		return
	}
	if p.childPane != nil {
		p.childPane.Release(panelPaneID(tabID))
	}
	if p.app != nil && p.app.ActiveSessionID() != "" {
		p.manualClosed[p.app.ActiveSessionID()] = true
	}
}

// PanelConsumesEscape 子 Agent 面板无模态拦截，交由宿主默认 Escape 路由。
func (p *Plugin) PanelConsumesEscape(_ int, _ string) bool { return false }

type panelBodyKey struct {
	empty, hasFooter                         bool
	selectedID, selectedSess                 string
	selectedSt                               domain.TaskState
	promptLen, resultLen, errLen, yieldCount int
	activityLen                              int
}

// BuildPanelBody 渲染右侧子 Agent 显微镜面板：顶部为纯净单智能体 AI Mascot 详情头（无筛选下拉菜单），
// 正文 ChildPane 仅随选中任务或结构状态变化重建，杜绝每秒闪白抖动与无效重挂载。
func (p *Plugin) BuildPanelBody(pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() {
		return
	}
	revSig, msg := p.mountUISignal(), bundleFor(m)
	hdrKey := fmt.Sprintf("subagents-hdr-%d-%s", req.TabID, req.SessionID)

	watchRev := func() [3]uint64 {
		var pRev, plRev uint64
		if p.app != nil {
			pRev, plRev = p.app.Signals.Watch(kit.DomainPanel), p.app.Signals.Watch(kit.DomainPlugins)
		}
		return [3]uint64{revSig.Get(), pRev, plRev}
	}
	listTasks := func() []domain.TaskRecord {
		if !p.enabled.Load() || strings.TrimSpace(req.SessionID) == "" {
			return nil
		}
		return p.Registry().Store().ListTasks(req.SessionID)
	}
	hasTasksMemo := ui.NewMemo(func() bool { _ = watchRev(); return len(listTasks()) > 0 })

	ui.Column().Key(fmt.Sprintf("subagents-panel-%d-%s", req.TabID, req.SessionID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(pal.Shell), s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(hasTasksMemo, func() {
			p.buildSingleAgentDetailHeader(pal, msg, req, hdrKey, watchRev, listTasks)
		})
		ui.DynamicOn(func() panelBodyKey {
			_ = watchRev()
			tasks := listTasks()
			if len(tasks) == 0 {
				return panelBodyKey{empty: true}
			}
			sel := p.resolveSelectedTask(req.SessionID, tasks)
			metrics := p.taskMetrics(sel, uiNow())
			hasOut := strings.TrimSpace(sel.ResultText) != "" || len(sel.Yielded) > 0 || len(sel.YieldWarnings) > 0 || strings.TrimSpace(sel.Error) != ""
			needWB := !sel.IsProviderNative() && !sel.State.IsActive() && (metrics.Incomplete || sel.State == domain.TaskFailed || sel.State == domain.TaskStopped)
			return panelBodyKey{
				selectedID: sel.ID, selectedSess: sel.SessionID, selectedSt: sel.State,
				hasFooter: hasOut || needWB, promptLen: len(sel.Prompt), resultLen: len(sel.ResultText),
				errLen: len(sel.Error), yieldCount: len(sel.Yielded) + len(sel.YieldWarnings),
				activityLen: len(sel.ActivityLog) + len(sel.CurrentActivity),
			}
		}, func(bk panelBodyKey) {
			if p.enabled.Load() {
				p.buildPanelBodyFlow(pal, msg, req, bk)
			}
		})
	})
}

func (p *Plugin) buildPanelBodyFlow(pal theme.Palette, msg msgBundle, req stateplugins.PanelBodyReq, bk panelBodyKey) {
	if bk.empty {
		emptyTitle, emptySub := chooseStr(strings.TrimSpace(req.SessionID) == "", msg.NoSessionTitle, msg.EmptyTitle), chooseStr(strings.TrimSpace(req.SessionID) == "", "", msg.EmptySubtitle)
		emptyView := func(ep theme.Palette) {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				feedback.EmptyState(ep, feedback.EmptySpec{Key: fmt.Sprintf("subagents-panel-empty-%d", req.TabID), Icon: icons.Bot, Title: emptyTitle, Subtitle: emptySub})
			})
		}
		if p.app != nil && p.childPane != nil {
			p.childPane.Build(p.app, pal, childchat.Options{PaneID: panelPaneID(req.TabID), Width: req.PanelW, Popout: req.Popout, SteerMode: true, ComposerDisabled: true, Placeholder: msg.SteerPlaceholderEmpty, EmptySlot: emptyView})
		} else {
			emptyView(pal)
		}
		return
	}
	tasks := p.Registry().Store().ListTasks(req.SessionID)
	if len(tasks) == 0 {
		return
	}
	selected := p.resolveSelectedTask(req.SessionID, tasks)
	isNative := selected.IsProviderNative()
	metrics, canSteer, hasFooter := p.taskMetrics(selected, uiNow()), selected.State == domain.TaskRunning && !isNative, bk.hasFooter
	placeholder := chooseStr(isNative, nativeview.ComposerPlaceholder(msg.en, selected.Provider),
		chooseStr(selected.State == domain.TaskRunning, msg.SteerPlaceholderRunning,
			chooseStr(selected.State == domain.TaskQueued, msg.SteerPlaceholderQueued, msg.SteerPlaceholderFinished)))
	renderBrief := func(bp theme.Palette, prompt string, msgID int, _ float32) bool {
		text := chooseStr(strings.TrimSpace(prompt) != "", strings.TrimSpace(prompt), strings.TrimSpace(selected.Prompt))
		if text == "" {
			return false
		}
		p.buildTaskBrief(bp, msg, fmt.Sprintf("%d-%s-%d", req.TabID, selected.ID, msgID), text)
		return true
	}
	var renderFooter func(fp theme.Palette, maxW float32)
	if hasFooter {
		renderFooter = func(fp theme.Palette, _ float32) {
			p.buildTurnReportAndWayBack(fp, msg, req.TabID, req.SessionID, selected, metrics)
		}
	}
	emptyKey := fmt.Sprintf("subagents-empty-flow-%d-%s", req.TabID, selected.ID)
	emptySlot := func(ep theme.Palette) {
		if strings.TrimSpace(selected.Prompt) == "" && !selected.State.IsActive() && !hasFooter && !nativeview.HasBodyContent(selected) {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				feedback.EmptyState(ep, feedback.EmptySpec{Key: emptyKey + "-noout", Icon: icons.Bot, Title: msg.NoOutputTitle})
			})
			return
		}
		ui.Column().Key(emptyKey+"-wrap").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			layout.NativeScroll(ep, emptyKey+"-scroll", p.ui.emptyScrollFor(emptyKey), layout.NativeScrollOptions{}, func() {
				ui.Column().Key(emptyKey).Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10)).Children(func() {
					if strings.TrimSpace(selected.Prompt) != "" {
						p.buildTaskBrief(ep, msg, fmt.Sprintf("%d-%s-empty", req.TabID, selected.ID), selected.Prompt)
					}
					if isNative {
						nativeview.BuildActivityCard(ep, emptyKey+"-act", selected, msg.en)
					}
					if hasFooter {
						p.buildTurnReportAndWayBack(ep, msg, req.TabID, req.SessionID, selected, metrics)
					}
				})
			})
		})
	}

	// 与顶栏 AI Mascot 420ms 融合节奏统一：切换智能体时正文以 140ms 轻柔淡入（ReduceMotion 瞬切），零硬切割裂感。
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	flowWrap := ui.Column().Key(fmt.Sprintf("subagents-body-%d-%s", req.TabID, selected.ID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	)
	if !reduced {
		fadeSpec := ui.Animation{Duration: 140 * time.Millisecond, Ease: theme.EasePlumeOut}
		op := ui.NewAnimated(0, fadeSpec)
		op.Animate(1, fadeSpec)
		flowWrap.Style(ui.LiveOpacity(op))
	}
	flowWrap.Children(func() {
		if p.app != nil && p.childPane != nil && (selected.SessionID != "" || isNative) {
			p.childPane.Build(p.app, pal, childchat.Options{
				PaneID: panelPaneID(req.TabID), SessionID: selected.SessionID, Width: req.PanelW, Popout: req.Popout,
				SteerMode: true, ComposerDisabled: !canSteer, ReadOnlyModelBadge: !isNative, ModelBadgeTip: msg.ModelBadgeTip,
				Placeholder: placeholder, EmptySlot: emptySlot, RenderFirstUserMsg: renderBrief, RenderTurnFooter: renderFooter,
				FilterReplyText: func(_ int, isLastReply bool, text string) string {
					return chooseStr(isLastReply && domain.ReportMatchesProse(selected, text), "", text)
				},
			})
		} else {
			emptySlot(pal)
		}
	})
}

type detailHeaderSnap struct {
	id, agent, desc, badge, statusText, liveAct, colorName string
	state                                                  domain.TaskState
	variant                                                mascot.Variant
	mascotSt                                               mascot.State
	waiting, canStop                                       bool
}

// buildSingleAgentDetailHeader 渲染右侧边栏纯净「单智能体详情头」：
// 26px 高辨识活体 #002 AI Mascot + 角色标题与语义状态徽标 + tnum 耗时/调用数 + 停止钮；
// 彻底移除筛选/切换下拉菜单与多任务叠堆触发器，顶栏常驻局部响应式刷新零整块重建。
func (p *Plugin) buildSingleAgentDetailHeader(
	pal theme.Palette, msg msgBundle, req stateplugins.PanelBodyReq, hdrKey string,
	watchRev func() [3]uint64, listTasks func() []domain.TaskRecord,
) {
	hdrHover := ui.NewSignal(false)
	var mascotReducedFn func() bool
	if p.app != nil {
		mascotReducedFn = func() bool {
			_ = p.app.Signals.Watch(kit.DomainSettings)
			return pal.Reduced || p.app.WatchReduceMotion()
		}
	}

	runningMemo := ui.NewMemo(func() bool {
		_ = watchRev()
		tasks := listTasks()
		if len(tasks) == 0 {
			return false
		}
		return p.resolveSelectedTask(req.SessionID, tasks).State == domain.TaskRunning
	})
	tickSig := mountDynamicSecondTicker(runningMemo.Get)

	snapMemo := ui.NewMemo(func() detailHeaderSnap {
		_ = watchRev()
		if runningMemo.Get() {
			_ = tickSig.Get()
		}
		tasks := listTasks()
		if len(tasks) == 0 {
			return detailHeaderSnap{}
		}
		sel := p.resolveSelectedTask(req.SessionID, tasks)
		waiting := sel.State.IsActive() && p.hasPendingApproval(sel.SessionID)
		metrics := p.taskMetrics(sel, uiNow())
		act := ""
		if sel.State == domain.TaskRunning && !waiting && !metrics.Reconnecting {
			act = p.liveTaskActivity(sel, msg)
		}
		av := p.taskAvatar(req.SessionID, sel.ID, sel.Agent, p.avatarMapFor(req.CWD))
		colName := chooseStr(av.Color != "", string(av.Color), "blue")
		desc := chooseStr(strings.TrimSpace(sel.Description) != "", strings.TrimSpace(sel.Description), msg.DefaultTaskTitle)
		badge := chooseStr(waiting, msg.StatusWaitingApproval, chooseStr(metrics.Reconnecting, msg.ReconnectingLabel, msg.statusLabel(sel.State)))
		return detailHeaderSnap{
			id: sel.ID, agent: sel.Agent, desc: desc, badge: badge, statusText: msg.headerMetaLine(sel.State, metrics),
			liveAct: act, colorName: colName, variant: display.MascotVariantForAvatar(av), state: sel.State,
			mascotSt: p.mascotStateForTask(sel, waiting, act), waiting: waiting, canStop: sel.State.IsActive() && !sel.IsProviderNative(),
		}
	})

	row := ui.Row().Key(hdrKey).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space10), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.Line),
	)
	row.OnHover(hdrHover.Set)
	row.Children(func() {
		ui.DynamicOn(func() [2]string {
			sn := snapMemo.Get()
			return [2]string{sn.colorName, string(sn.variant)}
		}, func(mk [2]string) {
			if mk[0] == "" {
				return
			}
			mascot.WithPalette(pal, func() mascot.State { return snapMemo.Get().mascotSt }, mascot.Options{
				Key: hdrKey + "-mascot-" + mk[1] + "-" + mk[0], Variant: mascot.Variant(mk[1]), Size: 26, ColorName: mk[0],
				ReducedFn: mascotReducedFn, HostHovered: hdrHover.Get,
				LabelFn: func() string { sn := snapMemo.Get(); return "@" + sn.agent + " " + sn.desc },
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Text(func() string { return snapMemo.Get().desc }).Key(hdrKey+"-title").Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold),
					s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				ui.Box().Key(hdrKey+"-badge").Style(
					s.NoShrink(true), s.Padding(1, theme.Space6), s.Radius(pal.RSM),
					s.Background(func() s.Color { bg, _ := headerBadgeColors(snapMemo.Get(), pal); return bg }),
				).Children(func() {
					ui.Text(func() string { return snapMemo.Get().badge }).Style(
						s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
						s.TextColor(func() s.Color { _, fg := headerBadgeColors(snapMemo.Get(), pal); return fg }),
					)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6), s.Overflow(s.Clip)).Children(func() {
				ui.Text(func() string { return "@" + snapMemo.Get().agent }).Style(
					s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true),
				)
				ui.Show(func() bool { return snapMemo.Get().statusText != "" }, func() {
					ui.Text(func() string { return snapMemo.Get().statusText }).Style(
						s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						s.TextColor(func() s.Color {
							sn := snapMemo.Get()
							return chooseColor(sn.state == domain.TaskFailed, pal.Danger, chooseColor(sn.waiting, pal.Accent, pal.InkFaint))
						}),
					)
				})
				ui.Show(func() bool { return snapMemo.Get().liveAct != "" }, func() {
					ui.Text(func() string { return snapMemo.Get().liveAct }).Style(
						s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(2), s.MinWidth(0),
					)
				})
			})
		})
		ui.Show(func() bool { return snapMemo.Get().canStop }, func() {
			action.IconButton(pal, action.IconSpec{
				Key: hdrKey + "-stop", Icon: icons.CircleStop, Label: msg.StopBtn, Tooltip: msg.StopTaskTip,
				Size: theme.HeightSM, IconSize: 15, Tone: action.IconToneDangerHover, ShrinkZero: true,
				OnClick: func() {
					if tid := snapMemo.Peek().id; tid != "" {
						_, _ = p.Registry().StopTask("", tid)
						p.bumpUI(kit.DomainPanel, kit.DomainPlugins)
					}
				},
			})
		})
	})
}

func headerBadgeColors(sn detailHeaderSnap, pal theme.Palette) (bg, fg s.Color) {
	switch {
	case sn.state == domain.TaskFailed:
		return pal.Danger.Alpha(0.14), pal.Danger
	case sn.waiting:
		return pal.Accent.Alpha(0.14), pal.Accent
	case sn.state == domain.TaskDone:
		return pal.Ok.Alpha(0.14), pal.Ok
	case sn.state == domain.TaskRunning:
		return pal.Ink.Alpha(0.08), pal.InkMuted
	default:
		return pal.Ink.Alpha(0.06), pal.InkFaint
	}
}

func (p *Plugin) resolveSelectedTask(parentID string, tasks []domain.TaskRecord) domain.TaskRecord {
	selID := p.selectedTask[parentID]
	for _, t := range tasks {
		if t.ID == selID {
			return t
		}
	}
	return orderRosterTasks(tasks)[0]
}

func (p *Plugin) buildWayBackRow(pal theme.Palette, msg msgBundle, key, parentID string, t domain.TaskRecord) {
	draftKey := fmt.Sprintf("%s:%d:%d", t.ID, t.ResumedCount, t.FinishedAt)
	draftedSig := ui.NewSignal(p.ui.wayBackDrafted[draftKey])
	baseLabel, baseIcon, draftText := msg.RedispatchBtn, icons.RotateCcw, msg.redispatchDraft(t)
	if t.Resumable {
		baseLabel, baseIcon, draftText = msg.ContinueBtn, icons.Play, msg.continueDraft(t)
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		ui.DynamicOn(draftedSig.Get, func(drafted bool) {
			label, icon := chooseStr(drafted, msg.DraftedBtn, baseLabel), baseIcon
			if drafted {
				icon = icons.Check
			}
			action.Button(pal, action.ButtonSpec{
				Key: key + "-btn", Label: label, Tooltip: msg.WayBackTip, Icon: icon, Tone: action.ToneSecondary, Size: action.SizeSM, Disabled: drafted,
				OnClick: func() {
					p.ui.wayBackDrafted[draftKey] = true
					draftedSig.Set(true)
					p.DraftInParentComposer(parentID, draftText, msg.DraftFilledToast)
				},
			})
		})
	})
}
