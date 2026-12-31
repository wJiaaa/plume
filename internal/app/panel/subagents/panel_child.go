// panel_child.go 实现子智能体面板嵌入式子会话窗格的 6 个行为钩子：
// ModelBadgeTip、Placeholder、EmptySlot、RenderFirstUserMsg、RenderTurnFooter 与 FilterReplyText，
// 以及 WayBack 续跑/重派回退按钮与无子任务空态外壳。
package subagents

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ReportMatchesProse 当任务已结束且终末助手正文与结构化或文本回报结论重复时返回 true，
// 供 FilterReplyText 折叠去重，避免在回报卡上方重复铺屏。
func ReportMatchesProse(det collabdata.TaskSnapshot, replyText string) bool {
	if det.State.IsActive() {
		return false
	}
	norm := func(raw string) string { return strings.Join(strings.Fields(strings.TrimSpace(raw)), " ") }
	rep := norm(replyText)
	if rep == "" {
		return false
	}
	if res := norm(det.ResultText); res != "" && (rep == res || strings.Contains(res, rep)) {
		return true
	}
	if sr, ok := collabdata.ParseStructuredReport(det.Yielded); ok && sr.Summary != "" {
		sum := norm(sr.Summary)
		if rep == sum || strings.Contains(sum, rep) {
			return true
		}
	}
	return false
}

func subagentComposerPlaceholder(det collabdata.TaskSnapshot) string {
	if det.IsProviderNative() {
		return locales.SubagentsComposerNativePH()
	}
	switch det.State {
	case delivery.TaskRunning:
		return locales.SubagentsComposerSteerPH()
	case delivery.TaskQueued:
		return locales.SubagentsComposerQueuedPH()
	default:
		return locales.SubagentsComposerFinishedPH()
	}
}

func (p *panelController) liveTaskDetail(taskID string) collabdata.TaskSnapshot {
	snap := *p.stateMemo.Peek()
	det, _ := snap.SelectedTask()
	if taskID == "" || det.ID == taskID {
		return det
	}
	for _, t := range snap.Tasks {
		if t.ID == taskID {
			return t
		}
	}
	return det
}

func (p *panelController) buildChildPaneConfig(taskID string) ChildPaneConfig {
	det := p.liveTaskDetail(taskID)
	isNative := det.IsProviderNative()
	briefPrefix := fmt.Sprintf("%s-brief-%s", p.viewKey, collabdata.SanitizeKey(taskID))
	// ModelBadgeTip 与 Placeholder 为静态字符串字段，经 ui.Untrack 读取当前语种文案，避免在 DynamicOn 内产生外层信号依赖。
	badgeTip := ui.Untrack(locales.SubagentsModelBadgeTip)
	placeholder := ui.Untrack(func() string { return subagentComposerPlaceholder(det) })
	return ChildPaneConfig{
		ComposerDisabled:   det.State != delivery.TaskRunning || isNative,
		ReadOnlyModelBadge: !isNative,
		ModelBadgeTip:      badgeTip,
		Placeholder:        placeholder,
		EmptySlot: func() {
			p.buildScrollableDetail(taskID)
		},
		RenderFirstUserMsg: func(msgText string, msgID int, _ float32) bool {
			text := cmp.Or(strings.TrimSpace(msgText), strings.TrimSpace(p.liveTaskDetail(taskID).Prompt))
			if text == "" {
				return false
			}
			buildTaskBrief(p.r, fmt.Sprintf("%s-%d", briefPrefix, msgID), text, p.briefOpen)
			return true
		},
		RenderTurnFooter: func(_ float32) {
			p.buildChildTurnFooter(taskID)
		},
		FilterReplyText: func(_ int, isLastReply bool, text string) string {
			if isLastReply && ReportMatchesProse(p.liveTaskDetail(taskID), text) {
				return ""
			}
			return text
		},
	}
}

type turnFooterRenderKey struct {
	id                 string
	state              delivery.TaskState
	resultLen          int
	errorLen           int
	yieldedCount       int
	yieldWarningsCount int
	resumable          bool
	resumedCount       int
	stopReason         string
	incomplete         bool
	finishedAt         int64
}

func (p *panelController) buildChildTurnFooter(taskID string) {
	footerKey := fmt.Sprintf("%s-turn-footer-%s", p.viewKey, collabdata.SanitizeKey(taskID))
	ui.DynamicOn(func() turnFooterRenderKey {
		det, _ := p.stateMemo.Get().SelectedTask()
		return turnFooterRenderKey{
			id:                 det.ID,
			state:              det.State,
			resultLen:          len(det.ResultText),
			errorLen:           len(det.Error),
			yieldedCount:       len(det.Yielded),
			yieldWarningsCount: len(det.YieldWarnings),
			resumable:          det.Resumable,
			resumedCount:       det.ResumedCount,
			stopReason:         det.StopReason,
			incomplete:         det.IsIncomplete(),
			finishedAt:         det.FinishedAt,
		}
	}, func(_ turnFooterRenderKey) {
		snap := *p.stateMemo.Peek()
		det, ok := snap.SelectedTask()
		if !ok {
			return
		}
		hasReport := det.HasReportOutput()
		showWB := det.ShowWayBack()
		if !hasReport && !showWB {
			return
		}
		parentID := cmp.Or(det.ParentSessionID, snap.ParentSessionID, p.liveParentID())
		ui.Column().Key(footerKey).Style(
			s.Width(s.Fill), s.Gap(theme.Space8), s.Padding(theme.Space6, 0, theme.Space4, 0),
		).Children(func() {
			if hasReport {
				buildReportSection(p.r, footerKey+"-report", det, p.copiedUntil)
			}
			if showWB {
				buildWayBackRow(p.r, p.host, footerKey+"-wb", parentID, det, p.wayBackDrafted, p.resumingSig, p.resumeTask)
			}
		})
	})
}

func buildWayBackRow(
	r ui.Reader[theme.Palette],
	host *Host,
	key, parentID string,
	detail collabdata.TaskSnapshot,
	draftedMap map[string]bool,
	resumingSig *ui.Signal[string],
	onResume func(taskID, parentID string),
) {
	directResume := detail.Resumable && host != nil && host.ResumeTask != nil && onResume != nil
	if directResume {
		isResuming := func() bool { return resumingSig != nil && resumingSig.Get() == detail.ID }
		ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key: key + "-btn", Label: locales.SubagentsWayBackContinue, Tooltip: locales.SubagentsWayBackContinue,
				Tone: primitive.ToneSecondary, Radius: primitive.RadiusSM, Height: theme.HeightSM,
				Padding: s.Padding(0, theme.Space8), Justify: s.Center, Disabled: isResuming,
				ExtraStyle: []s.Attr{s.Disabled(s.Opacity(0.42))},
				OnClick: func() {
					if isResuming() {
						return
					}
					onResume(detail.ID, parentID)
				},
				Children: func(_ primitive.InteractiveState) {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
						buildSmallIcon(icons.Play, 12, palInk(r))
						ui.Text(locales.SubagentsWayBackContinue).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightRegular), s.SingleLine(true))
					})
				},
			})
		})
		return
	}

	draftKey := fmt.Sprintf("%s:%d:%d", detail.ID, detail.ResumedCount, detail.FinishedAt)
	draftedSig, baseIcon := ui.NewSignal(draftedMap[draftKey]), icons.RotateCcw
	if detail.Resumable {
		baseIcon = icons.Play
	}
	labelFn := func() string {
		if draftedSig.Get() {
			return locales.SubagentsWayBackPlaced()
		}
		if detail.Resumable {
			return locales.SubagentsWayBackContinue()
		}
		return locales.SubagentsWayBackRedispatch()
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: key + "-btn", Label: labelFn, Tooltip: locales.SubagentsWayBackTooltip,
			Tone: primitive.ToneSecondary, Radius: primitive.RadiusSM, Height: theme.HeightSM,
			Padding: s.Padding(0, theme.Space8), Justify: s.Center, Disabled: draftedSig.Get,
			ExtraStyle: []s.Attr{s.Disabled(s.Opacity(0.42))},
			OnClick: func() {
				if draftedSig.Peek() {
					return
				}
				draftedMap[draftKey] = true
				draftedSig.Set(true)
				if host != nil && host.DraftInParent != nil {
					host.DraftInParent(strings.TrimSpace(parentID), wayBackDraftText(detail), locales.SubagentsWayBackToast())
				}
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.Show(draftedSig.Get, func() { buildSmallIcon(icons.Check, 12, palInk(r)) })
					ui.Show(func() bool { return !draftedSig.Get() }, func() { buildSmallIcon(baseIcon, 12, palInk(r)) })
					ui.Text(labelFn).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightRegular), s.SingleLine(true))
				})
			},
		})
	})
}

func (p *panelController) buildEmptyState() {
	hasSess := func() bool {
		return strings.TrimSpace(cmp.Or(p.stateMemo.Get().ParentSessionID, p.liveParentID())) != ""
	}
	emptySlot := func() {
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			feedback.EmptyState(feedback.EmptySpec{
				Key: p.viewKey + "-empty", Icon: icons.Bot,
				Title: func() string {
					if !hasSess() {
						return locales.SubagentsEmptyNoSession()
					}
					return locales.SubagentsEmptyTitle()
				},
				Subtitle: func() string {
					if !hasSess() {
						return ""
					}
					return locales.SubagentsEmptySubtitle()
				},
			})
		})
	}
	if p.host.BuildChild != nil {
		placeholder := ui.Untrack(func() string {
			if !hasSess() {
				return locales.SubagentsEmptyNoSession()
			}
			return locales.SubagentsEmptyComposerPH()
		})
		p.host.BuildChild("", ChildPaneConfig{
			ComposerDisabled: true,
			Placeholder:      placeholder,
			EmptySlot:        emptySlot,
		})
		return
	}
	emptySlot()
}
