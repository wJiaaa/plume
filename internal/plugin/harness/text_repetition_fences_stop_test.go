package harness

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// TestLeakedToolArgumentsStopAndStayOutOfHistory 校验模型把工具参数写进正文时尽快停下，且继续后不再把残片发回模型。
func TestLeakedToolArgumentsStopAndStayOutOfHistory(t *testing.T) {
	const prefix = "登录服务不在同一路径，我先找到它。"
	for _, tc := range []struct{ name, prefix string }{
		{"with_text_before", prefix},
		{"leak_from_start", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openGuardTestStore(t)
			h := NewDefaultHarness(agent.NewKernel(store, agent.NewRegistry()))
			ctx := context.Background()
			sess, err := store.Create(ctx)
			if err != nil {
				t.Fatal(err)
			}

			model := &leakedArgumentsModel{prefix: tc.prefix}
			shown := ""
			res, err := h.RunTurn(ctx, model, agent.TurnRequest{SessionID: sess.ID, Text: "接入单点登录"}, agent.TurnCallbacks{
				OnText:        func(delta string) { shown += delta },
				OnTextReplace: func(text string) { shown = text },
			})
			if err != nil {
				t.Fatalf("截停不应返回错误: %v", err)
			}
			if res.Stop.Reason != session.StopReasonStalled || res.Stop.Error != locales.LoopTextRepeated() {
				t.Fatalf("应按重复输出停下，实际 %+v", res.Stop)
			}
			if model.sentBlocks > 100 {
				t.Fatalf("应尽快断开，实际已收到 %d 个代码块", model.sentBlocks)
			}
			if shown != tc.prefix || res.Reply.Text() != tc.prefix {
				t.Fatalf("界面与存盘都只应剩正常正文: shown=%q reply=%q", shown, res.Reply.Text())
			}

			res, err = h.RunTurn(ctx, model, agent.TurnRequest{SessionID: sess.ID, Continue: true}, agent.TurnCallbacks{})
			if err != nil || res.Stop.Reason != session.StopReasonDone {
				t.Fatalf("继续后应正常完成: stop=%+v err=%v", res.Stop, err)
			}
			for _, msg := range model.lastHistory {
				if strings.Contains(msg.Text(), "```") {
					t.Fatalf("参数残片不应再发回模型: %q", msg.Text())
				}
			}
		})
	}
}

type leakedArgumentsModel struct {
	prefix      string
	calls       int
	sentBlocks  int
	lastHistory []llm.Message
}

func (m *leakedArgumentsModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *leakedArgumentsModel) StreamWithOptions(ctx context.Context, history []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.calls++
	m.lastHistory = history
	var text strings.Builder
	emit := func(delta string) {
		text.WriteString(delta)
		if cb.OnText != nil && delta != "" {
			cb.OnText(delta)
		}
	}
	reply := func(reason string) llm.Message {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: text.String()}},
			StopReason: reason,
		}
	}
	if m.calls > 1 {
		emit("已经接好。")
		return reply(llm.StopDone), nil
	}
	emit(m.prefix)
	for i := 0; i < 500; i++ {
		for _, v := range []string{fmt.Sprintf("class Handler%d", i), "sample-service", "**/*.java", "3"} {
			if ctx.Err() != nil {
				return reply(llm.StopAborted), nil
			}
			m.sentBlocks++
			emit("\n  \n  \n\n```\n" + v + "\n```")
		}
	}
	return reply(llm.StopDone), nil
}
