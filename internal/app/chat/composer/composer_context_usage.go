// composer_context_usage.go 计算当前或指定会话的上下文窗口用量、实测增量累加与多色分段明细。
package composer

import (
	"math"

	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) currentContextUsage() (state.ContextUsageInfo, bool) {
	return a.contextUsageForSession(a.CurrentID)
}

func (a *view) contextUsageForSession(sessionID string) (state.ContextUsageInfo, bool) {
	if sessionID == "" {
		sessionID = a.CurrentID
	}
	model, ok := a.contextTargetModel(sessionID)
	if !ok || model.ContextTokens <= 0 {
		return state.ContextUsageInfo{}, false
	}
	view := a.Views[sessionID]
	if view == nil || len(view.Messages) == 0 {
		return state.ContextUsageInfo{}, false
	}
	lastUsageIdx, lastUsage := latestMeasuredUsage(view.Messages)
	segments, memFiles, estTotal, compactedAfterUsage := buildContextSegments(view, lastUsageIdx)
	if lastUsage == nil && estTotal == 0 {
		return state.ContextUsageInfo{}, false
	}
	used := estTotal
	measured := false
	var inTok, outTok, crTok, cwTok int
	if lastUsage != nil && !compactedAfterUsage {
		extra := 0
		for i := lastUsageIdx + 1; i < len(view.Messages); i++ {
			extra += chatrun.EstimateTokens(view.Messages[i].Text)
		}
		used = lastUsage.Total + extra
		segments = mergePostUsageDelta(segments, extra)
		measured = true
		inTok, outTok, crTok, cwTok = lastUsage.Input, lastUsage.Output, lastUsage.CacheRead, lastUsage.CacheWrite
	}
	return state.ContextUsageInfo{
		UsedTokens:  used,
		WindowTotal: model.ContextTokens,
		Ratio:       float64(used) / float64(model.ContextTokens),
		Measured:    measured,
		Input:       inTok,
		Output:      outTok,
		CacheRead:   crTok,
		CacheWrite:  cwTok,
		Segments:    segments,
		MemoryFiles: memFiles,
	}, true
}

// contextTargetModel 始终以「下一轮将发送的目标模型」窗口作分母，换小窗口模型时立刻反映真实压力。
func (a *view) contextTargetModel(sessionID string) (state.ComposerModel, bool) {
	if sessionID != "" && sessionID != a.CurrentID && a.Bus.ModelForSession != nil {
		if m, ok := a.Bus.ModelForSession(sessionID); ok {
			return m, true
		}
	}
	return a.ActiveModel()
}

func latestMeasuredUsage(messages []*state.ChatMessage) (int, *llm.Usage) {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if !m.Mine && m.Done && m.Usage != nil && m.Usage.Total > 0 {
			return i, m.Usage
		}
	}
	return -1, nil
}

// buildContextSegments 解析会话估算的分段数据，并判断最新压缩是否晚于最后一次实测回复。
func buildContextSegments(view *state.SessionView, lastUsageIdx int) (segments []state.ContextSegment, memFiles []session.MemoryFileToken, estTotal int, compactedAfterUsage bool) {
	est := view.ContextEstimate
	if est == nil {
		return nil, nil, 0, false
	}
	memFiles = est.MemoryFiles
	rawSegs := []state.ContextSegment{
		{Key: "systemPrompt", Tokens: est.SystemPrompt},
		{Key: "memoryFiles", Tokens: est.Conventions + est.Memory},
		{Key: "tools", Tokens: est.Tools},
		{Key: "mcpTools", Tokens: est.MCPTools},
		{Key: "skills", Tokens: est.Skills},
		{Key: "messages", Tokens: est.Messages},
	}
	for _, s := range rawSegs {
		if s.Tokens > 0 {
			segments = append(segments, s)
			estTotal += s.Tokens
		}
	}
	if !est.Compacted {
		return segments, memFiles, estTotal, false
	}
	var lastMsgTs int64
	if lastUsageIdx >= 0 {
		msg := view.Messages[lastUsageIdx]
		if !msg.FinishedAt.IsZero() {
			lastMsgTs = msg.FinishedAt.UnixMilli()
		} else if !msg.CreatedAt.IsZero() {
			lastMsgTs = msg.CreatedAt.UnixMilli()
		}
	}
	compactedAfterUsage = lastMsgTs == 0 || est.At == 0 || est.At >= lastMsgTs
	return segments, memFiles, estTotal, compactedAfterUsage
}

func mergePostUsageDelta(segments []state.ContextSegment, extra int) []state.ContextSegment {
	if extra <= 0 || len(segments) == 0 {
		return segments
	}
	for i := range segments {
		if segments[i].Key == "messages" {
			segments[i].Tokens += extra
			return segments
		}
	}
	return append(segments, state.ContextSegment{Key: "messages", Tokens: extra})
}

// buildContextRingTrigger 对齐旧 Plume ContextMeter.tsx：14px 圆环，hover 不铺灰底（仅提透明度防糊掉轨道），>=80% 切红。
func (a *view) buildContextRingTrigger(c *ui.Context, info state.ContextUsageInfo, p theme.Palette) {
	m := locales.In(c.Locale())
	pct := int(math.Round(min(max(info.Ratio, 0), 1) * 100))
	tip := m.ChatContextUsageTooltip(pct, kit.FormatTokens(info.UsedTokens), kit.FormatTokens(info.WindowTotal))
	btn := ui.ButtonBase(c.Key("ctx-meter-btn")).Size(28, 28).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(m.ChatContextUsageLabel()).Tooltip(tip).
		Bind(&a.ContextBtnHandle)
	p.Hover(btn)
	if a.ContextMenuOpen || btn.Hovered() {
		btn.Opacity(1.0)
	} else {
		btn.Opacity(0.80)
	}

	ratio := float32(min(max(info.Ratio, 0), 1))
	trackCol, arcCol := p.Line, p.Accent
	if info.Ratio >= 0.80 {
		arcCol = p.Danger
	}
	segs := info.Segments
	winTotal := float32(max(1, info.WindowTotal))
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		const radius, strokeW float32 = 5.25, 2.0 // 14px 视框内对应 24px 视框的 r=9
		painter.StrokePath((&ui.Path{}).Circle(cx, cy, radius), strokeW, trackCol)
		if info.Ratio < 0.80 && len(segs) > 0 {
			var cursor float32
			for _, seg := range segs {
				if seg.Tokens <= 0 {
					continue
				}
				span := float32(seg.Tokens) / winTotal
				if span < 0.015 {
					span = 0.015
				}
				end := min(float32(1), cursor+span)
				if end > cursor {
					painter.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Trim(cursor, end), strokeW, kit.ContextSegmentColor(seg.Key, p))
					cursor = end
				}
				if cursor >= 1 {
					break
				}
			}
			return
		}
		if ratio > 0 {
			painter.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), ratio)), strokeW, arcCol)
		}
	})
	btn.OnClick(func() {
		open := !a.ContextMenuOpen
		a.CloseTransientPopovers()
		a.ContextMenuOpen = open
	})
}
