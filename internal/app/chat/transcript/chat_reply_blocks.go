// chat_reply_blocks.go 渲染助手 Markdown 正文段、可折叠思考过程块与自动重试状态行。
package transcript

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) transformReplyText(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, raw string, streaming, hideFollowup bool) string {
	out := raw
	if hideFollowup {
		if streaming {
			out = nativeui.StripStreamingFollowup(out)
		} else {
			out = nativeui.StripFollowup(out)
		}
	}
	if a.PluginSurfaces != nil {
		out = a.PluginSurfaces.ApplyReplyTransforms(out)
	}
	if !streaming && cp != nil && cp.Child.FilterReplyText != nil {
		out = cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), out)
	}
	return out
}

// buildReplySegmentFor 渲染一段回复正文与操作栏：历史已完成回复直走静态 markdown.View；流式回复消费 msg.EnsureStream() 走 markdown.Stream + 释放层追高。
func (a *view) buildReplySegmentFor(view *state.SessionView, cp *pane.ChatPane, mdOpts *markdown.Options, m *state.ChatMessage, userSeq int, isLastRound, showActions bool, stats *state.TurnFooterStats, sessionRunning bool, onReveal func(bool), p theme.Palette) {
	col := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msg-%d", m.Id))).Style(s.Width(s.Fill), s.Gap(4))
	colHovered := ui.NewSignal(false)
	col.OnHover(colHovered.Set)
	cwd, hideFollowup := a.paneCWD(cp, view), a.shouldHideFollowupFor(view, cp, m)

	if m.Done && m.Pace == nil {
		if onReveal != nil {
			ui.Current().Post(func() { onReveal(true) })
		}
		suppressed := cp != nil && cp.Child.FilterReplyText != nil && strings.TrimSpace(cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), m.Text)) == ""
		col.Children(func() {
			if m.Text != "" && !suppressed {
				chatmd.ConfigureMarkdownOptionsForPane(a.App, a.host.Markdown, cp, mdOpts, p, cwd, m.Id, chatmd.KindReply)
				markdown.View(a.transformReplyText(view, cp, m, m.Text, false, hideFollowup), mdOpts).Key(paneScopedKey(cp, fmt.Sprintf("md-%d", m.Id)))
			}
			if showActions && !suppressed && strings.TrimSpace(m.Text) != "" {
				a.buildReplyActionsFor(view, cp, m, col, colHovered.Get, userSeq, isLastRound, nil, stats, sessionRunning, p)
			}
		})
		return
	}

	c, reduced := ui.Current(), a.ReduceMotion() || p.Reduced
	m.Streamed = true
	ss, vp := m.EnsureStream(), a.TranscriptViewportFor(cp, view)
	renderedSig, streamDoneSig, liveGrowthSig, suppressedSig := ui.NewSignal(""), ui.NewSignal(false), ui.NewSignal(true), ui.NewSignal(false)

	var wakeCancel func()
	var wakeLoop *ui.FrameLoop
	stopWake := func() {
		if wakeCancel != nil {
			wakeCancel()
			wakeCancel = nil
		}
		if wakeLoop != nil {
			wakeLoop.Stop()
			wakeLoop = nil
		}
	}
	ui.OnCleanup(stopWake)

	var advancePace func(time.Time)
	advancePace = func(now time.Time) {
		stopWake()
		raw := m.Text
		if ss != nil {
			if st := ss.Text.Peek(); (len(st) > len(raw) || m.Done) && (st != "" || m.Text == "") {
				raw = st
			}
		}
		done := m.Done || (ss != nil && ss.Done.Peek())
		if done && cp != nil && cp.Child.FilterReplyText != nil && strings.TrimSpace(cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), raw)) == "" {
			suppressedSig.Set(true)
			streamDoneSig.Set(true)
			liveGrowthSig.Set(false)
			return
		}
		suppressedSig.Set(false)
		shown, wake := anim.AdvanceReplyPrefix(&m.Pace, raw, done, now, reduced)
		isStreaming, prefix := !done || shown < len(raw), raw
		if shown < len(raw) {
			prefix = raw[:shown]
		}
		setIfChanged(renderedSig, a.transformReplyText(view, cp, m, prefix, isStreaming, hideFollowup))
		setIfChanged(streamDoneSig, !isStreaming)
		setIfChanged(liveGrowthSig, isStreaming)
		if !wake.IsZero() {
			if wait := wake.Sub(now); wait <= 25*time.Millisecond {
				wakeLoop = ui.OnFrame(func(f ui.Frame) bool { wakeLoop = nil; advancePace(f.Now); return false })
			} else {
				wakeCancel = c.After(wait, func() { wakeCancel = nil; advancePace(c.Now()) })
			}
		}
	}

	ui.Watch(func() uint64 {
		a.watchDomains(kit.DomainChat)
		if ss == nil {
			return 0
		}
		return kit.FnvMixUint64(kit.FnvMixBool(kit.FnvMixString(0, ss.Text.Get()), ss.Done.Get()), ss.Progress.Get())
	}, func(_, _ uint64) { advancePace(c.Now()) })

	var mdEl *markdown.ViewElement
	var caughtUp ui.Reader[bool]
	col.Children(func() {
		chatmd.ConfigureMarkdownOptionsForPane(a.App, a.host.Markdown, cp, mdOpts, p, cwd, m.Id, chatmd.KindReply)
		caughtUp = a.buildGrowingReply(vp, paneScopedKey(cp, fmt.Sprintf("grow-%d", m.Id)), liveGrowthSig.Get, func() ui.Element {
			mdEl = markdown.Stream(renderedSig, streamDoneSig, mdOpts)
			mdEl.Key(paneScopedKey(cp, fmt.Sprintf("md-%d", m.Id)))
			return mdEl.Element
		})
		type revealState struct{ rev, suppressed bool }
		revealedMemo := ui.NewMemo(func() revealState {
			if suppressedSig.Get() {
				return revealState{rev: true, suppressed: true}
			}
			rev := streamDoneSig.Get() && (mdEl == nil || mdEl.Revealed() == nil || mdEl.Revealed().Get()) && (caughtUp == nil || caughtUp.Get())
			return revealState{rev: rev}
		})
		ui.Watch(revealedMemo.Get, func(rs, _ revealState) {
			if onReveal != nil {
				onReveal(rs.rev)
			}
			if rs.rev && m.Streamed && !m.ReplyRevealedOnce && len(m.Text) >= state.ReplyChunkMinBytes && vp != nil {
				if (vp.ListEl != nil && vp.ListEl.AtEnd()) || kit.ScrollY(vp.ScrollState) <= 1 {
					m.ReplyRevealedOnce = true
					c.Post(func() { a.Signals.Notify(kit.DomainChat) })
				}
			}
		})
		if showActions {
			ui.DynamicOn(revealedMemo.Get, func(rs revealState) {
				if rs.suppressed || strings.TrimSpace(m.Text) == "" {
					return
				}
				if rs.rev {
					a.buildReplyActionsFor(view, cp, m, col, colHovered.Get, userSeq, isLastRound, nil, stats, sessionRunning, p)
				} else {
					ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("actions-slot-%d", m.Id))).Style(s.Height(30))
				}
			})
		}
	})
}

// buildThinkingBlockFor 消费 msg.EnsureStream() 绘制可折叠思考过程块。
func (a *view) buildThinkingBlockFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, live bool, p theme.Palette) {
	c := ui.Current()
	msgs, cwd, reduced := locales.In(c.Locale()), a.paneCWD(cp, view), a.ReduceMotion() || p.Reduced
	stateKey, ss := fmt.Sprintf("think-%d", m.Id), m.EnsureStream()
	openSig, nowSig := ui.NewSignal(view.IsGroupOpen(stateKey) || m.ThinkingOpen), ui.NewSignal(c.Now())
	if live && !m.ThinkingStartedAt.IsZero() {
		startIntervalTicker(c, 250*time.Millisecond, func() bool { return !m.Done }, nowSig.Set)
	}

	summaryMemo := ui.NewMemo(func() [2]string {
		if !live {
			return [2]string{thoughtDurationLabelFor(msgs, m.ThinkingDurationMs), ""}
		}
		var elapsed time.Duration
		var elapsedText string
		if !m.ThinkingStartedAt.IsZero() {
			elapsed = max(time.Duration(0), nowSig.Get().Sub(m.ThinkingStartedAt))
			elapsedText = kit.FormatElapsed(elapsed)
		}
		return [2]string{kit.LiveThinkingWordFor(msgs, elapsed), elapsedText}
	})

	palSig, headHovered, hdrHovered := ui.NewSignal(p), ui.NewSignal(false), ui.NewSignal(false)
	fgAnim := anim.ChevronHoverColor(palSig, hdrHovered, func(pl theme.Palette) s.Color { return pl.InkMuted }, func(pl theme.Palette) s.Color { return pl.Ink })

	var bodyShown ui.Reader[float32]
	ui.Column().Key(paneScopedKey(cp, "think-wrap-"+stateKey)).Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Key(paneScopedKey(cp, "think-head-"+stateKey)).Style(
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.MinHeight(26), s.Gap(4), s.Align(s.Center),
		).OnHover(headHovered.Set).Children(func() {
			modelID, modelName := a.ResolveMessageModel(cp, view, m)
			kit.DrawModelBrandMark(paneScopedKey(cp, "think-brand-"+stateKey), modelID, modelName, 20, live, headHovered, p, reduced)
			hdr := ui.ButtonBase().Key(paneScopedKey(cp, "think-hdr-"+stateKey)).Style(
				s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(26), s.Padding(0, 8, 0, 2),
				s.Radius(p.RPill), s.Align(s.Center), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating),
				s.Background(hoverColor(hdrHovered, s.Transparent, p.CardHover)),
			).Label(func() string { return msgs.ChatThinkingLabel(summaryMemo.Get()[0]) }).Expanded(openSig).OnHover(hdrHovered.Set).OnClick(func() {
				next, shrinking := !openSig.Peek(), float32(0)
				if !next && bodyShown != nil {
					shrinking = ui.Untrack(bodyShown.Get)
				}
				a.HoldTranscriptFor(cp, view, c.Now(), shrinking)
				view.SetGroupOpen(stateKey, next)
				m.ThinkingOpen = next
				if next && live {
					m.ThinkingPinned = true
				}
				openSig.Set(next)
			})
			theme.ApplyPressMotion(hdr, reduced)
			hdr.Children(func() {
				ui.Row().Style(s.Gap(4), s.Align(s.Center), s.MaxWidth(s.Percent(100))).Children(func() {
					swapKey := func() string {
						if live {
							return "live:" + summaryMemo.Get()[0]
						}
						return "done:" + summaryMemo.Get()[0]
					}
					anim.PlumeSwapText(paneScopedKey(cp, "think-word-"+stateKey), swapKey, func() string { return summaryMemo.Get()[0] }, 13, p.InkMuted, p.Ink, live, reduced)
					if live {
						ui.Show(func() bool { return summaryMemo.Get()[1] != "" }, func() {
							ui.Box().Style(s.Width(2), s.Height(2), s.Radius(1), s.Background(func() s.Color { return fgAnim.Get().Alpha(0.45) }), s.NoShrink(true))
							ui.Text(func() string { return summaryMemo.Get()[1] }).Style(s.FontSize(12.5), s.TextColor(fgAnim.Get), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
						})
					} else {
						anim.RotatingChevron(openSig, 12, p.InkMuted.Alpha(0.75), 0.25, reduced)
					}
				})
			})
		})

		bodyShown = anim.PlumeCollapse(paneScopedKey(cp, "think-body-"+stateKey), openSig, reduced, func() {
			ui.Box().Style(s.Width(s.Fill), s.Margin(4, 0, 2, 0), s.BorderWidth(0, 0, 0, 1.5), s.BorderColor(p.Line), s.Padding(2, 0, 2, 12)).Children(func() {
				if live {
					type liveThinkTail struct {
						shown   string
						omitted int
					}
					tailMemo := ui.NewMemo(func() liveThinkTail {
						a.watchDomains(kit.DomainChat)
						raw := m.Thinking
						if ss != nil {
							if st := ss.Thinking.Get(); len(st) > len(raw) {
								raw = st
							}
						}
						sh, om := liveThinkingTail(raw, 16000, 4000)
						return liveThinkTail{sh, om}
					})
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Show(func() bool { return tailMemo.Get().omitted > 0 }, func() {
							ui.Text(func() string { return msgs.ChatThinkingOmitted(tailMemo.Get().omitted) }).Style(s.FontSize(12), s.Italic(true), s.TextColor(p.InkFaint))
						})
						ui.Text(func() string { return tailMemo.Get().shown }).Style(s.FontSize(max(float32(12), a.Prefs.FontSizeValue()-1)), s.LineHeight(1.5), s.TextColor(p.InkFaint)).Selectable()
					})
				} else {
					thinkMD := chatmd.OptionsForPane(a.App, a.host.Markdown, cp, p, cwd, m.Id, chatmd.KindThinking)
					markdown.View(m.Thinking, thinkMD).Key(paneScopedKey(cp, "think-md-"+stateKey))
				}
			})
		})
	})
}

func thoughtDurationLabelFor(m locales.Messages, durationMs int64) string {
	if durationMs < 1000 {
		return m.ChatThinkingDurationBrief()
	}
	if secs := int(durationMs / 1000); secs < 60 {
		return m.ChatThinkingDurationSec(secs)
	} else {
		return m.ChatThinkingDurationMinSec(secs/60, secs%60)
	}
}

func liveThinkingTail(text string, keepRunes, stepRunes int) (tail string, omitted int) {
	runes := []rune(text)
	if len(runes) <= keepRunes {
		return text, 0
	}
	cut := min(len(runes)-keepRunes, ((len(runes)-keepRunes+stepRunes-1)/stepRunes)*stepRunes)
	for i := cut; i < min(len(runes), cut+200); i++ {
		if runes[i] == '\n' {
			cut = i + 1
			break
		}
	}
	return string(runes[cut:]), cut
}

func (a *view) buildRetryRowFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, p theme.Palette) {
	c := ui.Current()
	msgs, entries := locales.In(c.Locale()), m.Retries
	if len(entries) == 0 && m.Retry != nil {
		n := m.Retry
		entries = []*state.RetryEntry{{
			Outcome: "waiting", Attempt: n.Attempt, MaxTries: n.MaxAttempts, Reason: n.Reason,
			Detail: n.Detail, Repeated: 1, Deadline: c.Now().Add(max(time.Second, n.Delay)), Expanded: m.RetryExpanded,
		}}
	}
	if len(entries) == 0 {
		return
	}
	reduced, palSig, nowSig := a.ReduceMotion() || p.Reduced, ui.NewSignal(p), ui.NewSignal(c.Now())
	for _, e := range entries {
		if e.Outcome != "gave_up" && e.Outcome != "recovered" && e.Outcome != "stopped" && !e.Deadline.IsZero() {
			startIntervalTicker(c, 500*time.Millisecond, nil, nowSig.Set)
			break
		}
	}

	ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("retry-%d", m.Id))).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for idx, item := range entries {
			entry := item
			if entry.Outcome == "gave_up" {
				continue
			}
			summaryFn := func() string {
				switch entry.Outcome {
				case "recovered":
					return msgs.ChatRetryRecovered(entry.Attempt, entry.Reason)
				case "stopped":
					if entry.MaxTries <= 0 {
						return msgs.ChatRetryStoppedUnlimited(entry.Attempt, entry.Reason)
					}
					return msgs.ChatRetryStopped(entry.Attempt, entry.MaxTries, entry.Reason)
				default:
					remSec, reason := int(math.Ceil(max(1.0, entry.Deadline.Sub(nowSig.Get()).Seconds()))), entry.Reason
					if entry.Repeated >= 3 {
						reason = msgs.ChatRetryRepeatedReason(entry.Repeated, reason)
					}
					if entry.MaxTries <= 0 {
						return msgs.ChatRetryWaitingUnlimited(entry.Attempt, reason, remSec)
					}
					return msgs.ChatRetryWaiting(entry.Attempt, entry.MaxTries, reason, remSec)
				}
			}
			expandable, rowKey := strings.TrimSpace(entry.Detail) != "" && strings.TrimSpace(entry.Detail) != strings.TrimSpace(entry.Reason), fmt.Sprintf("retry-%d-%d", m.Id, idx)
			renderLeadAndText := func() {
				switch entry.Outcome {
				case "recovered":
					ui.Icon(icons.CheckCircle).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true))
				case "stopped":
					ui.Icon(icons.CircleStop).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true))
				default:
					anim.DrawStatusSpinner(13, p.InkFaint, reduced)
				}
				ui.Text(summaryFn).Style(s.FontSize(13), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			}
			if !expandable {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(2, 2)).Children(renderLeadAndText)
				continue
			}
			expSig, btnHovered := ui.NewSignal(entry.Expanded), ui.NewSignal(false)
			arrowCol := anim.ChevronHoverColor(palSig, btnHovered, func(pl theme.Palette) s.Color { return pl.InkFaint }, func(pl theme.Palette) s.Color { return pl.InkMuted })
			var detailShown ui.Reader[float32]
			ui.ButtonBase().Key(paneScopedKey(cp, rowKey+"-hdr")).Style(
				s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Padding(2, 2), s.Align(s.Center), s.Cursor(s.CursorPointer),
			).Label(summaryFn).Expanded(expSig).OnHover(btnHovered.Set).OnClick(func() {
				shrinking := float32(0)
				if entry.Expanded && detailShown != nil {
					shrinking = ui.Untrack(detailShown.Get)
				}
				a.HoldTranscriptFor(cp, view, c.Now(), shrinking)
				entry.Expanded = !entry.Expanded
				m.RetryExpanded = entry.Expanded
				expSig.Set(entry.Expanded)
			}).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MaxWidth(s.Percent(100))).Children(func() {
					renderLeadAndText()
					anim.RotatingChevron(expSig, 10, arrowCol.Peek(), 0.25, reduced)
				})
			})
			detailShown = anim.PlumeCollapse(paneScopedKey(cp, rowKey+"-detail-collapse"), expSig, reduced, func() {
				ui.Box().Key(paneScopedKey(cp, rowKey+"-detail")).Style(
					s.Width(s.Fill), s.Padding(8, 10), s.Radius(p.RBtn), s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft),
				).Children(func() {
					ui.Text(entry.Detail).Style(s.Font("monospace"), s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.InkFaint)).Selectable()
				})
			})
		}
	})
}
