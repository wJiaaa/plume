// compaction_row.go 渲染自动压缩中间状态行（进行中/等重试/本地降级/失败）与手动 /compact 气泡+结果形态，并提供进度事件合入辅助。
package cards

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ApplyCompactionProgressToView 将 Wave 1 compaction.ProgressEvent 各阶段状态实时合入 SessionView.CompactionRuns：
// - running / retrying / fallback_local / failed / canceled 维持并更新在途自动/手动压缩行；
// - done 且携带正式 Run 时替换为最终压缩记录，转录自动转为分隔线形态。
func ApplyCompactionProgressToView(
	view *state.SessionView,
	stage string,
	manual bool,
	via, reason string,
	attempt int,
	errText string,
	beforeMsgs, afterMsgs int,
	run *session.CompactionRun,
) {
	if view == nil {
		return
	}
	normStage := strings.ToLower(strings.TrimSpace(stage))
	if normStage == "canceled" {
		normStage = "cancelled"
	}
	if normStage == "done" && run != nil {
		cp := *run
		if cp.Status == "" {
			cp.Status = "done"
		}
		replaceActiveCompactionRun(view, cp)
		view.Compacting = false
		return
	}
	afterSeq := -1
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if view.Messages[i] != nil && view.Messages[i].Seq >= 0 {
			afterSeq = view.Messages[i].Seq
			break
		}
	}
	id := "cmp-auto-live"
	if manual {
		id = "cmp-manual-live"
	}
	if run != nil && run.ID != "" {
		id = run.ID
		if run.AfterSeq >= 0 {
			afterSeq = run.AfterSeq
		}
	}
	next := session.CompactionRun{
		ID:         id,
		At:         time.Now().UnixMilli(),
		AfterSeq:   afterSeq,
		Manual:     manual,
		Status:     normStage,
		Via:        via,
		Error:      strings.TrimSpace(errText),
		BeforeMsgs: beforeMsgs,
		AfterMsgs:  afterMsgs,
		Retries:    attempt,
	}
	if run != nil && strings.TrimSpace(run.Note) != "" {
		next.Note = strings.TrimSpace(run.Note)
	}
	switch normStage {
	case "running", "retrying", "fallback_local":
		view.Compacting = true
	case "failed", "cancelled", "done":
		view.Compacting = false
	}
	replaceActiveCompactionRun(view, next)
}

func replaceActiveCompactionRun(view *state.SessionView, next session.CompactionRun) {
	for i := len(view.CompactionRuns) - 1; i >= 0; i-- {
		cur := view.CompactionRuns[i]
		if cur.ID == next.ID || (isLiveCompactionStatus(cur.Status) && cur.Manual == next.Manual) {
			if next.Note == "" && cur.Note != "" {
				next.Note = cur.Note
			}
			if next.AfterSeq < 0 && cur.AfterSeq >= 0 {
				next.AfterSeq = cur.AfterSeq
			}
			view.CompactionRuns[i] = next
			return
		}
	}
	view.CompactionRuns = append(view.CompactionRuns, next)
}

func isLiveCompactionStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "retrying", "fallback_local":
		return true
	default:
		return false
	}
}

// BuildCompactionRow 根据自动/手动与当前阶段渲染压缩状态行：
// - 手动 /compact 渲染用户气泡 + 下方进度/结果行；
// - 自动压缩进行中/等重试/本地降级/失败渲染紧凑状态行，压完（done）转为分隔线。
func BuildCompactionRow(p theme.Palette, m locales.Messages, key string, run *session.CompactionRun, reduced bool) {
	if run == nil {
		return
	}
	if run.Manual {
		ui.Column().Key(key+"-manual").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			cmdText := "/compact"
			if note := strings.TrimSpace(run.Note); note != "" {
				cmdText += " " + note
			}
			ui.Row().Key(key+"-bubble-row").Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				ui.Box().Key(key+"-bubble").Style(
					s.Padding(8, 14), s.Radius(min(2*p.RBtn, 16)), s.Background(p.BubbleUserBg),
				).Children(func() {
					ui.Text(cmdText).Style(s.FontSize(13.5), s.TextColor(p.Ink)).Selectable()
				})
			})
			buildCompactionStatusOrDivider(p, m, key, run, reduced)
		})
		return
	}
	buildCompactionStatusOrDivider(p, m, key, run, reduced)
}

func buildCompactionStatusOrDivider(p theme.Palette, m locales.Messages, key string, run *session.CompactionRun, reduced bool) {
	status := strings.ToLower(strings.TrimSpace(run.Status))
	detail := strings.TrimSpace(run.Note)
	if run.Manual {
		detail = ""
	}
	switch status {
	case "running":
		buildCompactionLiveRow(p, key, m.CompactRunning(), detail, reduced)
	case "retrying":
		attempt := max(1, run.Retries)
		text := fmt.Sprintf("压缩上下文重试中（第 %d 次）…", attempt)
		if errMsg := strings.TrimSpace(run.Error); errMsg != "" {
			detail = errMsg
		}
		buildCompactionLiveRow(p, key, text, detail, reduced)
	case "fallback_local":
		buildCompactionLiveRow(p, key, "正在切换本地降级压缩上下文…", detail, reduced)
	case "failed":
		text := m.CompactFailed(run.Error)
		ui.Row().Key(key+"-failed").Style(
			s.Width(s.Fill), s.Padding(4, 2), s.Gap(6), s.Align(s.Center),
		).Children(func() {
			ui.Icon(icons.CircleAlert).Style(s.Width(13), s.Height(13), s.TextColor(p.Danger), s.Shrink(0))
			ui.Text(text).Style(
				s.FontSize(12.5), s.TextColor(p.Danger), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			).Tooltip(text)
		})
	case "cancelled", "canceled":
		display.DividerRow(p, display.DividerRowSpec{
			Key:    key,
			Icon:   icons.Minimize2,
			Text:   m.CompactCancelled(),
			Detail: detail,
			Color:  p.InkFaint,
		})
	default:
		text := m.CompactDoneSummary(run.BeforeMsgs, run.AfterMsgs)
		if run.Via == "fallback" || run.Via == "dropped" {
			text = m.CompactDoneLocal(run.BeforeMsgs, run.AfterMsgs)
		}
		display.DividerRow(p, display.DividerRowSpec{
			Key:    key,
			Icon:   icons.Minimize2,
			Text:   text,
			Detail: detail,
			Color:  p.InkFaint,
		})
	}
}

func buildCompactionLiveRow(p theme.Palette, key, text, detail string, reduced bool) {
	ui.Row().Key(key+"-live").Style(
		s.Width(s.Fill), s.Padding(4, 2), s.Gap(8), s.Align(s.Center),
	).Children(func() {
		anim.DrawStatusSpinner(13, p.Accent, reduced)
		ui.Text(text).Style(
			s.FontSize(12.5), s.TextColor(p.InkMuted), s.FontFeatures("tnum"),
			s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		).Tooltip(text)
		if detail != "" {
			ui.Text(detail).Style(
				s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			).Tooltip(detail)
		}
	})
}

func startRetryTicker(c *ui.Context, interval time.Duration, onTick func(time.Time)) {
	var cancel func()
	var schedule func()
	schedule = func() {
		cancel = c.After(interval, func() {
			cancel = nil
			onTick(c.Now())
			schedule()
		})
	}
	schedule()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
}

// BuildRetryRowFor 渲染助手消息下方的自动重试状态行与可展开错误详情面板。
func BuildRetryRowFor(scopeKey func(string) string, reduced bool, m *state.ChatMessage, p theme.Palette, onHold func(time.Time, float32)) {
	c := ui.Current()
	msgs, entries := locales.In(c.Locale()), m.Retries
	if len(entries) == 0 && m.Retry != nil {
		n := m.Retry
		entries = []*state.RetryEntry{{Outcome: "waiting", Attempt: n.Attempt, MaxTries: n.MaxAttempts, Reason: n.Reason, Detail: n.Detail, Repeated: 1, Deadline: c.Now().Add(max(time.Second, n.Delay)), Expanded: m.RetryExpanded}}
	}
	if len(entries) == 0 {
		return
	}
	palSig, nowSig := ui.NewSignal(p), ui.NewSignal(c.Now())
	for _, e := range entries {
		if e.Outcome != "gave_up" && e.Outcome != "recovered" && e.Outcome != "stopped" && !e.Deadline.IsZero() {
			startRetryTicker(c, 500*time.Millisecond, nowSig.Set)
			break
		}
	}
	ui.Column().Key(scopeKey(fmt.Sprintf("retry-%d", m.Id))).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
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
			ui.ButtonBase().Key(scopeKey(rowKey+"-hdr")).Style(s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Padding(2, 2), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(summaryFn).Expanded(expSig).OnHover(btnHovered.Set).OnClick(func() {
				shrinking := float32(0)
				if entry.Expanded && detailShown != nil {
					shrinking = ui.Untrack(detailShown.Get)
				}
				if onHold != nil {
					onHold(c.Now(), shrinking)
				}
				entry.Expanded = !entry.Expanded
				m.RetryExpanded = entry.Expanded
				expSig.Set(entry.Expanded)
			}).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MaxWidth(s.Percent(100))).Children(func() {
					renderLeadAndText()
					anim.RotatingChevron(expSig, 10, arrowCol.Peek(), 0.25, reduced)
				})
			})
			detailShown = anim.PlumeCollapse(scopeKey(rowKey+"-detail-collapse"), expSig, reduced, func() {
				ui.Box().Key(scopeKey(rowKey+"-detail")).Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(p.RBtn), s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
					ui.Text(entry.Detail).Style(s.Font("monospace"), s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.InkFaint)).Selectable()
				})
			})
		}
	})
}
