// chat_message_footer.go 负责消息操作栏与停机/失败续跑提示渲染。
package transcript

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type tailRenderKey struct {
	mode       uint8 // 0=none, 1=running, 2=failed, 3=resume
	msgID      int
	stopReason session.TurnStopReason
	text       string
	hint       string
	hasBgWork  bool
	aborted    bool
}

// buildTranscriptTailFor 以静态快照渲染转录底部运行行或停下/失败续写行（供非列表单测直接调用）。
func (a *view) buildTranscriptTailFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	turnMsgs []*statetranscript.ChatMessage,
	last *statetranscript.ChatMessage,
	running, revealed bool,
) {
	a.buildTranscriptTailLiveFor(
		view,
		cp,
		func() []*statetranscript.ChatMessage { return turnMsgs },
		func() *statetranscript.ChatMessage { return last },
		func() bool { return running },
		func() bool { return revealed },
	)
}

// buildTranscriptTailLiveFor 在目标窗格转录最底部响应式渲染运行行或停下/失败续写行，
// 运行态直连 chatrun.BuildRunningIndicatorForLive，跨步切换绝不卸载重挂。
func (a *view) buildTranscriptTailLiveFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	readTurnMsgs func() []*statetranscript.ChatMessage,
	readLast func() *statetranscript.ChatMessage,
	readRunning, readRevealed func() bool,
) {
	a.buildTranscriptTailLiveWithHandoffFor(view, cp, readTurnMsgs, readLast, readRunning, readRevealed, nil)
}

func (a *view) resolveTailRenderKey(
	view *state.SessionView,
	cp *pane.ChatPane,
	sid string,
	m locales.Messages,
	last *statetranscript.ChatMessage,
	running, revealed bool,
) tailRenderKey {
	hideTodoNote := (cp == nil || !cp.IsChild()) && cards.HasVisiblePlanCard(a.app, view, sid)
	hideResumeRow := cp != nil && cp.Child.SteerMode && cp.Child.RenderTurnFooter != nil
	hasBgWork, aborted := cards.HasBlockingBackgroundWork(a.app, sid), isTurnAbortedOrCanceled(view, last)
	stopReason := session.StopReasonDone
	if view != nil && view.LastStop != nil {
		stopReason = view.LastStop.Reason
	}
	if last == nil {
		if !running && !hideResumeRow {
			if note := resumeNoteForStoppedTurn(m, view, nil, hideTodoNote, hasBgWork); note != "" {
				return tailRenderKey{mode: 3, stopReason: stopReason, text: note, hasBgWork: hasBgWork, aborted: aborted}
			}
		}
		return tailRenderKey{}
	}
	if running || !last.Done || !revealed {
		return tailRenderKey{mode: 1}
	}
	if last.Failed != "" {
		return tailRenderKey{mode: 2, msgID: last.Id, stopReason: stopReason, text: last.Failed, hint: last.FailedHint, hasBgWork: hasBgWork, aborted: aborted}
	}
	if !hideResumeRow {
		if note := resumeNoteForStoppedTurn(m, view, last, hideTodoNote, hasBgWork); note != "" {
			return tailRenderKey{mode: 3, msgID: last.Id, stopReason: stopReason, text: note, hasBgWork: hasBgWork, aborted: aborted}
		}
	}
	return tailRenderKey{}
}

func (a *view) buildTranscriptTailLiveWithHandoffFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	readTurnMsgs func() []*statetranscript.ChatMessage,
	readLast func() *statetranscript.ChatMessage,
	readRunning, readRevealed func() bool,
	handoff *chatrun.HandoffState,
) {
	pal, sid := theme.Reader(), paneSessionID(cp, view)
	readMsgs := localeMsgsReader()
	modeMemo := ui.NewMemo(func() tailRenderKey {
		if sig := a.app.ViewSignal(sid, view); sig != nil {
			_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchTodo()
		}
		_, _ = a.app.AgentRuntime.Workflow.WatchPlanModeRev(), a.app.BgJobsAndWakeupsRev()
		if pk := sid; pk != "" || view != nil {
			if pk == "" {
				pk = view.UiKey()
			}
			a.app.AgentRuntime.Workflow.EnsureInit()
			_ = a.app.AgentRuntime.Workflow.Plans.SessionSignal(pk).Get()
		}
		last, running, revealed := readLast(), readRunning != nil && readRunning(), readRevealed == nil || readRevealed()
		return a.resolveTailRenderKey(view, cp, sid, readMsgs(), last, running, revealed)
	})

	ui.DynamicOn(modeMemo.Get, func(tk tailRenderKey) {
		switch tk.mode {
		case 0:
			return
		case 1:
			chatrun.BuildRunningIndicatorForLiveWithHandoff(a.app, view, cp, readTurnMsgs, readLast, handoff)
			return
		}
		var continueAction, retryAction func()
		// 只读与 SteerMode 托管子窗格不允许以 CauseHuman 自行续跑或重试。
		canStartOwnTurn := cp == nil || cp.Child.CanStartOwnTurn()
		if !tk.hasBgWork && canStartOwnTurn {
			continueAction = func() {
				if sid != "" && a.host.ContinueSession != nil {
					a.host.ContinueSession(sid)
				} else if a.host.ContinueCurrent != nil {
					a.host.ContinueCurrent()
				}
			}
		}
		if !tk.aborted && canStartOwnTurn {
			retryAction = func() {
				a.app.RequestRetryConfirmation(paneID(cp), sid)
			}
		}
		var diagAction func()
		if sid != "" && a.host.ExportSessionDiagnostic != nil {
			diagSID := sid
			diagAction = func() { a.host.ExportSessionDiagnostic(diagSID) }
		}
		if tk.mode == 2 {
			ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("fail-card-%d", tk.msgID))).Style(
				s.Width(s.Fill), s.MaxWidth(560), s.Padding(12, 14), s.Gap(6), s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RCard), s.Background(cur.Danger.Alpha(0.05).Over(cur.Card)), s.BorderColor(cur.Danger.Alpha(0.26).Over(cur.Line)))
				}),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.CircleAlert).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Danger), s.NoShrink(true))
					ui.Text(tk.text).Style(s.FontSize(13.5), s.LineHeight(1.45), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0)).Selectable()
					if tk.hint == "check-key" || tk.hint == "check-model" {
						tipFn := func() string {
							if tk.hint == "check-model" {
								return locales.ChatOpenSettingsCheckModel()
							}
							return locales.ChatOpenSettingsCheckKey()
						}
						a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("fail-settings-%d", tk.msgID)), icons.Settings, locales.ChatGoToSettings, tipFn, func() {
							a.app.OpenSettings(statenav.SecModels)
							a.focusMainIfPopout(cp)
						})
					}
					if diagAction != nil {
						a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("fail-diag-%d", tk.msgID)), icons.FileArchive, locales.ChatExportDiagnostic, locales.ChatExportDiagnosticTooltip, diagAction)
					}
					if continueAction != nil {
						a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("fail-cont-%d", tk.msgID)), icons.Play, locales.ChatContinue, locales.ChatContinueTooltip, continueAction)
					}
					if retryAction != nil {
						a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("fail-retry-%d", tk.msgID)), icons.RotateCcw, locales.RetryConfirmButton, locales.ChatRegenerateTooltip, retryAction)
					}
				})
			})
			return
		}
		var resumeDiagAction func()
		switch tk.stopReason {
		case session.StopReasonError, session.StopReasonStalled, session.StopReasonMaxTurns, session.StopReasonInterrupted:
			resumeDiagAction = diagAction
		}
		a.buildResumeRowFor(cp, tk.text, tk.stopReason, tk.msgID, readMsgs, continueAction, retryAction, resumeDiagAction)
	})
}

func (a *view) focusMainIfPopout(cp *pane.ChatPane) {
	if cp != nil && cp.IsPopout() && a.app.Host.FocusMainWindow != nil {
		a.app.Host.FocusMainWindow()
	}
}

func isTurnAbortedOrCanceled(view *state.SessionView, last *statetranscript.ChatMessage) bool {
	if view != nil && view.LastStop != nil && view.LastStop.Reason == session.StopReasonInterrupted {
		return true
	}
	if last == nil || strings.TrimSpace(last.Failed) == "" {
		return false
	}
	low := strings.ToLower(last.Failed)
	return strings.Contains(low, "canceled") || strings.Contains(low, "cancelled") || strings.Contains(low, "aborted") ||
		(view != nil && view.LastStop != nil && view.LastStop.Reason == session.StopReasonAborted)
}

// resumeNoteForStoppedTurn 根据持久化的 TurnStop、末尾消息状态与未完成待办映射停机恢复文案。
// 当存在活跃子智能体/后台任务等待自动回传（hasBgWork=true）时，不误展示历史 StopReasonStalled 停滞告警。
func resumeNoteForStoppedTurn(m locales.Messages, view *state.SessionView, last *statetranscript.ChatMessage, hideIncompleteTodo, hasBgWork bool) string {
	if view != nil && view.LastStop != nil {
		switch view.LastStop.Reason {
		case session.StopReasonDone, "":
		case session.StopReasonAborted:
			return m.ResumeStoppedUser()
		case session.StopReasonError:
			if strings.TrimSpace(view.LastStop.Error) != "" {
				return view.LastStop.Error
			}
			return m.ResumeStoppedError()
		case session.StopReasonInterrupted:
			return m.ResumeStoppedInterrupt()
		case session.StopReasonMaxTurns:
			if strings.TrimSpace(view.LastStop.Error) != "" {
				return view.LastStop.Error
			}
			return m.LoopMaxStepsLimit()
		case session.StopReasonStalled:
			if hasBgWork {
				return ""
			}
			if strings.TrimSpace(view.LastStop.Error) != "" {
				return view.LastStop.Error
			}
			return m.LoopStalled()
		}
	}
	if last != nil && last.Stopped {
		return m.ResumeStoppedUser()
	}
	if !hideIncompleteTodo {
		if n := cards.CountIncompleteTodos(view); n > 0 {
			return m.ResumeIncompleteTodos(n)
		}
	}
	return ""
}

// buildResumeRowFor 渲染消息底部的极简纯字停机恢复行：
// 用户主动暂停采用零外框布局（极细双竖微标 + 静音说明 + 1px 细竖线 + 无描边纯字悬停动作），延续运行态轻盈呼吸感；
// 异常停滞/上限/错误采用无描边极淡琥珀柔底 + 5px 状态点与同款纯字动作，杜绝套娃双框与多图标噪音。
func (a *view) buildResumeRowFor(
	cp *pane.ChatPane,
	note string,
	stopReason session.TurnStopReason,
	msgID int,
	readMsgs func() locales.Messages,
	continueAction, retryAction, diagAction func(),
) {
	pal := theme.Reader()
	isWarning := stopReason == session.StopReasonStalled ||
		stopReason == session.StopReasonMaxTurns ||
		stopReason == session.StopReasonError
	hasActions := continueAction != nil || retryAction != nil || diagAction != nil

	rowAttrs := []s.Attr{
		s.AlignSelf(s.Start),
		s.MaxWidth(s.Percent(100)),
		s.MinHeight(26),
		s.Align(s.Center),
		s.Wrap(true),
		s.GapX(theme.Space4),
		s.GapY(theme.Space4),
	}
	if isWarning {
		rowAttrs = append(rowAttrs,
			s.Padding(5, 6, 5, 10),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				bg := cur.Warning.Alpha(theme.Lerp(0.06, 0.09, cur.DarkMix))
				return s.Of(s.Radius(cur.RSM), s.Background(bg))
			}),
		)
	}

	ui.Box().Style(s.Width(s.Fill), s.MaxWidth(620)).Children(func() {
		var rowEl, statusEl, actionsEl ui.Element
		wrappedSig := ui.NewSignal(false)
		if hasActions {
			ui.AfterFrame(func() {
				if !rowEl.Valid() || !statusEl.Valid() || !actionsEl.Valid() {
					return
				}
				rowR := rowEl.Bounds()
				stR := statusEl.Bounds()
				actR := actionsEl.Bounds()
				if rowR.W <= 0 || stR.W <= 0 || actR.W <= 0 {
					return
				}
				cur := wrappedSig.Peek()
				next := cur
				if !cur {
					if actR.Y > stR.Y+8 {
						next = true
					}
				} else if stR.H <= 22 && stR.W+actR.W+24 <= rowR.W {
					// 预留 24px（含竖线宽度、间距与 8px 滞回带），避免容器临界宽度处隐藏/显现竖线来回抖动。
					next = false
				}
				if next != cur {
					wrappedSig.Set(next)
				}
			})
		}

		ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("resume-%d", msgID))).Ref(&rowEl).Style(rowAttrs...).Children(func() {
			textTone := primitive.TextFaint
			statusAlign := s.Center
			if isWarning {
				textTone = primitive.TextMuted
				statusAlign = s.Start
			}
			ui.Row().Ref(&statusEl).Style(s.Align(statusAlign), s.Gap(theme.Space6), s.Shrink(1), s.MinWidth(0)).Children(func() {
				if isWarning {
					// 12.5px×1.4 首行几何中心为 6.25pt，叠加 0.75pt 中文字形光学下沉得到 7pt，保证单行与多行均贴合首行中线。
					ui.Box().Style(
						s.Width(5), s.Height(5), s.Radius(3), s.NoShrink(true),
						s.Margin(7, 0, 0, 0),
						s.Background(s.Palette.Warning),
					)
				} else {
					buildResumePauseMark(pal)
				}
				primitive.Text(primitive.TextSpec{
					Value:      func() string { return note },
					Size:       primitive.SizeSmall,
					Tone:       textTone,
					LineHeight: 1.4,
					ExtraStyle: []s.Attr{s.Shrink(1), s.MinWidth(0)},
				})
			})
			if !hasActions {
				return
			}
			// 竖线左侧补 6px 外距配合 4px 行间距得到 10px 视觉留白，与右侧 4px 行间距加按钮 7px 左内边距（11px）光学对称；
			// 视觉下沉 0.75pt 对齐中英文字形光学中线，窄容器换行到第二行时收起竖线，避免行首悬空残留分隔符。
			ui.Show(func() bool { return !wrappedSig.Get() }, func() {
				ui.Box().Style(
					s.Width(1), s.Height(10), s.NoShrink(true),
					s.Margin(0, 0, 0, theme.Space6),
					s.Y(0.75),
					s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
						if isWarning {
							return cur.Warning.Alpha(theme.Lerp(0.22, 0.28, cur.DarkMix))
						}
						return cur.Line
					})),
				)
			})
			ui.Row().Ref(&actionsEl).Style(s.Align(s.Center), s.Gap(theme.Space2), s.Wrap(true), s.NoShrink(true)).Children(func() {
				if continueAction != nil {
					buildResumeTextAction(
						paneScopedKey(cp, fmt.Sprintf("resume-cont-%d", msgID)),
						func() string { return readMsgs().ChatContinue() },
						func() string { return readMsgs().ChatContinueTooltip() },
						true,
						continueAction,
					)
				}
				if retryAction != nil {
					buildResumeTextAction(
						paneScopedKey(cp, fmt.Sprintf("resume-retry-%d", msgID)),
						func() string { return readMsgs().RetryConfirmButton() },
						func() string { return readMsgs().ChatRegenerateTooltip() },
						continueAction == nil,
						retryAction,
					)
				}
				if diagAction != nil {
					buildResumeTextAction(
						paneScopedKey(cp, fmt.Sprintf("resume-diag-%d", msgID)),
						func() string { return readMsgs().ChatExportDiagnostic() },
						func() string { return readMsgs().ChatExportDiagnosticTooltip() },
						continueAction == nil && retryAction == nil,
						diagAction,
					)
				}
			})
		})
	})
}

func buildResumePauseMark(pal ui.Reader[theme.Palette]) {
	barCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	// 因为中英文字形墨迹中线较行盒几何中心略低约 0.75pt，所以视觉微调下沉 0.75pt 与「已暂停」光学居中。
	ui.Row().Style(s.Align(s.Center), s.Gap(2.5), s.NoShrink(true), s.Y(0.75)).Children(func() {
		ui.Box().Style(s.Width(1.75), s.Height(9), s.Radius(1), s.Background(barCol))
		ui.Box().Style(s.Width(1.75), s.Height(9), s.Radius(1), s.Background(barCol))
	})
}

func buildResumeTextAction(key string, labelFn, tipFn func() string, primary bool, onClick func()) {
	tone := primitive.ToneSubtle
	weight := theme.WeightRegular
	if primary {
		tone = primitive.ToneGhost
		weight = theme.WeightMedium
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      labelFn,
		Tooltip:    tipFn,
		Tone:       tone,
		Radius:     primitive.RadiusSM,
		Height:     theme.HeightSM,
		Padding:    s.Padding(0, 7),
		ShrinkZero: true,
		PressScale: theme.PressScaleDown,
		OnClick:    onClick,
		Children: func(st primitive.InteractiveState) {
			primitive.Text(primitive.TextSpec{
				Value:      labelFn,
				Size:       primitive.SizeSmall,
				Weight:     weight,
				Color:      st.Fg,
				SingleLine: true,
			})
		},
	})
}

func (a *view) quietIconButton(key string, icon *ui.SVG, labelFn, tipFn func() string, onClick func()) {
	action.IconButton(action.IconSpec{
		Key:      key,
		Icon:     icon,
		Label:    labelFn,
		Tooltip:  tipFn,
		Size:     20,
		IconSize: 11,
		Radius:   theme.Peek().RSM,
		OnClick:  onClick,
	})
}

// buildUserMessageActionsFor 对齐旧 Plume UserBubble.tsx，所有会话操作优先走目标会话回调。
func (a *view) buildUserMessageActionsFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	hoverTarget ui.Element,
	targetHovered, readLastUser, readRunning func() bool,
) {
	c, pal := ui.Current(), theme.Reader()
	readMsgs := localeMsgsReader()
	readRed := a.reducedReader(pal)
	sid := paneSessionID(cp, view)
	copiedSig := ui.NewSignal(false)
	action.ActionRow(action.ActionRowSpec{
		Key:         paneScopedKey(cp, fmt.Sprintf("actions-%d", m.Id)),
		Gap:         action.ActionRowUserGap,
		Hovered:     targetHovered,
		FocusTarget: hoverTarget,
		Copied:      copiedSig,
		Reduced:     readRed,
		Children: func() {
			if !m.CreatedAt.IsZero() {
				sentNow := c.Now()
				ui.Text(func() string {
					return kit.FormatSentAtFor(readMsgs(), m.CreatedAt, sentNow)
				}).Style(
					s.FontSize(12),
					s.TextColor(palFaint(pal)),
					s.FontFeatures("tnum"),
				).Tooltip(m.CreatedAt.Format("2006/01/02 15:04:05"))
			}
			a.copyMiniButtonFor(view, cp, m, copiedSig)
			// 新发乐观消息落盘前 Seq 为 -1，回填 UserSeq 后仅响应式挂载操作钮，不重建整颗用户气泡。
			ui.Show(func() bool {
				_ = a.app.ViewSignal(sid, view).WatchMessages()
				return m.Seq >= 0
			}, func() {
				if cp == nil || cp.Child.CanStartOwnTurn() {
					ui.DynamicOn(func() [2]bool {
						return [2]bool{readLastUser != nil && readLastUser(), readRunning != nil && readRunning()}
					}, func(st [2]bool) {
						isLastUser, sessionRunning := st[0], st[1]
						undoTipFn := func() string {
							if sessionRunning {
								return locales.ChatRevertDisabledRunning()
							}
							return locales.ChatRevertEditLabel()
						}
						editTipFn := func() string {
							if sessionRunning {
								return locales.ChatEditDisabledRunning()
							}
							if !isLastUser {
								return locales.ChatEditDisabledNotLast()
							}
							return locales.ChatEditResendLabel()
						}
						action.IconButton(action.IconSpec{
							Key:      paneScopedKey(cp, fmt.Sprintf("revert-%d", m.Id)),
							Icon:     icons.Undo,
							Label:    locales.ChatRevertEditLabel,
							Tooltip:  undoTipFn,
							Size:     26,
							IconSize: 12.5,
							Radius:   theme.Peek().RBtn,
							Disabled: func() bool { return sessionRunning },
							OnClick: func() {
								a.app.WindowForPane(cp).SetConfirmTarget(paneID(cp), sid)
								if a.host.RequestRevertMessage != nil {
									a.host.RequestRevertMessage(cp, m, isLastUser)
								}
							},
						})
						action.IconButton(action.IconSpec{
							Key:      paneScopedKey(cp, fmt.Sprintf("edit-%d", m.Id)),
							Icon:     icons.Pencil,
							Label:    locales.ChatEditResendLabel,
							Tooltip:  editTipFn,
							Size:     26,
							IconSize: 12.5,
							Radius:   theme.Peek().RBtn,
							Disabled: func() bool { return sessionRunning || !isLastUser },
							OnClick: func() {
								if a.host.BeginInlineEdit != nil {
									a.host.BeginInlineEdit(cp, m)
								}
								a.app.ViewSignal(sid, view).BumpMeta()
							},
						})
					})
				}
				if cp == nil || !cp.IsChild() {
					action.IconButton(action.IconSpec{
						Key:      paneScopedKey(cp, fmt.Sprintf("fork-user-%d", m.Id)),
						Icon:     icons.Split,
						Label:    locales.ChatForkHere,
						Tooltip:  locales.ChatForkHere,
						Size:     26,
						IconSize: 12.5,
						Radius:   theme.Peek().RBtn,
						Rotate90: true,
						OnClick: func() {
							if a.host.ForkAtMessage != nil {
								a.host.ForkAtMessage(cp, m)
							}
						},
					})
				}
			})
		},
	})
}

// buildReplyActionsFor 渲染回复底栏：悬停或聚焦时平滑淡入，
// 左侧放置操作图标按钮（复制 / 重试 / 分叉与插件槽位），右侧内联展示相对时间与轮次统计摘要。
func (a *view) buildReplyActionsFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	hoverTarget ui.Element,
	targetHovered func() bool,
	isLastRound bool,
	turnHovered func() bool,
	stats *statetranscript.TurnFooterStats,
	sessionRunning bool,
) {
	pal := theme.Reader()
	readMsgs := localeMsgsReader()
	readRed := a.reducedReader(pal)
	sid := paneSessionID(cp, view)
	replySID := sid
	if replySID == "" {
		replySID = a.app.CurrentID
	}
	replyTarget := fmt.Sprintf("msg:%d", m.Id)
	if m.Seq >= 0 {
		replyTarget = fmt.Sprintf("seq:%d", m.Seq+1)
	}
	copiedSig := ui.NewSignal(false)
	action.ActionRow(action.ActionRowSpec{
		Key:     paneScopedKey(cp, fmt.Sprintf("actions-%d", m.Id)),
		Gap:     action.ActionRowReplyGap,
		OffsetX: action.ActionRowReplyOffsetX,
		AlwaysShown: func() bool {
			return a.host.HasActiveReplyActionForTarget != nil && a.host.HasActiveReplyActionForTarget(replySID, replyTarget)
		},
		Hovered:         targetHovered,
		ExternalHovered: turnHovered,
		FocusTarget:     hoverTarget,
		Copied:          copiedSig,
		Reduced:         readRed,
		Children: func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(action.ActionRowReplyGap), s.NoShrink(true)).Children(func() {
				a.buildArcReplyCoreControlsFor(view, cp, m, sid, isLastRound, sessionRunning, copiedSig)
				if a.host.BuildReplyActionsForTarget != nil {
					a.host.BuildReplyActionsForTarget(replySID, replyTarget)
				} else if a.host.BuildReplyActions != nil {
					a.host.BuildReplyActions(replySID)
				}
			})
			cards.BuildTurnMetaInline(paneScopedKey(cp, fmt.Sprintf("turn-meta-%d", m.Id)), m.CreatedAt, stats, readMsgs, pal)
		},
	})
	a.buildExternalTurnFooterFor(cp, sid, m.Id)
}

func (a *view) copyMiniButtonFor(view *state.SessionView, cp *pane.ChatPane, m *statetranscript.ChatMessage, copiedSig *ui.Signal[bool]) {
	readMsgs := localeMsgsReader()
	spec := action.CopySpec{
		Key:      paneScopedKey(cp, fmt.Sprintf("copy-%d", m.Id)),
		Label:    locales.CommonCopy,
		Tooltip:  locales.ChatCopyMessageTooltip,
		Text:     func() string { return a.formatMessageForCopy(view, cp, m) },
		Copied:   copiedSig,
		Size:     30,
		IconSize: 15,
		Radius:   theme.Peek().RBtn,
	}
	if m != nil && m.Mine && len(m.Images) > 0 && a.host.Composer != nil && a.host.Composer.BuildMessageClipboardData != nil {
		buildClipboardData := a.host.Composer.BuildMessageClipboardData
		spec.OnWrite = func(fallbackText string) {
			c := ui.Current()
			if data, ok := buildClipboardData(fallbackText, m.Images, m.FileRefs, m.Text, ui.Untrack(readMsgs)); ok {
				c.Clipboard().SetData(data)
				return
			}
			c.WriteClipboard(fallbackText)
		}
	}
	if m != nil && !m.Mine && a.host.PageCopy != nil {
		spec.OnWrite = func(reply string) { a.copyReplyWithPages(view, cp, m, reply, ui.Untrack(readMsgs)) }
	}
	kit.CopyIconButton(spec)
}
