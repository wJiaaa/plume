// spawn_offer_flow_test.go 在真实壳层里走一遍「要不要另开会话」：模型问完这一轮就结束，输入框照常能用，
// 用户点了卡片以后会话自动接着做；卡片还在时，会话接着跑也不算卡在等人。
package shell

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

const offerTaskBrief = "把安装说明写完整，覆盖三个平台。"

// offerModel 按对话走到哪一步决定怎么回：先问要不要另开会话，收到同意后带着完整说明真正开会话。
// seen 按请求先后留下每次读到的全部对话文字。
type offerModel struct {
	mu   sync.Mutex
	hold chan struct{}
	seen []string
}

func (m *offerModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	last := history[len(history)-1]
	said, result := last.Text(), ""
	for _, c := range last.Content {
		if c.Type == "tool_result" {
			result = c.Result
		}
	}
	var all strings.Builder
	for _, msg := range history {
		all.WriteString(msg.Text() + "\n")
	}
	m.mu.Lock()
	m.seen = append(m.seen, all.String())
	hold := m.hold
	m.mu.Unlock()
	call := func(id string, args map[string]any) (llm.Message, error) {
		raw, _ := json.Marshal(args)
		return llm.Message{
			Role: llm.RoleAssistant, StopReason: llm.StopToolUse,
			Content: []llm.Content{{Type: "tool_use", ID: id, Name: "spawn_session", Input: raw}},
		}, nil
	}
	switch {
	case strings.Contains(result, "Asked the person"):
		said = "问过你了，选好我就继续。"
	case strings.Contains(result, "Started"):
		said = "已经在新会话里开始写。"
	case strings.Contains(said, "顺便把安装说明也写了"):
		return call("call-offer", map[string]any{"initiation": "offer", "title": "写安装说明"})
	case strings.Contains(said, "in a new session. Call spawn_session now"):
		return call("call-launch", map[string]any{
			"initiation": "offer", "proposal_id": "call-offer", "prompt": offerTaskBrief, "context": "fork",
		})
	case strings.Contains(said, "先跑个长的") && hold != nil:
		select {
		case <-hold:
		case <-ctx.Done():
		}
		said = "长的跑完了。"
	default:
		said = "收到。"
	}
	onText(said)
	return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: said}}}, nil
}

func (c *modeChat) say(text string) {
	c.t.Helper()
	if !c.h.app.turns.SendMessageToViewWithDelivery(c.h.app.Views[c.sid], false, text, nil, nil, commands.DeliveryDefault, false) {
		c.t.Fatalf("发送 %q 被拒绝", text)
	}
}

func (c *modeChat) replied(text string) bool {
	return slices.ContainsFunc(c.h.app.Views[c.sid].Messages, func(m *statetranscript.ChatMessage) bool {
		return m != nil && !m.Mine && m.Done && m.Text == text
	})
}

// clickButton 等卡片动画停稳、按钮位置不再变化后再点，免得点在移动途中。
func clickButton(t *testing.T, h *harness, name string) {
	t.Helper()
	find := func() (at ui.Rect) {
		h.tester.Frame()
		for _, acc := range h.tester.AccessAll() {
			if acc.Role == ui.RoleButton && acc.Name == name && acc.Bounds.W > 0 && acc.Bounds.H > 0 {
				at = acc.Bounds
			}
		}
		return at
	}
	var at ui.Rect
	h.applyUntil("按钮 "+name+" 停稳", func() bool {
		prev := find()
		h.tester.Advance(300 * time.Millisecond)
		at = find()
		return at.W > 0 && at == prev
	})
	p := ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}
	h.tester.Press(p, 0)
	h.tester.Release(p)
}

func TestOfferEndsTurnAndAnswerContinuesConversation(t *testing.T) {
	c := openModeChat(t, agent.PermissionAuto)
	h := c.h
	h.tester.SetLocale("zh-Hans")
	model := &offerModel{hold: make(chan struct{})}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return model }

	doneNotices := 0
	h.app.Host.NotifyDesktop = func(_, _, body string) {
		if body == locales.AppNotifyReplyDone() {
			doneNotices++
		}
	}

	c.say("顺便把安装说明也写了")
	h.applyUntil("问完以后这一轮正常结束", func() bool {
		h.tester.Frame()
		return !h.app.IsRunning(c.sid) && len(h.app.AgentRuntime.Approvals()) == 1
	})
	if !c.replied("问过你了，选好我就继续。") {
		t.Fatalf("这一轮应由模型自己收尾：%q", h.tester.Texts())
	}
	if state.HasPendingApproval(h.app.AgentRuntime.Approvals(), c.sid) {
		t.Fatal("等用户选不应算卡住回合")
	}

	// 提问时已经提醒过，这一轮结束不再报完成；卡片还留着的时候，后面的回合照常报。
	if doneNotices != 0 {
		t.Fatalf("在等用户选的这一轮报了 %d 次完成", doneNotices)
	}
	c.say("先说点别的")
	h.applyUntil("后面的回合报一次完成", func() bool { return !h.app.IsRunning(c.sid) && doneNotices == 1 })

	// 卡片还在时用户照常发新消息，会话接着跑，侧聊也仍能替用户暂停它。
	side := seedSideChat(t, h, c.sid)
	c.say("先跑个长的")
	h.applyUntil("新消息已经在跑", func() bool {
		model.mu.Lock()
		defer model.mu.Unlock()
		return slices.ContainsFunc(model.seen, func(s string) bool { return strings.Contains(s, "先跑个长的") })
	})
	if len(h.app.AgentRuntime.Approvals()) != 1 || len(h.app.Views[c.sid].Queue) != 0 {
		t.Fatalf("新消息应直接开始，卡片留着：queue=%+v", h.app.Views[c.sid].Queue)
	}
	if out := pauseMainFromSideChat(t, h, side.ID); out.IsError {
		t.Fatalf("只剩一张不占回合的询问卡时，侧聊应能暂停主会话：%+v", out)
	}
	h.applyUntil("主会话停下", func() bool { return !h.app.IsRunning(c.sid) })
	if len(h.app.AgentRuntime.Approvals()) != 1 {
		t.Fatal("停掉后来的回合不应收走之前的询问")
	}

	clickButton(t, h, "开新会话")
	var spawned session.Summary
	h.applyUntil("会话自动接着做并开出新会话", func() bool {
		h.tester.Frame()
		for _, sum := range h.app.Sessions {
			if sum.SpawnOriginID() == c.sid {
				spawned = sum
			}
		}
		// 新会话跑完会自动回报，主会话可能已经又接了一轮，所以只看这句回复有没有出现过。
		return spawned.ID != "" && !h.app.IsRunning(c.sid) && c.replied("已经在新会话里开始写。")
	})
	if len(h.app.AgentRuntime.Approvals()) != 0 {
		t.Fatalf("选完应收起卡片：%+v", h.app.AgentRuntime.Approvals())
	}
	// 新会话带着这里的对话接着做，但「去开一个会话」那句是说给原会话的，不能带过去。
	recs, err := h.store.Records(context.Background(), spawned.ID)
	if err != nil {
		t.Fatal(err)
	}
	var carried strings.Builder
	for _, rec := range recs {
		carried.WriteString(rec.Message.Text() + "\n")
	}
	if got := carried.String(); !strings.Contains(got, "先跑个长的") || !strings.Contains(got, offerTaskBrief) || strings.Contains(got, "Call spawn_session now") {
		t.Fatalf("新会话带走的对话不对：%q", got)
	}
	h.settle()
	for _, want := range []string{"写安装说明", "另开会话"} {
		if !h.tester.HasText(want) {
			t.Fatalf("对话里应看得出选了什么，缺 %q：%q", want, h.tester.Texts())
		}
	}
}

// TestAcceptedOfferInPlanModeLeavesStartableCard 用户先切到计划模式再点同意：只读期间模型不能替他开会话，
// 这一轮结束后卡片变成可以自己点开始的样子，不会不了了之。
func TestAcceptedOfferInPlanModeLeavesStartableCard(t *testing.T) {
	c := openModeChat(t, agent.PermissionAuto)
	h := c.h
	h.tester.SetLocale("zh-Hans")
	model := &offerModel{}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return model }
	c.say("顺便把安装说明也写了")
	h.applyUntil("问完以后这一轮正常结束", func() bool {
		h.tester.Frame()
		return !h.app.IsRunning(c.sid) && len(h.app.AgentRuntime.Approvals()) == 1
	})

	turnhost.SetSessionPlanMode(&h.app.App, c.sid, true)
	h.app.RT.WaitTurns()
	clickButton(t, h, "开新会话")
	spawn := h.app.nativeCollab.SpawnModule()
	h.applyUntil("没开成的恢复成待开启卡片", func() bool {
		h.tester.Frame()
		view, ok := spawn.ProposalView(context.Background(), c.sid, "call-offer")
		return ok && !h.app.IsRunning(c.sid) && view.Status == collabdata.ProposalPending && view.ErrorText != ""
	})
	for _, sum := range h.app.Sessions {
		if sum.SpawnOriginID() == c.sid {
			t.Fatalf("计划模式下模型不应开出新会话：%+v", sum)
		}
	}
}

// TestAnswerResumesStoppedQueue 用户停掉回合、后面还压着没发出去的消息时点卡片：先发压着的那条，答复随同一轮送到，
// 不会点了没反应。
func TestAnswerResumesStoppedQueue(t *testing.T) {
	c := openModeChat(t, agent.PermissionAuto)
	h := c.h
	h.tester.SetLocale("zh-Hans")
	model := &offerModel{hold: make(chan struct{})}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return model }
	saw := func(text string) bool {
		model.mu.Lock()
		defer model.mu.Unlock()
		return slices.ContainsFunc(model.seen, func(s string) bool { return strings.Contains(s, text) })
	}
	c.say("顺便把安装说明也写了")
	h.applyUntil("问完以后这一轮正常结束", func() bool {
		h.tester.Frame()
		return !h.app.IsRunning(c.sid) && len(h.app.AgentRuntime.Approvals()) == 1
	})
	c.say("先跑个长的")
	h.applyUntil("新消息已经在跑", func() bool { return saw("先跑个长的") })
	c.say("再看看这个")
	h.app.turns.StopSession(c.sid)
	h.applyUntil("停下来，后一条还压着", func() bool {
		return !h.app.IsRunning(c.sid) && len(h.app.Views[c.sid].Queue) == 1
	})

	clickButton(t, h, "就在这里做")
	h.applyUntil("压着的消息发出，答复也送到", func() bool {
		return !h.app.IsRunning(c.sid) && len(h.app.Views[c.sid].Queue) == 0 && saw("再看看这个") && saw("done here")
	})
}
