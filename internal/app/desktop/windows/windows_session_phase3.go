// windows_session_phase3.go 为独立会话窗口补齐压缩分隔行、跨模型切换分隔行、停机续跑条、排队/插话操作条与上下文用量指示。
package windows

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type popoutRowKind uint8

const (
	popoutRowMessage popoutRowKind = iota
	popoutRowCompaction
	popoutRowModelSwitch
	popoutRowResume
)

type popoutTranscriptRow struct {
	Kind       popoutRowKind
	Key        string
	Msg        *state.ChatMessage
	Compaction *session.CompactionRun
	FromModel  string
	ToModel    string
	ResumeMsg  *state.ChatMessage
}

// buildSessionWindowRows 合并消息、压缩分隔行、模型切换行与非运行态停机恢复条，保证独立窗与主窗信息对等。
func buildSessionWindowRows(view *state.SessionView, running bool) []popoutTranscriptRow {
	if view == nil {
		return nil
	}
	runs := view.CompactionRuns
	emitted := make([]bool, len(runs))
	var rows []popoutTranscriptRow

	emitRunsUpTo := func(maxSeq int) {
		for i := range runs {
			if emitted[i] || runs[i].AfterSeq < 0 || runs[i].AfterSeq > maxSeq {
				continue
			}
			emitted[i] = true
			cp := runs[i]
			rows = append(rows, popoutTranscriptRow{
				Kind:       popoutRowCompaction,
				Key:        "sw-cmp-" + cp.ID,
				Compaction: &cp,
			})
		}
	}

	lastModel := ""
	for _, msg := range view.Messages {
		// 尚未分配序号的在途新消息（Seq < 0）严格晚于所有历史已落盘压缩行，先发射防掉底闪跳。
		if msg.Seq < 0 {
			emitRunsUpTo(math.MaxInt)
		} else if msg.Seq > 0 {
			emitRunsUpTo(msg.Seq - 1)
		}
		if !msg.Mine && msg.Done && msg.ModelID != "" {
			if lastModel != "" && lastModel != msg.ModelID {
				rows = append(rows, popoutTranscriptRow{
					Kind:      popoutRowModelSwitch,
					Key:       fmt.Sprintf("sw-msw-%d-%s", msg.Id, msg.ModelID),
					FromModel: lastModel,
					ToModel:   msg.ModelID,
				})
			}
			lastModel = msg.ModelID
		}
		rows = append(rows, popoutTranscriptRow{
			Kind: popoutRowMessage,
			Key:  fmt.Sprintf("sw-msg-%d", msg.Id),
			Msg:  msg,
		})
		if msg.Seq >= 0 {
			emitRunsUpTo(msg.Seq)
		}
	}
	for i := range runs {
		if emitted[i] {
			continue
		}
		cp := runs[i]
		rows = append(rows, popoutTranscriptRow{
			Kind:       popoutRowCompaction,
			Key:        "sw-cmp-" + cp.ID,
			Compaction: &cp,
		})
	}

	if !running {
		// 与主窗一致：仅回溯本回合（遇非 Steered 用户消息止步），防止上一轮停止态跨轮误报。
		var lastReply *state.ChatMessage
		for i := len(view.Messages) - 1; i >= 0; i-- {
			m := view.Messages[i]
			if m.Mine {
				if !m.Steered {
					break
				}
				continue
			}
			lastReply = m
			break
		}
		hasStop := (view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != session.StopReasonDone) ||
			(lastReply != nil && (lastReply.Stopped || strings.TrimSpace(lastReply.Failed) != ""))
		if hasStop {
			rows = append(rows, popoutTranscriptRow{
				Kind:      popoutRowResume,
				Key:       "sw-resume-tail",
				ResumeMsg: lastReply,
			})
		}
	}
	return rows
}

func (a *view) buildSessionWindowRow(c *ui.Context, sw *state.SessionPopoutWindow, view *state.SessionView, row popoutTranscriptRow, freshMount bool, p theme.Palette) {
	m := locales.In(c.Locale())
	switch row.Kind {
	case popoutRowMessage:
		a.buildRichPreviewMessage(c, "sw-"+sw.SessionID+"-", row.Msg, freshMount, p)
	case popoutRowCompaction:
		a.buildPopoutCompactionRow(c, row.Compaction, m, p)
	case popoutRowModelSwitch:
		display.DividerRow(c, p, display.DividerRowSpec{
			Key:   row.Key,
			Icon:  icons.RefreshCw,
			Text:  m.ModelSwitchDivider(row.FromModel, row.ToModel),
			Color: p.InkFaint,
		})
	case popoutRowResume:
		a.buildPopoutResumeRow(c, sw, view, row.ResumeMsg, m, p)
	}
}

func (a *view) buildPopoutCompactionRow(c *ui.Context, run *session.CompactionRun, m locales.Messages, p theme.Palette) {
	if run == nil {
		return
	}
	var text string
	col := p.InkFaint
	switch run.Status {
	case "running":
		text = m.CompactRunning()
		col = p.Accent
	case "failed":
		text = m.CompactFailed(run.Error)
		col = p.Danger
	case "cancelled":
		text = m.CompactCancelled()
	default:
		if run.Via == "fallback" || run.Via == "dropped" {
			text = m.CompactDoneLocal(run.BeforeMsgs, run.AfterMsgs)
		} else {
			text = m.CompactDoneSummary(run.BeforeMsgs, run.AfterMsgs)
		}
	}
	display.DividerRow(c, p, display.DividerRowSpec{
		Key:    "sw-cmp-div-" + run.ID,
		Icon:   icons.Minimize2,
		Text:   text,
		Detail: strings.TrimSpace(run.Note),
		Color:  col,
	})
}

func (a *view) buildPopoutResumeRow(c *ui.Context, sw *state.SessionPopoutWindow, view *state.SessionView, last *state.ChatMessage, m locales.Messages, p theme.Palette) {
	note := popoutResumeNote(m, view, last)
	if note == "" {
		return
	}
	ui.Row(c.Key("sw-resume-" + sw.SessionID)).FillWidth().Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, note).FontSize(12.5).TextColor(p.InkFaint).SingleLine().Shrink(1).MinWidth(0).Tooltip(note)
		ui.Text(c, "·").FontSize(12.5).TextColor(p.Line).SingleLine().Shrink(0)
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:      "sw-resume-cont-" + sw.SessionID,
			Icon:     icons.Play,
			Label:    m.ChatContinue(),
			Tooltip:  m.ChatContinueTooltip(),
			Size:     20,
			IconSize: 13,
			Radius:   p.RSM,
			Tone:     kit.IconToneGhost,
			OnClick: func() {
				if a.Bus.ContinueSession != nil {
					a.Bus.ContinueSession(sw.SessionID)
				}
			},
		})
	})
}

func popoutResumeNote(m locales.Messages, view *state.SessionView, last *state.ChatMessage) string {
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
			return m.LoopOutputLimit()
		case session.StopReasonStalled:
			if strings.TrimSpace(view.LastStop.Error) != "" {
				return view.LastStop.Error
			}
			return m.LoopStalled()
		}
	}
	if last != nil {
		if failed := strings.TrimSpace(last.Failed); failed != "" {
			return failed
		}
		if last.Stopped {
			return m.ResumeStoppedUser()
		}
	}
	return ""
}

// buildSessionWindowQueueStrip 渲染独立会话窗输入框上方的待发送队列条（含插话徽标、插进这一轮、立即发送与删除）。
func (a *view) buildSessionWindowQueueStrip(c *ui.Context, sw *state.SessionPopoutWindow, view *state.SessionView, running bool, p theme.Palette) {
	if view == nil || len(view.Queue) == 0 {
		return
	}
	m := locales.In(c.Locale())
	nowTip := m.ChatQueueSendNow()
	if running {
		nowTip = m.ChatQueueSendNowBusyTooltip()
	}
	ui.Column(c.Key("sw-queue-"+sw.SessionID)).FillWidth().Radius(p.RCard).Background(p.Card.Alpha(0.65)).
		Border(1, p.LineSoft).Clip().Role(ui.RoleList).Label(m.ChatQueueListLabel()).Children(func() {
		for _, item := range view.Queue {
			q := item
			preview := popoutQueuePreview(q, m)
			row := ui.Row(c.Key("sw-qitem-"+q.ID)).FillWidth().Height(30).Padding(0, 8).AlignItems(ui.Center).Gap(6)
			p.Hover(row)
			if row.Hovered() {
				row.Background(p.CardHover)
			}
			row.Children(func() {
				if q.Steered {
					ui.Row(c.Key("sw-qsteer-badge-"+q.ID)).Shrink(0).Padding(1, 5).Radius(p.RSM).
						Background(p.Accent.Alpha(0.14)).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.QueueSteerBadge()).FontSize(11).FontWeight(theme.WeightMedium).TextColor(p.Accent).SingleLine()
					})
				}
				ui.Text(c, preview).FontSize(12.5).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0).Tooltip(preview)
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
					if running && !q.Steered && a.Bus.PromoteQueueItemToSteer != nil {
						kit.IconButton(c, p, kit.IconButtonSpec{
							Key: "sw-qsteer-" + q.ID, Icon: icons.CornerUpRight, Label: m.QueuePromoteSteer(), Tooltip: m.QueuePromoteSteer(),
							Size: 22, IconSize: 13, Radius: p.RSM, Tone: kit.IconToneGhost,
							OnClick: func() { a.Bus.PromoteQueueItemToSteer(view, q.ID) },
						})
					}
					if a.Bus.SendQueueItemNow != nil {
						kit.IconButton(c, p, kit.IconButtonSpec{
							Key: "sw-qnow-" + q.ID, Icon: icons.CornerDownLeft, Label: m.ChatQueueSendNow(), Tooltip: nowTip,
							Size: 22, IconSize: 13, Radius: p.RSM, Tone: kit.IconToneGhost,
							OnClick: func() { a.Bus.SendQueueItemNow(view, q.ID) },
						})
					}
					if a.Bus.RemoveQueueItem != nil {
						kit.IconButton(c, p, kit.IconButtonSpec{
							Key: "sw-qdel-" + q.ID, Icon: icons.Trash2, Label: m.ChatQueueDeleteItem(), Tooltip: m.ChatQueueDeleteItem(),
							Size: 22, IconSize: 13, Radius: p.RSM, Tone: kit.IconToneDangerHover,
							OnClick: func() { a.Bus.RemoveQueueItem(view, q.ID) },
						})
					}
				})
			})
		}
	})
}

func popoutQueuePreview(q session.QueueItem, m locales.Messages) string {
	preview := strings.TrimSpace(q.Preview)
	if preview == "" {
		preview = strings.TrimSpace(q.DisplayText)
	}
	if preview == "" {
		preview = strings.TrimSpace(q.Text)
	}
	if nl := strings.IndexAny(preview, "\r\n"); nl >= 0 {
		preview = preview[:nl]
	}
	if preview == "" && len(q.Attachments) > 0 {
		preview = m.ChatQueueAttachmentsPreview(len(q.Attachments))
	}
	return preview
}

// buildSessionWindowContextBadge 在独立会话窗输入框底栏渲染该会话的多色上下文用量条与百分比。
func (a *view) buildSessionWindowContextBadge(c *ui.Context, sw *state.SessionPopoutWindow, p theme.Palette) {
	if a.Bus.ContextUsageForSession == nil {
		return
	}
	info, ok := a.Bus.ContextUsageForSession(sw.SessionID)
	if !ok {
		return
	}
	pct := int(math.Round(min(max(info.Ratio, 0), 1) * 100))
	textCol := p.InkFaint
	if info.Ratio >= 0.80 {
		textCol = p.Danger
	}
	m := locales.In(c.Locale())
	tip := m.ChatContextUsageTooltip(pct, kit.FormatTokens(info.UsedTokens), kit.FormatTokens(info.WindowTotal))
	ui.Row(c.Key("sw-ctx-" + sw.SessionID)).Shrink(0).AlignItems(ui.Center).Gap(6).Tooltip(tip).Children(func() {
		if len(info.Segments) > 0 {
			segs := make([]display.BarSegment, 0, len(info.Segments))
			for _, s := range info.Segments {
				segs = append(segs, display.BarSegment{
					Key:   s.Key,
					Value: float32(s.Tokens),
					Color: kit.ContextSegmentColor(s.Key, p),
				})
			}
			ui.Box(c).Width(56).Shrink(0).Children(func() {
				display.SegmentedBar(c, p, display.SegmentedBarSpec{
					Key:      "sw-ctx-bar-" + sw.SessionID,
					Height:   5,
					Total:    float32(max(1, info.WindowTotal)),
					Segments: segs,
				})
			})
		}
		ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(11).TextColor(textCol).FontFeatures("tnum").SingleLine()
	})
}
