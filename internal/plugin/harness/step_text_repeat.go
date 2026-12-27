// step_text_repeat.go 封装单步流式正文复读检测状态与截短正文重写逻辑。
package harness

import (
	"plume/internal/core/agent/guard"
	"plume/internal/core/llm"
)

// stepTextRepeatGuard 封装单步流式正文复读检测状态，确保命中后原子截停并阻断后续帧泄漏。
type stepTextRepeatGuard struct {
	detector  *guard.TextRepeatDetector
	repeated  bool
	truncated string
}

func newStepTextRepeatGuard() *stepTextRepeatGuard {
	return &stepTextRepeatGuard{detector: guard.NewTextRepeatDetector()}
}

func (g *stepTextRepeatGuard) reset() {
	g.detector = guard.NewTextRepeatDetector()
	g.repeated = false
	g.truncated = ""
}

func (g *stepTextRepeatGuard) feed(delta, fullText string) (truncated string, hitNow bool) {
	if g.repeated {
		return g.truncated, false
	}
	if _, ok := g.detector.Feed(delta); !ok {
		return "", false
	}
	g.repeated = true
	g.truncated = g.detector.Truncate(fullText)
	return g.truncated, true
}

// applyTruncatedReplyText 在正文复读截停时重写助手回复正文，保留思考与用量并丢弃未执行的工具调用。
func applyTruncatedReplyText(reply *llm.Message, truncated string) {
	kept := make([]llm.Content, 0, len(reply.Content)+1)
	for _, part := range reply.Content {
		if part.Type == "text" || part.Type == "tool_use" {
			continue
		}
		kept = append(kept, part)
	}
	if truncated != "" {
		kept = append(kept, llm.Content{Type: "text", Text: truncated})
	}
	reply.Content = kept
	reply.StopReason = llm.StopDone
	reply.ErrorMessage = ""
}
