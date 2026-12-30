package shell

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	chattools "plume/internal/app/chat/tools"
	deskoverlays "plume/internal/app/desktop/overlays"
	sidebarsess "plume/internal/app/sidebar/sessions"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

const (
	groupRanReply    = "跑完了，输出是 hi，顺手建了文件 x。"
	groupFailedReply = "好的，这条命令先不跑了，有需要再叫我。"
)

func groupReply(failed bool) string {
	if failed {
		return groupFailedReply
	}
	return groupRanReply
}

type approvalTestModel struct {
	step atomic.Int32
	// command 是第一步要跑的命令，空时跑 "echo hi && touch x"；more 是之后每一步再跑的一条；
	// reply 按最后一条命令是否没跑成（被拒、被拦或出错）定收尾那句话，空时回 "denied handled"。
	command string
	more    []string
	reply   func(failed bool) string
}

func (m *approvalTestModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *approvalTestModel) StreamWithOptions(_ context.Context, history []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	if n := int(m.step.Add(1)); n <= 1+len(m.more) {
		cmd := m.command
		if n > 1 {
			cmd = m.more[n-2]
		} else if cmd == "" {
			cmd = "echo hi && touch x"
		}
		in, _ := json.Marshal(map[string]any{"command": cmd})
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "tool_use", ID: "call-approval-" + strconv.Itoa(n), Name: "bash", Input: in}},
			StopReason: llm.StopToolUse,
		}, nil
	}
	text := "denied handled"
	if m.reply != nil {
		text = m.reply(lastToolFailed(history))
		if cb.OnText != nil {
			cb.OnText(text)
		}
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: text}},
		StopReason: llm.StopDone,
	}, nil
}

// lastToolFailed 报告历史里最后一条工具结果是否没跑成。
func lastToolFailed(history []llm.Message) bool {
	for i := len(history) - 1; i >= 0; i-- {
		for _, c := range history[i].Content {
			if c.Type == "tool_result" {
				return c.IsError || c.Status == "denied"
			}
		}
	}
	return false
}

func TestApprovalTimeoutAutoDeniesAndPrioritizesNotifications(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.Prefs.SetPermissionMode(string(agent.PermissionAsk))

	s1 := seedTestSession(t, h, "待批准会话", nil)
	s2 := seedTestSession(t, h, "失败会话", nil)
	h.settle()
	sidebarsess.SetSessionActivity(&h.app.App, s2.ID, statenav.ActivityFailed)

	// 1. 验证入队审批触发桌面通知、设置过期时间，并在侧栏分组摘要与通知列表中居于最高优先级。
	notified := 0
	h.app.Host.NotifyDesktop = func(sid, title, body string) {
		if sid == s1.ID && title != "" {
			notified++
		}
	}
	respCh := make(chan agent.ApprovalDecision, 1)
	exp := time.Now().Add(5 * time.Minute)
	chattools.EnqueueApproval(&h.app.App, agent.ApprovalRequest{
		ID:        "req-1",
		CallID:    "call-1",
		SessionID: s1.ID,
		ToolName:  "bash",
		Title:     "运行命令",
	}, respCh, exp)

	if notified != 1 {
		t.Fatalf("入队审批应触发一次桌面通知，实际 %d", notified)
	}
	if !chattools.HasPendingApprovalForSession(&h.app.App, s1.ID) || !chattools.HasPendingApprovalForCall(&h.app.App, "call-1") {
		t.Fatal("入队审批后应能按会话与调用 ID 检索到待审批状态")
	}
	mark, cnt := sidebarsess.GroupActivityOf(&h.app.App, &h.app.sidebar.sessions, []session.Summary{s2, s1})
	if mark != sidebarsess.GroupMarkApproval || cnt != 1 {
		t.Fatalf("分组摘要应优先返回 groupMarkApproval(1)，实际 (%q, %d)", mark, cnt)
	}
	entries := deskoverlays.NotificationEntries(&h.app.App, &h.app.desktop.overlays, locales.In("zh-Hans"))
	if len(entries) < 2 || entries[0].SessionID != s1.ID {
		t.Fatalf("通知菜单应将待批准会话置顶，实际：%+v", entries)
	}
	if got := deskoverlays.UnreadNotificationCount(&h.app.App, &h.app.desktop.overlays); got != 2 {
		t.Fatalf("未读通知数应同时计入待批准与失败会话，实际 %d", got)
	}

	// 验证原子结算：连续两次 resolveApproval 仅放行一次且不阻塞。
	chattools.ResolveApproval(&h.app.App, "req-1", agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman})
	chattools.ResolveApproval(&h.app.App, "req-1", agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman})
	select {
	case dec := <-respCh:
		if dec.Verdict != agent.VerdictAllowOnce {
			t.Fatalf("首次结算应生效 VerdictAllowOnce，实际 %+v", dec)
		}
	default:
		t.Fatal("resolveApproval 应立即向 respCh 发送决策")
	}

	// 2. 验证真实 approver 计时器（统一 5 分钟超时契约）超时自动拒绝并清空待审批列表。
	h.app.turns.ApprovalTimeout = 60 * time.Millisecond
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return &approvalTestModel{} }
	h.app.turns.StartTurn(h.app.Views[s1.ID], "run", nil, false, h.app.Models()[0])

	h.applyUntil("approval timeout", func() bool {
		return !h.app.IsRunning(s1.ID) && len(h.app.AgentRuntime.Approvals()) == 0
	})
	if len(h.app.AgentRuntime.Approvals()) != 0 {
		t.Fatalf("超时后待审批队列应自动清空，剩余 %d 条", len(h.app.AgentRuntime.Approvals()))
	}
	if h.app.IsRunning(s1.ID) {
		t.Fatal("超时自动拒绝后本轮应正常收尾结束")
	}
}
