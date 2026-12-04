// Package turnhost 承接主应用单轮对话的审批器与 TurnCallbacks 回调装配，保持 shell/app_turn.go 精简高内聚。
package turnhost

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	chatfilelink "plume/internal/app/chat/filelink"
	chattools "plume/internal/app/chat/tools"
	panelframe "plume/internal/app/panel/frame"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// CallbackDeps 汇集构建单轮 TurnCallbacks 与 Approver 所需的宿主上下文及回调。
type CallbackDeps struct {
	App                 *state.App
	View                *state.SessionView
	CurReply            **state.ChatMessage
	ModelID             string
	ScopeCWD            string
	SessionID           string
	ApprovalTimeout     time.Duration
	Update              func(func())
	UpdateAndNotify     func(func())
	NewMessage          func(mine bool, text string, at time.Time) *state.ChatMessage
	MarkWaitingRetries  func(m *state.ChatMessage, outcome string)
	RecordRetryWaiting  func(m *state.ChatMessage, notice llm.RetryNotice, now time.Time)
	RecordTouchedFile   func(view *state.SessionView, cwd, toolName string, input json.RawMessage, diffPath string)
	OnSteeredRemoveItem func(itemID string)
}

// BuildApprover 构造阻塞等待人工审批卡片回复或超时的 Approver 回调。
func BuildApprover(d CallbackDeps) agent.Approver {
	return func(actx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		if req.SessionID == "" {
			req.SessionID = d.SessionID
		}
		respCh := make(chan agent.ApprovalDecision, 1)
		timeout := d.ApprovalTimeout
		if timeout <= 0 {
			timeout = 5 * time.Minute
		}
		expiresAt := time.Now().Add(timeout)
		d.UpdateAndNotify(func() { chattools.EnqueueApproval(d.App, req, respCh, expiresAt) })
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case dec := <-respCh:
			return dec, nil
		case <-timer.C:
			d.UpdateAndNotify(func() { chattools.CancelApproval(d.App, req.ID) })
			return agent.DecisionDeny, errors.New(locales.ApprovalTimedOut())
		case <-actx.Done():
			d.UpdateAndNotify(func() { chattools.CancelApproval(d.App, req.ID) })
			return agent.DecisionDeny, actx.Err()
		}
	}
}

// BuildTurnCallbacks 构造单轮推演的流式增量、多步切换、工具起止与重试回调。
func BuildTurnCallbacks(d CallbackDeps) agent.TurnCallbacks {
	return agent.TurnCallbacks{
		OnStepStart: func(_ int, replySeq int) {
			d.UpdateAndNotify(func() {
				cur := *d.CurReply
				state.CloseThinkingTimer(cur)
				cur.Done = true
				cur.Retry = nil
				d.MarkWaitingRetries(cur, "recovered")
				cur.FinishedAt = time.Now()
				next := d.NewMessage(false, "", time.Now())
				next.Seq = replySeq
				next.ModelID = d.ModelID
				next.StartedAt = time.Now()
				next.ThinkingOpen = false
				next.ThinkingPinned = true
				d.View.Messages = append(d.View.Messages, next)
				*d.CurReply = next
			})
		},
		OnStepSaved: func(_ int, replySeq int) {
			d.UpdateAndNotify(func() {
				if replySeq >= 0 {
					(*d.CurReply).Seq = replySeq
				}
			})
		},
		OnSteered: func(item session.QueueItem, seq int) {
			copied := item
			done := make(chan struct{})
			d.UpdateAndNotify(func() {
				defer close(done)
				now := time.Now()
				cur := *d.CurReply
				state.CloseThinkingTimer(cur)
				cur.Done = true
				cur.Retry = nil
				d.MarkWaitingRetries(cur, "recovered")
				cur.FinishedAt = now

				user := d.NewMessage(true, copied.Text, now)
				user.Seq = seq
				user.Images = append([]llm.Content(nil), copied.Attachments...)
				user.FileRefs = append([]llm.FileAttachment(nil), copied.FileRefs...)
				user.Steered = true
				user.Done = true
				user.SentAt = now
				d.View.Messages = append(d.View.Messages, user)
				d.View.Returning = false
				d.View.UnreadWhileAway = 0
				d.View.Slack = 0
				d.View.HoldUntil = time.Time{}
				d.View.ListState.ScrollToEnd()
				// 气泡已落库并推入转录流后再撤排队条，彻底消除排队条消失的真空闪烁。
				if d.OnSteeredRemoveItem != nil && copied.ID != "" {
					d.OnSteeredRemoveItem(copied.ID)
				}
			})
			timer := time.NewTimer(500 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-done:
			case <-timer.C:
			}
		},
		OnReset: func() {
			d.UpdateAndNotify(func() {
				cur := *d.CurReply
				cur.Text = ""
				cur.Thinking = ""
				cur.ToolCalls = nil
				cur.FirstWordAt = time.Time{}
				cur.ThinkingStartedAt = time.Time{}
				cur.ThinkingDurationMs = 0
			})
		},
		OnText: func(delta string) {
			d.UpdateAndNotify(func() {
				cur := *d.CurReply
				cur.Retry = nil
				d.MarkWaitingRetries(cur, "recovered")
				state.CloseThinkingTimer(cur)
				nowDelta := time.Now()
				if cur.FirstWordAt.IsZero() {
					cur.FirstWordAt = nowDelta
				}
				cur.ProgressAt = nowDelta
				cur.Text += delta
				d.View.RecordUnreadIfAway()
			})
		},
		OnThinking: func(delta string) {
			d.UpdateAndNotify(func() {
				cur := *d.CurReply
				cur.Retry = nil
				d.MarkWaitingRetries(cur, "recovered")
				nowDelta := time.Now()
				if cur.ThinkingStartedAt.IsZero() {
					cur.ThinkingStartedAt = nowDelta
				}
				cur.ProgressAt = nowDelta
				cur.Thinking += delta
			})
		},
		OnToolUseStart: func(id, name string) {
			d.UpdateAndNotify(func() {
				cur := *d.CurReply
				cur.Retry = nil
				d.MarkWaitingRetries(cur, "recovered")
				state.CloseThinkingTimer(cur)
				for _, tc := range cur.ToolCalls {
					if tc.Id == id {
						return
					}
				}
				cur.ToolCalls = append(cur.ToolCalls, &state.ToolCallEntry{
					Id:      id,
					Name:    name,
					Pending: true,
					Done:    false,
				})
			})
		},
		OnToolUseDelta: func(id, partialJSON string) {
			d.Update(func() {
				for _, tc := range (*d.CurReply).ToolCalls {
					if tc.Id == id {
						tc.PartialInput += partialJSON
						return
					}
				}
			})
		},
		OnToolUse: func(call llm.Content) {
			cCopy := call
			d.Update(func() {
				cur := *d.CurReply
				for _, tc := range cur.ToolCalls {
					if tc.Id == cCopy.ID {
						tc.Input = cCopy.Input
						tc.PartialInput = string(cCopy.Input)
						return
					}
				}
				cur.ToolCalls = append(cur.ToolCalls, &state.ToolCallEntry{
					Id:           cCopy.ID,
					Name:         cCopy.Name,
					Input:        cCopy.Input,
					PartialInput: string(cCopy.Input),
					Pending:      true,
					Done:         false,
				})
			})
		},
		OnToolStart: func(call llm.Content) {
			cCopy := call
			d.Update(func() {
				cur := *d.CurReply
				cur.Retry = nil
				d.MarkWaitingRetries(cur, "recovered")
				state.CloseThinkingTimer(cur)
				started := time.Now()
				for _, tc := range cur.ToolCalls {
					if tc.Id == cCopy.ID {
						tc.Input = cCopy.Input
						tc.Pending = false
						tc.Done = false
						if tc.StartedAt.IsZero() {
							tc.StartedAt = started
						}
						return
					}
				}
				cur.ToolCalls = append(cur.ToolCalls, &state.ToolCallEntry{
					Id:        cCopy.ID,
					Name:      cCopy.Name,
					Input:     cCopy.Input,
					Pending:   false,
					Done:      false,
					StartedAt: started,
				})
				d.View.RecordUnreadIfAway()
			})
		},
		OnToolOutputDelta: func(id, chunk string) {
			d.UpdateAndNotify(func() {
				for _, tc := range (*d.CurReply).ToolCalls {
					if tc.Id == id {
						if len(tc.LiveOutput) < 24*1024 {
							tc.LiveOutput += chunk
						}
						return
					}
				}
			})
		},
		OnToolDone: func(call llm.Content, tr llm.Content) {
			cCopy, rCopy := call, tr
			d.UpdateAndNotify(func() {
				cur := *d.CurReply
				var target *state.ToolCallEntry
				for _, tc := range cur.ToolCalls {
					if tc.Id == cCopy.ID {
						target = tc
						break
					}
				}
				if target == nil {
					target = &state.ToolCallEntry{Id: cCopy.ID, Name: cCopy.Name, Input: cCopy.Input}
					cur.ToolCalls = append(cur.ToolCalls, target)
				}
				target.Pending, target.Done, target.FinishedAt = false, true, time.Now()
				target.Summary, target.Result, target.IsError, target.Status, target.DurationMs = rCopy.Summary, rCopy.Result, rCopy.IsError, rCopy.Status, rCopy.DurationMs
				target.DiffPath, target.DiffOld, target.DiffNew = rCopy.DiffPath, rCopy.DiffOld, rCopy.DiffNew
				if rCopy.DiffPath != "" && (rCopy.DiffOld != "" || rCopy.DiffNew != "") {
					target.DiffAdded, target.DiffRemoved = chattools.ComputeDiffCounts(rCopy.DiffOld, rCopy.DiffNew)
				}
				if len(rCopy.Images) > 0 {
					cur.ToolImages = append(cur.ToolImages, rCopy.Images...)
				}
				d.View.LastToolName, d.View.LastToolSummary, d.View.LastToolFinishedAt = cCopy.Name, chattools.SummarizeToolInput(cCopy.Name, cCopy.Input), target.FinishedAt
				d.RecordTouchedFile(d.View, d.ScopeCWD, cCopy.Name, cCopy.Input, rCopy.DiffPath)

				if !rCopy.IsError && (cCopy.Name == "write" || cCopy.Name == "edit" || cCopy.Name == "bash") {
					chatfilelink.InvalidateFileExistCache(d.App)
					if d.ScopeCWD != "" {
						sidebarproj.RefreshGitStatusFor(d.App, d.ScopeCWD, true)
					}
					panelframe.SyncOpenPanelsWorkspace(d.App, true)
				}
			})
		},
		OnRetry: func(notice llm.RetryNotice) {
			n := notice
			d.UpdateAndNotify(func() {
				cur := *d.CurReply
				cur.Retry = &n
				d.RecordRetryWaiting(cur, n, time.Now())
			})
		},
		OnCompaction: func(run session.CompactionRun) {
			r := run
			d.UpdateAndNotify(func() {
				upsertCompactionRun(d.View, r)
			})
		},
		OnContextEstimate: func(est session.ContextEstimate) {
			cp := est
			d.UpdateAndNotify(func() {
				d.View.ContextEstimate = &cp
			})
		},
	}
}

func upsertCompactionRun(view *state.SessionView, run session.CompactionRun) {
	if view == nil || run.ID == "" {
		return
	}
	for i := range view.CompactionRuns {
		if view.CompactionRuns[i].ID == run.ID {
			view.CompactionRuns[i] = run
			return
		}
	}
	view.CompactionRuns = append(view.CompactionRuns, run)
}
